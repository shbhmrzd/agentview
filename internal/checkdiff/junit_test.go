package checkdiff

import (
	"strings"
	"testing"
)

func TestParseJUnit(t *testing.T) {
	cases := []struct {
		name, xml               string
		want                    int
		failed, incomplete, err bool
	}{
		{"flat", `<testsuite name="unit" tests="2" failures="0" errors="0" skipped="1"><testcase classname="p.C" name="ok"/><testcase name="later"><skipped/></testcase></testsuite>`, 2, false, false, false},
		{"wrapped", `<testsuites tests="1"><testsuite name="api" tests="1"><testcase name="x"/></testsuite></testsuites>`, 1, false, false, false},
		{"failure", `<testsuite name="unit" tests="1" failures="1"><testcase name="x"><failure message="secret token">details</failure></testcase></testsuite>`, 1, true, false, false},
		{"unrun", `<?xml version="1.0"?><testsuite name="unit" tests="1"><testcase name="x" status="notrun"/></testsuite>`, 1, false, true, false},
		{"disabled", `<testsuite name="unit" tests="1"><testcase name="x" status="disabled"/></testsuite>`, 1, false, true, false},
		{"result error", `<testsuite name="unit" tests="1" errors="1"><testcase name="x" result="error"/></testsuite>`, 1, true, false, false},
		{"duplicate", `<testsuite name="unit" tests="2"><testcase name="x"/><testcase name="x"/></testsuite>`, 1, false, true, false},
		{"count mismatch", `<testsuite name="unit" tests="3"><testcase name="x"/></testsuite>`, 1, false, true, false},
		{"disabled total", `<testsuite name="unit" disabled="1"><testcase name="ok"/></testsuite>`, 1, false, true, false},
		{"mixed", `<testsuite name="unit"><testcase name="x"><skipped/><failure/></testcase></testsuite>`, 0, false, false, true},
		{"duplicate declaration", `<?xml version="1.0"?><?xml version="1.0"?><testsuite name="s"/>`, 0, false, false, true},
		{"nonstandard skip", `<testsuite name="unit"><testcase name="x" skipped="true"/></testsuite>`, 0, false, false, true},
		{"empty status", `<testsuite name="unit"><testcase name="x" status=""/></testsuite>`, 0, false, false, true},
		{"metadata", `<testsuite name="unit"><testcase name="x" file="src/foo" line="5" time="0.23"/></testsuite>`, 1, false, false, false},
		{"hidden test", `<testsuite name="unit" tests="1"><wrapper><testcase name="x"/></wrapper></testsuite>`, 0, false, false, true},
		{"directive", `<!DOCTYPE testsuite [<!ENTITY x "hidden">]><testsuite tests="0"/>`, 0, false, false, true},
		{"bad outcome", `<testsuite name="unit" tests="1"><testcase name="x" status="mystery"/></testsuite>`, 0, false, false, true},
		{"duplicate attrs", `<testsuite name="unit" tests="1"><testcase name="x" name="y"/></testsuite>`, 0, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseJUnit([]byte(tc.xml))
			if (err != nil) != tc.err {
				t.Fatalf("error presence mismatch: %v", err)
			}
			if err != nil {
				if strings.Contains(err.Error(), "secret") {
					t.Fatal("error leaked document content")
				}
				return
			}
			if len(got.Tests) != tc.want || got.Failed != tc.failed || got.Incomplete != tc.incomplete {
				t.Fatalf("got %#v", got)
			}
		})
	}
}

func TestParseJUnitLimitsAndPrivacy(t *testing.T) {
	if _, err := ParseJUnit(make([]byte, MaxBytes+1)); err == nil {
		t.Fatal("oversized input accepted")
	}
	_, err := ParseJUnit([]byte(`<testsuite name="unit" tests="1"><testcase name="PRIVATE_USER_DATA" status="bad-secret"/></testsuite>`))
	if err == nil || strings.Contains(err.Error(), "PRIVATE_USER_DATA") || strings.Contains(err.Error(), "bad-secret") {
		t.Fatalf("unsafe parse error: %v", err)
	}
}
