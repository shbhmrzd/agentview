package audit

import "testing"

func TestScopeAssessment(t *testing.T) {
	root := Position{Source: 0, Request: 1}
	child := Position{Source: 1, Request: 1}
	grandchild := Position{Source: 2, Request: 1}

	t.Run("deep path and exact match", func(t *testing.T) {
		index, err := NewScopeIndex([]ScopeRule{
			{Position: root, Allow: []string{"read", "write"}, MaxDepth: 3},
			{Position: child, Allow: []string{"read"}, MaxDepth: 2},
			{Position: grandchild, Allow: []string{"read"}, MaxDepth: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := index.Assess([]Position{root, child, grandchild}, "read")
		if got.Status != "within_scope" || got.Reason != "all_scopes_match" || got.Boundary != nil {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("narrowing blocks tool", func(t *testing.T) {
		index, err := NewScopeIndex([]ScopeRule{
			{Position: root, Allow: []string{"read", "write"}, MaxDepth: 3},
			{Position: child, Allow: []string{"read"}, MaxDepth: 2},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := index.Assess([]Position{root, child}, "write")
		if got.Status != "outside_scope" || got.Reason != "tool_not_listed" || got.Boundary == nil || *got.Boundary != child {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("attempted widening remains constrained by parent", func(t *testing.T) {
		index, err := NewScopeIndex([]ScopeRule{
			{Position: root, Allow: []string{"read"}, MaxDepth: 4},
			{Position: child, Allow: []string{"read", "write"}, MaxDepth: 3},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := index.Assess([]Position{root, child}, "write")
		if got.Status != "outside_scope" || got.Reason != "tool_not_listed" || got.Boundary == nil || *got.Boundary != root {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("deny shadows allow", func(t *testing.T) {
		index, err := NewScopeIndex([]ScopeRule{{Position: root, Allow: []string{"read", "write"}, Deny: []string{"read"}, MaxDepth: 1}})
		if err == nil {
			t.Fatal("expected overlapping lists to be rejected")
		}
		index, err = NewScopeIndex([]ScopeRule{{Position: root, Allow: []string{"read", "write"}, Deny: []string{"remove"}, MaxDepth: 1}})
		if err != nil {
			t.Fatal(err)
		}
		got := index.Assess([]Position{root}, "remove")
		if got.Status != "outside_scope" || got.Reason != "explicit_deny" || got.Boundary == nil || *got.Boundary != root {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("depth boundary", func(t *testing.T) {
		index, err := NewScopeIndex([]ScopeRule{
			{Position: root, Allow: []string{"read"}, MaxDepth: 1},
			{Position: child, Allow: []string{"read"}, MaxDepth: 2},
			{Position: grandchild, Allow: []string{"read"}, MaxDepth: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := index.Assess([]Position{root, child, grandchild}, "read")
		if got.Status != "outside_scope" || got.Reason != "depth_exceeded" || got.Boundary == nil || *got.Boundary != root {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("missing scope remains unknown unless outside is proven", func(t *testing.T) {
		index, err := NewScopeIndex([]ScopeRule{{Position: child, Allow: []string{"read"}, MaxDepth: 2}})
		if err != nil {
			t.Fatal(err)
		}
		got := index.Assess([]Position{root, child}, "read")
		if got.Status != "unknown" || got.Reason != "missing_scope" || got.Boundary == nil || *got.Boundary != root {
			t.Fatalf("unexpected result: %+v", got)
		}
		got = index.Assess([]Position{root, child}, "write")
		if got.Status != "outside_scope" || got.Reason != "tool_not_listed" || got.Boundary == nil || *got.Boundary != child {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("invalid paths and unknown tool", func(t *testing.T) {
		index, err := NewScopeIndex([]ScopeRule{{Position: root, Allow: []string{"read"}, MaxDepth: 1}})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range [][]Position{nil, {root, root}, {{Source: -1, Request: 1}}, {child, root}, {root, {Source: 0, Request: 2}}} {
			got := index.Assess(path, "read")
			if got.Status != "unknown" {
				t.Fatalf("path %v: %+v", path, got)
			}
		}
		got := index.Assess([]Position{root}, "  ")
		if got.Status != "unknown" || got.Reason != "invalid_tool" {
			t.Fatalf("unexpected result: %+v", got)
		}
	})
}

func TestNewScopeIndexRejectsInvalidRules(t *testing.T) {
	base := ScopeRule{Position: Position{Source: 0, Request: 1}, Allow: []string{"read"}, MaxDepth: 1}
	cases := []ScopeRule{
		{Position: base.Position, Allow: nil, MaxDepth: 1},
		{Position: base.Position, Allow: []string{"*"}, MaxDepth: 1},
		{Position: base.Position, Allow: []string{"read", "read"}, MaxDepth: 1},
		{Position: base.Position, Allow: []string{" read"}, MaxDepth: 1},
		{Position: base.Position, Allow: []string{"tool*"}, MaxDepth: 1},
		{Position: base.Position, Allow: []string{"bad\x00name"}, MaxDepth: 1},
		{Position: base.Position, Allow: []string{"read"}, Deny: []string{"read"}, MaxDepth: 1},
		{Position: base.Position, Allow: []string{"read"}, MaxDepth: 0},
		{Position: Position{Source: 0, Request: 0}, Allow: []string{"read"}, MaxDepth: 1},
	}
	for _, rule := range cases {
		if _, err := NewScopeIndex([]ScopeRule{rule}); err == nil {
			t.Errorf("accepted invalid rule: %+v", rule)
		}
	}
	if _, err := NewScopeIndex([]ScopeRule{base, base}); err == nil {
		t.Error("accepted duplicate rule")
	}
}

func TestScopeSiblingsAndExactDepth(t *testing.T) {
	a, b := Position{0, 8702}, Position{0, 8703}
	idx, err := NewScopeIndex([]ScopeRule{{Position: a, Allow: []string{"Read"}, MaxDepth: 1}, {Position: b, Allow: []string{"Publish"}, MaxDepth: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if idx.Assess([]Position{a}, "Read").Status != "within_scope" || idx.Assess([]Position{b}, "Read").Status != "outside_scope" {
		t.Fatal("leaked grant to sibling")
	}
	if got := idx.Assess([]Position{a, {1, 23}}, "Read"); got.Reason != "depth_exceeded" {
		t.Fatal(got)
	}
}
