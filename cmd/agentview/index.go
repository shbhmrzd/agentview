package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/index"
	"github.com/shbhmrzd/agentview/internal/observe"
)

func runIndex(ctx context.Context, mode string, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet(mode, flag.ContinueOnError)
	flags.SetOutput(errOut)
	var dir string
	flags.Func("store", "dedicated private index `directory` (instead of --default-store)", func(value string) error {
		// Never let an empty path silently redirect --clear to the default store.
		if value == "" || value == "--default-store" || value == "-default-store" {
			return errors.New("expected a directory after --store")
		}
		dir = value
		return nil
	})
	useDefault := flags.Bool("default-store", false, "use ~/.agentview-index instead of --store")
	agent := flags.String("agent", "", "claude, codex or copilot")
	var file, root string
	var clearStore bool
	var search searchOptions
	if mode == "index" {
		flags.StringVar(&file, "file", "", "one JSONL transcript")
		flags.StringVar(&root, "dir", "", "scan a Claude or Codex session directory once")
		flags.BoolVar(&clearStore, "clear", false, "remove all indexed metadata from this store")
	} else {
		search.bind(flags)
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || (dir != "") == *useDefault {
		fmt.Fprintln(errOut, "provide exactly one of --store DIR or --default-store and no positional arguments")
		return 2
	}
	if *agent != "" || (mode == "index" && !clearStore) {
		if !index.SupportsProvider(*agent) || (*agent == "copilot" && root != "") {
			fmt.Fprintln(errOut, "index supports Claude and Codex JSONL, plus explicit Copilot files")
			return 2
		}
	}
	if mode == "index" {
		if clearStore && (file != "" || root != "" || *agent != "") || !clearStore && (file == "") == (root == "") {
			fmt.Fprintln(errOut, "use --agent with one of --file or --dir, or use --clear alone with the selected store")
			return 2
		}
	} else if err := search.validate(*agent); err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	if *useDefault {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			fmt.Fprintln(errOut, "cannot locate the default index; provide --store DIR")
			return 1
		}
		if info, err := os.Stat(home); err != nil || !info.IsDir() {
			fmt.Fprintln(errOut, "cannot locate the default index; provide --store DIR")
			return 1
		}
		dir = filepath.Join(home, ".agentview-index")
	}
	path, err := filepath.Abs(dir)
	if err == nil && (mode == "search" || clearStore) {
		_, err = os.Lstat(filepath.Join(path, "index.sqlite"))
	}
	if err != nil {
		if *useDefault && errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(errOut, "no default index yet; run agentview index --default-store --agent <adapter> --file <source> first")
			return 1
		}
		fmt.Fprintf(errOut, "cannot locate index %q\n", err.Error())
		return 1
	}
	store, err := index.Open(ctx, path)
	if err != nil {
		fmt.Fprintf(errOut, "cannot open index %q\n", err.Error())
		return 1
	}
	defer store.Close()
	enc := json.NewEncoder(out)
	switch {
	case clearStore:
		err = store.Clear(ctx)
		if err == nil {
			err = enc.Encode(map[string]bool{"cleared": true})
		}
	case mode == "search":
		err = search.run(ctx, store, enc)
	default:
		err = ingestSources(ctx, store, enc, *agent, root, file)
	}
	if err != nil {
		fmt.Fprintf(errOut, "%s failed %q\n", mode, err.Error())
		return 1
	}
	return 0
}

func ingestSources(ctx context.Context, store *index.Store, enc *json.Encoder, agent, root, file string) error {
	failed := 0
	visit := func(path string) error {
		result := struct {
			index.Source
			index.Report
			Error string `json:"error,omitempty"`
		}{Source: index.Source{Provider: agent, Scope: "local", Path: path}}
		var err error
		result.Report, err = store.IndexFile(ctx, result.Source)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			result.Error = err.Error()
			failed++
		}
		return enc.Encode(result)
	}
	if root != "" {
		if err := observe.VisitJSONL(ctx, agent, root, visit); err != nil {
			return err
		}
	} else {
		path, err := filepath.Abs(file)
		if err != nil {
			return err
		}
		// Use the same parent path as directory discovery. Keep the final
		// component intact so the observer still rejects symlink files.
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return err
		}
		if err := visit(filepath.Join(parent, filepath.Base(path))); err != nil {
			return err
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d sources incomplete, inspect per-source errors", failed)
	}
	return nil
}

type searchOptions struct {
	q                     index.Query
	since, until, project string
	radius                int
	verify                bool
	includeContent        bool
	command               *string
}

func (s *searchOptions) bind(f *flag.FlagSet) {
	f.StringVar(&s.q.SessionKey, "session", "", "exact session key")
	f.StringVar(&s.project, "project", "", "project directory")
	f.StringVar(&s.q.Kind, "kind", "", "event kind, for example tool.result")
	f.StringVar(&s.q.Tool, "tool", "", "tool category, for example bash or exec_command")
	f.StringVar(&s.since, "since", "", "inclusive RFC3339 source timestamp")
	f.StringVar(&s.until, "until", "", "exclusive RFC3339 source timestamp")
	f.BoolVar(&s.q.FailuresOnly, "failures", false, "only recorded failures")
	f.BoolVar(&s.includeContent, "include-content", false, "allow --command to compare original requests locally")
	f.Func("command", "exact shell `command` to match with --failures --include-content", func(value string) error {
		s.command = &value
		return nil
	})
	f.BoolVar(&s.q.IncludeArchived, "archived", false, "include earlier generations")
	f.IntVar(&s.q.Limit, "limit", 20, "maximum matches before command filtering (1-500)")
	f.IntVar(&s.radius, "context", 0, "neighboring events per side plus a paired request or result (1-20, 0 disables context)")
	f.BoolVar(&s.verify, "verify", false, "reread each matched current transcript to verify the indexed prefix")
}

func (s *searchOptions) validate(provider string) error {
	s.q.Provider = provider
	s.q.Tool = strings.ToLower(s.q.Tool)
	if s.command != nil || s.includeContent {
		if s.command == nil || strings.TrimSpace(*s.command) == "" || !s.includeContent || !s.q.FailuresOnly || s.q.IncludeArchived {
			return errors.New("use --command with nonempty text, --failures and --include-content, without --archived")
		}
		if provider == "copilot" || (s.q.Kind != "" && s.q.Kind != "tool.result") {
			return errors.New("--command supports Claude and Codex tool results only")
		}
		s.q.Kind = "tool.result"
	}
	if s.q.Limit < 1 || s.q.Limit > 500 || s.radius < 0 || s.radius > 20 {
		return errors.New("limit must be 1-500 and context must be 0-20")
	}
	if s.project != "" {
		path, err := filepath.Abs(s.project)
		if err != nil {
			return err
		}
		s.q.ProjectKey = index.ProjectKey(path)
	}
	var err error
	if s.since != "" {
		s.q.Since, err = time.Parse(time.RFC3339Nano, s.since)
		if err != nil {
			return err
		}
	}
	if s.until != "" {
		s.q.Until, err = time.Parse(time.RFC3339Nano, s.until)
		if err != nil {
			return err
		}
	}
	if !s.q.Until.IsZero() && !s.q.Since.Before(s.q.Until) {
		return errors.New("until must be later than since")
	}
	return nil
}

type searchMatch struct {
	index.Hit
	Verification string      `json:"verification"`
	Context      []index.Hit `json:"context,omitempty"`
}

type searchResult struct {
	Coverage        index.Coverage         `json:"coverage"`
	CommandCoverage *index.CommandCoverage `json:"command_coverage,omitempty"`
	AtLimit         bool                   `json:"at_limit"`
	Matches         []searchMatch          `json:"matches"`
}

func (s *searchOptions) run(ctx context.Context, store *index.Store, enc *json.Encoder) error {
	coverage, err := store.Coverage(ctx, s.q.Provider)
	if err != nil {
		return err
	}
	result := searchResult{Coverage: coverage, Matches: []searchMatch{}}
	var hits []index.Hit
	if s.command != nil {
		var counts index.CommandCoverage
		hits, counts, err = store.SearchCommand(ctx, s.q, *s.command)
		result.CommandCoverage = &counts
		result.AtLimit = counts.Candidates == s.q.Limit
	} else {
		hits, err = store.Search(ctx, s.q)
		result.AtLimit = len(hits) == s.q.Limit
	}
	if err != nil {
		return err
	}
	verified := make(map[index.Source]string)
	for _, h := range hits {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := searchMatch{Hit: h, Verification: "unchecked"}
		if s.command != nil {
			m.Verification = "prefix_matches"
		} else if h.Archived {
			m.Verification = "archived"
		} else if s.verify {
			if _, ok := verified[h.Source]; !ok {
				err := store.VerifyHit(ctx, h)
				switch {
				case err == nil:
					verified[h.Source] = "prefix_matches"
				case errors.Is(err, observe.ErrPrefixChanged), errors.Is(err, index.ErrConflict):
					verified[h.Source] = "changed"
				case ctx.Err() != nil:
					return ctx.Err()
				default:
					verified[h.Source] = "unavailable"
				}
			}
			m.Verification = verified[h.Source]
		}
		if s.radius > 0 {
			m.Context, err = store.Context(ctx, h, s.radius)
			if err != nil {
				return err
			}
		}
		result.Matches = append(result.Matches, m)
	}
	return enc.Encode(result)
}
