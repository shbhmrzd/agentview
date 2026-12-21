#if AGENTVIEW_TESTS
import Foundation

func runCompanionTests() {
    let token = String(repeating: "b", count: 64)
    let dashboard = "http://127.0.0.1:51483/#token=\(token)"
    let target = String(repeating: "a", count: 32)
    let item = #"{"agent":"codex","target":"\#(target)","kind":"tool","at":1777000000}"#
    let stable = String(repeating: "d", count: 32)
    let source = String(repeating: "e", count: 32)
    let signal = #"{"agent":"codex","target":"\#(target)","kind":"tool","at":1777000000,"id":"\#(stable)","source":"\#(source)","worker":false,"live":true}"#
    let valid = #"{"version":1,"url":"\#(dashboard)","status":"ready","sources":2,"count":1,"undated":1,"items":[\#(item)],"omitted":0,"inbox":[\#(signal)]}"#
    func accepts(_ line: String) -> Bool {
        (try? Snapshot.parse(Data(line.utf8))) != nil
    }

    func tryParse(_ line: String) -> Snapshot { try! Snapshot.parse(Data(line.utf8)) }
    let snapshot = tryParse(valid)
    precondition(snapshot.inbox.count == 1 && snapshot.inbox[0].id == stable && snapshot.inbox[0].live)
    precondition(!accepts(valid.replacingOccurrences(of: stable, with: "private-session")))
    precondition(!accepts(valid.replacingOccurrences(of: source, with: "/private/path")))
    precondition(!accepts(valid.replacingOccurrences(of: signal, with: signal + "," + signal)))
    precondition(!accepts(valid.replacingOccurrences(of: #""omitted":0"#, with: #""omitted":-1"#)))
    precondition(snapshot.dashboard?.absoluteString == dashboard)
    precondition(snapshot.destination(for: target)?.absoluteString == dashboard + "&failure=" + target)
    precondition(snapshot.destination(for: target + "&next=invalid") == nil)
    let frozen = snapshot.destination(for: target)!
    precondition(snapshot.permits(frozen) && !snapshot.permits(URL(string: frozen.absoluteString + "&more")!))
    checkDashboardRoutes(snapshot, failure: frozen,
        replacement: tryParse(valid.replacingOccurrences(of: "51483", with: "51484")))
    let different = valid.replacingOccurrences(of: target, with: String(repeating: "c", count: 32))
    precondition(tryParse(different).permits(frozen))
    precondition(!tryParse(different.replacingOccurrences(of: "51483", with: "51484")).permits(frozen))
    for badURL in [
        "https://127.0.0.1:51483/#token=\(token)", dashboard + "&next=invalid",
        "http://127.0.0.1:51483@evil.example/#token=\(token)",
        "http://127.0.0.1:0/#token=\(token)", "http://127.0.0.1:65536/#token=\(token)",
        "http://127.0.0.1:51483/?token=\(token)", "http://127.0.0.1:51483/#token=\(token.uppercased())",
        "file:///tmp/invalid", "http://localhost:51483/#token=\(token)"
    ] {
        precondition(!accepts(valid.replacingOccurrences(of: dashboard, with: badURL)))
    }
    for (old, new) in [
        (target, "abc"), (target, target.uppercased()), ("codex", "unexpected"),
        ("tool", "arbitrary"), ("ready", "unknown"), ("1777000000", "-1"),
        (#""version":1"#, #""version":2"#), (#""sources":2"#, #""sources":1"#),
        (#""count":1"#, #""count":0"#), (#""undated":1"#, #""undated":-1"#)
    ] {
        precondition(!accepts(valid.replacingOccurrences(of: old, with: new)))
    }
    for state in ["ready", "partial", "unavailable", "indexing"] {
        let empty = #"{"version":1,"url":"\#(dashboard)","status":"\#(state)","sources":0,"count":0,"undated":0,"items":[],"omitted":0,"inbox":[]}"#
        precondition(accepts(empty))
    }

    var parser = FrameReader()
    var updates = [Snapshot]()
    let next = valid.replacingOccurrences(of: "codex", with: "claude")
    let inputs = Data((valid + "\n" + next + "\n").utf8)
    try! parser.feed(inputs.prefix(12)) { updates.append($0) }
    precondition(updates.isEmpty)
    try! parser.feed(inputs.dropFirst(12)) { updates.append($0) }
    precondition(updates.map { $0.items[0].agent.label } == ["Codex", "Claude Code"])
    let changedURL = valid.replacingOccurrences(of: "51483", with: "51484")
    for invalid in [Data((changedURL + "\n").utf8), Data(repeating: 65, count: FrameReader.limit + 1)] {
        do {
            try parser.feed(invalid) { _ in fatalError("Unexpected frame") }
            fatalError("Accepted invalid stream")
        } catch { }
    }

    var feed = Feed(now: 10)
    precondition(!feed.expired(now: 24) && feed.expired(now: 25))
    feed.accept(snapshot, now: 20)
    precondition(!feed.expired(now: 34) && feed.expired(now: 35))
    print("Companion frame, URL, stream and watchdog tests passed")
    precondition(CommandLine.arguments.count == 3)
    try! checkLiveObserver(URL(fileURLWithPath: CommandLine.arguments[1]), profile: CommandLine.arguments[2])
}

// Use the same launch path as the app. The build script supplies a temporary
// profile to this process so that the test also covers environment inheritance.
private func checkLiveObserver(_ helper: URL, profile: String) throws {
    let environment = ProcessInfo.processInfo.environment
    for key in ["HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR"] {
        precondition(environment[key] == profile, "Expected an isolated test profile")
    }
    let files = FileManager.default
    let root = URL(fileURLWithPath: profile, isDirectory: true)
    let projects = root.appendingPathComponent("projects")
    try files.createDirectory(at: projects, withIntermediateDirectories: false)
    try files.createDirectory(at: root.appendingPathComponent("sessions"), withIntermediateDirectories: false)
    let at = ISO8601DateFormatter().string(from: Date().addingTimeInterval(-60))
    let request = #"{"type":"assistant","timestamp":"\#(at)","sessionId":"synthetic","message":{"role":"assistant","content":[{"type":"tool_use","id":"call-1","name":"Bash","input":{"command":"example"}}]}}"#
    let line = #"{"type":"user","timestamp":"\#(at)","sessionId":"synthetic","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-1","is_error":true,"content":"example"}]}}"#
    try Data((request + "\n" + line + "\n").utf8).write(to: projects.appendingPathComponent("synthetic.jsonl"))

    let observer = Observer(helper: helper)
    var received = false
    var closed = false
    var samples = 0
    var ready: Snapshot?
    try observer.start { frame in
        guard let frame else { closed = true; return }
        samples += 1
        if frame.status == .ready, frame.sources == 1, frame.count == 1,
           frame.items.first?.agent == .claude, frame.items.first?.kind == .tool,
           frame.inbox.count == 1, !frame.inbox[0].live, !frame.inbox[0].worker,
           frame.inbox[0].target == frame.items[0].target, frame.omitted == 0 {
            received = true
            ready = frame
        }
    }
    let deadline = Date().addingTimeInterval(20)
    while !received && !closed && Date() < deadline {
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    }
    if let ready, environment["AGENTVIEW_WEBKIT_TESTS"] == "1" {
        MainActor.assumeIsolated { checkWebKit(ready) }
    }
    observer.stop()
    let stopDeadline = Date().addingTimeInterval(10)
    while !closed && Date() < stopDeadline {
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    }
    precondition(received && closed, "Expected a synthetic failure and observer shutdown on EOF (samples=\(samples),received=\(received),closed=\(closed))")
    print("Swift observer received the synthetic failure and disconnected on EOF")
}
#endif
