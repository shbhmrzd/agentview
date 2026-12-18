package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const rovoSnapshotLimit = 16 << 20

func runRovo(ctx context.Context, r *report, binary, dir string, deadline time.Duration) error {
	r.Stage = "preflight"
	cli, kind, err := selectRovoCLI(r.NativeCLI, exec.LookPath)
	if err != nil {
		return err
	}
	r.NativeCLI = kind
	return runRovoCLI(ctx, r, binary, dir, cli, deadline)
}

func selectRovoCLI(choice string, lookup func(string) (string, error)) (string, string, error) {
	if choice == "" || choice == "auto" {
		if path, err := lookup("rovo"); err == nil {
			return path, "rovo", nil
		}
		choice = "acli"
	}
	if choice != "rovo" && choice != "acli" {
		return "", "", errors.New("unsupported Rovo CLI selection")
	}
	path, err := lookup(choice)
	return path, choice, err
}

func runRovoCLI(ctx context.Context, r *report, binary, dir, cli string, deadline time.Duration) (runErr error) {
	if _, err := os.Stat(binary); err != nil {
		return err
	}
	versionCommands := [][]string{{"--version"}}
	if r.NativeCLI == "acli" {
		versionCommands = append(versionCommands, []string{"rovodev", "--version"})
	} else if r.NativeCLI != "rovo" {
		return errors.New("native Rovo CLI must be selected before running the check")
	}
	for index, args := range versionCommands {
		vctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		version, err := ownedCommand(vctx, cli, args...).Output()
		cancel()
		if err != nil {
			return fmt.Errorf("native version: %w", err)
		}
		if index == 0 {
			r.Version = strings.TrimSpace(string(version))
		} else {
			r.RuntimeVersion = strings.TrimSpace(string(version))
		}
	}
	id, err := uuid()
	if err != nil {
		return err
	}
	seed := "AGENTVIEW_SEED_" + strings.ReplaceAll(id, "-", "")
	live := "AGENTVIEW_LIVE_" + strings.ReplaceAll(id, "-", "")
	workspace := filepath.Join(dir, "workspace")
	store := filepath.Join(dir, "sessions")
	for _, path := range []string{workspace, store} {
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
	}
	// A new config and empty MCP file avoid inheriting project/global settings.
	// Only a literal printf command is allowed; this is not an OS sandbox.
	for name, data := range map[string]string{"rovo.yml": "{}\n", "mcp.json": `{"mcpServers":{}}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			return err
		}
	}
	r.Stage = "seed_native_session"
	if err := rovoTurn(ctx, cli, r.NativeCLI, r.ModelOverride, workspace, dir, "seed", "", seed, deadline); err != nil {
		return err
	}
	r.Stage = "locate_native_snapshot"
	r.Source, r.SessionID, err = findRovoSource(store)
	if err != nil {
		return err
	}
	r.Stage = "attach_existing_history"
	viewerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	viewer := ownedCommand(viewerCtx, binary, "follow", "--agent", "rovo", "--file", r.Source, "--include-content", "--format", "jsonl", "--max-record-bytes", fmt.Sprint(rovoSnapshotLimit), "--poll", "100ms")
	viewer.Cancel = func() error { return viewer.Process.Signal(syscall.SIGTERM) }
	stderr, err := privateFile(filepath.Join(dir, "viewer.stderr.txt"))
	if err != nil {
		return err
	}
	defer stderr.Close()
	viewer.Stderr = stderr
	pipe, err := viewer.StdoutPipe()
	if err != nil {
		return err
	}
	log, err := privateFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return err
	}
	defer log.Close()
	if err := viewer.Start(); err != nil {
		return err
	}
	events := make(chan observed, 512)
	scanned := make(chan error, 1)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(pipe)
		scanner.Buffer(make([]byte, 4096), 20<<20)
		writer := &limitedWriter{w: log, remaining: 8 << 20}
		for scanner.Scan() {
			line := append([]byte(nil), scanner.Bytes()...)
			if _, err := writer.Write(append(line, '\n')); err != nil {
				scanned <- err
				return
			}
			var event observed
			if err := json.Unmarshal(line, &event); err != nil {
				scanned <- err
				return
			}
			select {
			case events <- event:
			case <-viewerCtx.Done():
				scanned <- viewerCtx.Err()
				return
			}
		}
		scanned <- scanner.Err()
	}()
	defer func() {
		cancel()
		scanErr := <-scanned
		waitErr := viewerExitError(viewer, viewer.Wait())
		if runErr == nil {
			if scanErr != nil && !errors.Is(scanErr, context.Canceled) {
				runErr = fmt.Errorf("capture viewer output: %w", scanErr)
			} else if waitErr != nil {
				runErr = fmt.Errorf("viewer exit: %w", waitErr)
			}
			if runErr != nil {
				r.Stage = "viewer_shutdown"
			}
		}
	}()
	if err := awaitRovo(ctx, events, r, seed, 15*time.Second); err != nil {
		return err
	}
	r.SeedObserved = true
	r.Stage = "resume_while_attached"
	if err := rovoTurn(ctx, cli, r.NativeCLI, r.ModelOverride, workspace, dir, "resume", r.SessionID, live, deadline); err != nil {
		return err
	}
	if err := awaitRovo(ctx, events, r, live, 15*time.Second); err != nil {
		return err
	}
	if err := viewer.Process.Signal(syscall.Signal(0)); err != nil {
		return fmt.Errorf("viewer exited before assertion: %w", err)
	}
	r.LiveObserved, r.ToolEvidence = true, true
	r.Stage = "metadata_and_source_integrity"
	before, modeBefore, err := fingerprint(r.Source)
	if err != nil {
		return err
	}
	inspectCtx, inspectCancel := context.WithTimeout(ctx, 15*time.Second)
	defer inspectCancel()
	metadata, err := ownedCommand(inspectCtx, binary, "inspect", "--agent", "rovo", "--file", r.Source, "--format", "jsonl", "--max-record-bytes", fmt.Sprint(rovoSnapshotLimit)).Output()
	if err != nil {
		return fmt.Errorf("metadata inspection: %w", err)
	}
	if err := checkMetadata(metadata, "rovo", r.SessionID, seed, live); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.jsonl"), metadata, 0600); err != nil {
		return err
	}
	after, modeAfter, err := fingerprint(r.Source)
	if err != nil {
		return err
	}
	if before != after || modeBefore != modeAfter {
		return errors.New("native source changed during read-only inspection")
	}
	r.MetadataOnly, r.SourceUnchanged, r.Stage = true, true, "complete"
	return nil
}

func rovoArgs(cliKind, model, dir, phase, session, marker string) ([]string, error) {
	args := []string{"legacy"}
	if cliKind == "acli" {
		args = []string{"rovodev", "run"}
	} else if cliKind != "rovo" {
		return nil, errors.New("unsupported Rovo CLI selection")
	}
	command := rovoCommand(marker)
	tools := map[string]string{}
	for _, name := range []string{"create_file", "delete_file", "move_file", "find_and_replace_code", "open_files", "expand_code_chunks", "expand_folder", "grep", "createTechnicalPlan", "getJiraIssue", "createJiraIssue", "updateJiraIssue", "getConfluencePage", "createConfluencePage"} {
		tools[name] = "deny"
	}
	overrides, err := json.Marshal(map[string]any{
		"sessions":             map[string]any{"persistenceDir": filepath.Join(dir, "sessions"), "enableWorkspaceStateSync": false},
		"atlassianConnections": map[string]any{"enabled": false},
		"logging":              map[string]any{"path": filepath.Join(dir, "rovo.log"), "enablePromptCollection": false},
		"mcp":                  map[string]any{"mcpConfigPath": filepath.Join(dir, "mcp.json")},
		"toolPermissions":      map[string]any{"default": "deny", "tools": tools, "bash": map[string]any{"default": "deny", "commands": []any{map[string]string{"command": "^" + regexp.QuoteMeta(command) + "$", "permission": "allow"}}}},
	})
	if err != nil {
		return nil, err
	}
	args = append(args, "--config-file", filepath.Join(dir, "rovo.yml"), "--config-override", string(overrides), "--output-file", filepath.Join(dir, phase+".answer.txt"))
	if model != "" {
		args = append(args, "--model", model)
	}
	if session != "" {
		if !validID(session) {
			return nil, errors.New("refusing to restore without an exact session UUID")
		}
		args = append(args, "--restore", session)
	}
	prompt := "This is a disposable AgentView compatibility test. Use the bash tool once to run exactly this command:\n" + command + "\nAfter reading its result, start your final response with " + marker + " on its own first line. Do not run any other command, read files, change files, delegate, or call external tools."
	return append(args, prompt), nil
}

func rovoCommand(marker string) string { return "printf " + marker + "_TOOL" }

func hasRovoMarker(answer, marker string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(answer), "\n")
	return strings.TrimSpace(first) == marker
}

func rovoTurn(ctx context.Context, cli, cliKind, model, workspace, dir, phase, session, marker string, timeout time.Duration) error {
	args, err := rovoArgs(cliKind, model, dir, phase, session, marker)
	if err != nil {
		return err
	}
	turnCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := ownedCommand(turnCtx, cli, args...)
	cmd.Dir = workspace
	out, err := privateFile(filepath.Join(dir, phase+".stdout.txt"))
	if err != nil {
		return err
	}
	defer out.Close()
	stderr, err := privateFile(filepath.Join(dir, phase+".stderr.txt"))
	if err != nil {
		return err
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr = &limitedWriter{w: out, remaining: 8 << 20}, &limitedWriter{w: stderr, remaining: 8 << 20}
	if err := cmd.Run(); err != nil {
		if turnCtx.Err() != nil {
			return fmt.Errorf("native %s: %w", phase, turnCtx.Err())
		}
		return fmt.Errorf("native %s: %w", phase, err)
	}
	answerFile, err := os.Open(filepath.Join(dir, phase+".answer.txt"))
	if err != nil {
		return fmt.Errorf("native %s did not save a final answer", phase)
	}
	defer answerFile.Close()
	answer, err := io.ReadAll(io.LimitReader(answerFile, 65537))
	if err != nil || len(answer) > 65536 || !hasRovoMarker(string(answer), marker) {
		return fmt.Errorf("native %s did not save the expected final answer", phase)
	}
	return nil
}

func findRovoSource(root string) (string, string, error) {
	var found, session string
	entries := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		entries++
		if entries > 256 {
			return errors.New("disposable session store exceeded lookup limit")
		}
		if entry.Name() != "session_context.json" {
			return nil
		}
		if !entry.Type().IsRegular() || found != "" {
			return errors.New("expected one regular native snapshot in the disposable store")
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, rovoSnapshotLimit+1))
		if err != nil {
			return err
		}
		var snapshot struct {
			ID       string          `json:"id"`
			Messages json.RawMessage `json:"message_history"`
		}
		if len(data) > rovoSnapshotLimit || json.Unmarshal(data, &snapshot) != nil || !validID(snapshot.ID) || len(snapshot.Messages) == 0 {
			return errors.New("unsupported native snapshot identity or shape")
		}
		found, session = path, snapshot.ID
		return nil
	})
	if err != nil {
		return "", "", err
	}
	if found == "" {
		return "", "", errors.New("no native snapshot in the disposable session store")
	}
	return found, session, nil
}

// Evidence is accumulated only within one accepted replacement projection.
// A tool's printed marker alone, an echoed prompt, or a stale revision cannot pass.
func awaitRovo(ctx context.Context, events <-chan observed, r *report, marker string, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var revision string
	var generation int64
	requests := map[string]string{}
	assistant, result := false, false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("expected Rovo assistant and paired tool evidence were not observed before deadline")
		case e, ok := <-events:
			if !ok {
				return errors.New("viewer output closed before Rovo evidence was complete")
			}
			r.Events[e.Kind]++
			if e.Agent != "rovo" || e.SessionID != r.SessionID || e.Source.Path != r.Source || e.ExecutionState != "unknown" || e.CaptureMode != "snapshot_observation" || e.Source.Kind != "snapshot" {
				return errors.New("Rovo evidence has incorrect identity or provenance")
			}
			if e.Kind == "snapshot.unstable" || e.Kind == "snapshot.invalid" || e.Kind == "snapshot.recovered" {
				continue
			}
			// The seed assertion can finish before ignored trailing parts have
			// drained. They cannot satisfy the resumed-turn gate.
			if r.SeedObserved && revision == "" && e.Kind != "snapshot.updated" && e.Source.Revision == r.SeedRevision && e.Source.Generation == r.Generation {
				continue
			}
			if e.Kind == "snapshot.updated" {
				if len(e.Source.Revision) != 64 || e.Source.Generation < 1 {
					return errors.New("snapshot boundary lacks a valid revision")
				}
				revision, generation = e.Source.Revision, e.Source.Generation
				requests, assistant, result = map[string]string{}, false, false
				continue
			}
			if strings.HasPrefix(e.Kind, "source.") || e.Kind == "snapshot.unsupported" || e.Kind == "snapshot.oversized" || strings.HasPrefix(e.Kind, "record.") && e.Kind != "record.ignored" {
				return fmt.Errorf("incomplete Rovo observation: %s", e.Kind)
			}
			if revision == "" || e.Source.Revision != revision || e.Source.Generation != generation || e.Source.ItemIndex == nil || *e.Source.ItemIndex < 0 {
				return errors.New("Rovo part is outside the accepted snapshot revision")
			}
			if e.Kind == "tool.requested" && e.ToolName == "bash" && e.ToolCallID != "" && e.ID != "" && e.Captured {
				var args struct {
					Command string `json:"command"`
				}
				if json.Unmarshal([]byte(e.Content), &args) == nil && args.Command == rovoCommand(marker) {
					requests[e.ToolCallID] = e.ID
				}
			}
			if e.Kind == "tool.result" && e.ToolName == "bash" && e.Captured && strings.Contains(e.Content, marker+"_TOOL") && e.IsError != nil && !*e.IsError && e.Correlation != nil && e.Correlation.Status == "paired" && e.Correlation.Request != nil && requests[e.ToolCallID] != "" && e.Correlation.Request.ID == requests[e.ToolCallID] {
				result = true
			}
			if e.Kind == "message.assistant" && e.Captured && hasRovoMarker(e.Content, marker) {
				assistant = true
			}
			if assistant && result {
				if r.SeedObserved {
					if revision == r.SeedRevision || generation <= r.Generation {
						return errors.New("resumed Rovo observation did not advance the snapshot revision")
					}
					r.LiveRevision = revision
				} else {
					r.SeedRevision, r.Generation = revision, generation
				}
				return nil
			}
		}
	}
}
