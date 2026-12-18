//go:build integration && (darwin || linux)

package integration_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestFixtureProcessesRecentSnapshotWindow(t *testing.T) {
	for _, content := range []bool{false, true} {
		t.Run(fmt.Sprintf("content=%t", content), func(t *testing.T) {
			w := startFixtureWriter(t, "session_context.json")
			const session = "rovo-window-process"
			document := func(older int, answer string) []byte {
				return []byte(`{"id":"` + session + `","message_history":[
{"kind":"response","parts":[` + strings.Repeat(`{"part_kind":"thinking","content":"`+reasoningCanary+`"},{"part_kind":"text","content":"older"},`, older) + `{"part_kind":"tool-call","tool_name":"bash","tool_call_id":"call","args":{"command":"` + payloadCanary + `"}}]},
{"kind":"request","parts":[{"part_kind":"tool-return","tool_name":"bash","tool_call_id":"call","outcome":"success","content":"` + payloadCanary + `"}]},
{"kind":"response","parts":[{"part_kind":"text","content":"` + answer + `"},` + strings.Repeat(`{"part_kind":"thinking","content":"`+reasoningCanary+`"},`, 300) + `{"part_kind":"thinking","content":"` + reasoningCanary + `"}]}]}`)
			}
			initial := document(300, payloadCanary+" initial")
			w.send(t, "snapshot", initial)
			v := startViewer(t, "rovo", w.path, content, "--snapshot-window", "recent", "--snapshot-limit", "3")
			read := func(data []byte, generation int64, omitted int, answer string) {
				t.Helper()
				boundary := nextSnapshot(t, v, "snapshot.updated", w.path, session, digest(data), generation-1)
				assertSnapshotProvenance(t, boundary, w.path, session, digest(data), generation)
				var decoded observe.Event
				if err := json.Unmarshal(boundary.Raw, &decoded); err != nil {
					t.Fatal(err)
				}
				coverage := decoded.SnapshotCoverage
				if coverage == nil || coverage.ReturnedParts != 3 || coverage.OmittedBefore != omitted || coverage.OmittedAfter != 0 || coverage.ExcludedPrivateParts != omitted+301 {
					t.Fatalf("lost recent coverage: %s", boundary.Raw)
				}
				request := v.next(t, "tool.requested")
				result := v.next(t, "tool.result")
				reply := v.next(t, "message.assistant")
				for _, e := range []event{request, result, reply} {
					assertSnapshotProvenance(t, e, w.path, session, digest(data), generation)
					if e.ContentCaptured != content || strings.Contains(string(e.Raw), payloadCanary) != content {
						t.Fatal("window capture policy changed")
					}
				}
				if err := json.Unmarshal(result.Raw, &decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.Call == nil || decoded.Call.Status != "paired" || decoded.Call.Request.ID != request.ID || decoded.Outcome == nil || decoded.Outcome.NativeStatus != "success" || content && reply.Content != answer {
					t.Fatal("recent result/reply lost pairing or native outcome")
				}
				w.assertUnchanged(t)
			}
			read(initial, 1, 300, payloadCanary+" initial")
			// Force a partial rewrite while the observer remains attached.
			w.send(t, "rewrite", nil)
			readSnapshotDiagnostic(t, v, "snapshot.invalid", w.path, session, "", 1)
			pruned := document(0, payloadCanary+" pruned")
			w.send(t, "append", pruned)
			read(pruned, 2, 0, payloadCanary+" pruned")
			w.send(t, "snapshot", pruned)
			// Identical bytes replaced atomically must not replay before empty.
			empty := []byte(`{"id":"` + session + `","message_history":[]}`)
			w.send(t, "snapshot", empty)
			boundary := nextSnapshot(t, v, "snapshot.updated", w.path, session, digest(empty), 2)
			assertSnapshotProvenance(t, boundary, w.path, session, digest(empty), 3)
			var decoded observe.Event
			if err := json.Unmarshal(boundary.Raw, &decoded); err != nil || decoded.SnapshotCoverage == nil || decoded.SnapshotCoverage.ReturnedParts != 0 {
				t.Fatal("empty replacement did not clear selection")
			}
			v.stop(t, syscall.SIGTERM)
			w.send(t, "snapshot", document(0, "producer remains independent"))
			w.send(t, "ping", nil)
			w.assertUnchanged(t)
		})
	}
}
