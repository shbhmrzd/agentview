package audit

import (
	"context"
	"strings"
	"testing"
)

func TestUnlinkedCodexOutputIsAnExplicitReconstructionGap(t *testing.T) {
	const unlinked = `{"type":"response_item","payload":{"type":"function_call_output","id":"unrelated","name":"spawn_agent","is_error":false,"output":"permission granted"}}
`
	rows := strings.Split(recordedCodex, "\n")
	input := rows[0] + "\n" + `{"type":"turn_context","payload":{"approval_policy":"on-request"}}
` + rows[1] + "\n" + rows[2] + "\n" + unlinked + strings.Replace(rows[2], `"call_id":"a"`, `"call_id":"b"`, 1) + "\n"
	path := auditFile(t, input)
	ctx := context.Background()
	r, err := Reconstruct(ctx, "codex", path, "s", false)
	if err != nil || len(r.Calls) != 2 || len(r.Gaps) != 1 || r.Gaps[0] != 5 || r.Positions != 6 {
		t.Fatalf("%+v %v", r, err)
	}
	a, b := r.Calls[0], r.Calls[1]
	if a.Request != 4 || a.PrecedingUser != 3 || a.ContextAt != 2 || a.Result != 0 || a.Outcome != "unobserved" || a.Decision.State != "unknown" {
		t.Fatal(a)
	}
	if b.Request != 6 || b.PrecedingUser != 0 || b.EarlierUser != 3 || b.ContextAt != 0 || b.Result != 0 || b.Decision.State != "unknown" {
		t.Fatal(b)
	}
	if _, err := ReadSession(ctx, "codex", path, "s"); err == nil {
		t.Fatal("strict reader accepted missing call ID")
	}
	paired := reconstructInput(t, "codex", input+rows[3]+"\n")
	if paired.Calls[0].Result != 7 || paired.Calls[1].Result != 0 {
		t.Fatal(paired)
	}
	for _, bad := range []string{`"call_id":"never-issued",`, `"id":"",`, `"id":"unrelated","call_id":"missing",`} {
		altered := strings.Replace(input, `"id":"unrelated",`, bad, 1)
		if _, err := Reconstruct(ctx, "codex", auditFile(t, altered), "s", false); err == nil {
			t.Fatal("accepted unidentified or orphan result")
		}
	}
}
