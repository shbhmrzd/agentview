import AppKit
import WebKit
import UniformTypeIdentifiers

// Derive destinations only from the bundled observer's validated launch URL.
// Fragment credentials belong to the main document, never to the trace explorer.
struct DashboardRoute {
    let dashboard: URL
    let destination: URL
    let root: URL
    let revealClient: RevealClient?

    init?(_ url: URL, snapshot: Snapshot) {
        guard let dashboard = snapshot.dashboard, snapshot.permits(url),
              let root = URL(string: "/", relativeTo: dashboard)?.absoluteURL else { return nil }
        self.dashboard = dashboard
        self.destination = url
        self.root = root
        self.revealClient = RevealClient(snapshot)
    }

    func permitsDocument(_ url: URL) -> Bool {
        // The page clears the fragment with replaceState after startup.
        url.absoluteString == destination.absoluteString || url.absoluteString == root.absoluteString
    }

    func isTraceExplorer(_ url: URL) -> Bool {
        url.absoluteString == root.absoluteString + "traces.html"
    }

    func isExport(_ url: URL) -> Bool {
        let prefix = "blob:" + root.absoluteString
        return url.absoluteString.hasPrefix(prefix)
            && UUID(uuidString: String(url.absoluteString.dropFirst(prefix.count))) != nil
    }

    func canResume(_ previous: DashboardRoute?) -> Bool {
        destination == dashboard && dashboard == previous?.dashboard
    }
}

@MainActor
final class DashboardWindow: NSObject, WKNavigationDelegate, WKDownloadDelegate, WKUIDelegate, NSWindowDelegate {
    private let window = DashboardPanel(contentRect: .init(x: 0, y: 0, width: 1280, height: 800),
        styleMask: [.titled, .closable, .resizable, .miniaturizable], backing: .buffered, defer: true)
    private let openInbox: () -> Void
    private let workspace: WorkspaceBridge
    private var route: DashboardRoute?
    private var sessionLink: SessionLink?
    private var webView: WKWebView?
    private var reveal: RevealBridge?
    private var store: WKWebsiteDataStore?
#if AGENTVIEW_TESTS
    var testView: WKWebView? { webView }
#endif

    init(defaults: UserDefaults = .standard, openInbox: @escaping () -> Void) {
        workspace = WorkspaceBridge(defaults: defaults)
        self.openInbox = openInbox
        super.init()
        window.delegate = self
        window.title = "AgentView"
        window.subtitle = "Local · Metadata only"
        window.minSize = NSSize(width: 820, height: 540)
        window.isReleasedWhenClosed = false
        window.center()
        window.setFrameAutosaveName("AgentViewDashboard")
        window.showInbox = openInbox
        let controls = NSStackView()
        controls.spacing = 8
        for (title, image, action) in [
            ("Inbox", "tray", #selector(showInbox)),
            ("Open in Browser", "safari", #selector(openBrowser))
        ] {
            let button = NSButton(title: title, target: self, action: action)
            button.bezelStyle = .texturedRounded
            button.image = NSImage(systemSymbolName: image, accessibilityDescription: nil)
            button.imagePosition = .imageLeading
            controls.addArrangedSubview(button)
        }
        controls.edgeInsets = NSEdgeInsets(top: 0, left: 4, bottom: 0, right: 12)
        controls.setFrameSize(controls.fittingSize)
        let accessory = NSTitlebarAccessoryViewController()
        accessory.layoutAttribute = .right
        accessory.view = controls
        window.addTitlebarAccessoryViewController(accessory)
    }

    @discardableResult
    func show(_ url: URL, snapshot: Snapshot, session: SessionLink? = nil) -> Bool {
        guard let next = DashboardRoute(url, snapshot: snapshot) else { return false }
        if session != nil || !next.canResume(route) || webView == nil {
            sessionLink = session
            load(next)
        }
        if window.isMiniaturized { window.deminiaturize(nil) }
        NSApp.activate(ignoringOtherApps: true)
        window.makeKeyAndOrderFront(nil)
        return true
    }

    func disconnect() {
        discardDocument()
        route = nil
        sessionLink = nil
        store = nil
        window.close()
    }

    @objc private func showInbox() { openInbox() }

    @objc private func openBrowser() {
        guard let route else { return }
        if !NSWorkspace.shared.open(route.destination) { NSSound.beep() }
    }

    func windowWillClose(_ notification: Notification) {
        if reveal?.sensitive == true { discardDocument() }
    }

    func webView(_ view: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        if view === webView { reveal?.revoke() }
    }

    private func discardDocument() {
        reveal?.revoke(notify: true)
        reveal?.view = nil
        reveal = nil
        workspace.activeView = nil
        webView?.stopLoading()
        webView?.navigationDelegate = nil
        webView?.uiDelegate = nil
        webView = nil
        window.contentView = nil
    }

    private func load(_ next: DashboardRoute) {
        // A hash-only navigation would leave the previous failure on screen.
        // Start a new document for every explicit target, keeping the same window.
        discardDocument()
        if route?.dashboard != next.dashboard { store = .nonPersistent() }
        route = next
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = store ?? .nonPersistent()
        configuration.preferences.javaScriptCanOpenWindowsAutomatically = false
        workspace.install(configuration.userContentController)
        if let sessionLink, let data = try? JSONEncoder().encode(sessionLink) {
            // Carry the selection into this document only. Keep IDs out of
            // the dashboard URL, browser history and saved workspace tabs.
            let script = "window.agentViewSession = \(String(decoding: data, as: UTF8.self));"
            configuration.userContentController.addUserScript(WKUserScript(source: script,
                injectionTime: .atDocumentStart, forMainFrameOnly: true))
        }
        if let client = next.revealClient {
            let bridge = RevealBridge(client: client)
            configuration.userContentController.addScriptMessageHandler(bridge, contentWorld: .page, name: "reveal")
            reveal = bridge
        }
        let view = WKWebView(frame: .zero, configuration: configuration)
        view.navigationDelegate = self
        view.uiDelegate = self
        webView = view
        workspace.activeView = view
        reveal?.view = view
        window.contentView = view
        window.makeFirstResponder(view)
        view.load(URLRequest(url: next.destination, cachePolicy: .reloadIgnoringLocalCacheData))
    }

    func webView(_ view: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard view === webView, let route, let url = action.request.url,
              action.request.httpMethod == "GET" else { return decisionHandler(.cancel) }
        if action.shouldPerformDownload && action.sourceFrame.isMainFrame && route.isExport(url) {
            return decisionHandler(.download)
        }
        if action.navigationType == .linkActivated && action.sourceFrame.isMainFrame && route.isTraceExplorer(url) {
            NSWorkspace.shared.open(url)
        }
        decisionHandler(action.targetFrame?.isMainFrame == true && route.permitsDocument(url) ? .allow : .cancel)
    }

    func webView(_ view: WKWebView, decidePolicyFor response: WKNavigationResponse,
                 decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        guard view === webView, response.isForMainFrame, let url = response.response.url,
              route?.permitsDocument(url) == true, response.response.mimeType == "text/html",
              (response.response as? HTTPURLResponse)?.statusCode == 200 else {
            decisionHandler(.cancel)
            failed(view)
            return
        }
        decisionHandler(.allow)
    }

    func webView(_ view: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        if (error as NSError).code != NSURLErrorCancelled { failed(view) }
    }

    func webView(_ view: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        if (error as NSError).code != NSURLErrorCancelled { failed(view) }
    }

    func webViewWebContentProcessDidTerminate(_ view: WKWebView) { failed(view) }

    private func failed(_ view: WKWebView) {
        guard webView === view else { return }
        discardDocument()
        let container = NSView()
        let label = NSTextField(labelWithString: "Couldn’t load the dashboard. Try again or open it in your browser.")
        let retry = NSButton(title: "Try Again", target: self, action: #selector(retryLoad))
        let stack = NSStackView(views: [label, retry])
        stack.orientation = .vertical
        stack.spacing = 14
        container.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([stack.centerXAnchor.constraint(equalTo: container.centerXAnchor),
                                     stack.centerYAnchor.constraint(equalTo: container.centerYAnchor)])
        window.contentView = container
    }

    @objc private func retryLoad() {
        if let route { load(route) }
    }

    // Import remains an explicit, single-file action initiated in the main page.
    func webView(_ view: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        guard view === webView, frame.isMainFrame else { return completionHandler(nil) }
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.json]
        panel.beginSheetModal(for: window) { [weak self, weak view] result in
            completionHandler(result == .OK && view != nil && self?.webView === view ? panel.urls : nil)
        }
    }

    func webView(_ view: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
        guard view === webView else { return download.cancel { _ in } }
        download.delegate = self
    }

    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse, suggestedFilename: String,
                  completionHandler: @escaping (URL?) -> Void) {
        guard let view = webView, download.webView === view, let url = download.originalRequest?.url,
              route?.isExport(url) == true else { return completionHandler(nil) }
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "agentview-evidence.jsonl"
        panel.beginSheetModal(for: window) { [weak self, weak view] result in
            completionHandler(result == .OK && view != nil && self?.webView === view ? panel.url : nil)
        }
    }

    func download(_ download: WKDownload, didFailWithError error: Error, resumeData: Data?) {
        guard download.webView === webView, webView != nil, (error as NSError).code != NSURLErrorCancelled else { return }
        let alert = NSAlert()
        alert.messageText = "Couldn’t save evidence"
        alert.informativeText = "Try a new filename or export from the browser."
        alert.beginSheetModal(for: window)
    }
}

// The menu bar app has no Edit or Window menu to supply key equivalents.
private final class DashboardPanel: NSWindow {
    var showInbox: (() -> Void)?

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if flags == .command {
            switch event.charactersIgnoringModifiers {
            case "w": performClose(nil); return true
            case "m": performMiniaturize(nil); return true
            case "i": showInbox?(); return true
            case "c": return NSApp.sendAction(#selector(NSText.copy(_:)), to: nil, from: self)
            case "v": return NSApp.sendAction(#selector(NSText.paste(_:)), to: nil, from: self)
            case "x": return NSApp.sendAction(#selector(NSText.cut(_:)), to: nil, from: self)
            case "a": return NSApp.sendAction(#selector(NSText.selectAll(_:)), to: nil, from: self)
            default: break
            }
        }
        return super.performKeyEquivalent(with: event)
    }
}
