# AgentView Desktop for macOS

The menu bar companion follows saved Claude Code and Codex sessions on this Mac. Click a recent failure to open its source in the existing browser dashboard. Your agents stay independent.

## Build and open

Use a Mac running macOS 13 or later, Xcode command line tools with Swift 5.9 or later, Go (see [go.mod](../go.mod)) and Make. Run these commands from a checkout of this version.

```sh
make desktop
open bin/AgentView.app
```

This builds for the current Mac with a bundled observer. No separate server or CLI installation is needed. To keep it in Applications, quit the preview and drag `bin/AgentView.app` into your personal Applications folder in Finder. The bundle is signed locally for development. There is no notarized Mac download or automatic updater in this preview.

## Use it during a coding session

1. Look for the waveform icon in the menu bar. An hourglass appears during startup. A warning triangle indicates incomplete coverage or a connection problem. The app does not add a Dock window.
2. Use Claude Code or Codex as usual. Open the menu to see the latest readings. **Open Dashboard** shows the full inventory, including sources outside the recent window.
3. Choose a failure to see **Counted failures** for the exact source, including a worker. For example, if a worker's test failed, inspect its history and check for a later successful result before deciding to rerun it. Switch to **All events** for the surrounding events.
4. If a shortcut has expired, reopen the menu for the latest list. To reconnect after a provider directory becomes available, choose **Restart Observer**. This gives the dashboard a new address. Open it again from the menu.
5. **Quit AgentView** stops the companion and its private observer. It leaves your coding agents, their files, and any separately started AgentView server alone.

## Understand the count

- Each source file contributes at most one item. The number counts sources whose last recorded tool, hook or API failure in source order is dated within the past 24 hours. A later success does not erase the failure. AgentView cannot infer whether an agent process is running.
- The menu shows up to five recent entries. The short reference distinguishes entries without printing a session name or path. Missing, invalid and future failure times are excluded from the count. Source timestamps depend on the writer's clock.
- **Needs attention** groups conversations and has tab-local review state. The menu counts individual sources independently, so its number can differ. A zero count only describes observed evidence.
- The menu receives a fresh reading about every three seconds. An open menu keeps its destinations stable. Reopen it to refresh. The browser checks the shortcut against its first inventory. Replacement, a newer failure or restarting the observer can invalidate the shortcut. History is read separately when opened, so the link does not freeze a transcript.

## Local access and privacy

Default sources are `~/.codex/sessions` and `~/.claude/projects`. The observer respects `CODEX_HOME` and `CLAUDE_CONFIG_DIR` inherited by the app. Finder may not inherit your terminal environment. For custom roots or other providers use [the CLI dashboard](dashboard.md).

The app starts the bundled Go observer on a random loopback port. It reads transcripts locally in metadata-only mode. The menu receives aggregate counts, provider, failure category, time, opaque navigation references and the private dashboard address through a pipe. The browser dashboard can show local metadata such as project names, session IDs and paths. Keep the launch link private. The access token is in the URL fragment, which the dashboard removes on load.

For message text, payloads or verification, use a separate, explicit `agentview serve --include-content` session. The companion does not enable content capture, configure login items, send notifications or upload session data.

## Test the bundle

`make test-desktop` builds and checks the app signature, exercises the Swift feed and runs the bundled observer against temporary synthetic sessions. It does not open a window or call a model. This check also runs in the macOS CI job. The regular Go integration suite covers the private stream, and the browser suite checks navigation and stale links.
