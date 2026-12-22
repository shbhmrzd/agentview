package evidence

import "testing"

func TestE04SubjectVersionAndRepositoryRevisionAreSeparate(t *testing.T) {
	base := Subject{Kind: SubjectPR, Values: map[SubjectDimension]ObservedValue{
		SubjectHost: {Value: "host-a", Observed: true}, SubjectRepository: {Value: "repo-a", Observed: true},
		SubjectNumber: {Value: "17", Observed: true}, SubjectBase: {Value: "base-1", Observed: true},
		SubjectHead: {Value: "head-1", Observed: true}, SubjectSnapshotTime: {Value: "snapshot-1", Observed: true},
	}, RepositoryRevision: ObservedValue{Value: "repo-revision-1", Observed: true}, CoverageComplete: true}
	changedProduct := base
	changedProduct.Values = cloneSubjectValues(base.Values)
	changedProduct.Values[SubjectHead] = ObservedValue{Value: "head-2", Observed: true}
	changedRepo := base
	changedRepo.RepositoryRevision = ObservedValue{Value: "repo-revision-2", Observed: true}

	product := CompareSubject(base, changedProduct)
	if product.Product != ComparisonDifferent || product.RepositoryRevision != ComparisonSame {
		t.Fatalf("product change comparison = %#v; want product different and repo same", product)
	}
	repository := CompareSubject(base, changedRepo)
	if repository.Product != ComparisonSame || repository.RepositoryRevision != ComparisonDifferent {
		t.Fatalf("repository change comparison = %#v; want product same and repo different", repository)
	}
}

func TestE04SubjectRequiresCompleteProjectionAndReportsKnownDelta(t *testing.T) {
	complete := Subject{Kind: SubjectPR, Values: map[SubjectDimension]ObservedValue{
		SubjectHost: {Value: "host-a", Observed: true}, SubjectRepository: {Value: "repo-a", Observed: true},
		SubjectNumber: {Value: "17", Observed: true}, SubjectBase: {Value: "base-1", Observed: true},
		SubjectHead: {Value: "head-1", Observed: true}, SubjectSnapshotTime: {Value: "snapshot-1", Observed: true},
	}, RepositoryRevision: ObservedValue{Value: "r1", Observed: true}, CoverageComplete: true}
	incomplete := complete
	incomplete.CoverageComplete = false
	if got := CompareSubject(complete, incomplete); got.Product != ComparisonUnknown {
		t.Fatalf("incomplete projection = %s; want unknown", got.Product)
	}

	partial := complete
	partial.Values = cloneSubjectValues(complete.Values)
	partial.Values[SubjectHead] = ObservedValue{}
	partial.Values[SubjectBase] = ObservedValue{Value: "base-2", Observed: true}
	got := CompareSubject(complete, partial)
	if got.Product != ComparisonDifferent {
		t.Fatalf("known mismatch plus missing field = %s; want different", got.Product)
	}
}

func TestE04CheckoutRequiresStableCompleteCoverage(t *testing.T) {
	checkout := Subject{Kind: SubjectCheckout, Values: map[SubjectDimension]ObservedValue{
		SubjectWorktree: {Value: "worktree-a", Observed: true}, SubjectRepository: {Value: "repo-a", Observed: true},
		SubjectSelectedVersion: {Value: "head-1", Observed: true}, SubjectHead: {Value: "head-1", Observed: true},
		SubjectIndexState: {Value: "clean", Observed: true}, SubjectTrackedState: {Value: "digest-a", Observed: true},
		SubjectRelevantUntracked: {Value: "none", Observed: true}, SubjectCoverage: {Value: "tracked+relevant-untracked", Observed: true},
	}, CoverageComplete: true, StableDuringRun: true}
	unstable := checkout
	unstable.StableDuringRun = false
	if got := CompareSubject(checkout, unstable); got.Product != ComparisonUnknown {
		t.Fatalf("changed-during-run checkout = %s; want unknown", got.Product)
	}
	dirtySibling := checkout
	dirtySibling.Values = cloneSubjectValues(checkout.Values)
	dirtySibling.Values[SubjectWorktree] = ObservedValue{Value: "worktree-b", Observed: true}
	dirtySibling.Values[SubjectTrackedState] = ObservedValue{Value: "dirty-sibling", Observed: true}
	if got := CompareSubject(checkout, dirtySibling); got.Product != ComparisonDifferent {
		t.Fatalf("different worktree state = %s; want different", got.Product)
	}
}

func TestE04CICheckoutDoesNotInheritAssociatedHead(t *testing.T) {
	ci := Subject{Kind: SubjectCI, Values: map[SubjectDimension]ObservedValue{
		SubjectIssuer: {Value: "ci-a", Observed: true}, SubjectRepository: {Value: "repo-a", Observed: true},
		SubjectWorkflow: {Value: "workflow-v1", Observed: true}, SubjectRun: {Value: "run-1", Observed: true},
		SubjectAttempt: {Value: "1", Observed: true}, SubjectJob: {Value: "test", Observed: true},
		SubjectReport: {Value: "report-1", Observed: true}, SubjectAssociatedHead: {Value: "head-1", Observed: true},
	}, CoverageComplete: true}
	checkedMerge := ci
	checkedMerge.Values = cloneSubjectValues(ci.Values)
	checkedMerge.Values[SubjectActualCheckout] = ObservedValue{Value: "merge-1", Observed: true}
	got := CompareSubject(ci, checkedMerge)
	if got.Product != ComparisonSame || got.Dimensions[SubjectActualCheckout] != ComparisonUnknown {
		t.Fatalf("missing versus known actual checkout = %#v; must not imply associated head was checked out", got)
	}
	otherCheckout := checkedMerge
	otherCheckout.Values = cloneSubjectValues(checkedMerge.Values)
	otherCheckout.Values[SubjectActualCheckout] = ObservedValue{Value: "head-1", Observed: true}
	if got := CompareSubject(checkedMerge, otherCheckout); got.Product != ComparisonDifferent {
		t.Fatalf("known actual checkout mismatch = %s; want different", got.Product)
	}
}

func cloneSubjectValues(in map[SubjectDimension]ObservedValue) map[SubjectDimension]ObservedValue {
	out := make(map[SubjectDimension]ObservedValue, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
