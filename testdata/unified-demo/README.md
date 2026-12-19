# One investigation, two native sessions

These original, synthetic records show a Codex test failure and a Claude Code review in one recorded workflow. They require no agent account. From the repository root, after `make build`, run

```sh
CODEX_HOME="$PWD/testdata/unified-demo/codex" \
CLAUDE_CONFIG_DIR="$PWD/testdata/unified-demo/claude" \
./bin/agentview serve --include-content --listen 127.0.0.1:0
```

Choose **All history** to see both transcripts. AgentView reads the files without executing the recorded tools. The trace in [workflow.json](workflow.json) declares the reviewer as a child of the build investigation.

Both sessions use the same tool call ID, `call-01`. The trace pairs each call with its native source through the example's `agentview.source` attribute and `gen_ai.conversation.id`. Codex reports an exit code of 1 for the test. Claude's successful file read reveals a return value of 500 nanoseconds instead of 500 milliseconds. The final response recommends a change. There is no recorded rerun to verify it.
