package verify

import "testing"

func TestCargoScopeSelection(t *testing.T) {
	for _, tc := range []struct {
		first, second string
		same          bool
	}{
		{"cargo test --workspace", "cargo test", false},
		{"cargo test --all-targets", "cargo test", false},
		{"cargo test --manifest-path worker/Cargo.toml", "cargo test --manifest-path app/Cargo.toml", false},
		{"cargo test --target aarch64-apple-darwin", "cargo test --target x86_64-apple-darwin", false},
		{"cargo test --release", "cargo test", false},
		{"cargo test --profile custom", "cargo test", false},
		{"cargo test -p worker", "cargo test", false},
		{"cargo test --doc", "cargo test --workspace", false},
		{"cargo test -- --skip a b", "cargo test -- --skip b a", false},
		{"cargo check --workspace", "cargo check", false},
		{"cargo clippy --all-targets", "cargo clippy", false},
		{"cargo test --offline --workspace", "cargo test --workspace -q", true},
		{"cargo test --all", "cargo test --workspace", true},
		{"cargo test --manifest-path worker/Cargo.toml", "cargo test --manifest-path=worker/Cargo.toml", true},
		{"cargo test -p worker --lib", "cargo test --lib -p worker -- --nocapture", true},
	} {
		a, b := classify(tc.first, "/repo"), classify(tc.second, "/repo")
		if !a.strict || !b.strict || (a.scope.key() == b.scope.key()) != tc.same {
			t.Errorf("%q and %q: want same=%v, got %+v and %+v", tc.first, tc.second, tc.same, a, b)
		}
		if a.scope.covers(b.scope) || b.scope.covers(a.scope) {
			t.Errorf("inferred project membership between %q and %q", tc.first, tc.second)
		}
	}
}
