//go:build integration && (darwin || linux)

package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Independent fixture processes exercise discovery and replacements through the
// built CLI. Browser tests separately run the built dashboard HTTP process.
func TestRovoDirectoryProcesses(t *testing.T) {
	root := directoryRoot(t)
	path := filepath.Join(root, "session_context.json")
	writer := startFixtureWriter(t, path)
	document := func(id, text string) []byte {
		return jsonLine(map[string]any{"id": id, "message_history": []any{map[string]any{"kind": "response", "parts": []any{map[string]any{"part_kind": "text", "content": text}}}}})
	}
	writer.send(t, "snapshot", document("initial", "EARLIER"))
	v := directoryViewer(t, "rovo", root, "none")
	directoryBoundary(t, v, "source.ready", path, false)
	until := func(kind, source string) event {
		t.Helper()
		for i := 0; i < 40; i++ {
			e := v.nextEvent(t)
			if e.Kind == kind && (source == "" || e.Source.Path == source) {
				return e
			}
			switch e.Kind {
			case "source.discovered", "source.ready", "source.metadata", "source.available", "snapshot.recovered", "snapshot.unstable":
			default:
				t.Fatalf("unexpected event before %s: %s", kind, e.Raw)
			}
		}
		t.Fatal("event barrier exceeded")
		return event{}
	}
	phase := func(e event, want string) {
		t.Helper()
		var value struct {
			Phase string `json:"observation_phase"`
		}
		if err := json.Unmarshal(e.Raw, &value); err != nil || value.Phase != want {
			t.Fatalf("phase %q, want %q", value.Phase, want)
		}
	}
	writer.send(t, "rewrite", []byte(`{"id":`))
	until("snapshot.invalid", path)
	writer.send(t, "snapshot", document("initial", "AFTER_ATTACH"))
	boundary := until("snapshot.updated", path)
	phase(boundary, "snapshot_update")
	message := v.next(t, "message.assistant")
	phase(message, "snapshot_update")
	if message.Content != "AFTER_ATTACH" || boundary.Source.Generation != 2 {
		t.Fatal("replacement not observed")
	}
	nested := filepath.Join(root, "later", "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(nested, "session_context.json")
	// The writer creates an empty file before accepting its first command.
	// Publish only the completed snapshot under the discoverable filename.
	second := startFixtureWriter(t, newPath+".pending")
	second.send(t, "snapshot", document("new-session", "DISCOVERED_HISTORY"))
	if err := os.Rename(second.path, newPath); err != nil {
		t.Fatal(err)
	}
	second.path = newPath // assertUnchanged checks the published file after the final ping.
	boundary = until("snapshot.updated", newPath)
	phase(boundary, "discovered_history")
	message = v.next(t, "message.assistant")
	if message.SessionID != "new-session" || message.Content != "DISCOVERED_HISTORY" {
		t.Fatal("new discovery identity")
	}
	writer.send(t, "hide", nil)
	until("source.unavailable", path)
	writer.send(t, "show", nil)
	until("source.available", path)
	// A metadata observation after same-byte reappearance is allowed; a replayed
	// snapshot boundary is not. The next changed document must be generation 3.
	writer.send(t, "snapshot", []byte(`{"id":"initial","message_history":[]}`))
	boundary = until("snapshot.updated", path)
	if boundary.Source.Generation != 3 {
		t.Fatal("same-byte reappearance incremented generation")
	}
	until("source.metadata", path) // Independently observed sidecar follows the accepted projection.
	v.stop(t, os.Interrupt)
	writer.send(t, "ping", nil)
	second.send(t, "ping", nil)
	writer.assertUnchanged(t)
	second.assertUnchanged(t)
}
