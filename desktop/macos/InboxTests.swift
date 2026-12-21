#if AGENTVIEW_TESTS
import Foundation

@MainActor
func runInboxTests() throws {
    let files = FileManager.default
    let root = files.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    try files.createDirectory(at: root, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
    defer { try? files.removeItem(at: root) }
    let file = root.appendingPathComponent("state/inbox.json")
    let stamp = Int64(Date().timeIntervalSince1970)
    let now = Date(timeIntervalSince1970: Double(stamp))
    let day: Int64 = 86_400
    let token = String(repeating: "b", count: 64)
    let url = "http://127.0.0.1:54638/#token=" + token

    // Model the actual split between a stable finding and a per-launch shortcut.
    typealias Row = [String: Any]
    func key(_ value: Int) -> String { String(format: "%032llx", UInt64(value)) }
    func row(_ id: Int, source: Int = 1, target: Int = 1, live: Bool = false, age: Int64 = 10) -> Row {
        ["id": key(id), "source": key(10_000 + source), "target": key(20_000 + target),
         "agent": "claude", "kind": "tool", "at": stamp - age, "worker": true, "live": live]
    }
    func frame(_ rows: [Row]) throws -> Snapshot {
        let recent = rows.filter { ($0["at"] as! Int64) >= stamp - day }
        let payload: Row = [
            "version": 1, "url": url, "status": "ready", "sources": rows.count, "count": recent.count,
            "undated": 0, "items": Array(recent.prefix(5)), "omitted": 0, "inbox": rows
        ]
        return try Snapshot.parse(JSONSerialization.data(withJSONObject: payload))
    }

    // Native and dashboard edits share a single durable decision per finding.
    let bridgeFile = root.appendingPathComponent("bridge.json")
    let bridge = InvestigationInbox(file: bridgeFile, now: now)
    let mark = Snapshot.Review(id: key(1), reviewed: true, nonce: key(500))
    let reopen = Snapshot.Review(id: key(1), reviewed: false, nonce: key(501))
    _ = bridge.accept(try frame([row(1)]), now: now)
    let bootstrap = bridge.reviewState()
    let wire = try JSONSerialization.jsonObject(with: JSONEncoder().encode(bootstrap)) as! Row
    precondition(Set(wire.keys) == ["states"] && bootstrap.states == [key(1): false])
    let acknowledged = bridge.reviewState(mark)
    let reply = try JSONSerialization.jsonObject(with: JSONEncoder().encode(acknowledged)) as! Row
    precondition(Set(reply.keys) == ["states", "ack", "ok"] && acknowledged.ack == key(500))
    precondition(acknowledged.ok == true && acknowledged.states == [key(1): true])
    precondition(InvestigationInbox(file: bridgeFile, now: now).entries.first?.reviewed == true)
    precondition(bridge.reviewState(reopen).ok == true && bridge.pending == [key(1)])
    precondition(InvestigationInbox(file: bridgeFile, now: now).entries.first?.reviewed == false)
    bridge.review(key(1), reviewed: true)
    precondition(bridge.reviewState().states == [key(1): true])
    bridge.disconnect("Offline")
    precondition(bridge.reviewState(reopen).ok == false && bridge.reviewState().states.isEmpty)
    _ = bridge.accept(try frame([row(2)]), now: now)
    let stale = bridge.reviewState(mark)
    precondition(stale.ack == mark.nonce && stale.ok == false && stale.states == [key(2): false])
    precondition(bridge.pending == [key(2)], "Never transfer a review to a replacement")

    let inbox = InvestigationInbox(file: file, now: now)
    let initial = try frame([row(1)])
    precondition(inbox.accept(initial, now: now).isEmpty, "Historical failures must not alert")
    precondition(inbox.pending == [key(1)] && inbox.entries.first?.worker == true)
    inbox.review(key(1), reviewed: true)
    precondition(inbox.pending.isEmpty && inbox.warning == nil)

    let retry = try frame([row(2, target: 2, live: true)])
    precondition(inbox.accept(retry, now: now) == [key(2)], "Same-second failure must reopen its source")
    precondition(inbox.accept(retry, now: now).isEmpty, "Repeated heartbeat must not alert twice")
    precondition(inbox.entries.count == 1 && inbox.available == [key(2)])
    inbox.review(key(1), reviewed: true)
    precondition(inbox.pending == [key(2)], "An old action must not review a replacement")
    inbox.review(key(2), reviewed: true)
    inbox.disconnect("Disconnected")
    precondition(inbox.available.isEmpty && inbox.entries.count == 1)

    let bytes = try Data(contentsOf: file)
    let mode = try files.attributesOfItem(atPath: file.path)[.posixPermissions] as! NSNumber
    precondition(mode.intValue & 0o077 == 0, "The inbox must be private to the current user")
    let json = try JSONSerialization.jsonObject(with: bytes) as! Row
    precondition(Set(json.keys) == ["entries", "version"])
    let text = String(decoding: bytes, as: UTF8.self)
    for secret in [token, "127.0.0.1", key(20_002), "target", root.path] {
        precondition(!text.contains(secret), "Launch data must not be persisted")
    }

    let relaunched = InvestigationInbox(file: file, now: now)
    precondition(relaunched.pending.isEmpty && relaunched.entries.first?.reviewed == true)
    precondition(relaunched.available.isEmpty, "The old target must not be reused")
    let rotated = try frame([row(2, target: 3, live: true)])
    precondition(relaunched.accept(rotated, now: now).isEmpty)
    precondition(relaunched.available == [key(2)] && relaunched.pending.isEmpty)
    relaunched.review(key(2), reviewed: false)
    precondition(InvestigationInbox(file: file, now: now).pending == [key(2)])

    let late = try frame([row(3, source: 2, target: 4, live: true, age: 301)])
    precondition(relaunched.accept(late, now: now).isEmpty, "Do not alert on late observations")
    let expired = InvestigationInbox(file: file, now: now.addingTimeInterval(Double(day * 7 + 1)))
    precondition(expired.entries.isEmpty, "Old entries must expire across a restart")

    // A large workspace can have more findings than fit in the menu or the store.
    let full = InvestigationInbox(file: root.appendingPathComponent("full.json"), now: now)
    let many = try frame((1...200).map { row($0, source: $0, target: $0, age: Int64($0 + 60)) })
    precondition(full.accept(many, now: now).isEmpty && full.entries.count == 200)
    var filter = InboxFilter()
    let first = full.entries[0]
    precondition(filter.rows(full.entries).count == 200 && !filter.active)
    filter.provider = .codex
    precondition(filter.active && filter.rows(full.entries).isEmpty)
    filter.provider = .claude
    filter.kind = .api
    precondition(filter.rows(full.entries).isEmpty)
    filter.kind = .tool
    full.review(first.id, reviewed: true)
    precondition(filter.rows(full.entries).count == 199)
    filter.reviewed = true
    precondition(filter.rows(full.entries).map(\.id) == [first.id])
    precondition(filter.replacement(for: first, in: full.entries) == nil)
    let updated = try frame([row(301, source: 1, age: 61)])
    _ = full.accept(updated, now: now)
    precondition(filter.rows(full.entries).isEmpty)
    precondition(filter.replacement(for: first, in: full.entries)?.id == key(301))
    let newest = try frame([row(201, source: 201, target: 201)])
    precondition(full.accept(newest, now: now).isEmpty)
    precondition(full.entries.count == 200 && full.entries.first?.id == key(201))
    precondition(!full.pending.contains(key(200)), "Oldest finding should have been evicted")

    // A file in place of the intended directory reliably blocks writes, even as root.
    let blocked = root.appendingPathComponent("blocked")
    let bad = Data("invalid inbox".utf8)
    try bad.write(to: blocked)
    let unavailable = InvestigationInbox(file: blocked.appendingPathComponent("state.json"), now: now)
    precondition(unavailable.accept(retry, now: now).isEmpty && unavailable.warning != nil)
    let corrupt = InvestigationInbox(file: blocked, now: now)
    precondition(corrupt.warning != nil && corrupt.accept(retry, now: now).isEmpty)
    corrupt.retrySave()
    let preserved = try Data(contentsOf: blocked)
    precondition(preserved == bad, "A corrupt store must never be overwritten silently")
    // A write failure after a successful load must suppress notifications.
    // Explicit review decisions survive a retry without backfilling alerts.
    let directory = root.appendingPathComponent("obstruction")
    let recoveringFile = directory.appendingPathComponent("inbox.json")
    let recovering = InvestigationInbox(file: recoveringFile, now: now)
    try bad.write(to: directory)
    precondition(recovering.accept(retry, now: now).isEmpty && recovering.warning != nil)
    recovering.review(key(2), reviewed: true)
    try files.removeItem(at: directory)
    recovering.retrySave()
    precondition(recovering.warning == nil && recovering.accept(retry, now: now).isEmpty)
    let restored = InvestigationInbox(file: recoveringFile, now: now)
    precondition(restored.entries.first?.reviewed == true)
    // Blocking writes during a dashboard edit must not change the live
    // decision, acknowledge it, or replay it later from a retry.
    let old = root.appendingPathComponent("old-directory")
    try files.moveItem(at: directory, to: old)
    try bad.write(to: directory)
    let reject = recovering.reviewState(Snapshot.Review(id: key(2), reviewed: false, nonce: key(502)))
    precondition(reject.ok == false && reject.states.isEmpty && recovering.warning != nil)
    precondition(recovering.entries.first?.reviewed == true)
    try files.removeItem(at: directory)
    try files.moveItem(at: old, to: directory)
    recovering.retrySave()
    precondition(recovering.reviewState().states == [key(2): true])
    precondition(InvestigationInbox(file: recoveringFile, now: now).entries.first?.reviewed == true)
    print("Inbox persistence, review, deduplication, retention and failure tests passed")
}
#endif
