import AppKit
import SwiftUI

@MainActor
final class InboxWindow {
    private let window: NSWindow

    init(inbox: InvestigationInbox, open: @escaping (String) -> Void) {
        let host = NSHostingController(rootView: InboxView(inbox: inbox, open: open))
        window = InboxPanel(contentViewController: host)
        window.title = "AgentView · Investigation Inbox"
        window.styleMask = [.titled, .closable, .miniaturizable, .resizable]
        window.isReleasedWhenClosed = false
        window.setContentSize(NSSize(width: 870, height: 560))
        window.center()
    }

    func show() {
        if window.isMiniaturized { window.deminiaturize(nil) }
        NSApp.activate(ignoringOtherApps: true)
        window.makeKeyAndOrderFront(nil)
    }
}

// The companion has no application menu to provide the usual Close shortcut.
private final class InboxPanel: NSWindow {
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if event.modifierFlags.intersection(.deviceIndependentFlagsMask) == .command,
           event.charactersIgnoringModifiers == "w" {
            performClose(nil)
            return true
        }
        return super.performKeyEquivalent(with: event)
    }
}

struct InboxFilter: Equatable {
    typealias Provider = Snapshot.Finding.Provider
    typealias Kind = Snapshot.Finding.Kind

    var reviewed = false
    var provider: Provider?
    var kind: Kind?

    var active: Bool { provider != nil || kind != nil }
    func rows(_ entries: [InboxEntry]) -> [InboxEntry] {
        entries.filter {
            reviewed == $0.reviewed && (provider == nil || provider == $0.agent)
                && (kind == nil || kind == $0.kind)
        }
    }

    // During a refresh keep the selection pinned to the exact evidence.
    // A changed source can be inspected only through an explicit new choice.
    func replacement(for entry: InboxEntry, in entries: [InboxEntry]) -> InboxEntry? {
        entries.first { $0.source == entry.source && $0.id != entry.id }
    }
}

@MainActor
private struct InboxView: View {
    @ObservedObject var inbox: InvestigationInbox
    let open: (String) -> Void
    @State private var filter = InboxFilter()
    @State private var selected: InboxEntry?
    @FocusState private var listFocused: Bool

    private var visible: [InboxEntry] { filter.rows(inbox.entries) }

    var body: some View {
        VStack(spacing: 0) {
            toolbar
            if let warning = inbox.warning {
                HStack {
                    Label(warning, systemImage: "exclamationmark.triangle")
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer()
                    Button("Retry Save") { inbox.retrySave() }
                }
                .padding(.horizontal, 16).padding(.vertical, 10)
                .background(.orange.opacity(0.12))
            }
            Divider()
            content
            Divider()
            HStack {
                Label(inbox.status, systemImage: "waveform.path.ecg")
                Spacer()
                Text("Local to this Mac  ·  Review doesn’t confirm a fix")
            }
            .font(.callout).foregroundStyle(.secondary)
            .padding(.horizontal, 18).padding(.vertical, 11)
        }
        .frame(minWidth: 780, minHeight: 480)
        .onAppear { if selected == nil { selectFirst() } }
        .onChange(of: filter) { _ in
            if !visible.contains(where: { $0.id == selected?.id }) { selectFirst() }
        }
        .onChange(of: inbox.entries) { _ in
            if selected == nil { selectFirst() }
        }
    }

    private func selectFirst() {
        selected = visible.first
        listFocused = true
    }

    private var toolbar: some View {
        let pending = inbox.pending.count
        return HStack(spacing: 10) {
            Picker("Review status", selection: $filter.reviewed) {
                Text("To review · \(pending)").tag(false)
                Text("Reviewed · \(inbox.entries.count - pending)").tag(true)
            }
            .pickerStyle(.segmented).labelsHidden()
            .frame(width: 278)
            Spacer()
            Image(systemName: "line.3.horizontal.decrease").foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Picker("Provider", selection: $filter.provider) {
                Text("All providers").tag(InboxFilter.Provider?.none)
                ForEach([InboxFilter.Provider.claude, .codex], id: \.self) { provider in
                    Text(provider.label).tag(Optional(provider))
                }
            }
            .labelsHidden().frame(width: 136)
            Picker("Failure category", selection: $filter.kind) {
                Text("All failures").tag(InboxFilter.Kind?.none)
                ForEach([InboxFilter.Kind.tool, .hook, .api, .other], id: \.self) { kind in
                    Text(kind == .other ? "Other failures" : kind.label).tag(Optional(kind))
                }
            }
            .labelsHidden().frame(width: 132)
            Button("Clear") { clearFilters() }
                .buttonStyle(.link).disabled(!filter.active)
        }
        .padding(.vertical, 14).padding(.horizontal, 18)
    }

    private func clearFilters() {
        filter = InboxFilter(reviewed: filter.reviewed)
    }

    private var content: some View {
        let rows = visible
        let selection = Binding<String?>(get: { selected?.id }, set: { id in
            if let entry = rows.first(where: { $0.id == id }) { selected = entry }
        })
        return HStack(spacing: 0) {
            VStack(spacing: 0) {
                HStack {
                    Text("\(rows.count) \(rows.count == 1 ? "source" : "sources")")
                    Spacer()
                    Text("Last 7 days  ·  Newest first")
                }
                .font(.callout).foregroundStyle(.secondary)
                .padding(.horizontal, 18).padding(.vertical, 12)
                List(rows, selection: selection) { entry in
                    InboxRow(entry: entry, available: inbox.available.contains(entry.id))
                        .tag(entry.id)
                }
                .listStyle(.sidebar).focused($listFocused)
            }
            .frame(minWidth: 304, idealWidth: 324, maxWidth: 370)
            .background(Color(nsColor: .controlBackgroundColor))
            Divider()
            Group {
                if let selected, let entry = rows.first(where: { $0.id == selected.id }) {
                    ScrollView { detail(entry) }
                } else if let selected {
                    changedSelection(selected)
                } else {
                    emptyState
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private var emptyState: some View {
        let reviewed = filter.reviewed
        return VStack(spacing: 12) {
            Image(systemName: filter.active ? "line.3.horizontal.decrease.circle" : (reviewed ? "checkmark.circle" : "tray"))
                .font(.system(size: 32)).foregroundStyle(.secondary).accessibilityHidden(true)
            if filter.active {
                Text("No matching findings").font(.title3.bold())
                Button("Clear Filters") { clearFilters() }
            } else {
                Text(reviewed ? "No reviewed findings" : "Nothing waiting for review").font(.title3.bold())
                Text(reviewed ? "Choose Mark Reviewed on a finding to move it here."
                    : "Recent failures from Claude Code and Codex appear here. Check observer coverage below.")
                    .foregroundStyle(.secondary)
            }
        }
        .multilineTextAlignment(.center).frame(maxWidth: 320).padding()
    }

    private func changedSelection(_ prior: InboxEntry) -> some View {
        let replacement = filter.replacement(for: prior, in: inbox.entries)
        return VStack(spacing: 12) {
            Image(systemName: "arrow.triangle.2.circlepath").font(.title).foregroundStyle(.secondary)
            Text("Finding changed").font(.title3.bold())
            if let current = inbox.entries.first(where: { $0.id == prior.id }),
               current.reviewed != filter.reviewed {
                Text(current.reviewed ? "This finding was marked reviewed." : "This finding was reopened.")
                Button(current.reviewed ? "Show Reviewed" : "Show To Review") {
                    filter = InboxFilter(reviewed: current.reviewed)
                    selected = current
                    listFocused = true
                }
            } else if let replacement {
                Text("This source now has a different failure. Your previous selection is no longer active.")
                Button("Show Latest Failure") {
                    filter = InboxFilter(reviewed: replacement.reviewed)
                    selected = replacement
                    listFocused = true
                }
            } else {
                Text("This finding left the current list. Select another finding to continue.")
                Button("Back to List") { selectFirst() }
            }
        }
        .multilineTextAlignment(.center).frame(maxWidth: 320).padding()
    }

    private func detail(_ entry: InboxEntry) -> some View {
        let available = inbox.available.contains(entry.id)
        return VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 9) {
                Label(entry.context, systemImage: entry.symbol)
                    .font(.headline)
                Spacer()
                Label(entry.reviewed ? "Reviewed" : "To review",
                      systemImage: entry.reviewed ? "checkmark.circle" : "circle.dotted")
                    .font(.callout.weight(.medium))
                    .padding(.horizontal, 10).padding(.vertical, 5)
                    .background((entry.reviewed ? Color.green : .orange).opacity(0.16), in: Capsule())
            }
            VStack(alignment: .leading, spacing: 7) {
                Text(entry.kind.label).font(.system(size: 26, weight: .semibold))
                HStack {
                    Text(entry.date.formatted(date: .abbreviated, time: .standard))
                    Text("·")
                    Text(entry.reference).monospaced().textSelection(.enabled)
                        .accessibilityLabel("Reference \(entry.reference)")
                }.foregroundStyle(.secondary)
            }
            HStack(spacing: 12) {
                Button { open(entry.id) } label: {
                    Label("Open Failure History", systemImage: "arrow.up.right")
                }
                .keyboardShortcut("o").buttonStyle(.borderedProminent)
                .disabled(!available)
                .help("Open recorded failures in the dashboard (⌘O)")
                Button(entry.reviewed ? "Reopen" : "Mark Reviewed") { move(entry) }
                    .keyboardShortcut(.return, modifiers: .command)
                    .help(entry.reviewed ? "Return to the review queue (⌘Return)" : "Move to Reviewed (⌘Return)")
            }
            .controlSize(.large)
            if !available {
                Label("History unavailable. This source may still be indexing, or it may have changed.",
                      systemImage: "exclamationmark.triangle")
                    .fixedSize(horizontal: false, vertical: true)
            }
            Divider()
            VStack(alignment: .leading, spacing: 14) {
                Text("What to check").font(.headline)
                hint("1", entry.kind.evidence)
                hint("2", entry.kind.followUp)
            }
            .padding(16).frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.accentColor.opacity(0.065), in: RoundedRectangle(cornerRadius: 12))
            Text("Latest failure per source  ·  Metadata only")
                .font(.callout).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(22)
    }

    private func hint(_ step: String, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(step).font(.callout.bold()).frame(width: 20, height: 20)
                .background(Color.accentColor.opacity(0.15), in: Circle())
            Text(text).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func move(_ entry: InboxEntry) {
        guard let index = visible.firstIndex(where: { $0.id == entry.id }) else { return }
        inbox.review(entry.id, reviewed: !entry.reviewed)
        let remaining = visible
        selected = remaining.isEmpty ? nil : remaining[min(index, remaining.count - 1)]
        listFocused = true
    }
}

private extension Snapshot.Finding.Kind {
    var evidence: String {
        switch self {
        case .tool: return "Match the tool result to its request. Check any recorded exit code or error flag."
        case .hook: return "Find the failing hook and check which action triggered it."
        case .api: return "Look for a recorded status or error code around this API call."
        case .other: return "Find the failure near this time in the source history."
        }
    }

    var followUp: String {
        switch self {
        case .tool: return "Check later calls for a retry of the same request. Another successful tool call may be unrelated."
        case .hook: return "Check whether the action continued or stopped after the hook ran."
        case .api: return "Check later attempts before deciding whether to retry the request."
        case .other: return "Look for a later result that addresses the same task."
        }
    }
}

private extension InboxEntry {
    var date: Date { Date(timeIntervalSince1970: TimeInterval(at)) }
    var reference: String { String(id.prefix(8)) }
    var context: String { agent.label + (worker ? " · Worker" : "") }
    var symbol: String { agent == .claude ? "asterisk" : "terminal" }
}

private struct InboxRow: View {
    let entry: InboxEntry
    let available: Bool

    var body: some View {
        HStack(spacing: 11) {
            Image(systemName: entry.symbol)
                .font(.system(size: 15, weight: .medium))
                .frame(width: 32, height: 32)
                .background((entry.agent == .claude ? Color.orange : .teal).opacity(0.21),
                            in: RoundedRectangle(cornerRadius: 9)).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 5) {
                HStack {
                    Text(entry.context).font(.headline)
                    Spacer()
                    TimelineView(.periodic(from: entry.date, by: 60)) { _ in
                        Text(entry.date.formatted(.relative(presentation: .numeric, unitsStyle: .abbreviated)))
                            .font(.caption)
                    }
                }
                HStack {
                    Text(entry.kind.label)
                    if !available {
                        Image(systemName: "exclamationmark.triangle").accessibilityLabel("Source unavailable")
                    }
                    Spacer()
                    Text(entry.reference).monospaced().font(.caption)
                }.font(.callout)
            }
        }
        .padding(.vertical, 9)
        .accessibilityElement(children: .combine)
    }
}
