package index

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSearchAcrossSources(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := openTestStore(t, filepath.Join(dir, "private"))
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.FixedZone("IST", 19800))
	second := start.Add(time.Nanosecond)
	session := strings.Repeat("a", 64)
	project := ProjectKey(dir)
	for _, tc := range []struct {
		provider string
		events   []Event
	}{
		{"claude", []Event{
			{Kind: "message.user", End: 2, SessionKey: session},
			{Kind: "tool.result", Position: Position{Offset: 2}, End: 4, OccurredAt: second,
				SessionKey: session, ProjectKey: project, Tool: "Bash", Failed: true},
		}},
		{"codex", []Event{
			{Kind: "message.assistant", End: 2, OccurredAt: start},
			{Kind: "tool.requested", Position: Position{Block: 1}, End: 2, OccurredAt: start, Tool: "exec"},
		}},
	} {
		src := Source{Provider: tc.provider, Scope: "local", Path: filepath.Join(dir, tc.provider+".jsonl")}
		b := Batch{Through: 4, Digest: sha256.Sum256([]byte("a\nb\n")), Events: tc.events}
		if _, err := s.Apply(ctx, src, Checkpoint{}, b); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		q    Query
		want string
	}{
		{Query{Limit: 4}, "tool.result tool.requested message.assistant message.user"},
		{Query{Limit: 1}, "tool.result"},
		{Query{Limit: 10, Provider: "codex"}, "tool.requested message.assistant"},
		{Query{Limit: 10, SessionKey: session}, "tool.result message.user"},
		{Query{Limit: 10, Kind: "tool.requested"}, "tool.requested"},
		{Query{Limit: 10, ProjectKey: project}, "tool.result"},
		{Query{Limit: 10, Tool: "Bash"}, "tool.result"},
		{Query{Limit: 10, FailuresOnly: true}, "tool.result"},
		{Query{Limit: 10, Provider: "codex", FailuresOnly: true}, ""},
		{Query{Limit: 10, Since: start, Until: second}, "tool.requested message.assistant"},
		{Query{Limit: 10, Since: second}, "tool.result"},
		{Query{Limit: 10, Until: second}, "tool.requested message.assistant"},
	} {
		hits, err := s.Search(ctx, tc.q)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		for _, hit := range hits {
			kinds = append(kinds, hit.Kind)
		}
		if got := strings.Join(kinds, " "); got != tc.want {
			t.Errorf("search %+v returned %q, want %q", tc.q, got, tc.want)
		}
	}
}

func TestContextIncludesDistantRequestWithinGeneration(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := openTestStore(t, filepath.Join(dir, "private"))
	src := Source{Provider: "claude", Scope: "local", Path: filepath.Join(dir, "session.jsonl")}
	request := Position{Block: 1}
	b := Batch{Through: 8, Digest: sha256.Sum256([]byte("a\nb\nc\nd\n")), Events: []Event{
		{Kind: "message.assistant", End: 2},
		{Kind: "tool.requested", Position: request, End: 2},
		{Kind: "message.user", Position: Position{Offset: 2}, End: 4},
		{Kind: "tool.result", Position: Position{Offset: 4}, End: 6, Request: &request},
		{Kind: "message.assistant", Position: Position{Offset: 6}, End: 8},
	}}
	cp, err := s.Apply(ctx, src, Checkpoint{}, b)
	if err != nil {
		t.Fatal(err)
	}
	blank := Batch{Reset: "source.rewritten", Through: 1, Digest: sha256.Sum256([]byte("\n"))}
	if _, err := s.Apply(ctx, src, cp, blank); err != nil {
		t.Fatal(err)
	}
	if hits, err := s.Search(ctx, Query{Limit: 10}); err != nil || len(hits) != 0 {
		t.Fatalf("blank replacement exposed archived evidence %v, %v", hits, err)
	}
	hits, err := s.Search(ctx, Query{Limit: 10, Kind: "tool.result", IncludeArchived: true})
	if err != nil || len(hits) != 1 || hits[0].Request == nil || *hits[0].Request != request {
		t.Fatalf("missing request link %v, %v", hits, err)
	}
	h := hits[0]
	h.Request = nil // Context must recover the stored link.
	for radius, count := range []int{2, 4, 4, 5} {
		got, err := s.Context(ctx, h, radius)
		if err != nil || len(got) != count {
			t.Fatalf("radius %d returned %v, %v", radius, got, err)
		}
		seen := 0
		for i, hit := range got {
			if hit.Source != src || hit.Generation != 1 || !hit.Archived || hit.Through != b.Through {
				t.Fatalf("wrong context provenance %+v", hit)
			}
			if i > 0 && got[i-1].Position.Offset > hit.Position.Offset {
				t.Fatal("context out of source order")
			}
			if hit.Position == request {
				seen++
			}
		}
		if seen != 1 {
			t.Fatalf("radius %d included the request %d times", radius, seen)
		}
	}
	h.Generation++
	if _, err := s.Context(ctx, h, 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing anchor should return sql.ErrNoRows, got %v", err)
	}
}

func TestQueryBoundsAndCancellation(t *testing.T) {
	s := openTestStore(t, filepath.Join(t.TempDir(), "private"))
	for _, q := range []Query{{}, {Limit: 501}, {Limit: 1, Since: time.Unix(2, 0), Until: time.Unix(1, 0)}} {
		if _, err := s.Search(t.Context(), q); err == nil {
			t.Errorf("accepted invalid query %+v", q)
		}
	}
	for _, radius := range []int{-1, 101} {
		if _, err := s.Context(t.Context(), Hit{}, radius); err == nil || errors.Is(err, sql.ErrNoRows) {
			t.Errorf("accepted invalid radius %d", radius)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Search(ctx, Query{Limit: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search returned %v", err)
	}
}
