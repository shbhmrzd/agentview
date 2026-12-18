package observe

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRovoNativeShapeEvidenceAndPrivacy(t *testing.T) {
	for _, capture := range []bool{false, true} {
		t.Run(map[bool]string{false: "metadata", true: "content"}[capture], func(t *testing.T) {
			info, _ := LookupAdapter("rovo")
			reader, err := NewSourceReader(info, "../../testdata/native-shapes/rovo.json", DefaultMaxRecordBytes)
			if err != nil {
				t.Fatal(err)
			}
			batch, err := reader.ReadBatch()
			if err != nil || len(batch.Records) != 1 {
				t.Fatalf("expected one accepted snapshot: %v, %d records", err, len(batch.Records))
			}
			n, err := NewNormalizer("rovo", capture)
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			events := n.Normalize(batch.Records[0], time.Unix(0, 0))
			counts := map[string]int{}
			requests := map[string]string{}
			for i, e := range events {
				counts[e.Kind]++
				if e.SessionID != "b59d579c-6cd7-4364-a066-a6366c5e495d" || e.NativeID != "" || e.MessageID != "" || e.TurnID != "" || e.ExecutionState != "unknown" {
					t.Fatalf("incorrect identity/state at %d", i)
				}
				if e.CaptureMode != "snapshot_observation" || e.Source.Kind != "snapshot" || e.Source.Revision != batch.Records[0].Source.Revision || len(e.Source.Revision) != 64 || e.Source.Generation != 1 {
					t.Fatalf("missing snapshot provenance at %d", i)
				}
				if i > 0 && (e.Source.ItemIndex == nil || *e.Source.ItemIndex != i-1 || e.TimeStatus != "source" || !strings.HasPrefix(e.OccurredAt, "2026-12-18T08:")) {
					t.Fatalf("lost part position/time at %d", i)
				}
				encoded, err := json.Marshal(e)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(encoded), "OMIT_ROVO_") || !capture && (e.ContentCaptured || strings.Contains(string(encoded), "ROVO_CONTENT_")) {
					t.Fatalf("private content emitted at %d", i)
				}
				if capture && (strings.HasPrefix(e.Kind, "message.") || strings.HasPrefix(e.Kind, "tool.")) && (!e.ContentCaptured || !strings.Contains(e.Content, "ROVO_CONTENT_")) {
					t.Fatalf("missing opted-in content at %d", i)
				}
				if e.Kind == "tool.requested" {
					requests[e.ToolCallID] = e.ID
				}
				if e.Kind == "tool.result" {
					if e.IsError == nil || *e.IsError || e.Call == nil || e.Call.Status != "paired" || e.Call.Request == nil || e.Call.Request.ID != requests[e.ToolCallID] || e.Call.Request.Source.Revision != e.Source.Revision {
						t.Fatalf("missing paired success evidence at %d", i)
					}
				}
			}
			want := map[string]int{"snapshot.updated": 1, "record.ignored": 2, "message.user": 2, "tool.requested": 2, "tool.result": 2, "message.assistant": 2}
			if !reflect.DeepEqual(counts, want) {
				t.Fatalf("semantics: got %v, want %v", counts, want)
			}
		})
	}
}
