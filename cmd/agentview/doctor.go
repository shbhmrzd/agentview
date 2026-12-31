package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/skills"
)

const doctorUsage = "agentview doctor [--sample N] [--json] [--help]"

const doctorHelp = `Usage: ` + doctorUsage + `

Inspect local AgentView readiness, discovered session stores, metadata parse
coverage, Codex lineage visibility, Git version, and installed agent skills.

Options:
  --sample N   Number of newest JSONL files to sample per provider (default: 5)
  --json       Print versioned JSON report
  --help       Show this help

Doctor is strictly read-only and metadata-only: it never reads prompts, tool
payloads, or secrets, and never modifies local files.
`

type doctorGitInfo struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	MeetsMin  bool   `json:"meets_recommended_min"`
}

type doctorSkillInfo struct {
	Agent string `json:"agent"`
	State string `json:"state"`
}

type doctorProviderInfo struct {
	Agent               string         `json:"agent"`
	RootsFound          int            `json:"roots_found"`
	FilesFound          int            `json:"files_found"`
	NewestModified      string         `json:"newest_modified_utc,omitempty"`
	SampledFiles        int            `json:"sampled_files"`
	EventsNormalized    int            `json:"events_normalized"`
	UnsupportedRecords  int            `json:"unsupported_records"`
	InvalidRecords      int            `json:"invalid_records"`
	OversizedRecords    int            `json:"oversized_records"`
	TopUnsupportedTypes []string       `json:"top_unsupported_types,omitempty"`
	CLIVersions         []string       `json:"cli_versions,omitempty"`
	LineageWarning      string         `json:"lineage_warning,omitempty"`
	Notes               []string       `json:"notes,omitempty"`
	unsupportedCounts   map[string]int `json:"-"`
}

type doctorReport struct {
	SchemaVersion   int                  `json:"schema_version"`
	Kind            string               `json:"kind"`
	AgentViewVer    string               `json:"agentview_version"`
	ObservedAt      time.Time            `json:"observed_at"`
	Status          string               `json:"status"` // ok, warnings
	Git             doctorGitInfo        `json:"git"`
	Skills          []doctorSkillInfo    `json:"skills"`
	Providers       []doctorProviderInfo `json:"providers"`
	Warnings        []string             `json:"warnings"`
	Recommendations []string             `json:"recommendations"`
}

func runDoctor(ctx context.Context, args []string, out, errOut io.Writer) int {
	f := flag.NewFlagSet("doctor", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	sample := f.Int("sample", 5, "files to sample per provider")
	asJSON := f.Bool("json", false, "JSON output")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(out, doctorHelp)
			return 0
		}
		fmt.Fprintln(errOut, doctorUsage)
		return 2
	}
	if f.NArg() != 0 || *sample < 0 || *sample > 50 {
		fmt.Fprintln(errOut, "doctor: --sample must be between 0 and 50")
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(errOut, "doctor: cannot locate home directory")
		return 1
	}
	report := buildDoctorReport(ctx, home, *sample)
	var buf bytes.Buffer
	if *asJSON {
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintln(errOut, "doctor: cannot encode JSON report")
			return 1
		}
	} else {
		renderDoctorText(&buf, report)
	}
	if _, err := out.Write(buf.Bytes()); err != nil {
		fmt.Fprintln(errOut, "doctor: write failed")
		return 1
	}
	return 0
}

func buildDoctorReport(ctx context.Context, home string, sample int) doctorReport {
	r := doctorReport{
		SchemaVersion:   1,
		Kind:            "doctor_report",
		AgentViewVer:    version,
		ObservedAt:      time.Now().UTC(),
		Status:          "ok",
		Git:             checkGitVersion(ctx),
		Skills:          []doctorSkillInfo{},
		Providers:       []doctorProviderInfo{},
		Warnings:        []string{},
		Recommendations: []string{},
	}

	if !r.Git.Available {
		r.Warnings = append(r.Warnings, "git binary not found on PATH; status, resume, and review require Git")
	} else if !r.Git.MeetsMin {
		r.Warnings = append(r.Warnings, fmt.Sprintf("git %s is older than recommended 2.50+ for worktree status/review", r.Git.Version))
	}

	for _, agent := range []string{"claude", "codex"} {
		_, state := skills.Status(agent)
		r.Skills = append(r.Skills, doctorSkillInfo{Agent: agent, State: state})
		switch state {
		case "not_installed":
			r.Recommendations = append(r.Recommendations, fmt.Sprintf("Install %s verify skill: agentview skills install --agent %s", agent, agent))
		case "outdated":
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s agentview-verify skill differs from this AgentView version", agent))
		}
	}

	rootsByAgent := map[string][]string{}
	for _, root := range serveRoots(home, "all", "", true, true) {
		rootsByAgent[root.Agent] = append(rootsByAgent[root.Agent], root.Path)
	}
	for _, agent := range []string{"claude", "codex", "rovo", "copilot"} {
		info := inspectProvider(ctx, agent, rootsByAgent[agent], sample)
		r.Providers = append(r.Providers, info)
		if info.LineageWarning != "" {
			r.Warnings = append(r.Warnings, info.LineageWarning)
		}
		if info.InvalidRecords > 0 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s: %d invalid records in sampled files", agent, info.InvalidRecords))
		}
	}

	if len(r.Warnings) > 0 {
		r.Status = "warnings"
	}
	return r
}

func checkGitVersion(ctx context.Context) doctorGitInfo {
	out, err := exec.CommandContext(ctx, "git", "--version").Output()
	if err != nil {
		return doctorGitInfo{}
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	ver := ""
	for _, f := range fields {
		if len(f) > 0 && f[0] >= '0' && f[0] <= '9' {
			ver = f
			break
		}
	}
	return doctorGitInfo{
		Available: true,
		Version:   ver,
		MeetsMin:  gitVersionAtLeast(ver, 2, 50),
	}
}

func gitVersionAtLeast(ver string, wantMajor, wantMinor int) bool {
	parts := strings.Split(ver, ".")
	if len(parts) < 2 {
		return false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return maj > wantMajor || (maj == wantMajor && min >= wantMinor)
}

func inspectProvider(ctx context.Context, agent string, roots []string, sample int) doctorProviderInfo {
	info := doctorProviderInfo{
		Agent:             agent,
		unsupportedCounts: map[string]int{},
	}
	type fileEntry struct {
		path string
		mod  time.Time
	}
	var files []fileEntry
	for _, root := range roots {
		st, err := os.Stat(root)
		if err != nil || !st.IsDir() {
			continue
		}
		info.RootsFound++
		if agent == "rovo" {
			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				if d.Name() == "session_context.json" {
					if fi, err := d.Info(); err == nil {
						files = append(files, fileEntry{path: p, mod: fi.ModTime()})
					}
				}
				return nil
			})
			continue
		}
		_ = observe.VisitJSONL(ctx, agent, root, func(p string) error {
			if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
				files = append(files, fileEntry{path: p, mod: fi.ModTime()})
			}
			return nil
		})
	}
	info.FilesFound = len(files)
	if len(files) == 0 {
		return info
	}
	slices.SortStableFunc(files, func(a, b fileEntry) int { return b.mod.Compare(a.mod) })
	info.NewestModified = files[0].mod.UTC().Format("2006-01-02T15:04:05Z")

	if agent == "rovo" || sample == 0 {
		if agent == "rovo" {
			info.Notes = append(info.Notes, "snapshot format; JSONL stream sampling skipped")
		}
		return info
	}

	cliVersions := map[string]bool{}
	codexHasDriftVersion := ""
	codexSawLineage := false
	codexSawSpawnCall := false

	limit := min(sample, len(files))
	for _, f := range files[:limit] {
		r, err := observe.NewReader(f.path, 256<<10, 64<<10)
		if err != nil {
			continue
		}
		r.Freeze()
		n, err := observe.NewNormalizer(agent, false)
		if err != nil {
			continue
		}
		info.SampledFiles++
		for batchIdx := 0; batchIdx < 4; batchIdx++ {
			b, err := r.ReadBatch()
			if err != nil {
				break
			}
			for _, rec := range b.Records {
				for _, ev := range n.Normalize(rec, time.Time{}) {
					info.EventsNormalized++
					if ev.AgentContext.CLIVersion != "" {
						cliVersions[ev.AgentContext.CLIVersion] = true
						if agent == "codex" && observe.CodexHidesSpawnMetadata(ev.AgentContext.CLIVersion) && codexHasDriftVersion == "" {
							codexHasDriftVersion = ev.AgentContext.CLIVersion
						}
					}
					if agent == "codex" {
						if ev.ParentThreadID != "" || ev.AgentContext.ParentThreadID != "" || ev.AgentContext.AgentPath != "" {
							codexSawLineage = true
						}
						if ev.Kind == "tool.requested" && (ev.ToolName == "spawn_agent" || strings.HasSuffix(ev.ToolName, ".spawn_agent")) {
							codexSawSpawnCall = true
						}
					}
					switch ev.Kind {
					case "record.unsupported":
						info.UnsupportedRecords++
						key := ev.NativeType
						if ev.NativeSubtype != "" {
							key += ":" + ev.NativeSubtype
						}
						info.unsupportedCounts[key]++
					case "record.invalid":
						info.InvalidRecords++
					case "record.oversized":
						info.OversizedRecords++
					}
				}
			}
			if !b.HasMore {
				break
			}
		}
		n.Close()
	}

	if len(cliVersions) > 0 {
		info.CLIVersions = slices.Sorted(maps.Keys(cliVersions))
	}
	if len(info.unsupportedCounts) > 0 {
		keys := slices.Sorted(maps.Keys(info.unsupportedCounts))
		slices.SortStableFunc(keys, func(a, b string) int { return info.unsupportedCounts[b] - info.unsupportedCounts[a] })
		for _, k := range keys[:min(5, len(keys))] {
			info.TopUnsupportedTypes = append(info.TopUnsupportedTypes, fmt.Sprintf("%s (%d)", k, info.unsupportedCounts[k]))
		}
	}
	if agent == "codex" && codexHasDriftVersion != "" && !codexSawLineage {
		if codexSawSpawnCall {
			info.LineageWarning = fmt.Sprintf("codex %s: spawn_agent calls observed without parent lineage metadata (Codex >= 0.137 hides spawn metadata by default)", codexHasDriftVersion)
		} else {
			info.Notes = append(info.Notes, fmt.Sprintf("Codex %s detected (>= 0.137 hides spawn-agent metadata by default; child trees may be unavailable)", codexHasDriftVersion))
		}
	}
	return info
}

func renderDoctorText(out *bytes.Buffer, r doctorReport) {
	fmt.Fprintf(out, "AgentView Doctor · %s (version %s)\n", strings.ToUpper(r.Status), r.AgentViewVer)
	if r.Git.Available {
		gitNote := "ok"
		if !r.Git.MeetsMin {
			gitNote = "below recommended 2.50+"
		}
		fmt.Fprintf(out, "Git       %s (%s)\n", r.Git.Version, gitNote)
	} else {
		out.WriteString("Git       not found on PATH\n")
	}

	skillParts := make([]string, len(r.Skills))
	for i, s := range r.Skills {
		skillParts[i] = fmt.Sprintf("%s=%s", s.Agent, strings.ReplaceAll(s.State, "_", " "))
	}
	fmt.Fprintf(out, "Skills    %s\n", strings.Join(skillParts, " · "))

	out.WriteString("\nSession stores\n")
	for _, p := range r.Providers {
		if p.RootsFound == 0 {
			fmt.Fprintf(out, "  %-8s not found\n", p.Agent)
			continue
		}
		line := fmt.Sprintf("  %-8s %d files", p.Agent, p.FilesFound)
		if p.NewestModified != "" {
			line += " · newest " + p.NewestModified
		}
		if len(p.CLIVersions) > 0 {
			line += " · cli " + strings.Join(p.CLIVersions, ",")
		}
		fmt.Fprintln(out, line)
		if p.SampledFiles > 0 {
			fmt.Fprintf(out, "           sampled %d newest · %d events · %d unsupported · %d invalid · %d oversized\n",
				p.SampledFiles, p.EventsNormalized, p.UnsupportedRecords, p.InvalidRecords, p.OversizedRecords)
		}
		if len(p.TopUnsupportedTypes) > 0 {
			fmt.Fprintf(out, "           top unsupported: %s\n", strings.Join(p.TopUnsupportedTypes, ", "))
		}
		if p.LineageWarning != "" {
			fmt.Fprintf(out, "           [WARN] %s\n", p.LineageWarning)
		}
		for _, note := range p.Notes {
			fmt.Fprintf(out, "           note: %s\n", note)
		}
	}

	if len(r.Warnings) > 0 {
		out.WriteString("\nWarnings\n")
		for _, w := range r.Warnings {
			fmt.Fprintf(out, "  · %s\n", w)
		}
	}
	if len(r.Recommendations) > 0 {
		out.WriteString("\nNext\n")
		for _, rec := range r.Recommendations {
			fmt.Fprintf(out, "  · %s\n", rec)
		}
	}
}
