# AgentView

A fast, zero-dependency, local cockpit for **Claude Code** and **Codex** sessions (plus Rovo and Copilot CLI).

AgentView reads your local agent transcripts directly—no SDKs, no cloud uploads, no agent instrumentation—so you can see what your agents are doing, inspect edited files and tool output, and check whether tests actually passed after the last edit.

![AgentView showing a failed test result, its matched input payload, and links to the full request and following reply.](docs/images/debugging-failure.png)

---

## Install

Requires Go 1.25+. Zero external Go runtime dependencies.

```sh
git clone https://github.com/sraizada42/agentview.git
cd agentview
go build -o bin/agentview ./cmd/agentview
```

Optional macOS menu-bar companion (macOS 13+):

```sh
sh scripts/build-macos.sh
open bin/AgentView.app
```

---

## The 3 Daily Workflows

### 1. Live Debugging Cockpit (`agentview serve`)

Open the local browser dashboard to inspect conversations, follow live activity, review every edited file and diff, trace multi-agent trees, and debug failures:

```sh
./bin/agentview serve --include-content
```

Open the tokenized `http://127.0.0.1:.../#token=...` URL printed in your terminal.

What you get inside every conversation:
- **History** — readable command blocks, multi-line tool output with highlighted `FAIL` lines, exit-code pills, paired request/result links, and collapsible raw JSON.
- **Files** — every recorded `Edit`, `Write`, `MultiEdit`, `NotebookEdit`, and `apply_patch` grouped by file with syntax-colored diffs and one-click jump back to the edit in History.
- **Live activity** — follow new events as your agent works.
- **Agent tree & Failure tree** — inspect parent/child delegations and see when a worker failed even if the main agent moved on.
- **Verification** — compare recorded test runs, edits, and completion claims.
- **Copy resume** — one-click copy of `cd <dir> && claude --resume <id>` or `codex resume <id>`.

*(Omit `--include-content` for metadata-only mode where prompts, commands, and outputs stay hidden.)*

---

### 2. Pre-PR Verification (`agentview verify` & Agent Skill)

Before opening a PR, check whether tests actually ran and passed **after the last recorded edit**—not before, not cached-only, not narrowed to a single test:

```sh
# Run from inside any project directory
./bin/agentview verify --include-content
```

Recognized check runners:
- **Go**: `go test`, `go build`, `go vet`
- **Python**: `pytest`, `python -m pytest`, `python3 -m pytest`, `uv run pytest`
- **Rust**: `cargo test`, `cargo check`, `cargo clippy`
- **JS / TS**: `npm test` / `npm run test*`, `pnpm test`, `yarn test`, `node --test`, `npx vitest`, `npx jest`, `npx playwright test`
- **JVM**: `mvn`/`./mvnw test|verify`, `gradle`/`./gradlew *test`

#### Install the built-in agent skill (let Claude Code or Codex run `verify` for you)

```sh
./bin/agentview skills install --agent claude
./bin/agentview skills install --agent codex
```

Then ask your agent *"run agentview-verify"* or invoke `/agentview-verify` (Claude Code) / `$agentview-verify` (Codex) before raising a PR.

---

### 3. Quick Terminal Status, Resume & Live Follow

Check sessions for the current repo without leaving your terminal:

```sh
# List sessions matching the current git repo / directory
./bin/agentview status

# Print the exact resume command for the latest session (add --include-content for a brief)
./bin/agentview resume

# Inspect or follow normalized transcript events in the terminal
./bin/agentview follow --agent claude --dir ~/.claude/projects
```

---

## Commands Reference

| Command | What it does |
| --- | --- |
| `agentview serve [--include-content]` | Launch the local browser cockpit (`127.0.0.1:7433`) |
| `agentview verify --include-content` | Check whether recognized tests ran after the last edit |
| `agentview skills <install\|uninstall> --agent <claude\|codex>` | Install or remove the `agentview-verify` skill |
| `agentview status [--repo DIR]` | List sessions matching the current repo |
| `agentview resume [--repo DIR]` | Print the resume command (and optional brief) for a session |
| `agentview <inspect\|follow> --agent <adapter>` | Inspect or stream normalized transcript events in the terminal |
| `agentview adapters` | List supported local agent transcript adapters |
| `agentview version` | Print build version |

Run `agentview <command> --help` for flags.

---

## Privacy & Epistemic Guarantees

- **Local & read-only**: AgentView binds only to `127.0.0.1` with a per-launch bearer token and never modifies agent processes or transcripts.
- **Metadata-only by default**: Pass `--include-content` explicitly to display prompts, commands, outputs, or file paths.
- **Evidence, not guesses**: Exit code `0` alone never counts as a passing test—AgentView requires a consistent runner summary and reports missing results, shell mutators, and unknown orderings as explicit gaps.

## Development & Tests

```sh
go vet -tags integration ./...
go test -race ./...
node --test tests/web/*.test.mjs
go test -race -tags integration ./tests/integration
sh scripts/build-macos.sh --test
```

See [docs/](docs/) for detailed notes on [the dashboard](docs/dashboard.md), [verification](docs/verification.md), [the verify skill](docs/verification-skill.md), [debugging failures](docs/debugging.md), and [the macOS companion](docs/desktop.md).
