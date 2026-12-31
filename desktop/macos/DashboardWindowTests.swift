#if AGENTVIEW_TESTS
import AppKit
import WebKit

func checkDashboardRoutes(_ snapshot: Snapshot, failure: URL, replacement: Snapshot) {
    func link(_ raw: String) -> SessionLink? { URL(string: raw).flatMap { SessionLink(url: $0) } }
    precondition(link("agentview://session/rovo/demo-42") == SessionLink(id: "demo-42", agent: "rovo"))
    precondition(link("agentview://session/test_1.2") == SessionLink(id: "test_1.2"))
    for bad in ["", "unknown/id", "codex/", "a/b/c", "a%2Fb", "..", "a?id=b", "a#reveal",
                "a%00", "a%20b", String(repeating: "x", count: 513)] {
        precondition(link("agentview://session/" + bad) == nil)
    }
    precondition(link("agentview://other/session/foo") == nil)
    precondition(link("https://session/rovo/demo") == nil)
    let start = DashboardRoute(snapshot.dashboard!, snapshot: snapshot)!
    let detail = DashboardRoute(failure, snapshot: snapshot)!
    precondition(start.canResume(detail))
    precondition(!detail.canResume(start) && !detail.canResume(detail))
    precondition(!start.canResume(nil))
    precondition(!start.canResume(DashboardRoute(replacement.dashboard!, snapshot: replacement)))
    precondition(DashboardRoute(failure, snapshot: replacement) == nil)
    precondition(detail.permitsDocument(failure) && detail.permitsDocument(detail.root))
    precondition(!detail.permitsDocument(replacement.dashboard!))
    let root = detail.root.absoluteString
    let trace = URL(string: root + "traces.html")!
    let blob = URL(string: "blob:" + root + UUID().uuidString)!
    precondition(detail.isTraceExplorer(trace) && !detail.permitsDocument(trace))
    precondition(detail.isExport(blob) && !detail.permitsDocument(blob))
    for text in [root + "api/sessions", root + "?outside", root + "traces.html#token=secret",
                 "blob:https://example.org/" + UUID().uuidString, "blob:" + root + "bad",
                 "http://127.0.0.1:80/", "file:///tmp/other", "javascript:alert(1)", "https://example.org/"] {
        let url = URL(string: text)!
        precondition(!detail.permitsDocument(url) && !detail.isTraceExplorer(url) && !detail.isExport(url))
        precondition(DashboardRoute(url, snapshot: snapshot) == nil)
    }
    let key = String(repeating: "a", count: 32)
    let input = #"{"active":"\#(key)","tabs":[{"key":"\#(key)","mode":"live","title":"secret"}]}"#
    let safe = WorkspaceTabs.validated(Data(input.utf8))!
    precondition(!String(decoding: safe, as: UTF8.self).contains("secret"))
    let filesTab = input.replacingOccurrences(of: "live", with: "files")
    let savedFiles = WorkspaceTabs.validated(Data(filesTab.utf8))!
    precondition(!String(decoding: savedFiles, as: UTF8.self).contains("secret"))
    for invalid in [input.replacingOccurrences(of: "live", with: "secret"),
                    input.replacingOccurrences(of: key, with: "private-session"), "{}"] {
        precondition(WorkspaceTabs.validated(Data(invalid.utf8)) == nil)
    }
    print("Dashboard launch, reuse, navigation and export rules passed")
}

// The optional real WebKit smoke test runs only on a logged-in Mac, with
// the synthetic profile and live observer used by the existing Swift tests.
@MainActor
func checkWebKit(_ snapshot: Snapshot) {
    _ = NSApplication.shared
    let suite = "AgentViewTests." + UUID().uuidString
    let defaults = UserDefaults(suiteName: suite)!
    defer { defaults.removePersistentDomain(forName: suite) }
    let dashboard = DashboardWindow(defaults: defaults, openInbox: {})
    let home = snapshot.dashboard!
    let target = snapshot.destination(for: snapshot.items[0].target)!
    func verify(_ view: WKWebView, _ condition: String) {
        let deadline = Date().addingTimeInterval(15)
        var ready = false
        while !ready && Date() < deadline {
            view.evaluateJavaScript(condition) { value, _ in ready = value as? Bool == true }
            RunLoop.main.run(until: Date().addingTimeInterval(0.1))
        }
        precondition(ready, "WebKit never reached the expected dashboard state")
    }
    precondition(dashboard.show(home, snapshot: snapshot))
    let view = dashboard.testView!
    precondition(!view.configuration.websiteDataStore.isPersistent)
    verify(view, "location.hash === '' && !document.querySelector('#active-work').hidden && !!document.querySelector('.aw-card')")
    view.evaluateJavaScript("document.querySelector('[data-provider=all]').click()")
    verify(view, "!!document.querySelector('.session-row') && !document.querySelector('#keep').disabled")
    view.evaluateJavaScript("document.querySelector('#keep').click()")
    verify(view, "document.querySelectorAll('.kept-open').length === 1")
    let window = view.window!
    window.performClose(nil)
    precondition(dashboard.show(home, snapshot: snapshot) && dashboard.testView === view)
    precondition(dashboard.show(home, snapshot: snapshot, session: SessionLink(id: "synthetic", agent: "rovo")))
    let missing = dashboard.testView!
    verify(missing, "document.querySelector('#notice').textContent.includes('No exact session ID') && document.querySelector('#selected-detail').hidden")
    precondition(dashboard.show(home, snapshot: snapshot, session: SessionLink(id: "synthetic", agent: "claude")))
    let linked = dashboard.testView!
    precondition(linked !== missing && linked.window === window)
    verify(linked, "document.querySelector('#detail-id').textContent === 'synthetic' && !document.querySelector('#reveal-dialog').open && !window.agentViewSession && location.hash === ''")
    precondition(dashboard.show(target, snapshot: snapshot))
    let detail = dashboard.testView!
    precondition(detail !== view && detail.window === window)
    verify(detail, "location.hash === '' && document.querySelector('#event-type')?.value === 'recorded-failures' && !!document.querySelector('#timeline details.tool-result')")
    verify(detail, "document.querySelectorAll('.kept-open').length === 1")
    detail.evaluateJavaScript("document.querySelector('.inspect-action').click()")
    verify(detail, "document.querySelector('#inspector').open && document.querySelector('#inspect-body').textContent.includes('Content not captured')")
    detail.evaluateJavaScript("document.querySelector('#inspect-close').click()")
    verify(detail, "!document.querySelector('#inspector').open")
    // The URLSession round trip already marked this finding reviewed.
    // Exercise a real WebKit write with its own Origin and wait for the refresh.
    verify(detail, "document.querySelector('#failure-review button')?.textContent === 'Reopen'")
    detail.evaluateJavaScript("document.querySelector('#failure-review button').click()")
    verify(detail, "document.querySelector('#failure-review button')?.textContent === 'Mark reviewed'")
    if snapshot.reveal_key != nil {
        checkRevealWindow(detail, window: window, verify: verify)
    }
    dashboard.disconnect()
    precondition(dashboard.testView == nil && !window.isVisible)
    print("WebKit loaded the authenticated dashboard, reused the window and opened the exact failure")
}
#endif
