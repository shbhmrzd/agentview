package workspace

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseWorktrees(t *testing.T) {
	h40 := strings.Repeat("a", 40)
	h64 := strings.Repeat("b", 64)
	tests := []struct {
		name, raw string
		n         int
		want      registration
		bad       bool
	}{
		{"linked", "worktree /tmp/repo\x00HEAD " + h40 + "\x00branch refs/heads/main\x00\x00", 1, registration{root: "/tmp/repo", ref: "refs/heads/main", oid: h40}, false},
		{"newline and spaces", "worktree /tmp/path with\nnewline\x00HEAD " + h64 + "\x00branch refs/heads/(detached)\x00locked reason\ntext\x00prunable old\x00\x00", 1, registration{root: "/tmp/path with\nnewline", ref: "refs/heads/(detached)", oid: h64, locked: true, prunable: true}, false},
		{"detached", "worktree /tmp/d\x00HEAD " + h40 + "\x00detached\x00\x00", 1, registration{root: "/tmp/d", oid: h40, detached: true}, false},
		{"bare", "worktree /tmp/b\x00bare\x00\x00", 1, registration{root: "/tmp/b", bare: true}, false},
		{"unborn", "worktree /tmp/u\x00HEAD " + strings.Repeat("0", 40) + "\x00branch refs/heads/new\x00\x00", 1, registration{root: "/tmp/u", ref: "refs/heads/new", oid: strings.Repeat("0", 40)}, false},
		{"wrong order", "HEAD " + h40 + "\x00worktree /tmp/r\x00branch refs/heads/main\x00\x00", 0, registration{}, true},
		{"empty branch", "worktree /tmp/r\x00HEAD " + h40 + "\x00branch refs/heads/\x00\x00", 0, registration{}, true},
		{"missing ending", "worktree /tmp/r\x00HEAD " + h40 + "\x00branch refs/heads/main\x00", 0, registration{}, true},
		{"detached head missing", "worktree /tmp/r\x00HEAD " + h40 + "\x00\x00", 0, registration{}, true},
		{"unknown", "worktree /tmp/r\x00HEAD " + h40 + "\x00junk\x00branch refs/heads/main\x00\x00", 0, registration{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseWorktrees([]byte(tt.raw))
			if tt.bad {
				if err == nil {
					t.Fatal("accepted malformed registry")
				}
				if got != nil {
					t.Fatalf("partial records: %#v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tt.n || got[0] != tt.want {
				t.Fatalf("got %#v", got)
			}
		})
	}
	raw := []byte("worktree /tmp/x\x00HEAD " + h40 + "\x00branch refs/heads/x\x00\x00")
	for i := 0; i < len(raw); i++ {
		if raw[i] == 0 {
			if _, err := parseWorktrees(raw[:i]); err == nil {
				t.Fatalf("accepted truncation at %d", i)
			}
		}
	}
}

func TestParseStatus(t *testing.T) {
	h := strings.Repeat("a", 40)
	hdr := "# branch.oid " + h + "\x00# branch.head (detached)\x00"
	row := func(xy, path string) string {
		return "1 " + xy + " N... 100644 100644 100644 " + h + " " + h + " " + path + "\x00"
	}
	tests := []struct {
		name, raw    string
		want         Changes
		branch       string
		initial, bad bool
	}{
		{"clean", hdr, Changes{}, "(detached)", false, false},
		{"staged unstaged deletion and untracked", hdr + row("MM", "file name") + row(".D", "gone\nname") + "? dir/\x00", Changes{Staged: 1, Unstaged: 2, UntrackedEntries: 1}, "(detached)", false, false},
		{"conflict", hdr + "u UU N... 100644 100644 100644 100644 " + h + " " + h + " " + h + " conflict\x00", Changes{Conflicts: 1}, "(detached)", false, false},
		{"initial", "# branch.oid (initial)\x00# branch.head new\x00", Changes{}, "new", true, false},
		{"zero object", strings.Replace(hdr, h, strings.Repeat("0", 40), 1), Changes{}, "", false, true},
		{"missing header", "# branch.oid " + h + "\x00", Changes{}, "", false, true},
		{"duplicate header", hdr + "# branch.head x\x00", Changes{}, "", false, true},
		{"unsupported rename", hdr + "2 R. N... 100644 100644 100644 " + h + " " + h + " R100 new\x00old\x00", Changes{}, "", false, true},
		{"bad xy", hdr + row("ZZ", "x"), Changes{}, "", false, true},
		{"empty path", hdr + row("M.", ""), Changes{}, "", false, true},
		{"incomplete", hdr + row("M.", "x")[:len(row("M.", "x"))-1], Changes{}, "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseStatus([]byte(tt.raw))
			if tt.bad {
				if err == nil {
					t.Fatal("accepted malformed status")
				}
				if got != (observation{}) {
					t.Fatalf("partial observation: %#v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.changes != tt.want || got.branch != tt.branch || got.initial != tt.initial {
				t.Fatalf("got %#v", got)
			}
		})
	}
	if _, err := parseStatus([]byte(hdr + row("M.", "x")[:len(row("M.", "x"))-1])); err == nil {
		t.Fatal("truncated record accepted")
	}
	if bytes.Contains([]byte(errPorcelain.Error()), []byte(h)) {
		t.Fatal("error leaks input")
	}
}
