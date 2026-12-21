# Provider adapter contract

Implemented 13 November 2026. Adapters are compiled-in Go implementations. There is no public plugin ABI, remote protocol, or process-control API. Claude, Codex and Rovo support recursive discovery. The dashboard and Mac companion include both Rovo stores by default. For directory inspection or following, select Rovo explicitly. Copilot CLI supports [explicit session-state directory observation](directory-observation.md#copilot-cli-directory-discovery) and individual files. [Grok Build](grok.md) supports explicit files only.

## Boundaries

`internal/observe/adapters.go` registers each descriptor, decoder factory, and optional snapshot validator. `agentview adapters` prints the registry's capabilities. File inspection uses the registry. Directory/dashboard support additionally needs a discovery rule, root selection, and acquisition-specific presentation.

Acquisition and interpretation are separate:

- `SourceReader` supplies bounded source records, diagnostics, and positions. JSONL uses `Reader`; replacement documents use `SnapshotReader`.
- Each decoder implements `Decode`, `Context`, and `Reset` and owns native session context for one attachment. A new normalizer gets independent state.
- `Normalizer` adds shared provenance, observation time, adapter version, capture mode, scoped session keys, and occurrence identities.
- The CLI selects a registered adapter and reader, then follows the same observation loop for every provider. It owns no native agent process.

The current providers are Claude transcript JSONL, Codex rollout JSONL, Copilot CLI disk event JSONL, Grok Build updates JSONL, and Rovo Dev CLI session-context snapshots. Source evidence is tracked in [provider-format-evidence.md](provider-format-evidence.md) and the current validation levels are summarized in the [README](../README.md).

## Identity and provenance

Native `session_id` remains unmodified. `session_key` is a SHA-256 namespace of provider, selected scope, and native session ID. The default scope is `local`; callers combining hosts/accounts must choose distinct stable `--scope` values. A missing native identity stays missing. Session identity is independent of source-file identity; changing a selected file need not imply a different native session.

Occurrence IDs include provider, scope, source path, generation, record position, projected-event index, raw record digest, and event kind. Snapshots also include the revision. These IDs identify observations, not semantic deduplication or durable restart checkpoints. There is no persistent ID migration contract yet.

`source.kind` discriminates positions. JSONL carries byte offsets. Snapshots carry a full-document revision hash and revision-local part index; snapshot JSON omits byte offsets. Native timestamps and observation timestamps remain distinct. File evidence always leaves `execution_state` unknown.

Copilot's envelope event ID, message ID, optional native agent ID, and optional checkpoint-replay flag remain distinct. A checkpointed physical row can replay earlier activity. Neither an agent ID nor a record-parent ID automatically establishes a subagent tree.

## Copilot CLI session metadata

For a selected `events.jsonl` file, the Copilot adapter exposes the recorded working directory as `working_directory` and the selected model as `agent_context.model`. Both are visible in metadata-only output. Treat paths as sensitive when sharing traces. Model selection describes session configuration and cannot establish which model answered an individual request.

- [Start](https://github.com/github/copilot-sdk/blob/540dc4e1ccd4aa174e7602465099a2aa93fab176/nodejs/src/generated/session-events.ts#L2442-L2556) and [resume](https://github.com/github/copilot-sdk/blob/540dc4e1ccd4aa174e7602465099a2aa93fab176/nodejs/src/generated/session-events.ts#L2643-L2716) read `data.context.cwd` and `data.selectedModel` independently. Each replaces prior values. Missing, malformed, blank or control-bearing values stay unknown. Paths are limited to 4,096 bytes and model names to 256 bytes.
- [Context changes](https://github.com/github/copilot-sdk/blob/540dc4e1ccd4aa174e7602465099a2aa93fab176/nodejs/src/generated/session-events.ts#L5107-L5142) use `data.cwd`. [Model changes and deselection](https://github.com/github/copilot-sdk/blob/540dc4e1ccd4aa174e7602465099a2aa93fab176/nodejs/src/generated/session-events.ts#L3433-L3602) use `data.newModel` or clear the selection. These updates affect subsequent root events.
- [Child events](https://docs.github.com/en/copilot/how-tos/copilot-sdk/features/streaming-events) carry `agentId` in the same log. The adapter keeps root settings off those events and ignores child changes to root configuration.

### Interleaved Copilot calls

Try the synthetic example with `./bin/agentview inspect --agent copilot --file testdata/copilot-interleaved.synthetic.jsonl --format jsonl`. The main agent and a reviewer both use the call ID `same`. The reviewer's failed `view` and the parent's successful `task` retain different request occurrences. A second child speaks between the parent's result and reply without consuming the parent's `preceding_calls`.

- Copilot adapter 0.3.0 uses the [event envelope and tool fields](https://docs.github.com/en/copilot/how-tos/copilot-sdk/features/streaming-events) within one selected source generation. An absent `agentId` denotes a root or session event. An explicit invalid identity or a legacy `parentToolCallId` without `agentId` leaves a diagnostic gap. Identifiers are case-sensitive, at most 4,096 bytes, and must be nonblank strings without surrounding whitespace, control or replacement characters.
- Pairing requires a known session, the same participant and an exact `toolCallId`. An execution start can corroborate a request. It cannot substitute for one. Conflicting names, repeated starts, incompatible recorded turns or reused IDs prevent pairing. A start or resume interrupts open pairs and pending follow-ups across the file. Previously used IDs remain known within that reader. A fresh source generation resets the reader.
- Only paired results can precede the next assistant message from the same participant. A user message or turn boundary ends that participant's window. Checkpoints and unreadable or unsupported records interrupt all windows. The pairing cache and follow-up queue each hold at most 128 entries across participants and share the evidence budget. Chronology cannot prove a response used a result.
- `subagent.started`, `subagent.completed` and `subagent.failed` retain the delegation call ID as lifecycle evidence. They cannot substitute for the tool result or establish a child ID from a display name. Their payloads stay private even in content mode. Validation uses synthetic disk records, without a native compatibility claim.


Coverage follows the pinned SDK schema and synthetic fixtures. Native CLI version compatibility remains unverified.

## Snapshot semantics

Rovo tool results preserve explicitly recorded `success`, `failed`, and `denied` values in `outcome.native_status`, with `outcome.basis: "native_outcome"`. The normalized `outcome.status` remains `success` or `failure`; both `failed` and `denied` retain `is_error: true` for existing consumers. Missing or null native outcomes produce `outcome.status: "unknown"` with no `native_status` or `is_error` field. Result text and library defaults do not establish an outcome. This evidence is available in metadata-only output and does not establish whether a process ran or the overall task succeeded.

A valid changed snapshot emits `snapshot.updated`, followed by the supported projection of that revision. Consumers replace the previous snapshot projection rather than append the contents as newly executed actions. An empty valid history explicitly clears the projected history. Pruning is a replacement, not evidence that previously executed tools were undone.

The reader suppresses identical bytes across repeated reads and inode replacements. It checks bounded reads, regular-file policy, metadata stability, JSON validity, and the registered provider's schema validator before advancing the accepted revision. Invalid or unsupported replacements keep the last accepted revision; diagnostics carry no raw contents. Recovery of the same accepted bytes does not replay the projection. Unknown future part kinds remain explicit unsupported records; invalid shapes of known supported parts reject the snapshot.

Memory/input size is bounded by `--max-record-bytes` (default 1 MiB, maximum 16 MiB). The default output remains a boundary, the first 254 parts, and an omission diagnostic when necessary; ignored system/thinking parts count toward this legacy bound. **This default is partial prefix coverage: long histories may omit their newest messages.**

Rovo adapter 0.2.0 adds opt-in `NormalizerOptions.SnapshotWindow`, exposed by `--snapshot-window first|recent`, `--snapshot-limit 1..254`, and inspection-only `--snapshot-cursor`. Windows exclude system/thinking parts before counting the limit; unknown/unsupported parts count toward the limit and remain diagnostics. Every selected part retains its original zero-based `source.item_index`. Snapshot occurrence/outline identities use that physical position, so overlapping selections of the same revision do not create different identities or collide across pages. The legacy prefix's position-derived identities remain unchanged.

The `snapshot.updated` boundary carries `snapshot_coverage`: total physical parts, excluded private parts, returned parts, the physical `[start_index, end_index_exclusive)` range, and omitted counts before/after the window. Omitted counts count non-private parts only. Private parts may lie inside that physical range; they never appear as payloads. An empty selection has an empty range at the end of the document and still emits a replacement boundary. Each selection has at most 254 projected parts plus one boundary; the whole-document byte bound still applies before selection. Each read parses/validates the complete document, so paging is not a constant-cost seek into a large file.

Opaque cursors encode a version, provider/scope/path hash, full-document revision, direction, position, and original page size. They require no server-side transcript cache. They are navigation tokens, not authorization or native agent identities. A cursor for another source/scope or a changed/pruned revision yields `snapshot.cursor_stale` without page contents; invalid positions yield `snapshot.cursor_invalid`. CLI inspection exits 1 for a rejected/unavailable page and 2 for malformed options/cursors. Identical bytes at the same selected source remain compatible, including after inode replacement. Changing page size requires a fresh window. Cursors are not durable restart checkpoints.

Correlation sees only the selected window. Requests/results across page boundaries are not silently joined; missing request evidence is exposed in `correlation` and `evidence_gap`, and coverage declares `pairing_scope: "selected_window"`. No hidden page warming captures private content or reconstructs whole-session execution. Follow mode recalculates the selected window on each accepted revision and preserves the normal replacement/last-good-snapshot semantics. Claude/Codex JSONL paging is unchanged. The reader's identity/size/modification-time checks are not a filesystem transaction and cannot detect every concurrent rewrite or intermediate save.

## Extending the registry

1. Establish a primary-source format contract, a pinned schema/version, and explicitly authorized native samples where feasible. CLI transport output is not automatically its persisted history format.
2. Choose an existing source reader or add a separately tested bounded reader. A new snapshot provider supplies validation before revision acceptance.
3. Implement a decoder in its own file and register its descriptor/factory. Declare partial/unknown/unavailable capabilities accurately; do not manufacture process state, native IDs, or subagent relationships.
4. Add original synthetic fixtures, table-driven conformance cases, and process tests against the actual built CLI. Include metadata-only behavior, reasoning exclusion, unknown fields/types, source replacement/recovery, and observer exit while the producer continues.
5. Run `make ci`. Perform a separate native history/live test before upgrading the compatibility claim. Record access, authentication, storage, or version blockers as non-passes.

The existing Go interface and versioned event envelope are sufficient for in-process adapters. If remote collectors or independently distributed adapters become necessary, a transport can be specified around the observation contract then. Observation and any future agent-control capability must remain separate interfaces.
