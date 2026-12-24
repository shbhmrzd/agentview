package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/shbhmrzd/agentview/internal/checkdiff"
)

const compareUsage = "agentview compare --format junit|go-json --baseline <report> --candidate <report> [--baseline-source <go-file> --candidate-source <go-file>] [--json] [--include-content] [--require-match]"

type compareOptions struct {
	format, baseline, candidate, before, after string
	reveal, json, strict                       bool
}
type comparison struct {
	Version int    `json:"version"`
	Format  string `json:"format"`
	checkdiff.Report
	Source *checkdiff.SourceReview `json:"source,omitempty"`
}

func (o *compareOptions) parse(args []string) error {
	flags := flag.NewFlagSet("compare", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	for name, dest := range map[string]*string{"format": &o.format, "baseline": &o.baseline, "candidate": &o.candidate, "baseline-source": &o.before, "candidate-source": &o.after} {
		flags.Func(name, "one value", func(s string) error {
			if s == "" || *dest != "" {
				return errors.New("one value required")
			}
			*dest = s
			return nil
		})
	}
	flags.BoolVar(&o.json, "json", false, "structured output")
	flags.BoolVar(&o.reveal, "include-content", false, "show private test names")
	flags.BoolVar(&o.strict, "require-match", false, "exit 3 if review is required")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || o.format != "junit" && o.format != "go-json" || o.baseline == "" || o.candidate == "" || (o.before == "") != (o.after == "") {
		return errors.New("invalid comparison options")
	}
	return nil
}

func runCompare(ctx context.Context, args []string, out, errOut io.Writer) int {
	var o compareOptions
	if err := o.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, compareUsage)
			fmt.Fprintln(out, "Compare two local test reports and optionally a Go test file pair. No commands run. See docs/compare.md.")
			return 0
		}
		fmt.Fprintln(errOut, compareUsage)
		return 2
	}
	report, err := o.compare(ctx)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	if ctx.Err() != nil {
		return 1
	}
	if o.json {
		err = json.NewEncoder(out).Encode(report)
	} else {
		_, err = io.WriteString(out, report.text())
	}
	if err != nil {
		fmt.Fprintln(errOut, "cannot write comparison")
		return 1
	}
	if o.strict && report.Verdict != "no_findings" {
		return 3
	}
	return 0
}

func (o compareOptions) compare(ctx context.Context) (comparison, error) {
	read := func(path, label string) (checkdiff.Run, error) {
		if err := ctx.Err(); err != nil {
			return checkdiff.Run{}, err
		}
		data, err := evidenceFile(path, label, checkdiff.MaxBytes)
		if err != nil {
			return checkdiff.Run{}, err
		}
		parse := checkdiff.ParseGo
		if o.format == "junit" {
			parse = checkdiff.ParseJUnit
		}
		r, err := parse(data)
		if err != nil {
			return checkdiff.Run{}, fmt.Errorf("%s report: %w", label, err)
		}
		return r, nil
	}
	left, err := read(o.baseline, "baseline")
	if err != nil {
		return comparison{}, err
	}
	right, err := read(o.candidate, "candidate")
	if err != nil {
		return comparison{}, err
	}
	r := comparison{Version: 1, Format: o.format, Report: checkdiff.Compare(left, right, o.reveal)}
	if o.before != "" {
		a, err := evidenceFile(o.before, "baseline source", checkdiff.MaxSourceBytes)
		if err != nil {
			return comparison{}, err
		}
		b, err := evidenceFile(o.after, "candidate source", checkdiff.MaxSourceBytes)
		if err != nil {
			return comparison{}, err
		}
		s, err := checkdiff.CompareSource(a, b, o.reveal)
		if err != nil {
			return comparison{}, err
		}
		r.Source = &s
		if len(s.Findings) > 0 {
			r.Verdict = "review_required"
			r.Issues = append(r.Issues, "test_source_changed")
		}
	}
	return r, nil
}

func (r comparison) text() string {
	var b strings.Builder
	label := func(s string) string { return strings.ReplaceAll(s, "_", " ") }
	fmt.Fprintf(&b, "Verification comparison · %s\n", label(r.Verdict))
	row := func(name string, t checkdiff.Totals) {
		fmt.Fprintf(&b, "  %-10s %d passed · %d failed · %d skipped · %d unknown\n", name, t.Passed, t.Failed, t.Skipped, t.Unknown)
	}
	row("Baseline", r.Baseline)
	row("Candidate", r.Candidate)
	var kinds []string
	for k := range r.Changes {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	for _, k := range kinds {
		fmt.Fprintf(&b, "  %s · %d\n", label(k), r.Changes[k])
	}
	for _, issue := range r.Issues {
		if r.Changes[issue] == 0 {
			fmt.Fprintf(&b, "  Review · %s\n", label(issue))
		}
	}
	for _, x := range r.Examples {
		if x.Test != nil {
			fmt.Fprintf(&b, "  %s → %s · suite %q class %q test %q\n", x.Before, x.After, x.Test.Suite, x.Test.Class, x.Test.Name)
		}
	}
	if r.Omitted > 0 {
		fmt.Fprintf(&b, "  %d more changes outside the preview\n", r.Omitted)
	}
	if s := r.Source; s != nil {
		fmt.Fprintf(&b, "Go test source · %d → %d test functions\n", s.Baseline, s.Candidate)
		for _, x := range s.Findings {
			fmt.Fprintf(&b, "  %s", label(x.Kind))
			if x.Function != "" {
				fmt.Fprintf(&b, " · %q", x.Function)
			}
			if x.BeforeLine > 0 {
				fmt.Fprintf(&b, " · baseline line %d", x.BeforeLine)
			}
			if x.AfterLine > 0 {
				fmt.Fprintf(&b, " · candidate line %d", x.AfterLine)
			}
			b.WriteByte('\n')
		}
		if s.Omitted > 0 {
			fmt.Fprintf(&b, "  %d more source findings\n", s.Omitted)
		}
	}
	if r.Verdict == "review_required" {
		fmt.Fprintln(&b, "Check the selected tests, skips and test edits. Rerun the intended suite against the reviewed revision.")
	}
	fmt.Fprintln(&b, "Supplied files only. This comparison cannot establish authorship, intent or which source revision was tested.")
	return b.String()
}
