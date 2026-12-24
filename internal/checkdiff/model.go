// Package checkdiff compares recorded test identities across two explicit
// snapshots. It makes no assumption about who ran them or why they differ.
package checkdiff

const (
	MaxTests = 50000
	MaxBytes = 32 << 20
)

type ID struct {
	Suite string `json:"suite"`
	Class string `json:"class,omitempty"`
	Name  string `json:"name"`
}

type Status string

const (
	Passed  Status = "passed"
	Failed  Status = "failed"
	Skipped Status = "skipped"
	Unknown Status = "unknown"
)

type Run struct {
	Tests      map[ID]Status
	Failed     bool
	Incomplete bool
}
