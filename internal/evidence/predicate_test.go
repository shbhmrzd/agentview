package evidence

import "testing"

func TestE06SavedPredicateWitnesses(t *testing.T) {
	old := PredicateRule{Kind: PredicateWholeTrimmed}
	new := PredicateRule{Kind: PredicateFirstTrimmedLine}
	witnesses := []PredicateWitness{
		{Input: "S", Marker: "S"},
		{Input: "R\nextra", Marker: "R"},
		{Input: "S\nmore\nextra", Marker: "S"},
		{Input: "R\nmore\nextra", Marker: "R"},
		{Input: "prefix R", Marker: "R"},
		{Input: "prefix\nR", Marker: "R"},
	}
	got := ComparePredicate(old, new, witnesses)
	if got.Relation != PredicateWideningSupported {
		t.Fatalf("predicate relation = %#v; want supported widening", got)
	}
	wantOld := []bool{true, false, false, false, false, false}
	wantNew := []bool{true, true, true, true, false, false}
	if len(got.Witnesses) != len(wantOld) {
		t.Fatalf("got %d witnesses; want %d", len(got.Witnesses), len(wantOld))
	}
	for i, result := range got.Witnesses {
		if result.OldAccepted != wantOld[i] || result.NewAccepted != wantNew[i] {
			t.Errorf("witness %d = %#v; want old=%v new=%v", i, result, wantOld[i], wantNew[i])
		}
	}
}

func TestE06UnsupportedPredicateStaysUnknown(t *testing.T) {
	got := ComparePredicate(PredicateRule{Kind: PredicateOther, Source: "some arbitrary expression"},
		PredicateRule{Kind: PredicateOther, Source: "another expression"},
		[]PredicateWitness{{Input: "marker", Marker: "marker"}})
	if got.Relation != PredicateRelationUnknown {
		t.Fatalf("unsupported predicate comparison = %#v; want unknown", got)
	}
}
