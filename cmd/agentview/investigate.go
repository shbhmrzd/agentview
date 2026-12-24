package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/shbhmrzd/agentview/internal/audit"
	"github.com/shbhmrzd/agentview/internal/collection"
	"github.com/shbhmrzd/agentview/internal/investigation"
)

const investigateUsage = "agentview investigate --plan <plan.json> --query <statement> [--receipt <run.json>] [--result <result.csv>]\n       or replace local evidence with --collect <https-base> --run-id <id> [--ca-file <pem>] [--use-token]\n       custody: --trust <public.pem> --checkpoint <sha256> [--chain <history.jsonl> for local files]\n       optional: [--agent codex|claude --file <session.jsonl> --session <id> --tool <name> --request <position>] [--include-content] [--json] [--require-match]\n       agentview investigate --fingerprints --query <statement> [--result <result.csv>]"

type investigationOptions struct {
	collectionOptions
	trust, checkpoint, chain             string
	selection                            audit.QuerySelection
	plan, query, receipt, result         string
	reveal, asJSON, strict, fingerprints bool
}

func (o *investigationOptions) parse(args []string) error {
	flags := flag.NewFlagSet("investigate", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	s := &o.selection
	var position string
	for name, ptr := range map[string]*string{"trust": &o.trust, "checkpoint": &o.checkpoint, "chain": &o.chain,
		"collect": &o.base, "run-id": &o.runID, "ca-file": &o.caFile,
		"agent": &s.Agent, "file": &s.File, "session": &s.Session, "tool": &s.Tool, "request": &position, "plan": &o.plan, "query": &o.query, "receipt": &o.receipt, "result": &o.result} {
		flags.Func(name, "one value", func(value string) error {
			if *ptr != "" || value == "" {
				return errors.New("expected one file")
			}
			*ptr = value
			return nil
		})
	}
	flags.BoolVar(&o.useToken, "use-token", false, "use a destination-bound bearer token")
	flags.BoolVar(&o.reveal, "include-content", false, "show private metadata and metric values")
	flags.BoolVar(&o.asJSON, "json", false, "structured output")
	flags.BoolVar(&o.strict, "require-match", false, "exit 3 unless consistent")
	flags.BoolVar(&o.fingerprints, "fingerprints", false, "print file digests only")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := o.validateCollection(); err != nil {
		return err
	}
	if err := o.validateCustody(); err != nil {
		return err
	}
	if position != "" || *s != (audit.QuerySelection{}) {
		n, err := strconv.Atoi(position)
		if err != nil || n < 1 || s.Agent != "codex" && s.Agent != "claude" || s.File == "" || strings.TrimSpace(s.Session) == "" || strings.TrimSpace(s.Tool) == "" || (o.receipt == "" && o.base == "") || o.fingerprints {
			return errors.New("incomplete transcript selection")
		}
		s.Request = n
	}
	if flags.NArg() != 0 || o.query == "" || (!o.fingerprints && o.plan == "") || o.fingerprints && (o.plan != "" || o.receipt != "" || o.reveal || o.strict || o.asJSON) {
		return errors.New("invalid options")
	}
	return nil
}

// Reject special files before reading. Check that the same regular file stayed
// at the selected path while the bounded snapshot was being read.
func evidenceFile(path, kind string, limit int64) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	bad := fmt.Errorf("cannot read %s as a stable regular file of at most %d bytes", kind, limit)
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > limit {
		return nil, bad
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, bad
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != before.Size() {
		return nil, bad
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, bad
	}
	return data, nil
}

func runInvestigate(ctx context.Context, args []string, out, errOut io.Writer) int {
	var o investigationOptions
	if err := o.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, investigateUsage)
			fmt.Fprintln(out, "Review a numeric claim. Only --collect contacts an HTTPS evidence archive. No query execution. Details can include private identifiers and values. See docs/investigations.md.")
			return 0
		}
		fmt.Fprintln(errOut, investigateUsage)
		return 2
	}
	code, err := o.review(ctx, out)
	if err != nil {
		fmt.Fprintln(errOut, "investigate:", err)
		return 1
	}
	return code
}

func (o investigationOptions) review(ctx context.Context, out io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return 1, err
	}
	q, err := evidenceFile(o.query, "query", 1<<20)
	if err != nil {
		return 1, err
	}
	if len(q) == 0 {
		return 1, errors.New("query file is empty")
	}
	data, err := evidenceFile(o.result, "result", 8<<20)
	if err != nil {
		return 1, err
	}
	if o.fingerprints {
		text := "query_sha256 " + investigation.Digest(q) + "\n"
		if data != nil {
			text += "result_sha256 " + investigation.Digest(data) + "\n"
		}
		_, err = io.WriteString(out, text)
		return 0, err
	}
	input, err := evidenceFile(o.plan, "plan", 256<<10)
	if err != nil {
		return 1, err
	}
	p, err := investigation.ParsePlan(input)
	if err != nil {
		return 1, err
	}
	a, err := o.assess(ctx, p, q, data)
	if err != nil {
		return 1, err
	}
	if err := ctx.Err(); err != nil {
		return 1, err
	}
	r, run, meta := a.report, a.run, a.meta
	var link *audit.QueryRequest
	if o.selection.Request > 0 {
		v, e := audit.CompareQuery(ctx, o.selection, q, *run)
		if e != nil {
			return 1, e
		}
		link = &v
	}
	if o.asJSON {
		err = json.NewEncoder(out).Encode(struct {
			investigation.Report
			Custody    *custodySummary      `json:"custody,omitempty"`
			Collection *collection.Metadata `json:"collection,omitempty"`
			Transcript *audit.QueryRequest  `json:"transcript,omitempty"`
		}{r, a.custody, meta, link})
	} else {
		summary := investigationSummary(r, a.custody)
		if meta != nil {
			summary += fmt.Sprintf("Collected over HTTPS at %s · result fetched %t\n", meta.CollectedAt, meta.ResultFetched)
		}
		if link != nil {
			summary += fmt.Sprintf("Transcript request %d · %s · tool outcome %s · decision %s\n", link.Request, strings.ReplaceAll(link.Status, "_", " "), link.Outcome, link.Decision)
		}
		_, err = io.WriteString(out, summary)
	}
	if err != nil {
		return 1, errors.New("cannot write report")
	}
	if o.strict && (r.Verdict != "consistent" || link != nil && link.Status != "matched") {
		return 3, nil
	}
	return 0, nil
}

func investigationSummary(r investigation.Report, verified *custodySummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Numeric claim · %s\n", strings.ReplaceAll(r.Verdict, "_", " "))
	fmt.Fprintf(&b, "Run %s · %d expected datasets · result %s · %d rows\n", r.RunStatus, r.ExpectedDatasets, strings.ReplaceAll(r.ResultStatus, "_", " "), r.Rows)
	for _, issue := range r.Issues {
		fmt.Fprintln(&b, "  -", strings.ReplaceAll(issue, "_", " "))
	}
	if d := r.Details; d != nil {
		p := d.Plan
		fmt.Fprintf(&b, "Claim %q = %s %q · expected window [%s, %s)\n", p.Metric, p.Claim, p.Unit, p.Window.Start, p.Window.End)
		for _, ds := range p.Datasets {
			fmt.Fprintf(&b, "  Expected %q @ %q\n", ds.Name, ds.Snapshot)
		}
		if run := d.Receipt; run != nil {
			fmt.Fprintf(&b, "Source %q · run %q · principal %q · started %s\n", run.Source, run.RunID, run.Principal, run.StartedAt)
			if run.Window.Start != "" {
				fmt.Fprintf(&b, "  Reported window [%s, %s)\n", run.Window.Start, run.Window.End)
			}
			for _, ds := range run.Datasets {
				fmt.Fprintf(&b, "  Reported %q @ %q\n", ds.Name, ds.Snapshot)
			}
		}
		if d.Observed != "" {
			fmt.Fprintf(&b, "Selected CSV value %s\n", d.Observed)
		}
	} else {
		fmt.Fprintln(&b, "Use --include-content privately to compare identities, windows and values.")
	}
	if verified != nil {
		verified.write(&b)
	} else if r.Provenance == "collected_https" {
		fmt.Fprintln(&b, "The selected server supplied this evidence. Check who controls the archive and its publisher.")
	} else {
		fmt.Fprintln(&b, "Supplied artifacts are unauthenticated.")
	}
	fmt.Fprintln(&b, "This comparison cannot prove who ran the query or whether it answers the right question.")
	return b.String()
}
