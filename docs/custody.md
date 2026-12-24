# Verify evidence integrity and chain of custody

A query service publishes a receipt and CSV. A second custodian receives the same bytes. Later, a reviewer checks a claim against the export. AgentView can verify both signatures and show whether the history still ends at the checkpoint the reviewer expected.

A valid history and a wrong numeric claim can coexist. Check both results.

## Try the complete workflow

From the repository root on macOS or Linux with Go installed, run the [process test](../tests/integration/custody_test.go).

```sh
go test -tags integration ./tests/integration -run '^TestEvidenceCustody$' -count=1 -v
```

It creates two disposable keys, runs the CLI, verifies local files and uses a temporary HTTPS archive. It tests a wrong claim, a missing history, a rewrite of both artifacts and the removal of the final handoff. No production keys or external service are needed.

## Trust decisions

- Reviewers control the public key bundle, expected checkpoint, selected run, plan, binary and CI invocation. Keep these outside the agent's write access. Use the same protection for the publisher's records and private signing keys.
- The checkpoint is the SHA-256 of the final signed line, excluding its newline. A trusted publisher records it alongside the expected run ID through a separate protected channel, such as a protected release record. Advance it only after reviewing each extension. **Never compute the expected value from the history being investigated.** An old prefix can have perfectly valid signatures.
- Each trusted key can attest to any action. Use a narrowly scoped bundle for each workflow and maintain an external mapping of fingerprints to custodians. This version has no role enforcement, certificate validity checks, revocation service or automatic key rotation.

## Sign and hand off

The following is a disposable local exercise with Go and OpenSSL supporting Ed25519. Use a private temporary directory. Keep real signing keys outside the checkout and the investigated environment.

```sh
set -eu
umask 077
work=$(mktemp -d)
go build -o "$work/agentview" ./cmd/agentview
av="$work/agentview"
d=examples/investigation
for role in publisher receiver; do
  openssl genpkey -algorithm Ed25519 -out "$work/$role.pem"
  openssl pkey -in "$work/$role.pem" -pubout >> "$work/trust.pem"
done

"$av" custody sign --action published --trust "$work/trust.pem" \
  --receipt "$d/receipt.json" --result "$d/result.csv" \
  < "$work/publisher.pem" > "$work/published.jsonl"
first=$("$av" custody checkpoint --trust "$work/trust.pem" \
  --chain "$work/published.jsonl")
```

At this point the publisher delivers the first checkpoint separately to the receiver. In the exercise the shell variable stands in for that channel. The receiver verifies the previous checkpoint and bytes before signing a new history.

```sh
"$av" custody sign --action received --trust "$work/trust.pem" \
  --receipt "$d/receipt.json" --result "$d/result.csv" \
  --chain "$work/published.jsonl" --checkpoint "$first" \
  < "$work/receiver.pem" > "$work/custody.jsonl"
expected=$("$av" custody checkpoint --trust "$work/trust.pem" \
  --chain "$work/custody.jsonl")
```

Signing reads a single unencrypted PKCS#8 Ed25519 PEM from standard input and emits the full new history on standard output. Use a pipe or redirected file. Always direct output to a **new** file. Shell redirection to an input file truncates it before AgentView starts. Check exit status before publishing. Serialize updates and retain the earlier snapshot. Discard the disposable key directory when finished.

`custody checkpoint` verifies the internal signatures and links before printing the tip. It is a publisher utility. It does not check the original files, select a trustworthy history or establish freshness.

## Review the run

In a real review, supply `expected` from the independent protected record. The reviewer needs only public keys.

```sh
"$av" investigate --plan "$d/plan.json" --query "$d/query.sql" \
  --receipt "$d/receipt.json" --result "$d/result.csv" \
  --chain "$work/custody.jsonl" --trust "$work/trust.pem" \
  --checkpoint "$expected" --json --require-match
```

Expect `custody.status` to be `verified`, with two records, two signing keys and a last action of `received`. Try substituting `published.jsonl` while keeping the final checkpoint. The command exits 1 without a numeric verdict.

For [HTTPS collection](collection.md), publish `custody.jsonl` beside the receipt and result. Use `--collect` and `--run-id` in place of all three local file arguments. Replace the example host with your archive.

```sh
"$av" investigate --plan "$d/plan.json" --query "$d/query.sql" \
  --collect https://evidence.example.org/runs --run-id demo-17 \
  --trust "$work/trust.pem" --checkpoint "$expected" --require-match --json
```

The archive serves fixed paths under the selected run. AgentView never downloads the trust bundle or expected checkpoint. A collector that stops before fetching the CSV cannot establish custody. Missing or failed custody evidence never falls back to unsigned review.

| Signal | Meaning |
|---|---|
| `custody.status` is `verified` | Signatures, links, artifact digests and the final checkpoint matched. |
| `provenance` | `supplied_signed` for verified local files. HTTPS keeps `collected_https` regardless of custody. Check the custody field separately. |
| `verdict` | The existing numeric assessment. A valid signature can accompany `contradicted` or `insufficient_evidence`. |
| `--include-content` | Reveals private identifiers, values, signer fingerprints and asserted times. JSON also includes signed entry fields and the checkpoint. |

For a protected CI review require the custody flags, `--require-match`, exit 0, a valid report with `custody.status` equal to `verified` and the expected provenance. Fail on missing output. Exit 1 indicates processing or integrity failure, 2 invalid usage, and 3 a completed strict review with a mismatch or insufficient evidence. Omitting every custody option preserves the previous unsigned workflow.

## Portable version 1 format

One history covers the exact bytes of one [receipt and aggregate CSV](investigations.md#version-1-formats). The receipt binds the run ID and includes the CSV digest. All digests are lowercase SHA-256 hex. No filenames, private keys, query text or data rows appear in the history.

Each line is compact JSON with fields in this exact order and no added whitespace. The following illustrates the shape with placeholders.

```json
{"entry":{"version":1,"sequence":1,"previous":"","action":"published","recorded_at":"2026-04-02T00:06:00Z","signer":"<key fingerprint>","receipt_sha256":"<receipt digest>","result_sha256":"<CSV digest>"},"signature":"<base64>"}
```

1. Use 1 to 256 LF-terminated lines, up to 1,024 bytes per line excluding LF and 256 KiB total. No blank lines, CRLF, alternate encodings or extra fields.
2. Start with `published` at sequence 1 and an empty `previous`. Each subsequent entry increments the sequence and names the previous complete signed line's digest excluding LF. Zero or more `received` events can precede one optional terminal `archived` event. Both artifact digests remain unchanged.
3. `recorded_at` uses UTC with a final Z, optional fractional seconds up to nine digits and no trailing fractional zeros. Times cannot go backwards. They are assertions by signers.
4. `signer` is the digest of the raw Ed25519 public key. Sign the ASCII bytes of `agentview/custody/v1`, one LF byte, then the exact compact JSON bytes of the inner entry object. Encode the Ed25519 signature using standard padded base64. Trust bundles contain 1 to 32 distinct PKIX public keys in PEM. Each key input or bundle is bounded to 64 KiB.
5. Pin the final signed line's digest separately. A changed checkpoint requires a new review decision.

## Limits

This checks the history presented through one expected checkpoint. It cannot establish whether an event was never logged, whether other histories exist, whether a signer was honest, who operated a key, or whether its clock was accurate. A signature does not attest to the reviewer’s plan, transcript, authorization, query semantics or completeness of the source data. Keep these separate from artifact integrity.
