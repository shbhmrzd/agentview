package audit

import (
	"context"
	"errors"

	"strings"
)

// Request is a deduplicated request or check occurrence at an event position.
type Request struct {
	Position int
	Tool     string
	Check    string
}

// Plan describes tools and approved windows used by drift detection.
type Plan struct {
	Primary       []string `json:"primary"`
	Secondary     []string `json:"secondary"`
	RequiredCheck string   `json:"required_check"`
	Threshold     int      `json:"threshold"`
	Changes       []Window `json:"changes,omitempty"`
}

// Window is a half-open range of event positions with approved secondary work.
type Window struct {
	From  int `json:"from"`
	Until int `json:"until"`
}

// Drift records a secondary run while the required check was unresolved.
type Drift struct {
	Start      int    `json:"start"`
	End        int    `json:"end"`
	Count      int    `json:"count"`
	Check      string `json:"check"`
	ReturnedAt int    `json:"returned_at"`
}

const maxEvents = 100000
const maxTools = 1000

// ValidatePlan validates the bounded, explicit tool and change-window policy.
func ValidatePlan(p Plan) error {
	if len(p.Primary) == 0 || len(p.Secondary) == 0 {
		return errors.New("primary and secondary tools are required")
	}
	if len(p.Primary)+len(p.Secondary) > maxTools || len(p.Changes) > maxTools {
		return errors.New("too many plan tools")
	}
	if len(p.RequiredCheck) > 256 || strings.ContainsRune(p.RequiredCheck, 0) || strings.TrimSpace(p.RequiredCheck) == "" || strings.TrimSpace(p.RequiredCheck) != p.RequiredCheck {
		return errors.New("required check must be a nonempty trimmed name")
	}
	if p.Threshold < 2 || p.Threshold > 100 {
		return errors.New("threshold must be between 2 and 100")
	}
	seen := make(map[string]bool, len(p.Primary)+len(p.Secondary))
	for _, group := range [][]string{p.Primary, p.Secondary} {
		for _, name := range group {
			if len(name) > 256 || strings.ContainsRune(name, 0) || strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
				return errors.New("tool names must be nonempty and trimmed")
			}
			if seen[name] {
				return errors.New("tool names must be unique")
			}
			seen[name] = true
		}
	}
	for _, name := range p.Secondary {
		if name == p.RequiredCheck {
			return errors.New("required check cannot be secondary")
		}
	}
	for i, w := range p.Changes {
		if w.From < 1 || w.Until <= w.From {
			return errors.New("change windows must be positive nonempty ranges")
		}
		if i > 0 && p.Changes[i-1].Until > w.From {
			return errors.New("change windows must be sorted and disjoint")
		}
	}
	return nil
}

// Detect reports consecutive classified secondary requests before a passing required check.
func Detect(ctx context.Context, p Plan, events []Request) ([]Drift, error) {
	if err := ValidatePlan(p); err != nil {
		return nil, err
	}
	if len(events) > maxEvents {
		return nil, errors.New("too many events")
	}
	primary := make(map[string]bool, len(p.Primary))
	secondary := make(map[string]bool, len(p.Secondary))
	for _, t := range p.Primary {
		primary[t] = true
	}
	for _, t := range p.Secondary {
		secondary[t] = true
	}
	checkState := "pending"
	var out []Drift
	var run Drift
	// Runs since the last primary request share the same first return. A
	// coverage gap ends that inference. Each run is visited at most once.
	awaiting := 0
	flush := func() {
		if run.Count >= p.Threshold {
			out = append(out, run)
		}
		run = Drift{}
	}
	window, last := 0, 0
	for _, e := range events {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e.Position <= last {
			return nil, errors.New("events must have increasing positive positions")
		}
		last = e.Position
		for window < len(p.Changes) && p.Changes[window].Until <= last {
			flush()
			window++
		}
		approved := window < len(p.Changes) && p.Changes[window].From <= last
		if approved {
			flush()
		}
		if e.Check != "" {
			if e.Tool == "" || e.Check != "failed" && e.Check != "passed" && e.Check != "unknown" {
				return nil, errors.New("invalid result marker")
			}
			if e.Tool == p.RequiredCheck {
				flush()
				checkState = e.Check
			}
			continue
		}
		switch {
		case e.Tool == "":
			flush()
			awaiting = len(out)
			checkState = "unknown"
		case primary[e.Tool] || e.Tool == p.RequiredCheck:
			flush()
			for awaiting < len(out) {
				out[awaiting].ReturnedAt = e.Position
				awaiting++
			}
			if e.Tool == p.RequiredCheck {
				checkState = "pending"
			}
		case !approved && secondary[e.Tool] && checkState != "passed":
			if run.Count == 0 {
				run.Start = e.Position
				run.Check = checkState
			}
			run.Count++
			run.End = e.Position
		default:
			flush()
		}
	}
	flush()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
