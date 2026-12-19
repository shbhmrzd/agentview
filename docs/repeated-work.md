# Investigate repeated requests

Suppose the agent runs `go test ./...` twice. A failed test followed by an edit and a successful run could be a useful verification step. A test launched before the first result arrived could be parallel work.

1. Start AgentView with `--include-content` to compare arguments locally. Pick a session and select **Repeated work** beside **Metrics**. The panel reads unfiltered history independently of your current filters.
2. Choose a repeated tool on the left. Select an occurrence and open **Request**, **Result** or **Following reply**. Open **Record provenance** to check the call ID and position in the source.
3. Select a later occurrence. Use **Intervening events** to inspect the messages, edits or context changes between the two requests. Event numbers refer to this read.
4. Select a compaction under **Context changes**. Use **Previous event** and **Next event** to examine nearby activity. A partial marker identifies only a header. Neither a marker nor an observed change in behavior establishes what context remained available.
5. Use **Reload findings** to include newly recorded activity. **Cancel read** or close the panel to stop loading. The original History filters stay in place.

A **possible retry** means a matching request appeared after a paired failure. It is a hypothesis. Current adapters do not identify individual retries. A matching command alone cannot establish intent, a loop or waste. A linked reply follows one or more results in recording order. It does not establish that the agent used any particular result.

## What can match

The tool name and full decoded argument text must be identical. Changes to quoting, whitespace, key order, a file offset or any other argument produce separate requests. Identical text can operate on a different environment or a changed file. Only a result linked to the original request by the normalizer can supply an outcome. Reused call IDs, missing pairs and absent replies leave evidence gaps.

Hidden, empty, clipped and partial arguments are excluded. Metadata-only mode still exposes recorded compaction markers. The analysis keeps evidence in memory until you reload or close the panel.

## Coverage

The panel reads up to 25 chronological history pages from the beginning of the file, with up to 200 events per page. It retains whole pages up to 16,777,216 characters of serialized events. For a saved snapshot it reads only the latest available window, which can include replayed work. Unsupported records and later pages can contain more evidence.

Matching accepts up to 262,144 characters per argument and 8,388,608 argument characters in total. Previews show up to 32,768 characters. These limits count UTF-16 code units. Check **Metrics** for source-level usage and [the debugging guide](debugging.md) for full-session searches.
