package workspace

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
)

type registration struct {
	root, ref, oid                   string
	detached, locked, prunable, bare bool
}
type observation struct {
	oid, branch string
	initial     bool
	changes     Changes
}

// Changes counts Git records. A tracked entry may count in both columns.
type Changes struct {
	Staged           int `json:"staged"`
	Unstaged         int `json:"unstaged"`
	UntrackedEntries int `json:"untracked_entries"`
	Conflicts        int `json:"conflicts"`
}

var errPorcelain = errors.New("invalid git porcelain data")

func parseWorktrees(raw []byte) ([]registration, error) {
	bad := func() ([]registration, error) { return nil, errPorcelain }
	if len(raw) < 2 || raw[len(raw)-1] != 0 || raw[len(raw)-2] != 0 {
		return bad()
	}
	fields := bytes.Split(raw, []byte{0})
	var records [][]string
	var current []string
	for i, field := range fields {
		if len(field) == 0 {
			if len(current) == 0 {
				if i != len(fields)-1 {
					return bad()
				}
				continue
			}
			records = append(records, current)
			current = nil
			continue
		}
		current = append(current, string(field))
	}
	if len(current) != 0 || len(records) == 0 {
		return bad()
	}
	out := make([]registration, 0, len(records))
	for _, fs := range records {
		if len(fs) == 0 || !strings.HasPrefix(fs[0], "worktree ") {
			return bad()
		}
		var r registration
		seenRoot, seenHead, seenBranch, seenDetached, seenBare := false, false, false, false, false
		for _, field := range fs {
			key, value, ok := strings.Cut(field, " ")
			if !ok {
				key, value = field, ""
			}
			switch key {
			case "worktree":
				if seenRoot || value == "" || !filepath.IsAbs(value) {
					return bad()
				}
				seenRoot, r.root = true, value
			case "HEAD":
				if seenHead || !validOID(value) {
					return bad()
				}
				seenHead, r.oid = true, value
			case "branch":
				if seenBranch || value == "" || value == "refs/heads/" || !strings.HasPrefix(value, "refs/heads/") {
					return bad()
				}
				seenBranch, r.ref = true, value
			case "detached":
				if seenDetached || value != "" {
					return bad()
				}
				seenDetached, r.detached = true, true
			case "bare":
				if seenBare || value != "" {
					return bad()
				}
				seenBare, r.bare = true, true
			case "locked":
				if r.locked {
					return bad()
				}
				r.locked = true
			case "prunable":
				if r.prunable {
					return bad()
				}
				r.prunable = true
			default:
				return bad()
			}
		}
		if !seenRoot {
			return bad()
		}
		if r.bare {
			if len(fs) != 2 || seenHead || seenBranch || seenDetached {
				return bad()
			}
		} else if !seenHead || (seenBranch == seenDetached) || (r.oid == strings.Repeat("0", len(r.oid)) && !seenBranch) {
			return bad()
		}
		out = append(out, r)
	}
	return out, nil
}

func parseStatus(raw []byte) (observation, error) {
	bad := func() (observation, error) { return observation{}, errPorcelain }
	if len(raw) == 0 || raw[len(raw)-1] != 0 {
		return bad()
	}
	parts := bytes.Split(raw, []byte{0})
	var out observation
	gotOID, gotHead := false, false
	width := 0
	for _, p := range parts[:len(parts)-1] {
		if len(p) == 0 {
			return bad()
		}
		if p[0] == '#' {
			line := string(p)
			if strings.HasPrefix(line, "# branch.oid ") {
				if gotOID {
					return bad()
				}
				v := strings.TrimPrefix(line, "# branch.oid ")
				gotOID = true
				if v == "(initial)" {
					out.initial = true
				} else if !validOID(v) || strings.Trim(v, "0") == "" || (width != 0 && len(v) != width) {
					return bad()
				} else {
					out.oid = v
					width = len(v)
				}
			} else if strings.HasPrefix(line, "# branch.head ") {
				if gotHead {
					return bad()
				}
				v := strings.TrimPrefix(line, "# branch.head ")
				if v == "" {
					return bad()
				}
				gotHead, out.branch = true, v
			}
			continue
		}
		line := string(p)
		switch {
		case strings.HasPrefix(line, "1 "):
			f := strings.SplitN(line, " ", 9)
			if len(f) != 9 || f[0] != "1" || !ordinaryXY(f[1]) || !validSub(f[2]) || !validMode(f[3]) || !validMode(f[4]) || !validMode(f[5]) || !validHash(f[6], &width) || !validHash(f[7], &width) || f[8] == "" {
				return bad()
			}
			if f[1][0] != '.' {
				out.changes.Staged++
			}
			if f[1][1] != '.' {
				out.changes.Unstaged++
			}
		case strings.HasPrefix(line, "u "):
			f := strings.SplitN(line, " ", 11)
			if len(f) != 11 || f[0] != "u" || !conflictXY(f[1]) || !validSub(f[2]) || !validMode(f[3]) || !validMode(f[4]) || !validMode(f[5]) || !validMode(f[6]) || !validHash(f[7], &width) || !validHash(f[8], &width) || !validHash(f[9], &width) || f[10] == "" {
				return bad()
			}
			out.changes.Conflicts++
		case strings.HasPrefix(line, "? "):
			if len(line) <= 2 {
				return bad()
			}
			out.changes.UntrackedEntries++
		default:
			return bad()
		}
	}
	if !gotOID || !gotHead {
		return bad()
	}
	return out, nil
}
func validOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := range s {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}
func validHash(s string, width *int) bool {
	if !validOID(s) {
		return false
	}
	if *width == 0 {
		*width = len(s)
	}
	return len(s) == *width
}
func validMode(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := range s {
		if s[i] < '0' || s[i] > '7' {
			return false
		}
	}
	return true
}
func validSub(s string) bool {
	if s == "N..." {
		return true
	}
	if len(s) != 4 || s[0] != 'S' {
		return false
	}
	for i := 1; i < 4; i++ {
		if s[i] != '.' && s[i] != "CMU"[i-1] {
			return false
		}
	}
	return true
}
func ordinaryXY(s string) bool {
	switch s {
	case ".M", ".T", ".D", ".A", "M.", "MM", "MT", "MD", "T.", "TM", "TT", "TD", "A.", "AM", "AT", "AD", "D.":
		return true
	}
	return false
}
func conflictXY(s string) bool {
	switch s {
	case "DD", "AU", "UD", "UA", "DU", "AA", "UU":
		return true
	}
	return false
}
