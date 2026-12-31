package dashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestUsageHistoryOptInAcrossPages(t *testing.T) {
	usage := `{"type":"token_usage_record","payload":{"response_id":"PRIVATE","thread_token_usage":{"input_tokens":0,"total_tokens":24}}}` + "\n"
	data := lookupMeta + usage + strings.Repeat(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":"PRIVATE"}}`+"\n", 210) + usage
	s, _, _ := lookupFixture(t, "codex", data, false)
	for _, query := range []string{"", "consequences=1", "usage=1"} {
		page := outlineRequest(t, s, query, 200)
		var reports, messages int
		for {
			for _, e := range page.Events {
				if e.Kind == "message.assistant" {
					messages++
					continue
				}
				reports++
				if e.Kind != "usage.snapshot" || e.UsageBasis != "codex_thread_cumulative" || e.ID == "" || e.Source.Offset == 0 ||
					e.Usage == nil || e.Usage.Input == nil || *e.Usage.Input != 0 || e.Usage.Output != nil || e.Usage.Total == nil || *e.Usage.Total != 24 {
					t.Fatalf("incorrect counter projection: %+v", e)
				}
				raw, err := json.Marshal(e)
				if err != nil || strings.Contains(string(raw), "PRIVATE") || e.Captured {
					t.Fatal("usage projection included private fields")
				}
			}
			if page.Next == "" {
				break
			}
			outlineRequest(t, s, "usage=1&cursor="+page.Next, 400)
			page = outlineRequest(t, s, "cursor="+page.Next, 200)
		}
		want := 0
		if query == "usage=1" {
			want = 2
		}
		if reports != want || messages != 210 {
			t.Fatalf("query %q: %d reports, %d messages", query, reports, messages)
		}
	}
	for _, query := range []string{"usage=0", "usage=1&usage=1", "usage=1&kind=tool.", "usage=1&consequences=1", "usage=1&query=demo"} {
		outlineRequest(t, s, query, 400)
	}
}

func TestUsageHistoryDoesNotProjectInheritedOrPartialReports(t *testing.T) {
	h := historyRead{includeUsage: true}
	e := observe.Event{Kind: "usage.snapshot", Usage: &observe.TokenUsage{Input: counter(1)}}
	if _, ok := displayEvent(e); ok {
		t.Fatal("usage must not enter the live timeline")
	}
	e.Inherited = true
	if _, ok := h.entry(e); ok {
		t.Fatal("inherited usage attributed to child")
	}
	e.Inherited, e.PartialRecord = false, true
	if _, ok := h.entry(e); ok {
		t.Fatal("partial usage reported")
	}
}
