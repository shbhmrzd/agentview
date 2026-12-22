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
    let command = #"{"id":"\#(stable)","reviewed":true,"nonce":"\#(source)"}"#
    let requested = valid.dropLast() + #","review":\#(command)}"#
    let review = tryParse(String(requested)).review!
    precondition(review.id == stable && review.reviewed && review.nonce == source)
    for invalid in [command.replacingOccurrences(of: stable, with: "bad"),
                    command.replacingOccurrences(of: source, with: "invalid"),
                    command.replacingOccurrences(of: "true", with: "1")] {
        precondition(!accepts(requested.replacingOccurrences(of: command, with: invalid)))
    }
    checkRevealProtocol(frame: valid, token: token)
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
    MainActor.assumeIsolated {
        try! checkLiveObserver(URL(fileURLWithPath: CommandLine.arguments[1]), profile: CommandLine.arguments[2])
    }
}

// Use the same launch path as the app. The build script supplies a temporary
// profile to this process so that the test also covers environment inheritance.
@MainActor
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
    let file = root.appendingPathComponent("reviews.json")
    let inbox = InvestigationInbox(file: file)
    var received = false
    var checking = false
    var stopping = false
    var ready: Snapshot?
    var closed = false
    var samples = 0
    try observer.start { frame in
        guard let frame else { closed = true; return }
        if stopping { return }
        samples += 1
        _ = inbox.accept(frame)
        precondition(observer.publish(inbox.reviewState(frame.review)))
        if checking { return }
        if frame.status == .ready, frame.sources == 1, frame.count == 1,
           frame.items.first?.agent == .claude, frame.items.first?.kind == .tool,
           frame.inbox.count == 1, !frame.inbox[0].live, !frame.inbox[0].worker,
           frame.inbox[0].target == frame.items[0].target, frame.omitted == 0 {
            checking = true
            Task { @MainActor in

                do {
                    try await checkSharedReview(frame)
                    ready = frame
                    received = inbox.pending.isEmpty &&
                        InvestigationInbox(file: file).entries.first?.reviewed == true
                } catch {
                    // Keep request details and private launch URL out of failure output.
                }
            }
        }
    }
    let deadline = Date().addingTimeInterval(20)
    while !received && !closed && Date() < deadline {
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    }
    if let ready, environment["AGENTVIEW_WEBKIT_TESTS"] == "1" {
        checkWebKit(ready)
        precondition(inbox.pending.count == 1 && InvestigationInbox(file: file).entries.first?.reviewed == false)
    }
    stopping = true
    observer.stop()
    let stopDeadline = Date().addingTimeInterval(10)
    while !closed && Date() < stopDeadline {
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    }
    precondition(received && closed, "Expected a synthetic failure and observer shutdown on EOF (samples=\(samples),received=\(received),closed=\(closed))")
    print("Swift observer shared a durable synthetic review and disconnected on EOF")
}

// Cross both private pipes through the authenticated loopback dashboard.
// Bootstrap can race the observer consuming its first set of review flags.
@MainActor
private func checkSharedReview(_ frame: Snapshot) async throws {
    let dashboard = frame.dashboard!
    let origin = "http://127.0.0.1:\(dashboard.port!)"
    let token = dashboard.fragment!.dropFirst("token=".count)
    let target = frame.inbox[0].target
    let session = URLSession(configuration: .ephemeral)
    defer { session.invalidateAndCancel() }

    func request(_ path: String, body: Data? = nil) async throws -> [String: Any] {
        var request = URLRequest(url: URL(string: origin + path)!, timeoutInterval: 5)
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        if let body {
            request.httpMethod = "POST"
            request.setValue(origin, forHTTPHeaderField: "Origin")
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = body
        }
        let (data, response) = try await session.data(for: request)
        guard (response as? HTTPURLResponse)?.statusCode == 200,
              let json = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        else { throw StreamError.invalid }
        return json
    }
    for _ in 0..<30 {
        let snapshot = try await request("/api/sessions")
        if let states = snapshot["desktop_reviews"] as? [String: Bool], states[target] == false {
            let body = try JSONSerialization.data(withJSONObject: ["target": target, "reviewed": true])
            let result = try await request("/api/desktop-review", body: body)
            guard result["target"] as? String == target,
                  result["reviewed"] as? Bool == true else { throw StreamError.invalid }
            return
        }
        try await Task.sleep(nanoseconds: 100_000_000)
    }
    throw StreamError.invalid
}
#endif
