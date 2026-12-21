package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testReviewTarget = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const testFindingID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func reviewPost(origin, bearer, body string) *http.Request {
	r := httptest.NewRequest("POST", "http://127.0.0.1:1234/api/desktop-review", strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Authorization", bearer)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func reviewServer() *Server {
	return &Server{authority: "127.0.0.1:1234", hosts: acceptedHosts("127.0.0.1:1234"), token: "private", Store: NewStore(false)}
}

func TestDesktopReviewAuthorization(t *testing.T) {
	s := reviewServer()
	const origin = "http://127.0.0.1:1234"
	const bearer = "Bearer private"
	body := fmt.Sprintf(`{"target":%q,"reviewed":true}`, testReviewTarget)
	check := func(r *http.Request, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
	}
	check(reviewPost(origin, bearer, body), 405)
	s.reviews = newReviewBridge()
	check(reviewPost(origin, "", body), 401)
	check(reviewPost(origin, "private", body), 403)
	check(reviewPost("", bearer, body), 403)
	check(reviewPost("http://localhost:1234", bearer, body), 403)
	check(reviewPost("https://example.test", bearer, body), 403)
	for _, input := range []string{body + "{}", body + strings.Repeat(" ", 513), strings.Replace(body, "true", "null", 1), strings.Replace(body, "reviewed", "other", 1), strings.Replace(body, testReviewTarget, "missing", 1)} {
		check(reviewPost(origin, bearer, input), 400)
	}
	req := reviewPost(origin, bearer, body)
	req.Header.Set("Content-Type", "text/plain")
	check(req, 415)
}

func TestDesktopReviewExactAcknowledgement(t *testing.T) {
	s := reviewServer()
	b := newReviewBridge()
	s.reviews = b
	frame := func(value bool, nonce string, ok bool) {
		msg := fmt.Sprintf(`{"states":{%q:%t}`, testFindingID, value)
		if nonce != "" {
			msg += fmt.Sprintf(`,"ack":%q,"ok":%t`, nonce, ok)
		}
		b.read(strings.NewReader(msg + "}\n"))
	}
	frame(false, "", false)
	row := inboxItem{ID: testFindingID, menuItem: menuItem{Target: testReviewTarget}}
	session := Session{inboxReady: true, Status: "watching", MenuTarget: testReviewTarget, inboxID: testFindingID}
	for _, tc := range []struct {
		name                     string
		current, reviewed, saved bool
		status                   int
	}{
		{"replaced", false, true, true, 409}, {"failed storage", true, true, false, 503}, {"review", true, true, true, 200}, {"reopen", true, false, true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"target":%q,"reviewed":%t}`, testReviewTarget, tc.reviewed)
			r := reviewPost("http://127.0.0.1:1234", "Bearer private", body)
			result := make(chan int, 1)
			go func() { w := httptest.NewRecorder(); s.Handler().ServeHTTP(w, r); result <- w.Code }()
			var p *reviewRequest
			select {
			case p = <-b.requests:
			case <-time.After(time.Second):
				t.Fatal("request missing")
			}
			if status := b.submit(r, testReviewTarget, true); status != 429 {
				t.Fatal("accepted concurrent mutation")
			}
			if !tc.current {
				if b.command(p, nil) != nil {
					t.Fatal("replayed stale target")
				}
			} else {
				cmd := b.command(p, []inboxItem{row})
				if cmd == nil || cmd.ID != row.ID || cmd.Reviewed != tc.reviewed {
					t.Fatal("incorrect command")
				}
				frame(false, strings.Repeat("d", 32), true)
				select {
				case <-result:
					t.Fatal("accepted unrelated acknowledgement")
				default:
				}
				frame(tc.reviewed && tc.saved, cmd.Nonce, tc.saved)
			}
			select {
			case status := <-result:
				if status != tc.status {
					t.Fatalf("response %d", status)
				}
			case <-time.After(time.Second):
				t.Fatal("missing result")
			}
			projected := b.project([]Session{session})
			if value, ok := projected[testReviewTarget]; !ok || value != (tc.current && tc.saved && tc.reviewed) {
				t.Fatal("wrong projection")
			}
			raw, _ := json.Marshal(projected)
			if strings.Contains(string(raw), testFindingID) {
				t.Fatal("stable finding ID leaked")
			}
		})
	}
	session.inboxID = "new"
	if len(b.project([]Session{session})) != 0 {
		t.Fatal("old decision applied to replacement")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if b.submit(httptest.NewRequestWithContext(ctx, "POST", "/", nil), testReviewTarget, false) != 503 || b.pending != nil {
		t.Fatal("disconnect retained a pending update")
	}
}

func TestDesktopReviewInvalidParentFrames(t *testing.T) {
	for _, data := range []string{"{}", `{"states":{"bad":true}}`, `{"states":{},"ok":true}`, `{"states":{},"ack":"bad","ok":true}`, `{"states":{},"other":1}`, strings.Repeat(" ", 17000) + "{}"} {
		b := newReviewBridge()
		b.read(strings.NewReader(data + "\n" + `{"states":{}}`))
		if b.states != nil {
			t.Fatal("accepted a malformed frame or kept reading")
		}
	}
}
