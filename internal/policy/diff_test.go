package policy

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestPolicySnapshots(t *testing.T) {
	a := map[string][]byte{"private/Makefile": []byte("secret"), "go.mod": {}}
	b := map[string][]byte{"go.mod": {}, "private/Makefile": []byte("secret")}
	if got := Compare(a, b, nil, false); got.Verdict != "no_findings" || got.Baseline != got.Candidate {
		t.Fatal(got)
	}
	if fingerprint(map[string][]byte{"ab": []byte("c")}) == fingerprint(map[string][]byte{"a": []byte("bc")}) {
		t.Fatal("file boundary lost")
	}
	delete(b, "go.mod")
	b["private/Makefile"] = []byte("secret2")
	b["private/new"] = []byte{}
	r := Compare(a, b, []string{"private/new"}, false)
	if r.Baseline == r.Candidate || r.Verdict != "review_required" || len(r.Changes) != 3 || r.Changes[0].Action != "removed" || r.Changes[1].Action != "modified" || r.Changes[2].Action != "added" {
		t.Fatal(r)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "secret") {
		t.Fatal("leaked path or content")
	}
	if Compare(a, b, nil, true).Changes[0].Path != "go.mod" {
		t.Fatal("missing path")
	}
	if !slices.Contains(Compare(a, a, []string{"typo"}, false).Issues, "requested_input_missing") || Compare(nil, nil, nil, false).Verdict != "review_required" {
		t.Fatal("credited missing evidence")
	}
}

func TestPolicyDriftAlwaysVisible(t *testing.T) {
	for _, name := range []string{"nested/pytest.ini", "nested/package.json", ".github/workflows/main.yaml", "pom.xml", "ci/manual.sh"} {
		r := Compare(map[string][]byte{name: []byte("x")}, map[string][]byte{name: []byte("y")}, nil, false)
		if len(r.Changes) != 1 || r.Verdict != "review_required" {
			t.Fatal(name)
		}
	}
}
