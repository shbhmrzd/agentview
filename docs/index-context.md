# Find the result of an indexed tool call

Start with a request to see its recorded result, or with a failure to find the request. This example uses a temporary copy of the Claude fixture. An intervening user message puts the result outside a one-event window.

Run from the repository root.

```sh
make build
demo="$(mktemp -d)"
file="$demo/session.jsonl"
store="$demo/index"
head -n 2 testdata/claude.synthetic.jsonl > "$file"
printf '%s\n' '{"type":"user","uuid":"extra","sessionId":"claude-example","message":{"role":"user","content":"Please summarize the failure."}}' >> "$file"
./bin/agentview index --store "$store" --agent claude --file "$file"

# The result arrives while AgentView is closed.
sed -n '3p' testdata/claude.synthetic.jsonl >> "$file"
./bin/agentview index --store "$store" --agent claude --file "$file"
./bin/agentview search --store "$store" --kind tool.requested --tool bash --context 1 --verify
./bin/agentview search --store "$store" --failures --context 1 --verify
```

Both searches should show the same pair in `matches[0].context`. Compare the result’s `request` with the request’s `position`, including block **1**. The result records `failed: true`. A missing failure flag cannot establish success.

- `--context N` (1–20) adds up to that many neighbors per side, the match itself and up to one paired record outside the window. Each appears once in source order. Omit the option to return matches alone.
- Only the stored request link establishes a pair. Adjacent records can be unrelated. Reused IDs before a result, gaps and incomplete lines can leave requests unpaired. Links stay within the same source and generation. Use `--archived` to include older generations after truncation or rewriting.
- `--verify` checks matched current prefixes. Newer bytes can remain unindexed. If indexing is interrupted, rerun it to resume from committed data. Retry search if the checkpoint changes while reading context.
- Search returns metadata, including sensitive paths. It omits payloads and native call IDs. Opening an existing v2 store builds the reverse lookup index once from stored links without rereading the original files. [Index retention and cleanup](../README.md#check-coverage-and-retention).
