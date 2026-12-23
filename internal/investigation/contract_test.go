package investigation

import (
	"strings"
	"testing"
)

const planJSON = `{"version":1,"query_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","datasets":[{"name":"events","snapshot":"2026-01-01"}],"window":{"start":"2026-01-01T00:00:00Z","end":"2026-01-02T00:00:00+00:00"},"metric":"count","unit":"rows","claim":"12.5"}`
const receiptJSON = `{"version":1,"source":"warehouse","run_id":"run-1","started_at":"2026-01-01T00:00:00Z","status":"succeeded"}`

func TestParsePlan(t *testing.T) {
	p, err := ParsePlan([]byte(planJSON))
	if err != nil {
		t.Fatal(err)
	}
	if p.Claim != "12.5" || p.Window.Start == "" {
		t.Fatalf("unexpected parsed plan: %#v", p)
	}
}

func TestPlanRejectsMalformedContracts(t *testing.T) {
	cases := []string{
		strings.Replace(planJSON, `"version":1`, `"Version":1`, 1),
		strings.Replace(planJSON, `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(planJSON, `"name":"events"`, `"name":"events","oops":true`, 1),
		strings.Replace(planJSON, `"start":"2026-01-01T00:00:00Z"`, `"start":"2026-01-01"`, 1),
		strings.Replace(planJSON, `"end":"2026-01-02T00:00:00+00:00"`, `"end":"2026-01-01T00:00:00Z"`, 1),
		strings.Replace(planJSON, `"end":"2026-01-02T00:00:00+00:00"`, `"end":"2026-01-02T00:00:00+24:00"`, 1),
		strings.Replace(planJSON, `"claim":"12.5"`, `"claim":"1e2"`, 1),
		strings.Replace(planJSON, `"claim":"12.5"`, `"claim":12.5`, 1),
		strings.Replace(planJSON, `"unit":"rows"`, `"unit":null`, 1),
	}
	for i, raw := range cases {
		if _, err := ParsePlan([]byte(raw)); err == nil {
			t.Errorf("case %d unexpectedly accepted", i)
		}
	}
}

func TestParseReceiptAllowsIncompleteEvidence(t *testing.T) {
	r, err := ParseReceipt([]byte(receiptJSON))
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != 1 || r.Status != "succeeded" {
		t.Fatalf("unexpected parsed receipt: %#v", r)
	}
}

func TestReceiptValidation(t *testing.T) {
	cases := []string{
		strings.Replace(receiptJSON, `"version":1,`, ``, 1),
		strings.Replace(receiptJSON, `"run_id":"run-1"`, `"run_id":"run-1","run_id":"other"`, 1),
		strings.Replace(receiptJSON, `"status":"succeeded"`, `"status":"unknown"`, 1),
		strings.Replace(receiptJSON, `"started_at":"2026-01-01T00:00:00Z"`, `"started_at":"2026-01-01"`, 1),
		strings.Replace(receiptJSON, `"status":"succeeded"`, `"status":"succeeded","unit":null`, 1),
	}
	for i, raw := range cases {
		if _, err := ParseReceipt([]byte(raw)); err == nil {
			t.Errorf("case %d unexpectedly accepted", i)
		}
	}
	finished := strings.Replace(receiptJSON, `"status":"succeeded"`, `"finished_at":"2025-12-31T23:59:59Z","status":"succeeded"`, 1)
	if _, err := ParseReceipt([]byte(finished)); err == nil {
		t.Fatal("accepted finished_at before started_at")
	}
}

func TestDocumentLimitAndDecimal(t *testing.T) {
	if _, err := ParsePlan(make([]byte, maxDocumentBytes+1)); err == nil {
		t.Fatal("accepted oversized input")
	}
	for _, valid := range []string{"0", "-2", "12.5", "0.01"} {
		if !ValidDecimal(valid) {
			t.Errorf("rejected %q", valid)
		}
	}
	for _, invalid := range []string{"", "+1", "01", "1.", ".1", "1e2", strings.Repeat("1", 65)} {
		if ValidDecimal(invalid) {
			t.Errorf("accepted %q", invalid)
		}
	}
}

func TestAmbiguousAndPrivateInput(t *testing.T) {
	for _, s := range []string{
		strings.Replace(planJSON, "00:00:00Z", "00:00:00.0000000009Z", 1),
		strings.Replace(planJSON, "00:00:00Z", "00:00:00+00:60", 1),
		strings.Replace(planJSON, "events", " events", 1),
		strings.Replace(planJSON, "events", "private\\u0008", 1),
		strings.Replace(planJSON, "{", "{\"private-field\":true,", 1),
		strings.Replace(planJSON, "{", "{\"principal\":\"\",", 1),
		strings.Replace(planJSON, "events", "\xff", 1),
		planJSON + "{}",
	} {
		if _, err := ParsePlan([]byte(s)); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("accepted ambiguous input or exposed metadata")
		}
	}
}
