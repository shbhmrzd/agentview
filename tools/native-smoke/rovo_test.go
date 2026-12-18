package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const rovoTestID = "c414ab65-7e19-4280-a701-91d41f56590c"

func TestRovoLauncherSelection(t *testing.T) {
	for _, tc := range []struct{ name, choice, available, want, calls string }{
		{"prefer standalone", "auto", "rovo,acli", "rovo", "rovo"},
		{"older installation", "auto", "acli", "acli", "rovo,acli"},
		{"explicit standalone", "rovo", "rovo,acli", "rovo", "rovo"},
		{"explicit older", "acli", "rovo,acli", "acli", "acli"},
		{"no silent fallback", "rovo", "acli", "", "rovo"},
		{"missing launchers", "auto", "", "", "rovo,acli"},
		{"invalid selection", "other", "rovo,acli", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			lookup := func(name string) (string, error) {
				calls = append(calls, name)
				for _, available := range strings.Split(tc.available, ",") {
					if available == name {
						return "/test/" + name, nil
					}
				}
				return "", exec.ErrNotFound
			}
			path, kind, err := selectRovoCLI(tc.choice, lookup)
			if strings.Join(calls, ",") != tc.calls {
				t.Fatalf("unexpected lookup order: %v", calls)
			}
			if tc.want == "" {
				if err == nil {
					t.Fatal("missing/invalid CLI accepted")
				}
			} else if err != nil || kind != tc.want || path != "/test/"+tc.want {
				t.Fatalf("selection: %q %q %v", path, kind, err)
			}
		})
	}
}

func TestRovoPlaintextCommands(t *testing.T) {
	for _, kind := range []string{"rovo", "acli"} {
		args, err := rovoArgs(kind, "", t.TempDir(), "seed", "", "MARKER")
		if err != nil {
			t.Fatal(err)
		}
		if kind == "rovo" {
			if args[0] != "legacy" || args[1] != "--config-file" {
				t.Fatalf("standalone must use plaintext legacy: %v", args)
			}
		} else if args[0] != "rovodev" || args[1] != "run" {
			t.Fatalf("incorrect ACLI invocation: %v", args)
		}
	}
	if _, err := rovoArgs("other", "", t.TempDir(), "seed", "", "MARKER"); err == nil {
		t.Fatal("unknown launcher accepted")
	}
}

func TestRovoArgsIsolation(t *testing.T) {
	dir := t.TempDir()
	args, err := rovoArgs("rovo", "test-model", dir, "resume", rovoTestID, "MARKER")
	if err != nil {
		t.Fatal(err)
	}
	value := func(flag string) string {
		for i := range args {
			if args[i] == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	if value("--restore") != rovoTestID || value("--model") != "test-model" || value("--config-file") != filepath.Join(dir, "rovo.yml") || value("--output-file") != filepath.Join(dir, "resume.answer.txt") {
		t.Fatalf("incorrect isolated invocation: %v", args)
	}
	var config struct {
		Sessions        struct{ PersistenceDir string }
		MCP             struct{ MCPConfigPath string }
		ToolPermissions struct {
			Default string
			Tools   map[string]string
			Bash    struct {
				Default  string
				Commands []struct{ Command, Permission string }
			}
		}
	}
	if err := json.Unmarshal([]byte(value("--config-override")), &config); err != nil {
		t.Fatal(err)
	}
	if config.Sessions.PersistenceDir != filepath.Join(dir, "sessions") || config.MCP.MCPConfigPath != filepath.Join(dir, "mcp.json") || config.ToolPermissions.Default != "deny" || config.ToolPermissions.Bash.Default != "deny" || len(config.ToolPermissions.Bash.Commands) != 1 {
		t.Fatalf("unsafe config: %+v", config)
	}
	for name, permission := range config.ToolPermissions.Tools {
		if permission != "deny" {
			t.Fatalf("unexpected allowed tool %s", name)
		}
	}
	if _, overridden := config.ToolPermissions.Tools["bash"]; overridden {
		t.Fatal("tool-level bash override bypasses the command allowlist")
	}
	rule := config.ToolPermissions.Bash.Commands[0]
	pattern := regexp.MustCompile(rule.Command)
	command := "printf MARKER_TOOL"
	if rule.Permission != "allow" || !pattern.MatchString(command) {
		t.Fatal("literal smoke command not allowed")
	}
	for _, other := range []string{command + "; pwd", command + " > file", "pwd", "echo MARKER_TOOL"} {
		if pattern.MatchString(other) {
			t.Fatalf("allowlist accepted %q", other)
		}
	}
	if _, err := rovoArgs("rovo", "", dir, "resume", "../another-session", "MARKER"); err == nil {
		t.Fatal("restored without exact UUID")
	}
}

func rovoEvidence(marker, revision string, generation int64) []observed {
	base := observed{Agent: "rovo", SessionID: rovoTestID, ExecutionState: "unknown", CaptureMode: "snapshot_observation", Source: position{Kind: "snapshot", Path: "source", Revision: revision, Generation: generation}}
	boundary := base
	boundary.Kind = "snapshot.updated"
	request := base
	request.Kind, request.ToolName, request.ToolCallID, request.ID, request.Content, request.Captured = "tool.requested", "bash", "call", "request-id", marker+"_TOOL", true
	args, _ := json.Marshal(map[string]string{"command": rovoCommand(marker)})
	request.Content = string(args)
	requestIndex := 0
	request.Source.ItemIndex = &requestIndex
	result := request
	result.Kind, result.ID = "tool.result", "result-id"
	result.Content = marker + "_TOOL"
	resultIndex := 1
	result.Source.ItemIndex = &resultIndex
	var paired observed
	_ = json.Unmarshal([]byte(`{"is_error":false,"correlation":{"status":"paired","request":{"occurrence_id":"request-id"}}}`), &paired)
	result.IsError, result.Correlation = paired.IsError, paired.Correlation
	assistant := base
	assistant.Kind, assistant.Content, assistant.Captured = "message.assistant", marker, true
	assistantIndex := 2
	assistant.Source.ItemIndex = &assistantIndex
	return []observed{boundary, request, result, assistant}
}

func TestRovoEvidenceRequiresOneCompleteRevision(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func([]observed) []observed
		pass   bool
	}{
		{"valid", func(e []observed) []observed { return e }, true},
		{"trailing assistant text", func(e []observed) []observed { e[3].Content = "MARKER\n\nWhat next?"; return e }, true},
		{"marker embedded in prose", func(e []observed) []observed { e[3].Content = "The requested marker is MARKER"; return e }, false},
		{"marker on later line", func(e []observed) []observed { e[3].Content = "Quoted prompt:\nMARKER"; return e }, false},
		{"prompt echo", func(e []observed) []observed { e[3].Kind = "message.user"; return e }, false},
		{"wrong session", func(e []observed) []observed { e[3].SessionID = "another"; return e }, false},
		{"wrong provider", func(e []observed) []observed { e[3].Agent = "codex"; return e }, false},
		{"wrong source", func(e []observed) []observed { e[3].Source.Path = "elsewhere"; return e }, false},
		{"missing boundary", func(e []observed) []observed { return e[1:] }, false},
		{"unpaired result", func(e []observed) []observed { e[2].Correlation = nil; return e }, false},
		{"wrong command with marker", func(e []observed) []observed { e[1].Content = `{"command":"echo MARKER_TOOL"}`; return e }, false},
		{"wrong request", func(e []observed) []observed { e[2].Correlation.Request.ID = "other"; return e }, false},
		{"unknown tool outcome", func(e []observed) []observed { e[2].IsError = nil; return e }, false},
		{"failed tool", func(e []observed) []observed { *e[2].IsError = true; return e }, false},
		{"missing capture", func(e []observed) []observed { e[2].Captured = false; return e }, false},
		{"cross revision", func(e []observed) []observed { e[2].Source.Revision = strings.Repeat("b", 64); return e }, false},
		{"replacement resets evidence", func(e []observed) []observed {
			return append(e[:3], rovoEvidence("MARKER", strings.Repeat("b", 64), 2)[0], rovoEvidence("MARKER", strings.Repeat("b", 64), 2)[3])
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := make(chan observed, 10)
			for _, e := range tc.mutate(rovoEvidence("MARKER", strings.Repeat("a", 64), 1)) {
				events <- e
			}
			close(events)
			r := &report{Agent: "rovo", SessionID: rovoTestID, Source: "source", Events: map[string]int{}}
			if err := awaitRovo(context.Background(), events, r, "MARKER", time.Second); (err == nil) != tc.pass {
				t.Fatalf("pass=%v, error=%v", tc.pass, err)
			}
		})
	}
}

func TestRovoResumeRequiresNewRevisionAndGeneration(t *testing.T) {
	for _, tc := range []struct {
		revision   string
		generation int64
		pass       bool
	}{{strings.Repeat("a", 64), 2, false}, {strings.Repeat("b", 64), 1, false}, {strings.Repeat("b", 64), 2, true}} {
		events := make(chan observed, 4)
		for _, e := range rovoEvidence("LIVE", tc.revision, tc.generation) {
			events <- e
		}
		close(events)
		r := &report{Agent: "rovo", SessionID: rovoTestID, Source: "source", Events: map[string]int{}, SeedObserved: true, SeedRevision: strings.Repeat("a", 64), Generation: 1}
		if err := awaitRovo(context.Background(), events, r, "LIVE", time.Second); (err == nil) != tc.pass {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}

func TestRovoResumeDiscardsSeedTail(t *testing.T) {
	seedRevision, liveRevision := strings.Repeat("a", 64), strings.Repeat("b", 64)
	events := make(chan observed, 5)
	tail := rovoEvidence("SEED", seedRevision, 1)[3]
	tail.Kind = "record.ignored"
	events <- tail
	for _, e := range rovoEvidence("LIVE", liveRevision, 2) {
		events <- e
	}
	close(events)
	r := &report{Agent: "rovo", SessionID: rovoTestID, Source: "source", Events: map[string]int{}, SeedObserved: true, SeedRevision: seedRevision, Generation: 1}
	if err := awaitRovo(context.Background(), events, r, "LIVE", time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestRovoSourceLookupRejectsAmbiguityAndSymlinks(t *testing.T) {
	for _, scenario := range []string{"empty", "valid", "ambiguous", "symlink", "invalid-id"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			data := []byte(`{"id":"` + rovoTestID + `","message_history":[]}`)
			path := filepath.Join(root, "session_context.json")
			switch scenario {
			case "valid", "ambiguous":
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				if scenario == "ambiguous" {
					dir := filepath.Join(root, "second")
					if err := os.Mkdir(dir, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "session_context.json"), data, 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "symlink":
				target := filepath.Join(t.TempDir(), "context.json")
				if err := os.WriteFile(target, data, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "invalid-id":
				if err := os.WriteFile(path, []byte(`{"id":"../other","message_history":[]}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got, id, err := findRovoSource(root)
			if scenario == "valid" {
				if err != nil || got != path || id != rovoTestID {
					t.Fatalf("lookup: %q %q %v", got, id, err)
				}
			} else if err == nil {
				t.Fatal("unsafe/ambiguous lookup accepted")
			}
		})
	}
}

// Only this subprocess branch simulates a native CLI; it never calls a model.
func TestMain(m *testing.M) {
	if os.Getenv("AGENTVIEW_ROVO_TEST_CLI") == "1" {
		if err := fakeRovoCLI(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeRovoCLI(args []string) error {
	kind := os.Getenv("AGENTVIEW_ROVO_TEST_KIND")
	if kind == "rovo" {
		if len(args) != 1 || args[0] != "--version" {
			if len(args) < 2 || args[0] != "legacy" {
				return fmt.Errorf("standalone CLI requires legacy plaintext mode")
			}
		}
	} else if kind == "acli" {
		if len(args) != 1 || args[0] != "--version" {
			if len(args) < 2 || args[0] != "rovodev" || (args[1] != "--version" && args[1] != "run") {
				return fmt.Errorf("incorrect ACLI command")
			}
		}
	} else {
		return fmt.Errorf("test launcher must be explicit")
	}
	if args[len(args)-1] == "--version" {
		fmt.Println("synthetic-test-cli")
		return nil
	}
	value := func(flag string) string {
		for i := range args {
			if args[i] == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	var config struct {
		Sessions struct{ PersistenceDir string }
	}
	if err := json.Unmarshal([]byte(value("--config-override")), &config); err != nil {
		return err
	}
	marker := strings.Split(strings.Split(args[len(args)-1], "start your final response with ")[1], " on its own first line")[0]
	sessionDir := filepath.Join(config.Sessions.PersistenceDir, rovoTestID)
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		return err
	}
	path := filepath.Join(sessionDir, "session_context.json")
	snapshot := struct {
		ID       string `json:"id"`
		Messages []any  `json:"message_history"`
	}{ID: rovoTestID}
	if value("--restore") != "" {
		if value("--restore") != rovoTestID {
			return fmt.Errorf("wrong restored ID")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &snapshot); err != nil {
			return err
		}
	}
	call := filepath.Base(value("--output-file"))
	message := func(kind string, part map[string]any) map[string]any {
		return map[string]any{"kind": kind, "parts": []any{part}}
	}
	snapshot.Messages = append(snapshot.Messages,
		message("request", map[string]any{"part_kind": "user-prompt", "content": marker}),
		message("response", map[string]any{"part_kind": "tool-call", "tool_name": "bash", "tool_call_id": call, "args": map[string]any{"command": rovoCommand(marker)}}),
		message("request", map[string]any{"part_kind": "tool-return", "tool_name": "bash", "tool_call_id": call, "content": marker + "_TOOL", "outcome": "success"}),
		message("response", map[string]any{"part_kind": "text", "content": marker + "\n\nSynthetic follow-up sentence."}))
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".next", data, 0600); err != nil {
		return err
	}
	if err = os.Rename(path+".next", path); err != nil {
		return err
	}
	return os.WriteFile(value("--output-file"), []byte(marker+"\n\nSynthetic follow-up sentence."), 0600)
}

func TestRovoHarnessSyntheticProcessPipeline(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "agentview")
	args := []string{"build", "-o", binary}
	if os.Getenv("AGENTVIEW_QA_RACE") == "1" {
		args = append(args, "-race")
	}
	args = append(args, "../../cmd/agentview")
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		t.Fatalf("build viewer: %v: %s", err, out)
	}
	cli, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"rovo", "acli"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("AGENTVIEW_ROVO_TEST_CLI", "1")
			t.Setenv("AGENTVIEW_ROVO_TEST_KIND", kind)
			r := &report{Agent: "rovo", NativeCLI: kind, Outcome: "failed", Stage: "preflight", Events: map[string]int{}}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := runRovoCLI(ctx, r, binary, t.TempDir(), cli, 10*time.Second); err != nil {
				t.Fatalf("stage %s: %v", r.Stage, err)
			}
			if !r.SeedObserved || !r.LiveObserved || !r.ToolEvidence || !r.MetadataOnly || !r.SourceUnchanged || r.SeedRevision == r.LiveRevision || r.Stage != "complete" {
				t.Fatalf("incomplete evidence: %+v", r)
			}
			if r.Version == "" || (r.RuntimeVersion != "") != (kind == "acli") {
				t.Fatalf("incorrect version provenance: %+v", r)
			}
		})
	}
}
