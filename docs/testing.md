# Testing AgentView

Run the deterministic suite from the repository root:

```sh
make ci
```

This invokes `scripts/ci.sh`: formatting checks, `go vet`, race-instrumented unit and CLI tests, process integration tests, bounded parser and stateful ownership fuzzing, and a build. It requires Go (the module selects Go 1.26.10) and Node.js 20+, and makes no model calls. In restricted environments, use a writable cache such as `GOCACHE=/private/tmp/agentview-go-cache make ci`.

## Test layers

- Unit and CLI regression tests check decoding, bounds, source changes, diagnostics, arguments, and content policy. Shared adapter conformance tests cover scoped identities, capabilities, source positions, and snapshot limits.
- Process integration scenarios exercise the built CLI against independent synthetic writers across Claude, Codex, Copilot, Rovo snapshots, Claude/Codex/Rovo directories, and authenticated dashboard HTTP endpoints. They cover append/replacement, incomplete input, recovery, source integrity, and the writer continuing after AgentView exits. Rovo cases additionally cover explicit success/failure/denial outcomes and bounded recent windows across large histories, private parts, partial saves, pruning, and empty replacements. Directory cases cover new nested directories, simultaneous new and resumed sessions, startup-history policy, per-source context, and finite reinspection. Unit tests cover frozen discovery boundaries, incomplete-tail memory, symlink replacement, fair scheduling, visible coverage limits, and compact terminal output. See the [integration suite](../tests/integration/README.md).
- Browser view-model tests use Node’s built-in test runner to verify time/provider/text filters, activity expiry and disconnection, tour-dismissal storage, safe wrapper formatting, bounded relationship traversal, ambiguous-recipient handling, and coordination filtering. Dashboard Go tests cover API authorization, history limits, source integrity, snapshot accounting, source-generation isolation, and the distinction between history/file discovery and newly appended conversation activity. Process tests verify that distinction for both Claude and Codex through the authenticated HTTP API.
- Theme tests cover startup choice, persistence, operating-system fallback, cross-tab updates, blocked storage, palette completeness, and common text contrast pairs. Tree tests cover provider isolation, missing/ambiguous parents, cycles, response limits, inherited-message exclusion, UTF-8 excerpt limits, generation resets, and metadata-only privacy. Both provider process cases also fetch the family endpoint.
- Each fuzz target runs for ten seconds by default; set `FUZZ_TIME` to change the sample duration. This is bounded sampling, not proof against all malformed input.

Use `make test`, `make integration`, or `make fuzz` to run a layer independently. Reports go to ignored `test-results/`. Statement coverage excludes separately built subprocesses and is not a completeness score. Fixtures are [original synthetic records](../testdata/README.md).

Rovo window/page regressions check 600-message histories, private-only and empty histories, forward/backward navigation with uneven page sizes, stable original positions/occurrence IDs, page-local pairing, unknown parts, malformed or cross-source cursors, replacement/pruning invalidation, source scope, and whole-document byte limits. CLI tests require a nonzero exit for rejected pages and visible coverage/navigation in text mode. These are synthetic regressions; the separately recorded native smoke result below does not claim native coverage of every windowing scenario.

On 2026-12-18, the window/page implementation was also checked by read-only inspection of the disposable Rovo `202612.18.1` snapshot saved by the earlier successful native run. Three pages at limit 5 exposed all 13 non-private parts; a recent window at limit 3 included the expected latest assistant answer. Overlapping views retained occurrence IDs, recursive metadata-only checks passed, and the source hash and mode were unchanged. This reused a saved native file without another model call; large-history and concurrent replacement coverage remains synthetic. Raw native content and the local validation report remain private.

## Local check history tests

Run `go test -race ./internal/checkledger`. The tests use temporary, private
directories and a separate SQLite database, not the transcript index. Child
processes exit before, during and after a result write. A committed start
without a committed result must remain unfinished, even if an earlier check
passed. It does not establish whether a process is still running.

The tests also cover competing completions, distinct checkout and check
histories, owner-only permissions, rejected links, and read-only queries
limited to 100 attempts. The internal store accepts fingerprints, timestamps,
fixed check names, process outcomes and summary counts, not raw output. No
existing command creates this history.

## Git worktree status tests

```sh
go test -race -count=1 ./internal/workspace ./cmd/agentview
go test -race -tags=integration -count=1 ./tests/integration -run '^TestStatus'
```

The process tests use the built CLI with temporary Git homes and repositories.
Use Git 2.50 or newer on macOS or Linux. The tests check linked-checkout
selection, staged and unstaged counts, prunable registrations, detached and
locked checkouts, path redaction and opt-in, missing-base output, and child
cleanup when a scan receives a termination signal. A 33-checkout fixture checks
full report coverage. Before-and-after Git metadata snapshots cover refs and
index files. Repeated performance measurements are outside the regular suite.

## Fixed local check tests

`go test -race ./internal/localcheck` uses disposable `make` and `npm`
executables. It does not run the repository suites recursively. The internal
runner accepts only `make ci` and `npm run test:e2e`. No dashboard or CLI
command uses it. Either check can execute project code; limiting the inherited
environment is not a sandbox or permission to run a check.

Tests distinguish process exit from reporter output. A zero exit alone supplies
no test count. The CI completion line records only that marker; the Playwright
summary needs a matching positive test count and an unambiguous final line.
The runner caps combined output at 1 MiB and runtime at 20 minutes. Interrupted
or over-limit runs return no summary. Results contain no raw output.

## Optional native smoke tests

```sh
make native-claude
make native-codex
make native-rovo
# Select a model available to the installed Codex login when needed:
go run ./tools/native-smoke --agent codex --agentview bin/agentview --model <available-model>
```

These commands start two model-backed turns in a new disposable session using the installed CLI's normal login and persistence. They may incur usage. They are never run by `make ci`. Optional `--timeout` and `--output` flags configure the harness; the default deadline is 90 seconds per turn. Claude uses a $0.50 estimated budget per invocation, which is not a billing guarantee.

For Claude and Codex, the harness identifies only its newly created session, observes its seed response, then resumes that exact session while the same AgentView follower runs. A pass requires the second assistant marker at a later source offset, expected native identity, metadata-only behavior, and unchanged source bytes. Prompt echoes do not count. The harness owns its test child processes; the product still only reads the chosen file.

Logs can contain native metadata and remain private. Native test sessions remain in the provider's store; the harness does not delete shared history or copy credentials. Missing authentication, unsupported storage, policy blocks, and native failures are not compatibility passes. The [README](../README.md) distinguishes native-tested and fixture-tested adapters.

The Rovo check prefers the installed standalone `rovo legacy` plaintext command. If `rovo` is not installed, auto selection uses `acli rovodev run` for older installations. Use `--rovo-cli rovo` or `--rovo-cli acli` to choose explicitly; a failed installed launcher never silently switches to another. The tested standalone CLI labels `legacy` temporary and internal-only, so check your distribution's `rovo legacy --help` before use. Standalone Rovo uses its existing OAuth login: `rovo auth status` checks it, and `rovo auth login` starts a fresh login if needed. ACLI has a separate authentication flow.

```sh
go run ./tools/native-smoke --agent rovo --rovo-cli rovo --agentview bin/agentview
# For an older ACLI installation:
go run ./tools/native-smoke --agent rovo --rovo-cli acli --agentview bin/agentview
```

Both launchers use a fresh config, workspace, empty MCP configuration, and session store beneath the private output directory. The check allows an exact literal `printf` command for each turn, denies other configured tools/commands, and restores only the UUID found in that disposable store. These permissions are CLI settings, not an operating-system sandbox. A pass requires two assistant markers on their respective responses' first lines (trailing text is allowed) and paired successful tool request/results from their respective snapshot revisions, with a new revision/generation after attachment, metadata-only output, and unchanged source bytes during inspection. Terminal output and prompt echoes cannot satisfy the observation gate. The report records the selected launcher and its version; ACLI runs additionally record the Rovo runtime version. Routine CI tests both launchers using synthetic native processes and the real AgentView binary; those tests do not establish native compatibility.

Headless Rovo runs may require `BILLING_CLOUD_ID` for the site whose Rovo credits you intend to use. Set that environment variable explicitly if the native CLI asks for a billing site; the isolated test config does not inherit the global config. You can get a site's cloud ID from its `/_edge/tenant_info` endpoint. A missing billing site is a failed precondition, not a successful test. See Atlassian's [session storage documentation](https://support.atlassian.com/rovo/docs/manage-sessions-in-rovo-dev-cli/) and [CLI settings](https://support.atlassian.com/rovo/docs/manage-rovo-dev-cli-settings/).

On 2026-12-18, standalone Rovo CLI `202612.18.1` on macOS arm64 passed the two-turn check through `rovo legacy`, using its existing OAuth login and default model. AgentView observed the seed and resumed assistant responses and paired successful `bash` requests/results from different snapshot revisions while the same follower remained attached. Metadata-only and source-integrity checks passed. This covers that CLI/version path, not Rovo cloud agents, every model, or every storage format. The corresponding original synthetic fixture in `testdata/native-shapes/rovo.json` tests observed field layouts, identity, timestamps, pairing, and privacy without publishing the native transcript.

GitHub Actions runs `make ci` and the Playwright suite on macOS and Linux for pull requests and main pushes. Native model calls remain opt-in. The tag release workflow waits for both platforms, builds four macOS/Linux archives with checksums, and creates a draft GitHub release.

## Browser integration tests

```sh
npm ci
npx playwright install chromium
make browser
```

Playwright launches the built binary on an ephemeral loopback port against disposable fixtures, never the user’s agent directories. It verifies failure evidence and paired payloads, child navigation through native task paths, history pagination and failed-page recovery, keyboard focus and notice persistence across polling, live appends, unknown timestamps, tour/theme controls, and a redacted download. Reports and failure traces stay under ignored `test-results/`. On Linux CI, `npx playwright install --with-deps chromium` installs the browser’s system dependencies. A sandbox that blocks browser launch or local listeners must allow those operations for this suite.

`testdata/native-shapes` contains hand-authored records matching locally observed field layouts. Regression tests assert specific semantic evidence and metadata-only privacy, not just an aggregate unsupported percentage. These fixtures are not proof of compatibility with every provider version.

## Release verification

Run `make release VERSION=dev` to create macOS/Linux amd64 and arm64 `.tar.gz` archives and SHA-256 checksums in ignored `dist/`. This requires Python 3 and tar in addition to Go. Archives contain only the executable, README and MIT license. `agentview version` identifies the build. A `v…` tag triggers verification and a draft release; publishing that draft remains a maintainer action. Cross-compilation alone does not establish runtime validation on every architecture.

Release archives currently have SHA-256 checksums, but no artifact attestations or platform code signing. Those are release hardening work, separate from parser and UI correctness.

Stabilization regressions combine inheritance with oversized records/history modes, optional metadata with valid tool failures, duplicate IDs with cache eviction, request allocation ownership with a shared multi-reader budget, and failure totals across tools/API/hooks. Browser tests also exercise real source disappearance and cursor invalidation, spawn/payload expansion across inventory updates, a recovered live-fetch error, keyboard focus during delayed pagination, and a late failure → full request → result → following reply workflow. These are synthetic reproducible cases; they do not establish compatibility with every native provider version.

Parent-follow-up regressions cover exact answer and participant matching, duplicate and missing returns, inherited/partial/hidden content, ambiguous source identities, intervening messages and boundaries, and continuation across history pages. Browser tests navigate from a clipped child preview through a parent return beyond 5,200 earlier records to the parent's first tool call and reply, then back to the child answer. The scenarios also reject another child's identical text and explain a missing return. Claude regressions additionally cover completed Agent/Task returns, shared parent/child session IDs, unique native agent IDs within a family, launch acknowledgements, paired-call requirements, exact metadata/result agreement, privacy, paged continuation, and browser links from both the child trace and latest-reply preview. Additional regressions cover native hand-back framing, bookkeeping records without message replay, background completion notifications, native-origin checks, user-written lookalikes, and launch call invalidation. These synthetic tests cover the supported shapes, not every provider’s return envelope.

On 2026-11-30, an opt-in native check used Codex CLI 0.149.0 with `gpt-5.6-sol` in a disposable read-only workspace. The parent actually spawned one child, waited, received its answer, and recorded a following reply. AgentView's browser opened unchanged copies of just those two newly created native JSONL sources and verified child answer → parent return → parent reply → child answer. SHA-256 checks confirmed that originals and copies were unchanged. The native return exposed a `FINAL_ANSWER` wrapper and missing root task-path metadata that the initial synthetic test did not cover; these now have synthetic regressions, along with navigation from a child-only source filter. Native records and screenshots remain private under ignored `test-results/`; they are not public fixtures. This is validation of that CLI/version/model path, not universal Codex or Claude compatibility. Model-backed checks require explicit opt-in and are not run by CI.

For an isolated correlation-retention measurement, run `go test ./internal/observe -run '^$' -bench '^BenchmarkSharedCorrelationRetention$' -benchtime=1x -benchmem`. It creates 256 readers with 128 pending calls each under a shared 64 MiB accounting budget and reports retained heap separately from charged bytes. This measures that component only; it is not a whole-dashboard memory limit or long-lived workspace benchmark.

On 2026-11-30, opt-in native checks also used Claude Code 2.1.316 with `claude-opus-5-5` in two disposable workspaces: one parent spawned a foreground child, and another spawned a background child and received its later native completion notification. Both real recordings passed the browser round trip: child answer → parent return/notification → following parent reply → child answer. Only the new parent/child JSONL files were copied, preserving the directory relationship and exact bytes; SHA-256 checks confirmed originals and copies remained unchanged. These runs exposed the hand-back frame, shared parent/child session ID, interleaved bookkeeping records, and native background notification origin fields now covered by synthetic regressions. The original Codex recording also passed again after these changes. An initial Claude attempt stopped on expired OAuth authentication before creating a child; successful checks ran after the user renewed the login. Raw native recordings, screenshots and test reports remain private under ignored `test-results/`.

### Rovo discovery and dashboard regression coverage

Default discovery tests cover both Rovo stores, folders created after launch, aliases, opt-out, the Mac companion and separate saved copies of the same session. File discovery tests exercise exact filename matching, metadata-only privacy, independently saved titles/workspaces, malformed/oversized/symlink metadata, native identity, and suppression of fork/subagent inference. Dashboard watcher/API tests exercise atomic replacement, unchanged bytes, invalid/oversized saves, deletion/reappearance, pruning/empty histories, new nested sessions, metadata isolation, window metrics, paired results/native outcomes, cache eviction, revision-bound paging, cursor rejection and redacted exports. Separate CLI processes verify recursive discovery and producer survival after observer exit. Chromium tests launch the actual server against disposable synthetic stores and exercise payload inspection, old-page recovery, source failures, title updates and discovery. These tests require no Rovo login or model calls; they do not claim native coverage of every storage/save behavior.

On 2026-12-18, the dashboard also passed read-only validation against the previously saved disposable native Rovo `202612.18.1` session: default discovery under the selected root, separate metadata availability, all 13 non-private parts, two paired native successful tool returns, snapshot provenance, and recursive metadata-only content exclusion. The source hash and permissions were unchanged. No new Rovo process or model call was used; concurrent save and large-history dashboard scenarios remain synthetic. The validation script and report remain private under ignored `test-results/`.
