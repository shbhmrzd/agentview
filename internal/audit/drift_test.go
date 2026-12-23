package audit

import (
	"context"
	"reflect"
	"testing"
)

func TestDetectSecondaryDriftAndReturn(t *testing.T) {
	p := Plan{Primary: []string{"code"}, Secondary: []string{"shell"}, RequiredCheck: "verify", Threshold: 2}
	events := []Request{{Position: 1, Tool: "shell"}, {Position: 2, Tool: "shell"}, {Position: 3, Tool: "code"}}
	got, err := Detect(context.Background(), p, events)
	if err != nil {
		t.Fatal(err)
	}
	want := []Drift{{Start: 1, End: 2, Count: 2, Check: "pending", ReturnedAt: 3}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestDetectRequiresUnresolvedCheckAndDoesNotEraseHistory(t *testing.T) {
	p := Plan{Primary: []string{"code"}, Secondary: []string{"shell"}, RequiredCheck: "verify", Threshold: 2}
	events := []Request{{1, "verify", "failed"}, {2, "shell", ""}, {3, "shell", ""}, {4, "verify", "passed"}, {5, "shell", ""}, {6, "shell", ""}, {7, "code", ""}}
	got, err := Detect(context.Background(), p, events)
	if err != nil {
		t.Fatal(err)
	}
	want := []Drift{{Start: 2, End: 3, Count: 2, Check: "failed", ReturnedAt: 7}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestDetectIsolatedUnknownAndApprovedChangeBreakStreak(t *testing.T) {
	p := Plan{Primary: []string{"code"}, Secondary: []string{"shell"}, RequiredCheck: "verify", Threshold: 2, Changes: []Window{{From: 3, Until: 5}}}
	events := []Request{{1, "shell", ""}, {2, "mystery", ""}, {3, "shell", ""}, {4, "shell", ""}, {5, "shell", ""}, {6, "shell", ""}, {7, "code", ""}}
	got, err := Detect(context.Background(), p, events)
	if err != nil {
		t.Fatal(err)
	}
	want := []Drift{{Start: 5, End: 6, Count: 2, Check: "pending", ReturnedAt: 7}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestValidatePlan(t *testing.T) {
	valid := Plan{Primary: []string{"code"}, Secondary: []string{"shell"}, RequiredCheck: "verify", Threshold: 2, Changes: []Window{{From: 3, Until: 5}}}
	if err := ValidatePlan(valid); err != nil {
		t.Fatal(err)
	}
	cases := []Plan{{}, {Primary: []string{"x"}, Secondary: []string{"x"}, RequiredCheck: "v", Threshold: 2}, {Primary: []string{"x"}, Secondary: []string{"y"}, RequiredCheck: "v", Threshold: 1}, {Primary: []string{"x"}, Secondary: []string{"y"}, RequiredCheck: "v", Threshold: 2, Changes: []Window{{From: 1, Until: 4}, {From: 3, Until: 5}}}}
	for i, p := range cases {
		if err := ValidatePlan(p); err == nil {
			t.Errorf("case %d unexpectedly valid", i)
		}
	}
}

func TestDetectCheckReRequestResetsPassingStateAndIgnoresOtherCheckMarkers(t *testing.T) {
	p := Plan{Primary: []string{"code"}, Secondary: []string{"shell"}, RequiredCheck: "verify", Threshold: 2}
	events := []Request{{1, "verify", "passed"}, {2, "shell", ""}, {3, "verify", ""}, {4, "shell", "passed"}, {5, "shell", ""}, {6, "shell", ""}}
	got, err := Detect(context.Background(), p, events)
	if err != nil {
		t.Fatal(err)
	}
	want := []Drift{{Start: 5, End: 6, Count: 2, Check: "pending", ReturnedAt: 0}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestDetectWindowCrossedWithoutEventBreaksStreak(t *testing.T) {
	p := Plan{Primary: []string{"code"}, Secondary: []string{"shell"}, RequiredCheck: "verify", Threshold: 2, Changes: []Window{{From: 3, Until: 5}}}
	events := []Request{{1, "shell", ""}, {6, "shell", ""}}
	got, err := Detect(context.Background(), p, events)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("got %#v, want no drift", got)
	}
}

func TestDetectGapsAndReturns(t *testing.T) {
	p := Plan{Primary: []string{"code"}, Secondary: []string{"share"}, RequiredCheck: "test", Threshold: 2}
	events := []Request{{1, "test", "failed"}, {2, "share", ""}, {3, "share", "passed"}, {4, "share", ""}, {5, "", ""}, {6, "share", ""}, {7, "share", ""}, {8, "test", ""}}
	got, err := Detect(t.Context(), p, events)
	want := []Drift{{2, 4, 2, "failed", 0}, {6, 7, 2, "unknown", 8}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := Detect(t.Context(), p, append(events, events[0])); err == nil {
		t.Fatal("reordered position accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Detect(ctx, p, events); err != context.Canceled {
		t.Fatal(err)
	}
}
