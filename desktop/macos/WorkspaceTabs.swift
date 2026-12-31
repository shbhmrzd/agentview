import Foundation
import WebKit

// The web view has no persistent website data. Store only bounded opaque
// source references and view names, never URLs, tokens, text or paths.
struct WorkspaceTabs: Codable {
    struct Tab: Codable {
        let key: String
        let mode: String
    }
    let tabs: [Tab]
    let active: String

    static func validated(_ data: Data) -> Data? {
        guard data.count <= 2048, let state = try? JSONDecoder().decode(Self.self, from: data),
              state.tabs.count <= 9, Set(state.tabs.map(\.key)).count == state.tabs.count,
              state.tabs.allSatisfy({ Snapshot.hex($0.key, length: 32) &&
                  ["history", "agents", "live", "metrics", "files"].contains($0.mode) }),
              state.active.isEmpty || state.tabs.contains(where: { $0.key == state.active })
        else { return nil }
        return try? JSONEncoder().encode(state)
    }
}

@MainActor
final class WorkspaceBridge: NSObject, WKScriptMessageHandler {
    private let name = "workspaceTabs.v1"
    private let defaults: UserDefaults
    weak var activeView: WKWebView?

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    func install(_ controller: WKUserContentController) {
        if let stored = defaults.data(forKey: name), let data = WorkspaceTabs.validated(stored),
           let json = String(data: data, encoding: .utf8) {
            controller.addUserScript(WKUserScript(source: "window.agentViewTabs = \(json);",
                injectionTime: .atDocumentStart, forMainFrameOnly: true))
        }
        controller.add(self, name: "workspace")
    }

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.name == "workspace", let activeView, message.webView === activeView,
              message.frameInfo.isMainFrame, JSONSerialization.isValidJSONObject(message.body),
              let data = try? JSONSerialization.data(withJSONObject: message.body),
              let safe = WorkspaceTabs.validated(data) else { return }
        defaults.set(safe, forKey: name)
    }
}
