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
        window.setContentSize(NSSize(width: 810, height: 500))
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

@MainActor
private struct InboxView: View {
    @ObservedObject var inbox: InvestigationInbox
    let open: (String) -> Void
    @State private var reviewed = false
    @State private var selection: String?
    @FocusState private var listFocused: Bool

    private var visible: [InboxEntry] { inbox.entries.filter { $0.reviewed == reviewed } }

    var body: some View {
        let pending = inbox.entries.filter { !$0.reviewed }.count
        let rows = visible
        VStack(spacing: 0) {
            HStack(spacing: 16) {
                Picker("Review status", selection: $reviewed) {
                    Text("To review · \(pending)").tag(false)
                    Text("Reviewed · \(inbox.entries.count - pending)").tag(true)
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .frame(width: 304)
                .onChange(of: reviewed) { _ in
                    selection = visible.first?.id
                    listFocused = true
                }
                Spacer()
                Text("Last 7 days · Latest failure per source")
                    .foregroundStyle(.secondary)
            }
            .padding(16)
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
            if rows.isEmpty {
                emptyState
            } else {
                HStack(spacing: 0) {
                    List(rows, selection: $selection) { entry in
                        InboxRow(entry: entry, available: inbox.available.contains(entry.id))
                            .tag(entry.id)
                    }
                    .listStyle(.sidebar)
                    .focused($listFocused)
                    .frame(minWidth: 305, idealWidth: 335, maxWidth: 380)
                    .onAppear {
                        if selection == nil { selection = rows.first?.id }
                        listFocused = true
                    }
                    Divider()
                    if let entry = rows.first(where: { $0.id == selection }) {
                        detail(entry)
                    } else {
                        Text("Select a finding to inspect its details.")
                            .foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                    }
                }
            }
            Divider()
            HStack {
                Label(inbox.status, systemImage: "waveform.path.ecg")
                    .fixedSize(horizontal: false, vertical: true)
                Spacer()
                Text("Review is local to this Mac. It doesn’t confirm a fix.")
            }
            .font(.callout).foregroundStyle(.secondary)
            .padding(.horizontal, 16).padding(.vertical, 12)
        }
        .frame(minWidth: 740, minHeight: 440)
    }

    private var emptyState: some View {
        VStack(spacing: 10) {
            Image(systemName: reviewed ? "checkmark.circle" : "tray")
                .font(.system(size: 32)).foregroundStyle(.secondary).accessibilityHidden(true)
            Text(reviewed ? "No reviewed findings" : "Nothing waiting for review")
                .font(.title3.weight(.semibold))
            Text(reviewed
                ? "Choose Mark Reviewed on a finding to move it here."
                : "Recent recorded failures from Claude Code and Codex appear here. Check observer coverage below.")
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 360)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func detail(_ entry: InboxEntry) -> some View {
        let available = inbox.available.contains(entry.id)
        return VStack(alignment: .leading, spacing: 14) {
            Text(entry.kind.label).font(.title.weight(.semibold))
            Text(entry.agent.label + (entry.worker ? " · Worker" : ""))
                .font(.headline)
            Divider()
            LabeledContent("Recorded") {
                Text(entry.date.formatted(date: .abbreviated, time: .complete))
            }
            LabeledContent("Reference") {
                Text(entry.reference).monospaced().textSelection(.enabled)
            }
            if available {
                Text("Open the failure history to check the result and any later retries.")
                    .foregroundStyle(.secondary)
            } else {
                Label("Source unavailable. The observer may still be indexing, or the source may have changed.",
                      systemImage: "exclamationmark.triangle")
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 8)
            HStack {
                Button("Open Failure") { open(entry.id) }
                    .keyboardShortcut("o")
                    .buttonStyle(.borderedProminent)
                    .disabled(!available)
                    .help("View recorded failures in your browser")
                Button(entry.reviewed ? "Reopen" : "Mark Reviewed") {
                    move(entry)
                }
                .keyboardShortcut(.return, modifiers: .command)
            }
            .controlSize(.large)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .padding(24)
    }

    private func move(_ entry: InboxEntry) {
        let rows = visible
        guard let index = rows.firstIndex(where: { $0.id == entry.id }) else { return }
        inbox.review(entry.id, reviewed: !entry.reviewed)
        let remaining = visible
        selection = remaining.isEmpty ? nil : remaining[min(index, remaining.count - 1)].id
        listFocused = true
    }
}

private extension InboxEntry {
    var date: Date { Date(timeIntervalSince1970: TimeInterval(at)) }
    var reference: String { String(id.prefix(8)) }
}

private struct InboxRow: View {
    let entry: InboxEntry
    let available: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack {
                Text(entry.kind.label).font(.headline)
                Spacer()
                Text(entry.date, style: .relative).font(.caption)
            }
            HStack(spacing: 6) {
                Text(entry.agent.label)
                if entry.worker { Text("· Worker") }
                Spacer()
                if !available {
                    Image(systemName: "exclamationmark.triangle")
                        .accessibilityLabel("Source unavailable")
                }
                Text(entry.reference).monospaced()
            }
            .font(.callout)
        }
        .padding(.vertical, 7)
        .accessibilityElement(children: .combine)
    }
}
