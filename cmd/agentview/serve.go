package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/shbhmrzd/agentview/internal/dashboard"
	"github.com/shbhmrzd/agentview/internal/observe"
)

func runServe(ctx context.Context, args []string, out, errOut io.Writer) int {
	// The desktop helper has no public flags or content capture option.
	if len(args) == 1 && args[0] == "--companion" {
		return runCompanion(ctx, os.Stdin, out, errOut)
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(errOut)
	demo := flags.Bool("demo", false, "explore a synthetic test failure and worker reply without reading personal sessions (only --listen may also be set)")
	tracesOnly := flags.Bool("traces-only", false, "open the local OTLP viewer without reading session directories (only --listen may also be set)")
	agent := flags.String("agent", "all", "agents: all (claude/codex/rovo), claude, codex, copilot, or rovo")
	dir := flags.String("dir", "", "custom session root (requires a single --agent)")
	includeCopilot := flags.Bool("include-copilot", false, "opt into Copilot CLI session-state alongside --agent all")
	includeRovo := flags.Bool("include-rovo", true, "include both Rovo session directories with --agent all (use --include-rovo=false to skip)")
	listen := flags.String("listen", "127.0.0.1:7433", "loopback IP and port for the dashboard")
	content := flags.Bool("include-content", false, "show message text and expandable tool payloads; reasoning is omitted")
	poll := flags.Duration("poll", time.Second, "directory polling interval, minimum 100ms")
	maxRecord := flags.Int("max-record-bytes", observe.DefaultMaxRecordBytes, "maximum complete JSONL record or snapshot size")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "unexpected positional arguments")
		return 2
	}
	options := dashboard.Options{TracesOnly: *tracesOnly}
	if *tracesOnly || *demo {
		mode := "traces-only"
		if *demo {
			mode = "demo"
		}
		var conflict string
		explicitListen := false
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "listen" {
				explicitListen = true
			} else if f.Name != mode {
				conflict = f.Name
			}
		})
		if conflict != "" {
			fmt.Fprintf(errOut, "--%s cannot be combined with --%s\n", mode, conflict)
			return 2
		}
		if *demo && !explicitListen {
			*listen = "127.0.0.1:0"
		}
	} else {
		if *agent != "all" && *agent != "claude" && *agent != "codex" && *agent != "rovo" && *agent != "copilot" {
			fmt.Fprintln(errOut, "serve supports all, claude, codex, copilot, or rovo")
			return 2
		}
		if *dir != "" && *agent == "all" {
			fmt.Fprintln(errOut, "--dir requires --agent claude, codex, copilot, or rovo")
			return 2
		}
		if *includeCopilot && *agent != "all" {
			fmt.Fprintln(errOut, "--include-copilot requires --agent all. Use --agent copilot for Copilot alone.")
			return 2
		}
		rovoFlag := false
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "include-rovo" {
				rovoFlag = true
			}
		})
		if rovoFlag && *includeRovo && *agent != "all" {
			fmt.Fprintln(errOut, "--include-rovo requires --agent all; use --agent rovo for Rovo alone")
			return 2
		}
		if *poll < 100*time.Millisecond || *maxRecord < 1 || *maxRecord > observe.MaxRecordBytes {
			fmt.Fprintln(errOut, "invalid poll interval or maximum record size")
			return 2
		}
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		options.Roots = serveRoots(home, *agent, *dir, *includeRovo, *includeCopilot)
		options.IncludeContent = *content
		options.Poll = *poll
		options.MaxRecordBytes = *maxRecord
	}
	var err error
	if *demo {
		err = dashboard.ServeDemo(ctx, *listen, out)
	} else {
		err = dashboard.Serve(ctx, *listen, options, out)
	}
	if err != nil {
		fmt.Fprintf(errOut, "dashboard: %q\n", err.Error())
		return 1
	}
	return 0
}

// The dashboard and companion enable Rovo by default. Verification uses only JSONL providers.
func serveRoots(home, agent, dir string, includeRovo, includeCopilot bool) []dashboard.Root {
	var roots []dashboard.Root
	for _, provider := range []string{"codex", "claude", "rovo", "copilot"} {
		if agent != "all" && agent != provider || agent == "all" && (provider == "rovo" && !includeRovo || provider == "copilot" && !includeCopilot) {
			continue
		}
		if provider == "rovo" && dir == "" {
			for _, folder := range []string{".rovo", ".rovodev"} {
				roots = append(roots, dashboard.Root{Agent: provider, Path: filepath.Join(home, folder, "sessions"), WaitForCreation: true})
			}
			continue
		}
		path := dir
		if path == "" {
			base, child := os.Getenv("CODEX_HOME"), "sessions"
			if provider == "claude" {
				base, child = os.Getenv("CLAUDE_CONFIG_DIR"), "projects"
			}
			if provider == "copilot" {
				base, child = os.Getenv("COPILOT_HOME"), "session-state"
			}
			if base == "" {
				base = filepath.Join(home, "."+provider)
			}
			path = filepath.Join(base, child)
		}
		roots = append(roots, dashboard.Root{Agent: provider, Path: path})
	}
	return roots
}

// runCompanion is private to the macOS bundle. The parent returns inbox decisions. Closing the pipe, even on a crash, ends only our observer.
func runCompanion(ctx context.Context, parent *os.File, out, errOut io.Writer) int {
	info, err := parent.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		fmt.Fprintln(errOut, "desktop observer requires a parent pipe")
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(errOut, "desktop observer needs a home directory")
		return 1
	}
	roots := serveRoots(home, "all", "", true, false)
	if err := dashboard.ServeCompanion(ctx, roots, parent, out); err != nil {
		fmt.Fprintln(errOut, "desktop observer stopped")
		return 1
	}
	return 0
}
