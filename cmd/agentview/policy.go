package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/shbhmrzd/agentview/internal/policy"
)

const policyUsage = "agentview policy --baseline DIR --candidate DIR [--path FILE ...] [--contract FILE [--receipt FILE --revision ID]] [--include-content] [--json] [--require-match]"

type policyOptions struct {
	base, next, plan, run, revision string
	extra                           []string
	reveal, structured, strict      bool
}

func (o *policyOptions) parse(args []string) error {
	f := flag.NewFlagSet("policy", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	invalid := errors.New("invalid policy options")
	for key, p := range map[string]*string{"baseline": &o.base, "candidate": &o.next, "contract": &o.plan, "receipt": &o.run, "revision": &o.revision} {
		f.Func(key, "one value", func(v string) error {
			if v == "" || *p != "" {
				return invalid
			}
			*p = v
			return nil
		})
	}
	f.Func("path", "additional relative file", func(v string) error {
		if v == "" || len(o.extra) >= 128 || len(v) > 4096 {
			return invalid
		}
		o.extra = append(o.extra, v)
		return nil
	})
	f.BoolVar(&o.structured, "json", false, "machine-readable report")
	f.BoolVar(&o.reveal, "include-content", false, "show paths and check names")
	f.BoolVar(&o.strict, "require-match", false, "exit 3 on findings")
	if err := f.Parse(args); err != nil {
		return err
	}
	if o.base == "" || o.next == "" || f.NArg() != 0 || (o.run == "") != (o.revision == "") || o.run != "" && o.plan == "" {
		return invalid
	}
	return nil
}

type policyReview struct {
	policy.Report
	Evidence *policy.Evidence `json:"evidence,omitempty"`
}

func (o policyOptions) review(ctx context.Context) (policyReview, error) {
	var review policyReview
	scan := func(dir, label string) (map[string][]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, err := policy.Scan(dir, o.extra)
		if err != nil {
			return nil, fmt.Errorf("cannot scan %s: check paths, permissions, file types and inventory limits", label)
		}
		return files, nil
	}
	a, err := scan(o.base, "baseline")
	if err != nil {
		return review, err
	}
	b, err := scan(o.next, "candidate")
	if err != nil {
		return review, err
	}
	review.Report = policy.Compare(a, b, o.extra, o.reveal)
	if o.plan != "" {
		plan, err := evidenceFile(o.plan, "contract", 1<<20)
		if err != nil {
			return review, err
		}
		receipt, err := evidenceFile(o.run, "receipt", 1<<20)
		if err != nil {
			return review, err
		}
		e, err := review.Correlate(plan, receipt, o.revision, o.reveal)
		if err != nil {
			return review, err
		}
		review.Evidence = &e
	}
	return review, ctx.Err()
}

func (r policyReview) text() string {
	var b strings.Builder
	label := func(s string) string { return strings.ReplaceAll(s, "_", " ") }
	fmt.Fprintf(&b, "Verification policy · %s\nBaseline  %d files · %s\nCandidate %d files · %s\n", label(r.Verdict), r.Baseline.Files, r.Baseline.Digest, r.Candidate.Files, r.Candidate.Digest)
	for _, c := range r.Changes {
		fmt.Fprintf(&b, "  %s %s", c.Kind, c.Action)
		if c.Path != "" {
			fmt.Fprintf(&b, " · %q", c.Path)
		}
		b.WriteByte('\n')
		for _, s := range c.Signals {
			fmt.Fprintf(&b, "    %s\n", label(s))
		}
	}
	if e := r.Evidence; e != nil {
		fmt.Fprintf(&b, "Contract · %s\n", e.Contract)
		if e.Linked {
			fmt.Fprintf(&b, "Receipt matched · %d of %d required checks reported passing\n", e.Passed, e.Required)
			for _, g := range e.Gaps {
				if g.Check != "" {
					fmt.Fprintf(&b, "  %q · %s\n", g.Check, label(g.Reason))
				}
			}
		} else {
			b.WriteString("No matching receipt. No check results credited.\n")
		}
	} else {
		b.WriteString("Files only. Required checks and run results were not assessed.\n")
	}
	for _, code := range r.Issues {
		fmt.Fprintf(&b, "Review · %s\n", label(code))
	}
	if r.Verdict == "review_required" {
		b.WriteString("Inspect the policy diff and confirm the original checks on the reviewed revision.\n")
	}
	b.WriteString("Local inputs only. AgentView cannot authenticate the issuer, establish intent or resolve external configuration.\n")
	return b.String()
}

func runPolicy(ctx context.Context, args []string, out, errOut io.Writer) int {
	var o policyOptions
	if err := o.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, policyUsage)
			fmt.Fprintln(out, "Compare two local trees without running project code. See docs/policy.md for evidence formats and limits.")
			return 0
		}
		fmt.Fprintln(errOut, policyUsage)
		return 2
	}
	r, err := o.review(ctx)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	if o.structured {
		err = json.NewEncoder(out).Encode(r)
	} else {
		_, err = io.WriteString(out, r.text())
	}
	if err != nil || ctx.Err() != nil {
		return 1
	}
	if o.strict && r.Verdict != "no_findings" {
		return 3
	}
	return 0
}
