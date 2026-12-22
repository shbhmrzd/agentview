//go:build integration && (darwin || linux)

package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Decode the private wire format independently of the server. No transcript
// fields belong here, even if an agent supplies them as metadata.
type companionSample struct {
	RevealKey                        string `json:"reveal_key"`
	Version                          int
	URL, Status                      string
	Sources, Count, Undated, Omitted int
	Inbox                            []struct {
		ID, Source, Agent, Target, Kind string
		At                              int64
		Live, Worker                    bool
	}
	Items []struct {
		Agent, Target, Kind string
		At                  int64
	}
}

func TestCompanionProcess(t *testing.T) {
	root := directoryRoot(t)
	codex, claude := filepath.Join(root, "one"), filepath.Join(root, "two")
	sessions, projects := filepath.Join(codex, "sessions"), filepath.Join(claude, "projects")
	for _, dir := range []string{sessions, projects} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	// Six recent failures exceed the menu's five slots. The two other
	// transcripts have fresh mtimes, but old and missing failure times.
	now := time.Now().UTC().Truncate(time.Second)
	for i := range 8 {
		id := fmt.Sprintf("private-claude-%d", i)
		block := map[string]any{"type": "tool_result", "tool_use_id": "call-1", "is_error": true, "content": payloadCanary}
		result := map[string]any{
			"type": "user", "sessionId": id,
			"message": map[string]any{"role": "user", "content": []any{block}},
		}
		at := now.Add(-time.Duration(i+2) * time.Minute)
		if i == 6 {
			at = now.Add(-25 * time.Hour)
		}
		if i != 7 {
			result["timestamp"] = at.Format(time.RFC3339)
		}
		data := append(seed("claude", id), tool("claude", id, false)...)
		if err := os.WriteFile(filepath.Join(projects, id+".jsonl"), append(data, jsonLine(result)...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const codexID = "private-codex"
	file := filepath.Join(sessions, "rollout-private.jsonl")
	initial := append(seed("codex", codexID), tool("codex", codexID, false)...)
	if err := os.WriteFile(file, initial, 0600); err != nil {
		t.Fatal(err)
	}
	before := verifySnapshot(t, root)

	ctx, cancel := context.WithTimeout(t.Context(), 7*operationDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, agentviewBinary, "serve", "--companion")
	cmd.Env = []string{"HOME=" + root, "CODEX_HOME=" + codex, "CLAUDE_CONFIG_DIR=" + claude, "GORACE=atexit_sleep_ms=0"}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()

	// Do not log raw status lines or the bearer token, even on failure.
	urlPattern := regexp.MustCompile(`^(http://127\.0\.0\.1:[1-9][0-9]{0,4})/#token=([0-9a-f]{64})$`)
	targetPattern := regexp.MustCompile(`^[0-9a-f]{32}$`)
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	var endpoint, token string
	wait := func(count int) companionSample {
		t.Helper()
		var frame companionSample
		for scanner.Scan() {
			line := scanner.Text()
			frame = companionSample{}
			decoder := json.NewDecoder(strings.NewReader(line))
			decoder.DisallowUnknownFields()
			if !json.Valid([]byte(line)) || decoder.Decode(&frame) != nil || frame.Version != 1 || len(frame.Items) > 5 {
				t.Fatal("invalid companion frame")
			}
			for _, private := range []string{root, payloadCanary, "private-", "exec_command", "Bash"} {
				if strings.Contains(line, private) {
					t.Fatal("private field in companion output")
				}
			}
			parts := urlPattern.FindStringSubmatch(frame.URL)
			if parts == nil || token != "" && (token != parts[2] || endpoint != parts[1]) {
				t.Fatal("invalid or changing private dashboard URL")
			}
			endpoint, token = parts[1], parts[2]
			if !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(frame.RevealKey) || frame.RevealKey == token || strings.Contains(frame.URL, frame.RevealKey) {
				t.Fatal("missing or exposed private credential")
			}
			if frame.Status == "ready" && frame.Sources == 9 && frame.Count == count {
				if frame.Undated != 1 || len(frame.Items) != 5 {
					t.Fatal("incorrect failure window")
				}
				if frame.Omitted != 0 || len(frame.Inbox) != count+1 {
					t.Fatal("expected recent sources and the 25-hour-old failure")
				}
				sources := map[string]bool{}
				for i, row := range frame.Inbox {
					if !targetPattern.MatchString(row.ID) || !targetPattern.MatchString(row.Source) || !targetPattern.MatchString(row.Target) || row.Worker || row.Kind != "tool" || sources[row.Source] {
						t.Fatal("invalid inbox entry")
					}
					sources[row.Source] = true
					if row.Live != (row.Agent == "codex") {
						t.Fatal("only appended evidence may alert")
					}
					if i < len(frame.Items) && row.Target != frame.Items[i].Target {
						t.Fatal("inbox/menu target mismatch")
					}
				}
				seen := map[string]bool{}
				for i, item := range frame.Items {
					if !targetPattern.MatchString(item.Target) || seen[item.Target] || item.Kind != "tool" || i > 0 && item.At >= frame.Items[i-1].At {
						t.Fatal("incorrect failure order, kind or target")
					}
					seen[item.Target] = true
				}
				return frame
			}
		}
		t.Fatalf("status stream ended before %d failures (sources %d, failures %d, context %v)", count, frame.Sources, frame.Count, ctx.Err())
		return frame
	}
	first := wait(6)
	if first.Items[0].Agent != "claude" || first.Items[0].At != now.Add(-2*time.Minute).Unix() {
		t.Fatal("incorrect latest historical failure")
	}

	result := jsonLine(map[string]any{
		"type": "response_item", "ordinal": 3, "timestamp": now.Add(-time.Minute).Format(time.RFC3339),
		"payload": map[string]any{"type": "function_call_output", "call_id": "call-1", "output": `{"exit_code":1,"output":"FAIL"}`},
	})
	writer, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Write(result); err != nil {
		t.Fatal(err)
	}
	before[file] += string(result)
	next := wait(7)
	if !next.Inbox[0].Live || next.Inbox[1].ID != first.Inbox[0].ID {
		t.Fatal("live update displaced an unrelated review identity")
	}
	if next.Items[0].Agent != "codex" || next.Items[0].At != now.Add(-time.Minute).Unix() || next.Items[1].Target != first.Items[0].Target {
		t.Fatal("appended failure did not lead the menu or stable target changed")
	}

	client := http.Client{Timeout: operationDeadline}
	for _, authorized := range []bool{false, true} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/sessions", nil)
		if err != nil {
			t.Fatal(err)
		}
		if authorized {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || bytes.Contains(body, []byte(token)) || bytes.Contains(body, []byte(payloadCanary)) {
			t.Fatal("invalid private response")
		}
		if !authorized {
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatal("missing authorization accepted")
			}
			continue
		}
		var snapshot struct {
			IncludeContent bool `json:"include_content"`
			Sessions       []struct {
				Target string `json:"menu_target"`
				ID     string `json:"session_id"`
			}
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &snapshot) != nil || snapshot.IncludeContent || len(snapshot.Sessions) != 9 {
			t.Fatal("incorrect dashboard metadata")
		}
		targets := map[string]string{}
		for _, s := range snapshot.Sessions {
			targets[s.Target] = s.ID
		}
		if targets[next.Items[0].Target] != codexID || targets[first.Items[0].Target] != "private-claude-0" {
			t.Fatal("menu targets do not resolve in dashboard")
		}
	}

	// Closing the parent's input pipe must stop the observer, even while
	// the original writer retains its open file descriptor.
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	// Consume any in-flight status line before waiting for process exit.
	for scanner.Scan() {
	}
	if err := cmd.Wait(); err != nil || scanner.Err() != nil || stderr.Len() != 0 {
		t.Fatalf("companion shutdown failed: %v, stream: %v, stderr bytes: %d", err, scanner.Err(), stderr.Len())
	}
	if !maps.Equal(before, verifySnapshot(t, root)) {
		t.Fatal("companion changed local files")
	}
	if _, err := writer.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
}

func TestCompanionRequiresParentPipeAndRejectsServeOptions(t *testing.T) {
	root := directoryRoot(t)
	for _, arg := range []string{"", "--include-content", "--include-rovo", "--listen=127.0.0.1:0", "--agent=all"} {
		ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
		cmd := exec.CommandContext(ctx, agentviewBinary, "serve", "--companion")
		// With no option, the child gets /dev/null rather than a pipe. For
		// conflicts, provide a real pipe to isolate the argument validation.
		if arg != "" {
			cmd.Args = append(cmd.Args, arg)
			cmd.Stdin = strings.NewReader("")
		}
		cmd.Env = []string{"HOME=" + root, "GORACE=atexit_sleep_ms=0"}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		cancel()
		if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "#token=") {
			t.Errorf("expected usage error without a private URL for %s", arg)
		}
	}
}
