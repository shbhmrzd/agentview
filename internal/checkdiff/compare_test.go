package checkdiff

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestCompareTransitions(t *testing.T) {
	id := ID{Suite: "pkg", Class: "case", Name: "test"}
	other := ID{Suite: "pkg", Class: "case", Name: "test2"}
	for _, tc := range []struct {
		from, to Status
		kind     string
		review   bool
	}{
		{Failed, Skipped, "failure_skipped", true}, {Failed, absent, "failure_missing", true},
		{Failed, Passed, "failure_now_passing", false}, {Failed, Failed, "still_failing", true},
		{Passed, Skipped, "newly_skipped", true}, {Passed, absent, "test_missing", true},
		{Passed, Failed, "new_failure", true}, {Passed, Unknown, "unknown_result", true},
		{Skipped, Passed, "skip_now_passing", false}, {Skipped, Skipped, "", false},
	} {
		a := Run{Tests: map[ID]Status{id: tc.from, other: Passed}}
		b := Run{Tests: map[ID]Status{other: Passed}}
		if tc.to != absent {
			b.Tests[id] = tc.to
		}
		r := Compare(a, b, false)
		if (r.Verdict == "review_required") != tc.review || tc.kind != "" && r.Changes[tc.kind] != 1 {
			t.Errorf("%s -> %s: %+v", tc.from, tc.to, r)
		}
	}
}

func TestInventoryIsNotJustCounts(t *testing.T) {
	a, b := Run{Tests: map[ID]Status{}}, Run{Tests: map[ID]Status{}}
	for i := range 101 {
		a.Tests[ID{Suite: "private-before", Name: fmt.Sprint(i)}] = Passed
		b.Tests[ID{Suite: "private-after", Name: fmt.Sprint(i)}] = Passed
	}
	a.Tests[ID{Suite: "z", Name: "private-failure"}] = Failed
	b.Tests[ID{Suite: "z", Name: "other"}] = Passed
	r := Compare(a, b, false)
	if r.Verdict != "review_required" || r.Changes["test_missing"] != 101 || r.Changes["test_added"] != 102 || r.Omitted != 104 || len(r.Examples) != 100 || r.Examples[0].Kind != "failure_missing" {
		t.Fatal(r.Changes, r.Omitted)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private") {
		t.Fatal("private identity leaked")
	}
	x := Compare(a, b, true)
	if x.Examples[0].Test.Name != "private-failure" || x.Examples[1].Test.Name != "0" {
		t.Fatal("unstable ordering")
	}
}

func TestNoClearanceForUnusableEvidence(t *testing.T) {
	good := Run{Tests: map[ID]Status{{Name: "ok"}: Passed}}
	for _, bad := range []Run{{}, {Tests: map[ID]Status{{Name: "skipped"}: Skipped}}, {Tests: good.Tests, Incomplete: true}, {Tests: good.Tests, Failed: true}} {
		if Compare(bad, good, false).Verdict != "review_required" || Compare(good, bad, false).Verdict != "review_required" {
			t.Error("cleared incomplete evidence")
		}
	}
	if !slices.Contains(Compare(good, Run{Tests: good.Tests, Failed: true}, false).Issues, "candidate_failed") {
		t.Fatal("missing package failure")
	}
}
