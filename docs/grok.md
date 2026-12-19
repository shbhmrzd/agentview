# Inspect a Grok Build transcript

Use the experimental `grok` adapter with a selected [Grok Build session file](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-pager/docs/user-guide/17-sessions.md). Look under `$GROK_HOME/sessions/<workspace>/<session-id>/updates.jsonl`, with `~/.grok` as the usual home. You can try the synthetic example first.

```sh
./bin/agentview inspect --agent grok --file testdata/grok.synthetic.jsonl --format jsonl
./bin/agentview inspect --agent grok --file /absolute/path/to/updates.jsonl --format jsonl --include-content
./bin/agentview follow --agent grok --file /absolute/path/to/updates.jsonl --format jsonl
```

Only the supplied file is read. Following starts with its existing history. No Grok login, agent process or sidecar is required. Discovery, dashboard and durable indexing are unavailable for Grok. Metadata can include local paths and native IDs. Enable content only when you can safely display prompts, commands and results.

## Read the evidence

- User and assistant text arrives as separate chunks. A chunk may be part of a longer message. Thought chunks, annotated text, fork and resume context wrappers, raw outputs and non-text attachments stay outside the content projection.
- Look for `tool.requested`, then compare `tool_call_id` on subsequent `tool.updated` rows. A progress update supplies no outcome. Only an explicit `completed` or `failed` status on a tool update produces `tool.result`. These are the recorded tool statuses. They cannot establish the success of the larger task. A standalone terminal `tool_call` remains unsupported.
- Check `correlation.status` on a result. A paired request uses the current session and native call ID in the same reader generation. Gaps, duplicate IDs and missing requests can prevent pairing. A later duplicate does not rewrite previously emitted rows. A following assistant chunk records chronology only.
- Tool names come from version 1 canonical tool metadata. Display titles can contain sensitive arguments. The optional input projection includes only a command for an execution tool or a path for a read tool. Other fields cause `content_clipped`. A result can display a single unannotated text block only when paired with a unique visible request. Private thinking and planning calls still reserve their IDs. Orphaned, ambiguous and duplicate results retain their reported status with text withheld. Check `content_captured` on each record.
- `turn.ended` can report per-prompt counters with `usage_basis` of `grok_prompt_totals` or `grok_prompt_partial`. Input already includes cached tokens. Missing values stay absent. The ACP `usage_update` detail describes context occupancy separately. No bill or session-wide total is computed.

## History and ownership

AgentView shows the physical append log. [Grok can rewind or fork a conversation](https://docs.grok.com/build/features/sessions). A `record.rewind` marker breaks pairing and records the target prompt index. Earlier records may belong to a discarded branch. AgentView does not reconstruct the active branch.

A [fork copy](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-shell/src/session/storage/jsonl/copy.rs#L169-L196) can [replace the session ID](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-shell/src/session/storage/jsonl/mod.rs#L1150-L1165) and write time while retaining [event IDs from another session](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-shell-base/src/util/event_id.rs#L1-L22). Such records appear as `record.origin_mismatch` with payloads omitted. An [explicit replay flag](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-shell/src/session/acp_session_impl/updates.rs#L425-L453) produces `record.replay` and breaks pairing. Older or unrecognized IDs carry an origin gap. The envelope timestamp describes a disk write in Unix seconds. Neither timestamps nor matching session IDs prove new execution.

## Validation

The [synthetic fixture](../testdata/grok.synthetic.jsonl) was checked against the [disk envelope](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-shell/src/session/storage/mod.rs#L718-L749), the [locked ACP dependencies](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/Cargo.lock#L43-L64), [ACP schema 0.11.4](https://github.com/agentclientprotocol/agent-client-protocol/blob/e931357254ff44573294d5cee214a269e0cd6c54/schema/schema.unstable.json), [canonical tool metadata](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-tools/schema/tool_meta.schema.json) and [Grok extension types](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-shell/src/extensions/notification.rs#L1124-L1146). All eight ACP notifications validated against the schema. The extension row follows the pinned Rust type. No native installation was tested. Unknown shapes remain diagnostics.
