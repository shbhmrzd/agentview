package evidence

import (
	"context"
	"fmt"
	"testing"
)

func BenchmarkEvidenceValidation(b *testing.B) {
	in := boundInput()
	in.Boundary.MaxRecords = 10000
	in.Records = make([]Record, 10000)
	for i := range in.Records {
		in.Records[i] = boundRecord("source-0", fmt.Sprintf("record-%d", i), 1)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ValidateInput(context.Background(), in); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEvidenceGraph(b *testing.B) {
	in := delegationChain(32)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ResolveLinks(context.Background(), in); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEvidenceEvaluate(b *testing.B) {
	for _, n := range []int{100, 10000} {
		b.Run(fmt.Sprintf("records-%d", n), func(b *testing.B) {
			p := reviewProp("selected", PropositionAttemptOutcome, "passed")
			records := make([]Record, 0, n-1)
			records = append(records, reviewObservation("selected-report", 1, p, "passed"))
			for i := 2; i < n; i++ {
				id := fmt.Sprintf("other-%d", i)
				records = append(records, reviewObservation(id, 1, reviewProp(id, PropositionAttemptOutcome, "passed"), "failed"))
			}
			in := reviewFixture(1, p, records...)
			in.Boundary.MaxRecords = n
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r, err := Evaluate(b.Context(), in)
				if err != nil || len(r.Findings) != 1 || r.Findings[0].Assessment.State != AssessmentSupported {
					b.Fatal("selected task result lost", err)
				}
			}
		})
	}
}
