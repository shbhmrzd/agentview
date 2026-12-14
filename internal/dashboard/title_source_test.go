package dashboard

import (
	"fmt"
	"testing"
)

func TestSessionTitlePrecedence(t *testing.T) {
	s := NewStore(true)
	apply := func(kind, title, source string) Session {
		t.Helper()
		e := sample("session")
		e.Agent, e.Kind, e.Content = "claude", kind, title
		if kind == "session.title" {
			e.SessionTitle, e.TitleSource = title, source
		}
		s.Apply(e)
		item, _, _ := s.Session(sourceID("claude", "session"))
		return item
	}
	if item := apply("message.user", "first request", ""); item.Title != "first request" || item.TitleSource != "request" {
		t.Fatalf("request title: %+v", item)
	}
	if item := apply("session.title", "generated", "ai"); item.Title != "generated" || item.TitleSource != "ai" {
		t.Fatalf("ai title should replace a request excerpt: %+v", item)
	}
	if item := apply("session.title", "named by user", "custom"); item.Title != "named by user" || item.TitleSource != "custom" {
		t.Fatalf("custom title should replace an ai title: %+v", item)
	}
	if item := apply("session.title", "regenerated", "ai"); item.Title != "named by user" || item.TitleSource != "custom" {
		t.Fatalf("ai title must not replace a custom title: %+v", item)
	}
	if item := apply("session.title", "renamed", "custom"); item.Title != "renamed" {
		t.Fatalf("a later custom title wins: %+v", item)
	}
}

func TestDiagnosticOverflowKeepsUnsupportedCategory(t *testing.T) {
	s := NewStore(false)
	for i := 0; i < 40; i++ {
		e := sample("session")
		e.Kind, e.NativeType = "record.unsupported", fmt.Sprintf("type-%02d", i)
		s.Apply(e)
	}
	invalid := sample("session")
	invalid.Kind = "record.invalid"
	s.Apply(invalid)
	diagnostics := s.Snapshot().Diagnostics
	if diagnostics["other"] != 1 || diagnostics["record.unsupported:other"] == 0 {
		t.Fatalf("overflow categories: %v", diagnostics)
	}
}
