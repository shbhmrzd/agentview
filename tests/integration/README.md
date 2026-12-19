# Process integration tests

These opt-in tests build the real AgentView binary once, start separate deterministic fixture-writer processes, and observe their files through AgentView's actual CLI. They do not start native agent CLIs, call a model, use account credentials, or read existing private histories. Passing these tests is process/fixture integration evidence, not native-agent compatibility evidence.

Run from the repository root:

```sh
go test -tags=integration ./tests/integration -count=1 -v
```

For race instrumentation in the test runner, fixture writers, and built AgentView subprocess:

```sh
AGENTVIEW_QA_RACE=1 go test -race -tags=integration ./tests/integration -count=1 -v
```

The suite runs on macOS and Linux. Its build tag keeps it out of default package tests. It uses the caller's Go cache; restricted environments can set `GOCACHE` to a writable temporary directory. The first build may need to download the Go modules listed in `go.mod`.

Append-log coverage includes Claude, Codex, and Copilot synthetic record shapes, native/session identifiers, tool call correlation, metadata-only and content-enabled output, initial history and subsequent activity, incomplete records, rotation while a partial record exists, missing-source recovery, source bytes and permissions, bounded observer shutdown, and a still-running producer accepting writes after the observer exits.

Rovo replacement-snapshot coverage verifies full projection boundaries and byte revision hashes, metadata/content policy, excluded reasoning, revision-local part positions without invented native message IDs, in-place rebuilds, partial and unsupported snapshot recovery, same-byte atomic replacement after disappearance, pruning, native session identity changes, and producer survival. Replayed snapshot contents represent the current document, not newly executed actions or semantic incremental deduplication. A transient `snapshot.unstable` diagnostic is allowed when a replacement races a read; unexpected projections and schema errors fail the test.

The recent-window process case places a tool request, successful result, and latest assistant response beyond 300 earlier messages, with hundreds of private parts on either side. It verifies bounded coverage, page-local pairing and native outcome evidence, metadata/content policy, partial-rewrite recovery, pruning, identical-byte replacement suppression, empty-history clearing, and an independent producer continuing after the observer exits. Cursor traversal/rejection and whole-document byte limits also have deterministic unit/CLI regression tests.

The fixture-writer protocol acknowledges each operation only after syncing its file and returns its PID, source length, and SHA-256. Tests compare those results against bytes independently accumulated from commanded writes. Viewer output and source-unavailable/available events form additional handshakes. Deadlines bound every wait; tests do not use sleep-only readiness assertions.

For the start-before-writes case, the viewer process is started before the first source records are written. The CLI currently has no empty-source readiness event, so this does not claim that the viewer completed its initial open before the first append. The first normalized event establishes the observation handshake before further activity is generated.

Native CLI smoke tests are a separate, explicitly enabled layer maintained by the main project. They can involve account access and model usage and must identify the actual CLI versions and execution outcomes.

Directory tests run independent Claude/Codex fixture writers beneath a shared root. They attach to existing history, create new nested directories and sessions, continue both old and new writers, and verify identity isolation, missing/replaced-source recovery, bounded shutdown, source integrity, and metadata-only historical inspection. `directory.ready` and per-source `source.ready` events provide explicit startup barriers. These are process tests against synthetic writers, not native model runs.

Dashboard process cases start the actual `serve` command on an ephemeral loopback port, use its per-launch token, verify old history versus new activity, discover a child agent written by an independent process, and prove both writers continue after the observer exits. These are deterministic HTTP integration tests; browser interaction is additionally checked manually through the local dashboard. No native model call is part of CI.

Rovo directory process tests use independent replacement writers and the built CLI to verify history suppression, new nested source discovery, revision phases, incomplete saves, same-byte reappearance, empty replacement, source integrity, and producer survival. Real browser tests separately start the dashboard binary against disposable Rovo-shaped stores, including discovery and partial/pruned/replaced snapshots. No login or model calls are made by these regressions.

## Reproduce a recovery or correlation failure

Run the same seed (41) as the macOS and Linux integration jobs from the repository root.

```sh
go test -tags=integration ./tests/integration -run '^TestFaultScenarios$' -count=1 -v -timeout 120s
```

All files and databases are synthetic and disposable. Each subprocess observes a file sync, a viewer event or a specific test indexer exit code before the next step. Only the child test process registers temporary SQLite triggers. The production binary has no crash controls.

| Subtest | Barrier and expected evidence |
| --- | --- |
| `index/before_write` | Exit before advancing the existing checkpoint. Only the original three blocks are durable. |
| `index/mid_batch` | Exit after the first new block. The checkpoint and both new blocks must roll back together. |
| `index/before_commit` | Exit after the second new block inside the transaction. The original checkpoint must survive. |
| `index/before_ack` | Exit after indexing commits, before the child can acknowledge delivery. All five blocks must already be searchable. |
| `parent_first`, `child_first` | Discover two Codex sources in opposite orders. A delayed spawn receipt and a duplicate share the child's call ID. Only the first receipt identifies the child, and each result can pair only within its own source. |
| `pruned_snapshot` | A pending Rovo request disappears before its return. The return stays unpaired until both appear in one revision. The outcome remains unknown. |

Each index run splits one Claude record at a seeded byte offset. After the crash, search checks the last committed blocks while the source is missing. The writer restores the source and appends results during downtime. Recovery must index the remaining blocks once, then add zero on replay. Both uninterrupted and recovered searches must agree with the fixture's nine expected physical positions and its one allowed request link. A failed tool result, an ambiguous reused ID, an absent request and a repeated result exercise independent expectations.

Verbose reports count lost and mismatched rows against expected positions, duplicates and unexpected rows against delivered rows, incorrect links against emitted request links, and missed links against required links. Explicit unknowns count matched unknown outcomes against expected unknown outcomes. A zero denominator means no such evidence was expected or emitted. Timing is one observation per restart, including the CLI launch and catch-up. Correctness checks and hang deadlines gate CI. Recovery latency has no performance threshold.

To isolate a failed boundary, keep its seed and subtest path from the failure log.

```sh
go test -tags=integration ./tests/integration -run '^TestFaultScenarios$/^seed_41$/^index$/^mid_batch$' -count=1 -v -timeout 120s
```

A larger local run varies the split and fixture IDs. `AGENTVIEW_FAULT_SEEDS` accepts 1 through 20 consecutive seeds starting at 41. Keep that setting when rerunning a seed above 41.

```sh
AGENTVIEW_FAULT_SEEDS=10 go test -tags=integration ./tests/integration -run '^TestFaultScenarios$' -count=1 -v -timeout 10m
```

The suite exercises process death on a running machine. Power loss, disk failure and genuine model behavior remain outside its scope.
