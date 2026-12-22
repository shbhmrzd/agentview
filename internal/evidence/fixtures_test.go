package evidence

func FixtureEnvelope(kind, id, content string) Envelope {
	return Envelope{Scope: "synthetic", Key: Key{Source: "fixture", Generation: 1, ID: id}, ObservedSeq: 1, Kind: kind, ContentID: content}
}

func FixtureReviewInput(cutoff uint64, records ...Record) ReviewInput {
	return ReviewInput{Boundary: Boundary{Scope: "synthetic", KnownThrough: cutoff, MaxRecords: 20},
		Decision: Decision{Task: Ref{Kind: KindTask, Key: Key{Source: "fixture", Generation: 1, ID: "task"}}, Purpose: PurposeReview, At: cutoff, EvaluationVersion: 1},
		Records:  records, Rules: RuleSet{Version: 1}}
}
