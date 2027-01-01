package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

//go:embed web/*
var assets embed.FS

type Options struct {
	demo           bool
	TracesOnly     bool
	Roots          []Root
	IncludeContent bool
	MaxRecordBytes int
	Poll           time.Duration
}

type Server struct {
	revealKey      string
	reviews        *reviewBridge
	failureKey     string
	evidenceBudget *observe.EvidenceBudget
	Store          *Store
	options        Options
	token          string
	authority      string
	hosts          map[string]bool
	historySlots   chan struct{}
	historyMu      sync.Mutex
	histories      map[string]*historyRead
}

func NewServer(options Options, authority string) (*Server, error) {
	if options.TracesOnly {
		if len(options.Roots) != 0 || options.IncludeContent || options.Poll != 0 || options.MaxRecordBytes != 0 {
			return nil, fmt.Errorf("traces-only mode cannot use session observer options")
		}
		// Static assets only. No session store, API token or file readers.
		return &Server{options: options, authority: authority, hosts: acceptedHosts(authority)}, nil
	}
	if options.Poll < 100*time.Millisecond {
		return nil, fmt.Errorf("poll must be at least 100ms")
	}
	if options.MaxRecordBytes < 1 || options.MaxRecordBytes > observe.MaxRecordBytes {
		return nil, fmt.Errorf("invalid maximum record size")
	}
	if len(options.Roots) == 0 {
		return nil, fmt.Errorf("at least one session directory is required")
	}
	roots := make([]Root, 0, len(options.Roots))
	seen := make(map[string]bool)
	for _, root := range options.Roots {
		if root.Agent != "claude" && root.Agent != "codex" && root.Agent != "rovo" && root.Agent != "copilot" {
			return nil, fmt.Errorf("dashboard supports claude, codex, copilot and rovo")
		}
		path, err := filepath.Abs(resolveRoot(root.Path, root.WaitForCreation))
		if err != nil {
			return nil, err
		}
		root.Path = path
		// Two Rovo installations can share a directory through a symlink.
		// Run one reader per canonical provider path, never per session ID.
		key := sourceID(root.Agent, root.Path)
		if !seen[key] {
			seen[key] = true
			roots = append(roots, root)
		}
	}
	options.Roots = roots
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	return &Server{failureKey: rand.Text(), evidenceBudget: observe.NewEvidenceBudget(64 * 1024 * 1024), Store: NewStore(options.IncludeContent), options: options, token: hex.EncodeToString(secret), authority: authority, hosts: acceptedHosts(authority), historySlots: make(chan struct{}, 2)}, nil
}

// acceptedHosts is the exact listener authority plus localhost on the same
// port when the listener is loopback. Browsers resolve localhost to loopback
// without DNS, so the alias does not reopen DNS rebinding; any other Host,
// including attacker-controlled names that resolve to 127.0.0.1, is rejected.
func acceptedHosts(authority string) map[string]bool {
	hosts := map[string]bool{authority: true}
	host, port, err := net.SplitHostPort(authority)
	if ip := net.ParseIP(host); err == nil && ip != nil && ip.IsLoopback() {
		hosts[net.JoinHostPort("localhost", port)] = true
	}
	return hosts
}

// Close releases idle reader evidence after request handling has stopped.
func (s *Server) Close() {
	s.historyMu.Lock()
	readers := s.histories
	s.histories = nil
	for _, h := range readers {
		h.retired.Store(true)
	}
	s.historyMu.Unlock()
	for _, h := range readers {
		closeHistory(h)
	}
}

func (s *Server) URL() string {
	if s.options.TracesOnly {
		return "http://" + s.authority + "/traces.html"
	}
	return "http://" + s.authority + "/#token=" + s.token
}

// Watch owns observers only; cancellation neither signals nor writes to agents.
func (s *Server) Watch(ctx context.Context) {
	s.watch(ctx, false)
}

func (s *Server) watch(ctx context.Context, companion bool) {
	var wg sync.WaitGroup
	for _, root := range s.options.Roots {
		root := root
		wg.Add(1)
		go func() {
			defer wg.Done()
			if root.WaitForCreation && !s.awaitRoot(ctx, root) {
				return
			}
			root.Status = "indexing"
			s.Store.SetRoot(root)
			normalizer := observe.NormalizerOptions{IncludeContent: s.options.IncludeContent, EvidenceBudget: s.evidenceBudget}
			if root.Agent == "rovo" {
				normalizer.SnapshotWindow = &observe.SnapshotWindow{Mode: "recent", Limit: maxSessionEvents}
			}
			directory, err := observe.NewDirectory(observe.DirectoryOptions{
				Agent: root.Agent, Root: root.Path, History: "all",
				Normalizer: normalizer, MaxRecordBytes: s.options.MaxRecordBytes,
				ReadyPerGeneration: companion && (root.Agent == "codex" || root.Agent == "claude"),
			})
			if err == nil {
				err = directory.RunBatches(ctx, s.options.Poll, func(events []observe.Event) error { s.Store.ApplyBatch(events); return ctx.Err() })
			}
			if err != nil && ctx.Err() == nil {
				root.Status, root.Detail = "unavailable", err.Error()
				s.Store.SetRoot(root)
			}
		}()
	}
	wg.Wait()
}

func (s *Server) Handler() http.Handler {
	static, _ := fs.Sub(assets, "web")
	files := http.FileServer(http.FS(static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		// Strict authority + origin + per-launch bearer token keep private local
		// transcripts out of unrelated websites and DNS rebinding requests.
		if !s.hosts[r.Host] {
			http.Error(w, "invalid host: this AgentView dashboard only answers at http://"+s.authority+"/. Open the complete URL printed in the terminal.", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && (!strings.HasPrefix(origin, "http://") || !s.hosts[strings.TrimPrefix(origin, "http://")]) {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
		reviewWrite := s.reviews != nil && r.URL.Path == "/api/desktop-review" && r.Method == http.MethodPost
		revealRead := s.revealKey != "" && r.Method == http.MethodPost && r.URL.Path == "/api/reveal"
		if r.Method != http.MethodGet && !reviewWrite && !revealRead {
			w.Header().Set("Allow", "GET")
			http.Error(w, "read-only API", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/traces.html", "/traces.css", "/traces.mjs", "/efficiency.mjs", "/assessments.mjs", "/trace-checks.mjs", "/trace-bundle.mjs", "/wait-analysis.mjs", "/trace-analysis.mjs", "/trace-demo.mjs", "/sdk-evidence.mjs", "/otlp.mjs", "/themes.css", "/theme.js":
			files.ServeHTTP(w, r)
			return
		}
		if s.options.TracesOnly {
			if r.URL.Path == "/" {
				http.Redirect(w, r, "/traces.html", http.StatusFound)
			} else {
				http.NotFound(w, r)
			}
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) != 1 {
				http.Error(w, "Open the complete URL printed by AgentView to connect.", http.StatusUnauthorized)
				return
			}
			if revealRead {
				s.reveal(w, r)
				return
			}
			if reviewWrite {
				s.reviewFailure(w, r)
				return
			}
			s.api(w, r)
			return
		}
		switch r.URL.Path {
		case "/file-edits.mjs", "/files-panel.mjs":
			files.ServeHTTP(w, r)
		case "/", "/app.js", "/active-work.mjs", "/active-work-model.mjs", "/active-work.css", "/workspace.mjs", "/workspace.css", "/inspector.mjs", "/inspector.css", "/reveal.mjs", "/reveal.css", "/style.css", "/investigation.mjs", "/investigation.css", "/investigation-links.mjs", "/helpers.mjs", "/tour.mjs", "/conversations.mjs", "/outline.mjs", "/work-findings.mjs", "/work-findings.css", "/repeated-work.mjs", "/session-comparison.mjs", "/comparison-panel.mjs", "/check-evidence.mjs", "/pytest-checks.mjs", "/npm-checks.mjs", "/jvm-checks.mjs", "/comparison.css", "/coordination-replay.mjs", "/timeline-sources.mjs", "/timeline-order.mjs", "/timeline-frame.mjs", "/timeline-details.mjs", "/timeline-analysis.mjs", "/timeline-checks.mjs", "/timeline-panel.mjs", "/timeline.css", "/replay-panel.mjs", "/replay.css", "/attention.css", "/attention-model.mjs", "/attention.mjs", "/verification.mjs", "/verification-claims.mjs", "/tool-retries.mjs", "/failure-recovery.mjs", "/failure-followup.mjs", "/failure-trail.mjs", "/failure-tree-sources.mjs", "/failure-tree-analysis.mjs", "/failure-tree-panel.mjs", "/failure-tree.css", "/verification-panel.mjs", "/revision-panel.mjs", "/revision-comparison.mjs", "/revision-order.mjs", "/revision-git.mjs", "/delegated-verification.mjs", "/verification.css":
			files.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/investigation" {
		s.investigation(w, r)
		return
	}
	if r.URL.Path == "/api/sessions" {
		snapshot := s.Store.Snapshot()
		snapshot.Demo = s.options.demo
		// The first inventory can be empty while root observers are starting.
		// Derive the landing view from configuration, not the first poll's timing.
		for _, root := range s.options.Roots {
			if root.Agent != s.options.Roots[0].Agent {
				snapshot.MultiProvider = true
				break
			}
		}
		if s.reviews != nil {
			if s.revealKey != "" {
				for i := range snapshot.Sessions {
					snapshot.Sessions[i].RevealRef = revealRef(&snapshot.Sessions[i])
				}
			}
			writeJSON(w, struct {
				Snapshot
				DesktopReviews map[string]bool `json:"desktop_reviews"`
				Indexing       map[string]bool `json:"desktop_indexing,omitempty"`
			}{snapshot, s.reviews.project(snapshot.Sessions), desktopIndexing(s.options.Roots, snapshot)})
			return
		}
		writeJSON(w, snapshot)
		return
	}
	if r.URL.Path == "/api/agents" {
		tree, ok := s.Store.AgentTree(r.URL.Query().Get("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, tree)
		return
	}
	if r.URL.Path != "/api/session" && r.URL.Path != "/api/history" && r.URL.Path != "/api/export" {
		http.NotFound(w, r)
		return
	}
	session, entries, ok := s.Store.Session(r.URL.Query().Get("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/api/export" {
		s.export(w, r, session)
		return
	}
	if r.URL.Path == "/api/session" {
		writeJSON(w, struct {
			Session Session `json:"session"`
			Events  []Entry `json:"events"`
		}{session, entries})
		return
	}
	s.history(w, r, session)
}

// Serve binds only to an explicit loopback IP. Port zero is useful in tests.
func Serve(ctx context.Context, address string, options Options, out io.Writer) error {
	return serve(ctx, address, options, out, nil)
}

func serve(ctx context.Context, address string, options Options, out io.Writer, parent io.Reader) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("listen address must use a loopback IP, e.g. 127.0.0.1:7433")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	view, err := NewServer(options, listener.Addr().String())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	companion := parent != nil
	if companion {
		view.reviews = newReviewBridge()
		var private [32]byte
		rand.Read(private[:])
		view.revealKey = hex.EncodeToString(private[:])
		go func() {
			view.reviews.read(parent)
			cancel()
		}()
	}
	var watchers sync.WaitGroup
	if !options.TracesOnly {
		watchers.Go(func() { view.watch(ctx, companion) })
	}
	httpServer := &http.Server{Handler: view.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 * 1024, BaseContext: func(net.Listener) context.Context { return ctx }}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = httpServer.Shutdown(shutdown)
	}()
	if _, err := url.Parse(view.URL()); err != nil {
		return err
	}
	var failed chan error
	if companion {
		// A stopped parent may no longer be consuming the pipe. Never hold the
		// store lock while writing, or gate shutdown on a blocked stdout write.
		failed = make(chan error, 1)
		go func() {
			if err := view.publishMenu(ctx, out); err != nil {
				failed <- err
				cancel()
			}
		}()
	} else {
		notice := "Observing session files only."
		if options.TracesOnly {
			notice = "Trace files open in your browser. Session discovery is off."
		} else if options.demo {
			notice = "Synthetic demo only. No personal session directories are watched."
		}
		fmt.Fprintf(out, "AgentView dashboard: %s\n%s Ctrl-C stops AgentView.\n", view.URL(), notice)
	}
	err = httpServer.Serve(listener)
	cancel()
	watchers.Wait()
	<-shutdownDone
	view.Close()
	if err == http.ErrServerClosed {
		select {
		case writeErr := <-failed:
			return writeErr
		default:
			return nil
		}
	}
	return err
}
