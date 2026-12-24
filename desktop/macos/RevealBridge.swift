import AppKit
import WebKit

// Never accept a URL, a capability, or an arbitrary query from WebKit.
struct RevealRequest {
    let fields: [String: String]
    let provider: String
    let earlier: Bool

    init?(_ message: [String: String]) {
        var fields = message
        let action = fields.removeValue(forKey: "action")
        guard action == "open" || action == "earlier",
              let id = fields["id"], Snapshot.hex(id, length: 32),
              let ref = fields["ref"], Snapshot.hex(ref, length: 32),
              let agent = fields["agent"],
              let provider = ["codex": "Codex", "claude": "Claude Code", "rovo": "Rovo"][agent],
              let session = fields["session_id"], !session.isEmpty, session.utf8.count <= 512,
              session.rangeOfCharacter(from: .controlCharacters.union(.newlines)) == nil else { return nil }
        if action == "earlier" {
            guard fields.count == 5, let cursor = fields["previous"], Self.validCursor(cursor) else { return nil }
        } else if let focus = fields["focus"] {
            guard fields.count == 5, agent != "rovo", !focus.isEmpty, focus.utf8.count <= 512,
                  focus.rangeOfCharacter(from: .controlCharacters) == nil else { return nil }
        } else if fields.count != 4 { return nil }
        self.fields = fields
        self.provider = provider
        self.earlier = action == "earlier"
    }

    static func validCursor(_ cursor: String) -> Bool {
        !cursor.isEmpty && cursor.utf8.count <= 4096 &&
            cursor.rangeOfCharacter(from: .whitespacesAndNewlines.union(.controlCharacters)) == nil
    }

    func follows(_ grant: RevealRequest?, cursor: String?) -> Bool {
        guard earlier, let grant, let cursor, let previous = fields["previous"],
              previous.utf8.elementsEqual(cursor.utf8) else { return false }
        return ["id", "ref", "agent", "session_id"].allSatisfy {
            fields[$0]!.utf8.elementsEqual(grant.fields[$0]!.utf8)
        }
    }
}

private final class NoRedirect: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

enum RevealFailure: String, Error {
    case changed, limit, busy, unavailable
    init(status: Int) {
        switch status {
        case 409: self = .changed
        case 413: self = .limit
        case 429: self = .busy
        default: self = .unavailable
        }
    }
}

// Bind the private launch key to one observer. It never enters the page,
// a browser URL, saved tabs or any web storage.
struct RevealClient {
    let origin: String
    private let bearer: String
    private let secret: String

    init?(_ snapshot: Snapshot) {
        guard let key = snapshot.reveal_key, let url = snapshot.dashboard, let port = url.port,
              let fragment = url.fragment else { return nil }
        origin = "http://127.0.0.1:\(port)"
        bearer = String(fragment.dropFirst("token=".count))
        secret = key
    }

    func request(_ action: RevealRequest) throws -> URLRequest {
        var request = URLRequest(url: URL(string: origin + "/api/reveal")!, timeoutInterval: 50)
        request.httpMethod = "POST"
        request.setValue(origin, forHTTPHeaderField: "Origin")
        request.setValue("Bearer " + bearer, forHTTPHeaderField: "Authorization")
        request.setValue(secret, forHTTPHeaderField: "X-AgentView-Reveal")
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try JSONEncoder().encode(action.fields)
        return request
    }

    func fetch(_ action: RevealRequest) async throws -> [String: Any] {
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.httpShouldSetCookies = false
        config.urlCredentialStorage = nil
        config.connectionProxyDictionary = [:]
        config.timeoutIntervalForResource = 55
        let session = URLSession(configuration: config)
        defer { session.invalidateAndCancel() }
        let request = try request(action)
        let (bytes, response) = try await session.bytes(for: request, delegate: NoRedirect())
        let limit = 2 * 1024 * 1024
        guard response.url == request.url, let http = response as? HTTPURLResponse else { throw StreamError.invalid }
        guard http.statusCode == 200 else { throw RevealFailure(status: http.statusCode) }
        guard response.mimeType == "application/json", response.expectedContentLength <= limit else {
            throw StreamError.invalid
        }
        var data = Data()
        for try await byte in bytes {
            guard data.count < limit else { throw StreamError.invalid }
            data.append(byte)
        }
        guard let page = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              page["events"] is [Any], page["coverage"] is String else { throw StreamError.invalid }
        if let previous = page["previous"] {
            guard let cursor = previous as? String, RevealRequest.validCursor(cursor) else { throw StreamError.invalid }
        }
        return page
    }
}

@MainActor
final class RevealBridge: NSObject, WKScriptMessageHandlerWithReply {
    let client: RevealClient
    weak var view: WKWebView?
    private var grant: RevealRequest?
    private var cursor: String?
    private var sheet: NSWindow?
    private var work: Task<Void, Never>?
    private var expiry: Task<Void, Never>?
    private var epoch = UUID()
    var sensitive: Bool { work != nil || grant != nil }

    init(client: RevealClient) { self.client = client }

    func revoke(notify: Bool = false) {
        epoch = UUID()
        expiry?.cancel()
        expiry = nil
        work?.cancel()
        work = nil
        grant = nil
        cursor = nil
        if let sheet { sheet.sheetParent?.endSheet(sheet, returnCode: .cancel) }
        sheet = nil
        view?.window?.subtitle = "Local · Metadata only"
        if notify {
            view?.evaluateJavaScript("window.dispatchEvent(new Event('agentview-hide-reveal'))")
        }
    }

    private func confirm(_ action: RevealRequest, in window: NSWindow) async -> Bool {
        guard window.attachedSheet == nil else { return false }
        let alert = NSAlert()
        alert.messageText = "Reveal session content?"
        let id = action.fields["id"]!
        alert.informativeText = """
        \(action.provider) · Source \(id.prefix(8))…\(id.suffix(4))
        Session \(action.fields["session_id"]!)

        Messages and tool data can contain secrets. Show this source in this window for up to five minutes. Switching sources or closing the window hides the content.
        """
        alert.addButton(withTitle: "Cancel")
        alert.addButton(withTitle: "Reveal")
        sheet = alert.window
        let result = await alert.beginSheetModal(for: window)
        if sheet === alert.window { sheet = nil }
        return result == .alertSecondButtonReturn
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage,
                               replyHandler: @escaping (Any?, String?) -> Void) {
        let origin = message.frameInfo.securityOrigin
        guard message.name == "reveal", message.frameInfo.isMainFrame,
              let view, view === message.webView, let window = view.window,
              "\(origin.protocol)://\(origin.host):\(origin.port)" == client.origin,
              let fields = message.body as? [String: String] else {
            return replyHandler(nil, "Unavailable")
        }
        if fields == ["action": "close"] {
            revoke()
            return replyHandler(["closed": true], nil)
        }
        guard window.isVisible, work == nil, let action = RevealRequest(fields),
              action.earlier ? action.follows(grant, cursor: cursor) : grant == nil else {
            return replyHandler(nil, "Unavailable")
        }
        let ticket = epoch
        work = Task { [weak self] in
            guard let self, self.epoch == ticket else { return replyHandler(nil, "Unavailable") }
            defer { if epoch == ticket { work = nil } }
            if !action.earlier {
                guard await confirm(action, in: window), epoch == ticket, window.isVisible else {
                    return replyHandler(["cancelled": true], nil)
                }
                grant = action
                expiry = Task { [weak self] in
                    try? await Task.sleep(for: .seconds(300))
                    guard !Task.isCancelled, self?.epoch == ticket else { return }
                    self?.revoke(notify: true)
                }
            }
            do {
                let page = try await client.fetch(action)
                guard epoch == ticket, window.isVisible else { throw StreamError.invalid }
                cursor = page["previous"] as? String
                window.subtitle = "Local · Session content visible"
                replyHandler(page, nil)
            } catch {
                guard epoch == ticket else { return replyHandler(["cancelled": true], nil) }
                revoke()
                // No raw response, path or native error crosses this boundary.
                replyHandler(["unavailable": (error as? RevealFailure ?? .unavailable).rawValue], nil)
            }
        }
    }
}
