//go:build integration && (darwin || linux)

package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/dashboard"
)

// Run the real server in a private home. The same native ID in two files
// must not let one installation hide the other or redirect a history read.
func TestRovoDefaultRoots(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		companion, legacy, skipRovo bool
	}{
		{name: "serve", legacy: true},
		{name: "serve opt-out", legacy: true, skipRovo: true},
		{name: "companion", companion: true, legacy: true},
		{name: "companion without legacy directory", companion: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := directoryRoot(t)
			mkdir := func(path string) {
				t.Helper()
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			mkdir(filepath.Join(home, ".codex", "sessions"))
			mkdir(filepath.Join(home, ".claude", "projects"))
			const session = "private-rovo-id"
			want := map[string]string{}
			for _, base := range []string{".rovo", ".rovodev"} {
				if !tc.legacy && base == ".rovodev" {
					continue
				}
				dir := filepath.Join(home, base, "sessions", session)
				mkdir(dir)
				path := filepath.Join(dir, "session_context.json")
				document := jsonLine(map[string]any{"id": session, "message_history": []any{
					map[string]any{"kind": "response", "parts": []any{map[string]any{
						"part_kind": "tool-call", "tool_name": "bash", "tool_call_id": base, "args": map[string]any{"command": payloadCanary},
					}}},
					map[string]any{"kind": "request", "parts": []any{map[string]any{
						"part_kind": "tool-return", "tool_name": "bash", "tool_call_id": base, "outcome": "failed",
						"content": payloadCanary, "timestamp": time.Now().UTC().Format(time.RFC3339),
					}}},
				}})
				if err := os.WriteFile(path, document, 0600); err != nil {
					t.Fatal(err)
				}
				want[path] = base
			}
			before := verifySnapshot(t, home)
			ctx, cancel := context.WithTimeout(t.Context(), 3*operationDeadline)
			defer cancel()
			args := []string{"serve", "--listen", "127.0.0.1:0"}
			if tc.skipRovo {
				args = append(args, "--include-rovo=false")
				clear(want)
			}
			if tc.companion {
				args = []string{"serve", "--companion"}
			}
			cmd := exec.CommandContext(ctx, agentviewBinary, args...)
			cmd.Env = []string{"HOME=" + home, "GORACE=atexit_sleep_ms=0"}
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					cmd.Wait()
				}
			}()

			var address string
			scanner := bufio.NewScanner(stdout)
			for scanner.Scan() {
				if !tc.companion {
					address = strings.TrimPrefix(scanner.Text(), "AgentView dashboard: ")
					break
				}
				var frame companionSample
				if json.Unmarshal(scanner.Bytes(), &frame) != nil || strings.Contains(scanner.Text(), session) ||
					strings.Contains(scanner.Text(), home) || strings.Contains(scanner.Text(), payloadCanary) {
					t.Fatal("invalid or non-private companion frame")
				}
				// Rovo saved snapshots can show failures in the dashboard but
				// cannot supply live alerts or persistent inbox shortcuts.
				if frame.Count != 0 || frame.Undated != 0 || frame.Omitted != 0 || len(frame.Items)+len(frame.Inbox) != 0 {
					t.Fatal("Rovo evidence entered the companion failure stream")
				}
				if frame.Status == "ready" && frame.Sources == len(want) {
					address = frame.URL
					break
				}
			}
			u, err := url.Parse(address)
			if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Fragment, "token=") {
				t.Fatal("local dashboard did not become ready")
			}
			client := http.Client{Timeout: operationDeadline}
			get := func(path string, out any) {
				t.Helper()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+u.Host+"/api/"+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(u.Fragment, "token="))
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				data, err := io.ReadAll(resp.Body)
				if err != nil || resp.StatusCode != http.StatusOK || bytes.Contains(data, []byte(payloadCanary)) || json.Unmarshal(data, out) != nil {
					t.Fatal("metadata-only dashboard returned private content or an invalid response")
				}
			}
			var snap dashboard.Snapshot
			for {
				snap = dashboard.Snapshot{}
				get("sessions", &snap)
				if tc.skipRovo {
					for _, root := range snap.Roots {
						if root.Agent == "rovo" {
							t.Fatal("Rovo observer started despite explicit opt-out")
						}
					}
				}
				ready := 0
				for _, source := range snap.Sessions {
					if source.Status == "watching" && source.SnapshotRevision != "" {
						ready++
					}
				}
				if ready == len(want) && len(snap.Roots) >= 2 {
					break
				}
				time.Sleep(30 * time.Millisecond)
			}
			if snap.IncludeContent || len(snap.Sessions) != len(want) {
				t.Fatal("unexpected content opt-in or source count")
			}
			for _, source := range snap.Sessions {
				base, ok := want[source.Path]
				if !ok || source.Agent != "rovo" || source.SessionID != session || source.MenuTarget != "" || source.Metrics.FailureEvidence != 1 {
					t.Fatal("unexpected Rovo source identity, target or failure evidence")
				}
				delete(want, source.Path)
				var page struct{ Events []dashboard.Entry }
				get("history?id="+url.QueryEscape(source.ID), &page)
				if len(page.Events) != 2 || page.Events[1].CallID != base || page.Events[1].Source.Path != source.Path || !page.Events[1].Error {
					t.Fatal("saved history did not come from the selected Rovo source")
				}
			}
			stdin.Close()
			if !tc.companion {
				if err := cmd.Process.Signal(os.Interrupt); err != nil {
					t.Fatal(err)
				}
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(before, verifySnapshot(t, home)) {
				t.Fatal("observation modified the synthetic home")
			}
		})
	}
}
