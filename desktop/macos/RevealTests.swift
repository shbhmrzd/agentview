#if AGENTVIEW_TESTS
import AppKit
import WebKit

func checkRevealProtocol(frame: String, token: String) {
    let secret = String(repeating: "e", count: 64)
    func privateFrame(_ value: String) -> Data {
        Data((frame.dropLast() + #","reveal_key":"\#(value)"}"#).utf8)
    }
    for bad in [token, secret.uppercased(), "invalid"] {
        precondition((try? Snapshot.parse(privateFrame(bad))) == nil)
    }
    let snapshot = try! Snapshot.parse(privateFrame(secret))
    precondition(snapshot.dashboard?.absoluteString.contains(secret) == false)
    precondition(RevealClient(try! Snapshot.parse(Data(frame.utf8))) == nil)
    var reader = FrameReader()
    try! reader.feed(privateFrame(secret) + Data([10])) { _ in }
    do {
        try reader.feed(privateFrame(String(repeating: "c", count: 64)) + Data([10])) { _ in
            preconditionFailure("Changed private key accepted")
        }
        preconditionFailure("Expected a rejected key change")
    } catch {}

    let id = String(repeating: "a", count: 32)
    let ref = String(repeating: "b", count: 32)
    let open = ["action":"open", "id":id, "ref":ref, "agent":"codex", "session_id":"synthetic"]
    let cursor = "opaque-cursor"
    let first = RevealRequest(open)!
    precondition(RevealRequest(open.merging(["focus":"call-1"]) { _,new in new }) != nil)
    precondition(RevealRequest(open.merging(["focus":""]) { _,new in new }) == nil)
    let earlier = open.merging(["action":"earlier","previous":cursor]) { _,new in new }
    precondition(RevealRequest(earlier)!.follows(first, cursor: cursor))
    precondition(!RevealRequest(earlier)!.follows(nil, cursor: cursor))
    precondition(!RevealRequest(earlier)!.follows(first, cursor: "different"))
    for (field, value) in ["id":ref, "ref":id, "agent":"rovo", "session_id":"different"] {
        precondition(!RevealRequest(earlier.merging([field:value]) { _,new in new })!.follows(first, cursor: cursor))
    }
    for (field, value) in ["id":secret, "ref":"bad", "action":"earlier", "agent":"other",
                           "session_id":"private\ninjection", "url":"file://", "previous":cursor] {
        precondition(RevealRequest(open.merging([field:value]) { _,new in new }) == nil)
    }
    for bad in ["", "space inside", "line\nbreak", String(repeating: "x", count: 4097)] {
        precondition(RevealRequest(earlier.merging(["previous":bad]) { _,new in new }) == nil)
    }

    precondition(RevealFailure(status: 409) == .changed)
    precondition(RevealFailure(status: 413) == .limit)
    precondition(RevealFailure(status: 429) == .busy)
    precondition(RevealFailure(status: 503) == .unavailable)
    let client = RevealClient(snapshot)!
    let request = try! client.request(first)
    precondition(request.url?.absoluteString == "http://127.0.0.1:51483/api/reveal")
    precondition(request.httpMethod == "POST" && request.value(forHTTPHeaderField: "Origin") == client.origin)
    precondition(request.value(forHTTPHeaderField: "X-AgentView-Reveal") == secret)
    precondition(request.value(forHTTPHeaderField: "Authorization") == "Bearer " + token)
    let fields = try! JSONDecoder().decode([String:String].self, from: request.httpBody!)
    precondition(fields == open.filter { $0.key != "action" })
    print("Reveal launch, request, identity and cursor checks passed")
}

// Exercise the real AppKit sheet and WKScriptMessageHandlerWithReply with the
// disposable profile. Never use the installed app or personal session files.
@MainActor
func checkRevealWindow(_ view: WKWebView, window: NSWindow, verify: (WKWebView, String) -> Void) {
    func answer(_ code: NSApplication.ModalResponse) {
        view.evaluateJavaScript("document.getElementById('reveal-open').click()")
        let deadline = Date().addingTimeInterval(10)
        while window.attachedSheet == nil && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        }
        guard let sheet = window.attachedSheet else { preconditionFailure("Missing reveal confirmation") }
        window.endSheet(sheet, returnCode: code)
    }

    // A logged-in Mac can still occlude the test window (e.g. a locked screen).
    // Simulate foreground visibility only for this disposable test document.
    view.evaluateJavaScript("if(document.hidden) Object.defineProperty(document, 'hidden', {configurable:true,value:false})")
    verify(view, "!!window.webkit.messageHandlers.reveal && !document.querySelector('#reveal-open').hidden")
    answer(.alertFirstButtonReturn)
    verify(view, "!document.querySelector('#reveal-dialog').open && !document.querySelector('#reveal-events').textContent")
    answer(.alertSecondButtonReturn)
    verify(view, "document.querySelector('#reveal-dialog').open && document.querySelector('#reveal-events').textContent.includes('example')")
    verify(view, "document.querySelector('#reveal-events').clientHeight > 60 && document.querySelector('#reveal-events pre').getBoundingClientRect().height > 0")
    view.evaluateJavaScript("document.querySelector('#reveal-hide').click()")
    verify(view, "!document.querySelector('#reveal-dialog').open && !document.querySelector('#reveal-events').textContent")
    answer(.alertSecondButtonReturn)
    verify(view, "document.querySelector('#reveal-events').textContent.includes('example')")
    window.performClose(nil)
    precondition(window.contentView == nil && !window.isVisible)
    print("Native reveal required consent, displayed synthetic data and cleared on hide and close")
}
#endif
