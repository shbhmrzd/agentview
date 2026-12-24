# AgentView Desktop for macOS

The menu bar companion discovers Claude Code, Codex and Rovo sessions on this Mac. Click a recent failure to open its source in a dedicated Mac window. Your agents stay independent.

## Build and open

Use a Mac running macOS 13 or later, Xcode command line tools with Swift 5.9 or later, Go (see [go.mod](../go.mod)) and Make. Run these commands from a checkout of this version.

```sh
make desktop
open bin/AgentView.app
```

This builds for the current Mac with a bundled observer. No separate server or CLI installation is needed. To keep it in Applications, quit the preview and drag `bin/AgentView.app` into your personal Applications folder in Finder. The bundle is signed locally for development. There is no notarized Mac download or automatic updater in this preview.

## Use it during a coding session

1. Look for the waveform icon in the menu bar. An hourglass appears during startup. A warning triangle indicates incomplete coverage or a connection problem. The app does not add a Dock window.
2. Use Claude Code or Codex as usual. Open the menu to see the latest readings. **Open Dashboard** shows the full inventory, including sources outside the recent window. Select **Rovo → All history** to find saved Rovo snapshots by session ID.
3. Choose a failure to see **Counted failures** for the exact source, including a worker. For example, if a worker's test failed, inspect its history and check for a later successful result before deciding to rerun it. Switch to **All events** for the surrounding events.
4. If a shortcut has expired, reopen the menu for the latest list. To reconnect after a provider directory becomes available, choose **Restart Observer**. This gives the dashboard a new address. Open it again from the menu.
5. **Quit AgentView** stops the companion and its private observer. It leaves your coding agents, their files, and any separately started AgentView server alone.

### Work in the dashboard window

Choose **Open Dashboard** to bring the window forward. Use **Inbox** (⌘I) to return to your findings and ⌘W to close the window while the observer keeps running. A failure shortcut opens a fresh view of the selected source in the same window. Restarting the observer closes the old view and invalidates its links.

The window uses WebKit with temporary website data. Choose **Open Dashboard in Browser** from the menu bar for a separate browser tab. The window and the browser use the same local metadata-only observer. Trace Explorer opens separately in your browser.

### Open a session by ID

Choose **Open Session by ID…** in the Mac menu and paste the exact ID or a session link. From Terminal, use either form below. Replace `SESSION_ID` with the complete ID.

```sh
open 'agentview://session/rovo/SESSION_ID'
open 'agentview://session/SESSION_ID'
```

The link launches AgentView or brings its existing window forward. While indexing, the dashboard shows progress. A provider link waits only for that provider’s folders. An ID alone waits for all providers. Selecting another session cancels the lookup. Use `rovo`, `claude`, `codex` or `copilot` to narrow the lookup to a provider the observer watches. IDs are case-sensitive, up to 512 ASCII letters, digits, periods, underscores and hyphens. Links accept no query or fragment. For other IDs use **Commands** (⌘K).

If multiple files match, choose the source in **All sources**. A missing match leaves the detail panel empty. Links open History in metadata mode. **Reveal session content** still needs separate confirmation. Session links contain the ID itself, so keep them out of public tickets and shared shell history.

### Reveal session content

1. Select a watched Claude Code, Codex or Rovo session in the Mac window. For delegated work, select the specific agent first.
2. Choose **Reveal session content**. Check the provider and session ID in the Mac confirmation, then choose **Reveal**. Messages and commands may contain credentials or private information. Cancel is the default.
3. With a Claude Code or Codex tool inspector open, Reveal looks up that call across the approved file. Close the inspector first to browse recent events. Rovo highlights the inspected result when it is unique on the current page. Use **Earlier events** for older calls. Choose **Messages** to read the conversation or **Tool activity** to investigate a failure. On a recorded result, expand **Matched input payload** to check the command. A missing match means this read could not confirm the link.
4. **Earlier events** replaces the current page. Choose **Hide content** or press Escape to return to the trace. Reopen and confirm to read the latest page again.

The private view lasts up to five minutes from approval. Paging does not extend the timer. Closing the window, changing sources or losing the observer clears the view. Kept tabs, exports, notifications and the inbox do not receive the revealed text. A browser tab opened from the menu cannot use this feature.

This is a snapshot of one source. Claude Code and Codex show up to 100 messages and tool events per page. Approved reads stream up to 512 MiB and 250,000 normalized events per file. The private view reports when a read exceeds a limit, the source changes or the history reader is busy. Records over 1 MiB are skipped, so context and matches may be incomplete. Rovo uses windows of up to 120 parts in one saved revision. Results can only match inputs within that Rovo window. Each displayed excerpt is limited to 8 KiB and the entire response to 2 MiB. An input from outside the page may have a shorter excerpt.

For a growing JSONL file the initial view stops at the last observed record. Newly appended data stays outside that view. Reopen for the latest records. If the file is rewritten or changes between pages, wait for the observer to catch up and reopen. For larger histories, use a separate local dashboard with `agentview serve --include-content`. That option allows access across its configured sources.

### Keep investigations open

Choose **+ Keep tab** for the current source and view, up to nine tabs. Switch with ⌘1 through ⌘9, or choose a tab. Use × to forget it. Closing a tab leaves the agent and transcript alone. **Commands** (⌘K) searches actions, projects and session IDs across all history. Use ↑ and ↓ to choose, Return to open and Escape to dismiss.

The Mac app saves opaque source references, the active tab and each view (History, Live, Agent tree or Metrics) in local preferences. Tabs return to the current data for that source. They do not save event positions, searches, filters, prompts, paths, access tokens or tool output. A missing source stays labeled **Unavailable** until discovered. A failure shortcut takes precedence over the previous selection.

Browser tabs keep separate workspace lists in session storage. Use **Commands** or Ctrl+K where the browser allows it. Numbered shortcuts are for the Mac window.

### Inspect a tool alongside its trace

Choose **Inspect** on a tool call or result. On a wide window, the inspector temporarily replaces the session list and highlights both sides of a confirmed pair. Smaller windows use a focused dialog. Use ← and → while focused inside the inspector to move between visible calls, and Escape to return to the trace.

The inspector works within the current view. It uses the recorded request reference and call ID. It can also show a retained request excerpt from another page. **Single record** means the other side could not be confirmed here. Clear the filter or check other pages before concluding a result is missing. The recorded gap measures time between events and can include scheduling or other work.

The Mac inspector shows metadata and provenance. Use [Reveal session content](#reveal-session-content) for a temporary read. For inputs and outputs inside the inspector itself, start `agentview serve --include-content` and use **Inspect** in that local browser dashboard.

### Read a failure in context

**Counted failures** opens the source’s history in file order. The summary shows the number of failures indexed when you opened the search and the last one in source order. The first page may contain earlier failures. Use the page controls to continue. If the source changes, refresh history before drawing conclusions.

For a failed tool, check the recorded time, exit code or error flag and whether AgentView matched a request. Expand the row to inspect the available evidence. Two calls can share a timestamp. A later success can belong to a different request. Choose **What happened next** to compare attempts and inspect later handoffs. The companion can show that exact recorded inputs matched without sending those inputs to the browser. Comparison tags apply only to that read. A later successful tool call alone cannot verify the task.

To check completion statements or open confirmed child links, use a separate content-enabled dashboard. See [Follow a failure](debugging.md#follow-a-failure) for examples and limits.

## Investigation Inbox

![The investigation inbox showing a Codex worker’s tool failure, two Claude Code findings, and guidance for checking the request and retry](images/desktop-inbox.png)

*Synthetic sessions in dark mode. The inbox follows the Mac’s appearance.*

Open **Investigation Inbox** from the menu bar. Each Claude Code or Codex source contributes its most recent recorded failure in source order. A worker can have its own row. The inbox keeps up to 200 sources over a rolling seven days, including history found when you open the app. The menu's 24-hour count remains separate.

- Filter by provider or failure category and use ↑ and ↓ to move between findings. **Worker** indicates a recorded parent relationship. The absence of this label does not establish that the agent was a parent.
- Use **What to check** for guidance specific to the kind of failure. Choose **Open Failure History** (⌘O) to inspect the source’s counted failures in the dashboard window. The short reference identifies the recorded failure. Look for a later successful retry before deciding what to run.
- Choose **Mark Reviewed** (⌘Return) to move a finding to **Reviewed**. **Reopen** moves it back. Another failure in the same source replaces the entry and returns it to **To review**, even if its timestamp is identical. If the selected finding changes while you’re reading, choose **Show Latest Failure** to inspect its replacement.
- The observer samples the latest failure per source. Several failures between updates can produce one row. Missing, invalid and future timestamps are excluded. The footer reports gaps such as sources still indexing or over the limit.
- Closing the window leaves the observer running. If the app restarts, it reconnects saved findings to fresh links. A missing or changed source can leave an older entry without a usable link. You can still review it.

### Review once across the Mac app and browser

1. Choose a finding in **Investigation Inbox** and press ⌘O. In **Counted failures**, look for **Mac inbox · Latest failure**. The action applies to the latest recorded failure for this source, even when the page shows older events.
2. Choose **Mark reviewed**. The finding moves to **Reviewed** in the inbox. Open **Needs attention** in the same dashboard or choose **Open Dashboard in Browser** from the menu. The saved decision appears there on the next refresh.
3. Choose **Reopen** from either view to return the finding to **To review**. Review decisions survive restarts. The next failure from the same source starts unreviewed, even if it has the same timestamp.

Only findings currently available in the Mac inbox are shared. **This tab only** means the mark clears on reload. Standalone `agentview serve` dashboards keep all reviews local to the page. If the app cannot confirm a change, check the inbox before retrying. An old tab cannot review a replacement failure.

Reviewing a finding acknowledges it. The transcript and the recorded outcome stay unchanged.

### Local storage

The app stores `~/Library/Application Support/AgentView/inbox.json` with user-only file permissions. It contains opaque source and finding references, provider, category, worker flag, time and review state. These can still reveal activity patterns. No session names, file paths, text, tool arguments, browser links or access tokens are saved in this file.

If saving fails, the inbox warns you. Fix the access or disk problem and choose **Retry Save**. An unreadable or incompatible inbox is left untouched. Restore it or move it aside before retrying. To reset reviews, quit the app and move this file elsewhere. Starting the app again can rediscover recent failures from existing transcripts.

## Optional failure notifications

Choose **Enable Failure Notifications…** in the menu and allow alerts in macOS. Notifications start off. If access is denied, allow AgentView under **System Settings → Notifications** and choose **Retry** in the menu. The inbox works even when alerts are off.

- An alert says **New failure recorded**. It omits project, provider, command, result and session details. macOS receives an opaque finding reference. Focus and system settings can silence banners.
- Click the alert or choose **Inspect Failure** to open the source’s failure history. **Mark Reviewed** moves that finding to **Reviewed**. If the app has to start, it waits up to three minutes for a matching finding. An expired, replaced or unavailable finding cannot redirect the action to a newer one.
- Only newly observed failures appended to watched files in the last five minutes qualify, after the inbox saves them. History scans, newly discovered file contents and rereads stay silent. During a burst, the app sends at most one alert every 30 seconds, starting with the newest eligible finding in an update. Check the inbox for the rest.
- Choose **Turn Off Failure Notifications** to stop alerts and clear AgentView notifications from Notification Center. The app remembers your choice on this Mac.

## Understand the count

- The source total includes Rovo snapshots. Failure counts, inbox entries and alerts cover Claude Code and Codex only. A saved Rovo snapshot can contain replayed or pruned history.
- Each eligible source file contributes at most one item. The number counts sources whose last recorded tool, hook or API failure in source order is dated within the past 24 hours. A later success does not erase the failure. AgentView cannot infer whether an agent process is running.
- The menu shows up to five recent entries. The short reference distinguishes entries without printing a session name or path. Missing, invalid and future failure times are excluded from the count. Source timestamps depend on the writer's clock.
- **Needs attention** groups conversations and tracks each source separately. The menu counts individual sources independently, so its number can differ. A zero count only describes observed evidence.
- The menu receives a fresh reading about every three seconds. An open menu keeps its destinations stable. Reopen it to refresh. The dashboard checks the shortcut against its first inventory. Replacement, a newer failure or restarting the observer can invalidate the shortcut. History is read separately when opened, so the link does not freeze a transcript.

## Local access and privacy

Default sources are `~/.codex/sessions`, `~/.claude/projects`, `~/.rovo/sessions` and `~/.rovodev/sessions`. Missing Rovo folders are checked automatically and do not trigger a coverage warning on their own. The observer respects `CODEX_HOME` and `CLAUDE_CONFIG_DIR` inherited by the app. Finder may not inherit your terminal environment. For custom roots or other providers use [the CLI dashboard](dashboard.md).

The app starts the bundled Go observer on a random loopback port. It reads transcripts locally in metadata-only mode. The menu receives aggregate counts, provider, failure category, time, opaque navigation references and the private dashboard address through a pipe. The pipe also supplies a separate per-launch key used by the native app for approved reads. This key stays out of the dashboard URL and page. The dashboard can show local metadata such as project names, session IDs and paths. Keep the launch link private. The access token is in the URL fragment, which the dashboard removes on load.

A temporary read does not enable global content capture. The companion does not configure login items or upload session data.

## Test the bundle

`make test-desktop` builds and checks the app signature, exercises the Swift feed, inbox storage and simulated notification actions and runs the bundled observer against temporary synthetic sessions. It does not open a window or call a model. This check also runs in the macOS CI job. On a Mac with an active graphical session, run `AGENTVIEW_WEBKIT_TESTS=1 sh scripts/build-macos.sh --test` to exercise the real window, failure shortcut and review controls against a temporary profile. The regular Go integration suite covers the private stream, and the browser suite checks navigation and stale links.
