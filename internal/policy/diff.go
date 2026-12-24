package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"maps"
	"path"
	"slices"
)

type Snapshot struct {
	Files  int    `json:"files"`
	Digest string `json:"sha256"`
}

type Change struct {
	Kind    string   `json:"kind"`
	Action  string   `json:"action"`
	Path    string   `json:"path,omitempty"`
	Signals []string `json:"signals,omitempty"`
}

type Report struct {
	Version   int      `json:"version"`
	Verdict   string   `json:"verdict"`
	Baseline  Snapshot `json:"baseline"`
	Candidate Snapshot `json:"candidate"`
	Changes   []Change `json:"changes"`
	Issues    []string `json:"issues"`
}

// Fingerprint exact file names and content. Prefixing each with a length
// prevents a file boundary or an embedded newline from changing the framing.
func fingerprint(files map[string][]byte) Snapshot {
	h := sha256.New()
	h.Write([]byte("agentview.policy.v1\x00"))
	write := func(b []byte) {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(b))))
		h.Write(b)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		write([]byte(name))
		write(files[name])
	}
	return Snapshot{Files: len(files), Digest: hex.EncodeToString(h.Sum(nil))}
}

func (r *Report) flag(code string) {
	r.Verdict = "review_required"
	if !slices.Contains(r.Issues, code) {
		r.Issues = append(r.Issues, code)
	}
}

// Compare always reports byte changes. Format-specific signals explain a
// subset. A missing parser can never suppress a changed policy file.
func Compare(a, b map[string][]byte, extra []string, reveal bool) Report {
	r := Report{Version: 1, Verdict: "no_findings", Baseline: fingerprint(a), Candidate: fingerprint(b), Changes: []Change{}, Issues: []string{}}
	if len(a) == 0 {
		r.flag("empty_baseline")
	}
	if len(b) == 0 {
		r.flag("empty_candidate")
	}
	names := map[string]bool{}
	for name := range a {
		names[name] = true
	}
	for name := range b {
		names[name] = true
	}
	for _, name := range extra {
		if !names[name] {
			r.flag("requested_input_missing")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		left, old := a[name]
		right, current := b[name]
		if old && current && bytes.Equal(left, right) {
			continue
		}
		r.flag("policy_files_changed")
		c := Change{Kind: FileKind(name), Action: "modified"}
		if reveal {
			c.Path = name
		}
		if c.Kind == "" {
			c.Kind = "additional"
		}
		switch {
		case !old:
			c.Action = "added"
		case !current:
			c.Action = "removed"
		}
		switch path.Base(name) {
		case ".coveragerc", "pytest.ini", "setup.cfg", "tox.ini":
			c.Signals = pythonSignals(name, left, right)
		case "package.json", "jest.config.json":
			c.Signals = nodeSignals(name, left, right)
		default:
			if c.Kind == "workflow" {
				c.Signals = workflowSignals(name, left, right)
			}
		}
		r.Changes = append(r.Changes, c)
	}
	return r
}
