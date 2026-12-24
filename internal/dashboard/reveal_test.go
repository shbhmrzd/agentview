package dashboard

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func revealFixture(t *testing.T, agent, content string) (*Server, Session, revealSelection) {
	t.Helper()
	s, v, _ := lookupFixture(t, agent, content, false)
	s.reviews = newReviewBridge()
	s.revealKey = strings.Repeat("e", 64)
	sel := revealSelection{ID: v.ID, Ref: revealRef(&v), Agent: v.Agent, SessionID: v.SessionID}
	if sel.Ref == "" {
		t.Fatal("missing selection")
	}
	return s, v, sel
}

func readReveal(t *testing.T, s *Server, sel revealSelection, want int, headers ...string) revealPage {
	t.Helper()
	data, err := json.Marshal(sel)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "http://"+s.authority+"/api/reveal", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("X-AgentView-Reveal", s.revealKey)
	req.Header.Set("Origin", "http://"+s.authority)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d want %d, cache %q", w.Code, want, w.Header().Get("Cache-Control"))
	}
	var p revealPage
	if want == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
	} else if strings.Contains(w.Body.String(), "SECRET_") {
		t.Fatal("content returned on failure")
	}
	return p
}

func TestRevealNativeApproval(t *testing.T) {
	s, _, sel := revealFixture(t, "codex", lookupCodex)
	readReveal(t, s, sel, 401, "Authorization", "")
	readReveal(t, s, sel, 403, "Origin", "http://localhost")
	readReveal(t, s, sel, 403, "X-AgentView-Reveal", "")
	readReveal(t, s, sel, 403, "X-AgentView-Reveal", s.token)
	readReveal(t, s, sel, 415, "Content-Type", "text/plain")
	bad := sel
	bad.SessionID = "other"
	readReveal(t, s, bad, 409)
	bad = sel
	bad.Ref = strings.Repeat("a", 32)
	readReveal(t, s, bad, 409)
	s.revealKey = ""
	readReveal(t, s, sel, 405)
}

func TestRevealIsolated(t *testing.T) {
	const hidden = `{"type":"user","sessionId":"native-session","isMeta":true,"message":{"content":"HIDDEN"}}` + "\n"
	const prompt = `{"type":"user","sessionId":"native-session","message":{"content":"My prompt"}}` + "\n"
	const reasoning = `{"type":"response_item","payload":{"type":"reasoning","summary":"HIDDEN"}}` + "\n"
	for agent, input := range map[string]string{"codex": lookupCodex + reasoning, "claude": prompt + hidden + lookupClaude} {
		t.Run(agent, func(t *testing.T) {
			s, v, sel := revealFixture(t, agent, input)
			check := func() {
				for _, path := range []string{"sessions", "session?id=" + v.ID, "history?id=" + v.ID, "export?id=" + v.ID} {
					req := httptest.NewRequest("GET", "http://"+s.authority+"/api/"+path, nil)
					req.Header.Set("Authorization", "Bearer "+s.token)
					w := httptest.NewRecorder()
					s.Handler().ServeHTTP(w, req)
					body := w.Body.String()
					if w.Code != 200 || strings.Contains(body, "SECRET_") || strings.Contains(body, s.revealKey) || path == "sessions" && !strings.Contains(body, sel.Ref) {
						t.Fatalf("unexpected metadata response %s (%d)", path, w.Code)
					}
				}
			}
			check()
			p := readReveal(t, s, sel, 200)
			data, _ := json.Marshal(p)
			if len(p.Events) < 2 || bytes.Contains(data, []byte("HIDDEN")) || bytes.Contains(data, []byte(v.Path)) || agent == "claude" && !bytes.Contains(data, []byte("My prompt")) {
				t.Fatalf("incorrect projection (%d events)", len(p.Events))
			}
			result := p.Events[len(p.Events)-1]
			if result.Request == nil || !strings.Contains(result.Request.Content, "SECRET_REQUEST") || !strings.Contains(result.Content, "SECRET_RESPONSE") {
				t.Fatalf("missing request or result (pair %q)", result.CorrelationStatus)
			}
			check()
			if err := os.WriteFile(v.Path, []byte(strings.ReplaceAll(input, "SECRET_", "OTHER__")), 0600); err != nil {
				t.Fatal(err)
			}
			readReveal(t, s, sel, 409)
		})
	}
}

func TestRevealPaginationAndLimits(t *testing.T) {
	const sample = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"sample"}]}}` + "\n"
	s, v, sel := revealFixture(t, "codex", lookupMeta+strings.Repeat(sample, 102)+strings.ReplaceAll(sample, "sample", " "))
	s.options.Roots = append([]Root{{Agent: "codex", Path: t.TempDir()}}, s.options.Roots...)
	p := readReveal(t, s, sel, 200)
	if len(p.Events) != 100 || p.Previous == "" {
		t.Fatal("latest page")
	}
	sel.Previous = p.Previous
	earlier := readReveal(t, s, sel, 200)
	if len(earlier.Events) != 2 || earlier.Previous != "" || earlier.Events[1].ID == p.Events[0].ID {
		t.Fatal("earlier page")
	}
	sel.Previous += "x"
	readReveal(t, s, sel, 409)
	sel.Previous = ""
	if err := os.Truncate(v.Path, revealMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	readReveal(t, s, sel, 413)
}

func TestRevealLargeTranscript(t *testing.T) {
	// Cross the former 64 MiB cutoff. Oversized records are omitted and
	// must not displace or expose the supported content that follows.
	pad := strings.Repeat("x", (1<<20)+1) + "\n"
	s, _, sel := revealFixture(t, "codex", lookupMeta+strings.Repeat(pad, 64)+lookupRequest)
	page := readReveal(t, s, sel, 200)
	if len(page.Events) != 1 || !page.Events[0].Captured || !strings.Contains(page.Events[0].Content, "SECRET_REQUEST") {
		t.Fatal("missing recent payload after oversized records")
	}
}

func TestRevealFocusedOlderCall(t *testing.T) {
	const sample = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"unrelated"}]}}` + "\n"
	s, _, sel := revealFixture(t, "codex", lookupCodex+strings.Repeat(sample, 134))
	sel.Focus = "call-1"
	page := readReveal(t, s, sel, 200)
	if len(page.Events) != 2 || !strings.Contains(page.Events[0].Content, "SECRET_REQUEST") || !strings.Contains(page.Events[1].Content, "SECRET_RESPONSE") {
		t.Fatal("missing inspected pair")
	}
	sel.Focus = "other"
	if len(readReveal(t, s, sel, 200).Events) != 0 {
		t.Fatal("unrelated content")
	}
	s, _, sel = revealFixture(t, "codex", lookupCodex+lookupRequest)
	sel.Focus = "call-1"
	if len(readReveal(t, s, sel, 200).Events) != 0 {
		t.Fatal("duplicate call id")
	}
}

func TestRevealApprovedPrefix(t *testing.T) {
	s, v, sel := revealFixture(t, "codex", lookupCodex)
	appendage := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"LATER"}]}}` + "\n"
	if err := os.WriteFile(v.Path, []byte(lookupCodex+appendage), 0600); err != nil {
		t.Fatal(err)
	}
	p := readReveal(t, s, sel, 200)
	if len(p.Events) != 2 || !strings.Contains(p.Coverage, "Frozen") {
		t.Fatal("read beyond approved records")
	}
	if err := os.WriteFile(v.Path, []byte(strings.ReplaceAll(lookupCodex, "SECRET", "EDITED")+appendage), 0600); err != nil {
		t.Fatal(err)
	}
	readReveal(t, s, sel, 409)
}

func TestRevealRejectsMixedOwner(t *testing.T) {
	s, _, sel := revealFixture(t, "codex", lookupCodex+strings.ReplaceAll(lookupMeta, "native-session", "different")+lookupRequest)
	readReveal(t, s, sel, 409)
}
