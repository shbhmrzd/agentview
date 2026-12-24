import AppKit

// Only an exact local lookup. Do not accept an observer address, filesystem
// path, token, action, or parameters that could request content disclosure.
struct SessionLink: Encodable, Equatable {
    let id: String
    let agent: String?

    init?(id: String, agent: String? = nil) {
        if let agent, !["claude", "codex", "rovo", "copilot"].contains(agent) { return nil }
        guard (1...512).contains(id.utf8.count), id != ".", id != "..",
              id.utf8.allSatisfy({ (48...57).contains($0) || (65...90).contains($0) ||
                  (97...122).contains($0) || [45, 46, 95].contains($0) }) else { return nil }
        self.id = id
        self.agent = agent
    }

    init?(url: URL) {
        let prefix = "agentview://session/"
        let raw = url.absoluteString
        guard raw.utf8.count <= 550, raw.hasPrefix(prefix) else { return nil }
        let parts = raw.dropFirst(prefix.count).split(separator: "/", omittingEmptySubsequences: false)
        guard (1...2).contains(parts.count), let last = parts.last else { return nil }
        self.init(id: String(last), agent: parts.count == 2 ? String(parts[0]) : nil)
    }

    // A menu-bar app has no Edit menu to supply the usual paste shortcut.
    private final class Input: NSTextField {
        override func performKeyEquivalent(with event: NSEvent) -> Bool {
            if event.modifierFlags.intersection(.deviceIndependentFlagsMask) == .command,
               event.charactersIgnoringModifiers == "v", let editor = currentEditor() {
                editor.paste(nil)
                return true
            }
            return super.performKeyEquivalent(with: event)
        }
    }

    @MainActor static func prompt() -> SessionLink? {
        let dialog = NSAlert()
        dialog.messageText = "Open session by ID"
        dialog.informativeText = "Paste the full session ID or an AgentView session link."
        let field = Input(frame: NSRect(x: 0, y: 0, width: 360, height: 26))
        field.placeholderString = "Session ID"
        field.setAccessibilityLabel("Session ID or link")
        dialog.accessoryView = field
        dialog.window.initialFirstResponder = field
        dialog.addButton(withTitle: "Open")
        dialog.addButton(withTitle: "Cancel")
        NSApp.activate(ignoringOtherApps: true)
        while dialog.runModal() == .alertFirstButtonReturn {
            let value = field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
            if let target = SessionLink(id: value) { return target }
            if let url = URL(string: value), let target = SessionLink(url: url) { return target }
            dialog.informativeText = "Enter an exact ID or an agentview://session/ link."
        }
        return nil
    }
}
