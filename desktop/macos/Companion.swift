import AppKit

@MainActor
final class Companion: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    private let menu = NSMenu()
    private let notifications = FailureNotifications()
    private let inbox: InvestigationInbox
    private lazy var dashboard = DashboardWindow { [weak self] in self?.showInbox() }
    private lazy var inboxWindow = InboxWindow(inbox: inbox) { [weak self] id in
        if self?.openFinding(id) != true { NSSound.beep() }
    }

    init(inbox: InvestigationInbox) {
        self.inbox = inbox
        super.init()
    }

    private var pendingSession: SessionLink?
    private var observer: Observer?
    private var feed = Feed(now: 0)
    private var failure: String?
    private var timer: Timer?
    private var tracking = false
    private var now: TimeInterval { ProcessInfo.processInfo.systemUptime }

    func applicationWillFinishLaunching(_ notification: Notification) {
        notifications.onAction = { [weak self] id, review in
            guard let self else { return }
            self.checkFeed()
            guard self.inbox.pending.contains(id), self.inbox.available.contains(id) else { return }
            if review {
                self.inbox.review(id, reviewed: true)
                if self.inbox.warning != nil { self.inboxWindow.show() }
            } else if !self.openFinding(id) {
                self.inboxWindow.show()
            }
        }
        notifications.changed = { [weak self] in self?.updateButton() }
        notifications.register()
    }

    private func syncNotifications() {
        let indexing = failure == nil && (feed.snapshot == nil || feed.snapshot?.status == .indexing)
        notifications.reconcile(inbox.pending, available: inbox.available, indexing: indexing)
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        inbox.onChange = { [weak self] in
            if let self, let observer = self.observer, !observer.publish(self.inbox.reviewState()) {
                self.disconnect("Observer disconnected")
                return
            }
            self?.syncNotifications()
            self?.updateButton()
        }
        menu.delegate = self
        menu.autoenablesItems = false
        item.menu = menu
        let timer = Timer(timeInterval: 3, target: self, selector: #selector(checkFeed), userInfo: nil, repeats: true)
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer
        restart()
    }

    // Launch Services can deliver a URL before applicationDidFinishLaunching.
    // Wait for a complete inventory so a second copy cannot arrive mid-lookup.
    func application(_ application: NSApplication, open urls: [URL]) {
        guard urls.count == 1, let url = urls.first, let target = SessionLink(url: url) else {
            NSSound.beep()
            return
        }
        requestSession(target)
    }

    @objc private func enterSessionID() {
        if let target = SessionLink.prompt() { requestSession(target) }
    }

    private func requestSession(_ target: SessionLink) {
        pendingSession = target
        if failure != nil { restart() }
        showPendingSession()
    }

    private func showPendingSession() {
        guard let target = pendingSession, let snapshot = feed.snapshot,
              snapshot.status != .indexing, let home = snapshot.dashboard else { return }
        pendingSession = nil
        if !dashboard.show(home, snapshot: snapshot, session: target) { NSSound.beep() }
    }

    func applicationWillTerminate(_ notification: Notification) {
        timer?.invalidate()
        dashboard.disconnect()
        observer?.stop()
        observer = nil
    }

    @objc private func restart() {
        dashboard.disconnect()
        observer?.stop()
        observer = nil
        failure = nil
        inbox.disconnect("Starting observer…")
        feed = Feed(now: now)
        syncNotifications()
        updateButton()

        guard let helper = Bundle.main.executableURL?.deletingLastPathComponent().appendingPathComponent("agentview") else {
            return disconnect("Observer missing")
        }
        let next = Observer(helper: helper)
        observer = next
        do {
            try next.start { [weak self, weak next] snapshot in
                guard let self, let next, self.observer === next else { return }
                guard let snapshot else { return self.disconnect("Observer disconnected") }
                self.feed.accept(snapshot, now: self.now)
                self.showPendingSession()
                let fresh = self.inbox.accept(snapshot)
                guard next.publish(self.inbox.reviewState(snapshot.review)) else {
                    return self.disconnect("Observer disconnected")
                }
                self.syncNotifications()
                self.notifications.deliver(fresh)
                self.updateButton()
            }
        } catch {
            disconnect("Could not start observer")
        }
    }

    @objc private func checkFeed() {
        if observer != nil && feed.expired(now: now) { disconnect("Observer stopped responding") }
    }

    private func disconnect(_ message: String) {
        dashboard.disconnect()
        observer?.stop()
        observer = nil
        failure = message
        inbox.disconnect(message)
        feed = Feed(now: now)
        syncNotifications()
        updateButton()
    }

    private var health: String {
        failure ?? feed.snapshot?.status.label ?? "Starting observer…"
    }

    private func updateButton() {
        // Keep a populated menu even before the first tracking event. Leave
        // the current menu untouched while a user is choosing a destination.
        if !tracking { rebuildMenu() }
        guard let button = item.button else { return }
        let snapshot = feed.snapshot
        let count = snapshot?.count ?? 0
        let symbol: String
        if failure != nil || snapshot?.status == .unavailable || snapshot?.status == .partial {
            symbol = "exclamationmark.triangle"
        } else if snapshot == nil || snapshot?.status == .indexing {
            symbol = "hourglass"
        } else {
            symbol = "waveform.path.ecg"
        }
        let detail = count == 0 ? "" : " · Claude Code and Codex · \(count) with failures in 24h"
        let label = "AgentView · \(health)" + detail
        button.image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)
        button.image?.isTemplate = true
        button.imagePosition = .imageLeading
        button.title = count == 0 ? "" : " \(count)"
        button.toolTip = label
        button.setAccessibilityLabel(label)
    }

    // Freeze each menu entry (including its target) for this opening. Incoming
    // updates refresh the status button, never a destination under the pointer.
    func menuWillOpen(_ menu: NSMenu) { tracking = true }
    func menuDidClose(_ menu: NSMenu) { tracking = false }

    func menuNeedsUpdate(_ menu: NSMenu) {
        guard !tracking else { return }
        checkFeed()
        rebuildMenu()
    }

    private func rebuildMenu() {
        menu.removeAllItems()
        caption("AgentView  ·  \(health)")
        let pending = inbox.pending.count
        action("Investigation Inbox  ·  \(pending) to review", #selector(showInbox), "i", "tray")
        if inbox.warning != nil { caption("Inbox changes not saved") }
        action("Open Session by ID…", #selector(enterSessionID), "l", "magnifyingglass")
        if pendingSession != nil { caption("Waiting for the session inventory…") }
        if let snapshot = feed.snapshot {
            let unit = snapshot.sources == 1 ? "source" : "sources"
            caption("\(snapshot.sources) \(unit)  ·  Metadata only")
            menu.addItem(.separator())
            caption("Claude Code and Codex  ·  Last 24 hours")
            caption("\(snapshot.count) \(snapshot.count == 1 ? "source" : "sources") with a recorded failure")
            if snapshot.count > 0 {
                caption("Latest per source  ·  Some may have recovered")
            }
            let relative = RelativeDateTimeFormatter()
            relative.unitsStyle = .short
            let date = Date()
            for row in snapshot.items {
                let time = relative.localizedString(for: Date(timeIntervalSince1970: Double(row.at)), relativeTo: date)
                let label = "\(row.agent.label)  ·  \(row.kind.label)  ·  \(row.target.prefix(6))  ·  \(time)"
                link(label, url: snapshot.destination(for: row.target), symbol: "arrow.up.right")
            }
            if snapshot.count > snapshot.items.count {
                caption("Showing the latest \(snapshot.items.count)")
            }
            if snapshot.undated > 0 {
                caption("\(snapshot.undated) excluded · Missing or invalid failure time")
            }
            menu.addItem(.separator())
            link("Open Dashboard", url: snapshot.dashboard, symbol: "macwindow", key: "o")
            let browser = action("Open Dashboard in Browser", #selector(openInBrowser(_:)), "", "safari")
            browser.representedObject = snapshot.dashboard
        } else if failure != nil {
            caption("Restart the observer to reconnect.")
        }
        let alerts = action(notifications.label, #selector(changeNotifications(_:)), "",
                            notifications.enabled ? "bell.slash" : "bell")
        alerts.representedObject = !notifications.enabled
        alerts.isEnabled = notifications.canChange
        action("Restart Observer", #selector(restart), "r", "arrow.clockwise")
        menu.addItem(.separator())
        action("Quit AgentView", #selector(quit), "q", "power")
    }

    private func caption(_ text: String) {
        menu.addItem(withTitle: text, action: nil, keyEquivalent: "").isEnabled = false
    }

    @discardableResult
    private func action(_ text: String, _ selector: Selector, _ key: String, _ symbol: String) -> NSMenuItem {
        let row = menu.addItem(withTitle: text, action: selector, keyEquivalent: key)
        row.target = self
        row.image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)
        return row
    }

    private func link(_ text: String, url: URL?, symbol: String, key: String = "") {
        guard let url else { return }
        let row = action(text, #selector(openLink(_:)), key, symbol)
        row.representedObject = url
    }

    @objc private func changeNotifications(_ row: NSMenuItem) {
        if let desired = row.representedObject as? Bool { notifications.setEnabled(desired) }
    }

    @objc private func showInbox() {
        checkFeed()
        inboxWindow.show()
    }

    private func openFinding(_ id: String) -> Bool {
        checkFeed()
        guard observer != nil, let snapshot = feed.snapshot, inbox.available.contains(id),
              let current = snapshot.inbox.first(where: { $0.id == id }),
              let url = snapshot.destination(for: current.target) else { return false }
        return dashboard.show(url, snapshot: snapshot)
    }

    @objc private func openLink(_ row: NSMenuItem) {
        checkFeed()
        guard observer != nil, let snapshot = feed.snapshot, let url = row.representedObject as? URL,
              snapshot.permits(url) else {
            NSSound.beep()
            return
        }
        if !dashboard.show(url, snapshot: snapshot) { NSSound.beep() }
    }

    @objc private func openInBrowser(_ row: NSMenuItem) {
        checkFeed()
        guard observer != nil, let url = row.representedObject as? URL, feed.snapshot?.dashboard == url,
              NSWorkspace.shared.open(url) else { return NSSound.beep() }
    }

    @objc private func quit() { NSApplication.shared.terminate(nil) }
}
