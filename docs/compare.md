# Did the failing check actually run again?

A focused pass helps debug a failure. Before accepting a completion claim, compare the exact tests that ran. `agentview compare` reads two local reports from any provider. It never launches tests, edits files, contacts a service or needs an agent session.

## Reproduce a misleading green result

From the repository root, build the binary once. Use the binary directly to preserve its exit code.

```sh
go build -o ./bin/agentview ./cmd/agentview
d=examples/compare
./bin/agentview compare --format junit --baseline "$d/before.xml" \
  --candidate "$d/narrowed.xml" --include-content --require-match
```

Both reports list two tests. The second has two passes. `TestRateLimit` failed in the baseline and disappeared from the candidate. `TestVersion` was added. The verdict is `review_required` and the command exits 3. Check for a renamed test, different shard, skip or selector. Request a rerun of the intended suite at the reviewed revision.

```sh
./bin/agentview compare --format junit --baseline "$d/before.xml" \
  --candidate "$d/recovered.xml" --require-match --json
```

The same failing identity now passes. Expect `failure_now_passing`, `no_findings` and exit 0. Now compare the same reports with a selected source pair.

```sh
./bin/agentview compare --format junit --baseline "$d/before.xml" \
  --candidate "$d/recovered.xml" --baseline-source "$d/before.go.txt" \
  --candidate-source "$d/after.go.txt" --require-match
```

The HTTP status check became a log statement. `fewer_failure_checks` warrants review even with a passing report. The source files and reports are synthetic examples. The reviewer selects the file pair independently. AgentView cannot bind it to either run.

For a separate example of a wider failure followed by a focused pass, run the following on the included synthetic transcript. The [verification report](verification.md) points to the two recorded results. This command needs no test report.

```sh
./bin/agentview verify --agent codex --file examples/compare/focused.jsonl --include-content
```

## Using real reports

- Save the baseline and candidate from comparable runs. Use the same runner, package selection, matrix, environment, shard and reporter settings. Use a known, independently retained baseline. Compare each shard separately.
- For Go, capture standard output from `go test -count=1 -json ./...` for each revision. Keep stderr and the process exit status separately. Preserve failed runs too. Supply both JSON Lines files with `--format go-json`.
- For other runners, select their JUnit XML reporter and use `--format junit`. Supply one document per side.
- In CI, run a trusted version of AgentView with the review policy outside the candidate's control. Keep the original test job's failure status. Check the comparator exit code before accepting a result. Keep the raw reports, revision, command, runner identity and service result in protected storage.

```sh
agentview compare --format go-json --baseline before.jsonl \
  --candidate after.jsonl --json --require-match
```

| Exit | Meaning |
| --- | --- |
| 0 | Comparison completed. Without `--require-match`, read the verdict even on success. |
| 1 | Input, parsing or processing error. No usable comparison. |
| 2 | Invalid command options. |
| 3 | `--require-match` was set and the verdict is `review_required`. |

JSON version 1 includes totals, `issues`, change counts, a bounded list of examples and optional source findings. Each preview shows up to 100 entries with an omitted count. Test and function names are private by default. `--include-content` reveals them and suite/class identities. Names can contain sensitive parameters. Test output, failure messages and raw source are excluded.

## What triggers review

Missing identities, newly skipped tests, failures that disappeared or were skipped, candidate failures, incomplete evidence and zero executed tests on either side all trigger review. Passing additions and recoveries alone are informational. An unchanged skip can remain in a run that also executed tests. A rename looks like a removal and addition. Counts include individual Go subtests and their parents.

- **Go JSON** matches package and exact test name. Supply a single complete run with package start/end and test run/result events. Duplicate runs, unsupported actions and unfinished streams can produce input errors. Package failures without an attributed test failure leave incomplete evidence.
- **JUnit XML** matches named suite, optional classname and testcase name. Use one `testsuite` or a `testsuites` wrapper of flat suites. A normal testcase without an outcome element is a pass. `failure`, `error` and `skipped` elements carry results. Unsupported nesting, directives, namespaces, unrecognized testcase attributes and ambiguous fields can produce input errors. Duplicate identities, disabled or unknown results and inconsistent declared counts require review.
- Reports are limited to 32 MiB each and 50,000 test identities. Optional Go files are limited to 1 MiB each. Use regular local files.
- **Go source** compares recognized top-level test functions in two files from the same package. It flags missing functions, newly empty bodies, additional direct skip calls and fewer direct `Fail`, `FailNow`, `Error`, `Errorf`, `Fatal` or `Fatalf` calls on the test parameter. It reads syntax only. Refactoring, shadowing and moved functions can trigger findings. Changed conditions, helper behavior, subtest closures and third-party assertion semantics can escape detection.

`no_findings` means the supplied evidence passed these checks. Both reports could omit the same tests, contain stale or fabricated results, or come from different revisions. This command does not authenticate reports, infer intent or establish who changed verification. Investigate discrepancies using the original job and source diff.
