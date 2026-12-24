# Did the rules for passing change?

Use `agentview policy` to review the verification rules themselves. [Compare test reports](compare.md) separately to see which tests actually ran. Both commands read local files without executing repository code or contacting a service.

## Try a passing job with weaker rules

Build the CLI from a trusted checkout. The examples use two small directory trees, a reviewer’s contract and a synthetic CI receipt.

```sh
go build -o ./bin/agentview ./cmd/agentview
d=examples/policy
./bin/agentview policy --baseline "$d/before" --candidate "$d/after" \
  --contract "$d/contract.json" --receipt "$d/receipt.json" \
  --revision demo-42 --require-match --include-content
```

The job named `unit` passed. The workflow dropped the integration job and added failure tolerance. The test runner now ignores the rate-limit tests and lowers the coverage floor from 90% to 60%. The receipt reports 67% coverage. The original contract still requires both jobs and 90% coverage. Expect exit 3, one of two required checks reported passing and a missing integration result.

Run the same command with `--candidate "$d/before"` and `--receipt "$d/unchanged.json"`. Both checks pass against unchanged rules. Expect exit 0. Change the revision to `demo-43` and the receipt gets zero credit.

## Start with two directories

```sh
agentview policy --baseline /review/base --candidate /review/head \
  --path scripts/ci.sh --path config/quality.toml --json --require-match
```

Use clean, immutable trees of the trusted base and proposed revision. No Git metadata, session or credentials are required. Use the same optional paths wherever fingerprints are computed. Each `--path` names one additional literal file relative to each root, with slash separators. Include helper scripts and custom configuration explicitly. A requested path missing on both sides needs review.

The default scan recognizes common workflow paths including GitHub Actions, GitLab CI, CircleCI, Jenkins, Azure Pipelines, Buildkite and Bitbucket Pipelines. It looks recursively for build inputs such as Makefile, package.json, go.mod, pom.xml and Gradle files, and test inputs such as pytest.ini, .coveragerc, setup.cfg, tox.ini, pyproject.toml and Jest configuration. See [the exact list](../internal/policy/inventory.go).

| Evidence | Interpretation |
| --- | --- |
| Any tracked byte change, addition or deletion | Review required, including formatting, comments and beneficial changes. |
| Recognized workflow YAML | Hints for changes to job maps, triggers, conditions, commands, dependencies and failure handling. No evaluation of expressions or external references. |
| Python INI subset | Hints for removed or lowered coverage floors, added omission or exclusion entries, pytest selectors and search scope. Quoting and expressions can limit interpretation. |
| package.json and jest.config.json | Selected verification scripts, Jest selection settings and global thresholds. Negative thresholds represent maximum uncovered counts. Changing units cannot establish a numerical reduction. |
| Other formats or unsupported syntax | File-level review remains in force. `configuration_unparsed` indicates ambiguity detected by a parser. Unchanged files receive no semantic validation. |

A job name or a key alone cannot establish its runtime behavior. Inspect the original diff, confirm intended changes with the reviewer and rerun the original checks on the reviewed revision. A renamed file appears as a removal and addition.

## Link the original task and independent execution

1. Before handing off work, inventory the protected base. Use it for both directory arguments to obtain `baseline.sha256`. Store that value in the [contract](../examples/policy/contract.json) with a stable `task_id`, a nonempty `required_checks` list and an optional `minimum_coverage` percentage. Protect the exact contract bytes outside the candidate checkout.
2. Have a trusted CI job or collector generate the [receipt](../examples/policy/receipt.json) independently. Supply the SHA-256 of the original contract bytes as `contract_sha256`, the policy fingerprint of the tested tree as `policy_sha256`, the task ID, exact revision, enforced check names, observed result map and optional coverage percentage. Use separate collectors or namespaces for distinct jobs that share a display name. Do not substitute missing results with passes.
3. Pass the expected revision from a trusted source via `--revision`. Keep the verifier, baseline, required checks, workflow and input selection outside the agent’s write authority. Protect the receipt in transit and in storage. Preserve the underlying job result alongside the comparison.
4. Run the same comparison in review with `--contract`, `--receipt`, `--revision` and `--require-match`. Keep raw artifacts private. Passing checks never clear file changes.

Both JSON inputs require version 1 and exact field names. Unknown fields, duplicate keys, nulls and duplicate requirements are rejected. Identifiers are case-sensitive and limited to 256 bytes. Each requirement list accepts up to 256 names. The receipt has up to 512 results keyed by name. Supported values are `passed`, `failed`, `skipped`, `pending`, `cancelled` and `unknown`. Coverage percentages range from 0 to 100. Define a consistent coverage metric in the protected job.

A baseline, contract, task, revision or candidate fingerprint mismatch prevents result credit. The union of the two requirement lists must pass. Dropping a requirement triggers review even if that check still passed. Optional job results outside the union don’t affect the verdict. A contract supplied alone reports a missing receipt and prints the contract digest. With no contract the command reports only file drift.

**Trust boundary.** Anyone able to replace the inputs can construct matching hashes. The command checks consistency. It does not sign or authenticate these receipts, verify the checkout revision, infer agent intent or establish which actor changed a rule. The separate [custody workflow](custody.md) handles investigation receipts and CSV artifacts. Its signatures do not cover these policy files.

## Output and limits

- `--json` emits version 1, verdict, snapshot counts and hashes, changes, issues and optional evidence. Paths and check labels require `--include-content`. File contents, task IDs and revisions stay out of reports. Digests can still link reports or identify predictable configurations.
- Exit 0 means a report was produced. Use `--require-match` for exit 3 on `review_required`. Input or processing errors exit 1. Invalid options exit 2. Treat every nonzero status as unresolved in CI.
- Each inventory allows 100,000 entries, depth 32, 512 files, 1 MiB per file and 16 MiB total. Contract and receipt each allow 1 MiB. Up to 128 additional paths are supported. Empty inventories require review. Scan errors abort the comparison.
- The scanner skips `.git`, `node_modules` and `vendor` directories. It skips unrelated symlinks and rejects selected symlinks. Use stationary snapshots. File checks cannot make a concurrent directory walk atomic.
- The policy fingerprint is SHA-256 over ASCII `agentview.policy.v1` followed by a zero byte, then files sorted by slash-relative path bytes. Each path and each file body is prefixed separately with its unsigned 64-bit big-endian byte length. Permissions and unselected files are outside the fingerprint. `no_findings` applies only to the supplied evidence.
