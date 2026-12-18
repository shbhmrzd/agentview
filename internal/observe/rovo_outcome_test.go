package observe

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRovoToolOutcomeEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, field, status, native string
		known, failed               bool
	}{
		{"success", `,"outcome":"success"`, "success", "success", true, false},
		{"failed", `,"outcome":"failed"`, "failure", "failed", true, true},
		{"denied", `,"outcome":"denied"`, "failure", "denied", true, true},
		{"absent", "", "unknown", "", false, false},
		{"null", `,"outcome":null`, "unknown", "", false, false},
	} {
		for _, capture := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/content=%t", tc.name, capture), func(t *testing.T) {
				// Output text is deliberately misleading: only recorded outcome
				// evidence may determine success/failure, including in metadata mode.
				raw := `{"id":"session","message_history":[{"kind":"request","parts":[{"part_kind":"tool-return","tool_name":"bash","tool_call_id":"c","content":"PRIVATE_OUTPUT: success failed denied Exit code: 1"` + tc.field + `}]}]}`
				n, err := NewNormalizer("rovo", capture)
				if err != nil {
					t.Fatal(err)
				}
				events := n.Normalize(Record{Source: Source{Kind: "snapshot", Generation: 1, Revision: "revision"}, Data: []byte(raw)}, time.Time{})
				if len(events) != 2 || events[1].Kind != "tool.result" {
					t.Fatalf("expected a boundary and result, got %+v", events)
				}
				e := events[1]
				if e.Outcome == nil || e.Outcome.Status != tc.status {
					t.Fatalf("outcome = %+v; want status %q", e.Outcome, tc.status)
				}
				if tc.known && e.Outcome.Basis != "native_outcome" {
					t.Fatalf("native outcome has incorrect evidence basis: %+v", e.Outcome)
				}
				if (e.IsError != nil) != tc.known || e.IsError != nil && *e.IsError != tc.failed || e.Failed() != tc.failed {
					t.Fatalf("lost backward-compatible error semantics: %+v", e)
				}
				encoded, err := json.Marshal(e)
				if err != nil {
					t.Fatal(err)
				}
				var wire struct {
					Outcome struct {
						NativeStatus *string `json:"native_status"`
					} `json:"outcome"`
				}
				if err := json.Unmarshal(encoded, &wire); err != nil {
					t.Fatal(err)
				}
				if (wire.Outcome.NativeStatus != nil) != tc.known || wire.Outcome.NativeStatus != nil && *wire.Outcome.NativeStatus != tc.native {
					t.Fatalf("lost native outcome distinction: %s", encoded)
				}
				if e.ContentCaptured != capture || strings.Contains(string(encoded), "PRIVATE_OUTPUT") != capture || e.ExecutionState != "unknown" {
					t.Fatalf("content or execution-state contract changed: %s", encoded)
				}
			})
		}
	}
}
