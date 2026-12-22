import Foundation

enum StreamError: Error {
    case invalid
}

// The menu never needs paths, prompts, arguments, or raw provider IDs.
struct Snapshot: Decodable {
    enum Health: String, Decodable {
        case indexing, ready, partial, unavailable

        var label: String {
            switch self {
            case .indexing: return "Indexing sessions"
            case .ready: return "Watching local files"
            case .partial: return "Partial coverage"
            case .unavailable: return "Session locations unavailable"
            }
        }
    }

    struct Finding: Decodable {
        enum Provider: String, Codable {
            case codex, claude
            var label: String { self == .claude ? "Claude Code" : "Codex" }
        }
        enum Kind: String, Codable {
            case tool, hook, api, other
            var label: String {
                switch self {
                case .tool: return "Tool failure"
                case .hook: return "Hook failure"
                case .api: return "API failure"
                case .other: return "Failure"
                }
            }
        }
        let agent: Provider
        let target: String
        let kind: Kind
        let at: Int64
    }

    // Only id and source survive observer launches. The target is temporary.
    struct Signal: Decodable {
        let id: String
        let source: String
        let agent: Finding.Provider
        let kind: Finding.Kind
        let worker: Bool
        let at: Int64
        let live: Bool
        let target: String
    }

    struct Review: Decodable {
        let id: String
        let reviewed: Bool
        let nonce: String
    }

    let review: Review?
    static let inboxLimit = 200
    let inbox: [Signal]
    let omitted: Int
    let version: Int
    let reveal_key: String?
    private let url: String
    let status: Health
    let sources: Int
    let count: Int
    let undated: Int
    let items: [Finding]

    // Accept only the exact launch URL emitted by this build of the bundled helper.
    // Check the original bytes before Foundation can normalize escapes or hostnames.
    var dashboard: URL? {
        let prefix = "http://127.0.0.1:"
        guard url.hasPrefix(prefix) else { return nil }
        let parts = String(url.dropFirst(prefix.count)).components(separatedBy: "/#token=")
        guard parts.count == 2, let port = UInt16(parts[0]), port > 0,
              String(port) == parts[0], Self.hex(parts[1], length: 64) else { return nil }
        return URL(string: url)
    }

    func destination(for target: String) -> URL? {
        guard dashboard != nil, Self.hex(target, length: 32) else { return nil }
        return URL(string: url + "&failure=" + target)
    }

    // Menu rows stay pinned during tracking. An old row can still open within
    // the same launch, but never after the observer changed ports or tokens.
    func permits(_ link: URL) -> Bool {
        guard let dashboard else { return false }
        if link == dashboard { return true }
        let prefix = dashboard.absoluteString + "&failure="
        guard link.absoluteString.hasPrefix(prefix) else { return false }
        return destination(for: String(link.absoluteString.dropFirst(prefix.count))) == link
    }

    static func hex(_ value: String, length: Int) -> Bool {
        value.utf8.count == length && value.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }

    private var validInbox: Bool {
        guard omitted >= 0, omitted <= sources, inbox.count <= Self.inboxLimit,
              inbox.count <= sources - omitted,
              Set(inbox.map(\.id)).count == inbox.count,
              Set(inbox.map(\.source)).count == inbox.count,
              Set(inbox.map(\.target)).count == inbox.count else { return false }
        return inbox.allSatisfy { signal in
            signal.at > 0 && signal.at <= 253402300799 &&
                [signal.id, signal.source, signal.target].allSatisfy { Self.hex($0, length: 32) }
        }
    }

    static func parse(_ data: Data) throws -> Snapshot {
        let snapshot = try JSONDecoder().decode(Snapshot.self, from: data)
        if let key = snapshot.reveal_key {
            guard hex(key, length: 64), snapshot.dashboard?.fragment != "token=" + key else { throw StreamError.invalid }
        }
        if let command = snapshot.review {
            guard hex(command.id, length: 32), hex(command.nonce, length: 32) else {
                throw StreamError.invalid
            }
        }
        guard snapshot.version == 1, snapshot.dashboard != nil, snapshot.validInbox,
              snapshot.count >= 0, snapshot.undated >= 0,
              snapshot.sources >= snapshot.count, snapshot.undated <= snapshot.sources - snapshot.count,
              snapshot.items.count == min(snapshot.count, 5),
              snapshot.items.allSatisfy({ $0.at > 0 && $0.at <= 253402300799 && hex($0.target, length: 32) }),
              Set(snapshot.items.map(\.target)).count == snapshot.items.count else {
            throw StreamError.invalid
        }
        return snapshot
    }
}

// A single reader per launch. Bound partial lines and never change origins mid-stream.
struct FrameReader {
    static let limit = 64 * 1024
    private var pending = Data()
    private var origin: URL?
    private var privateKey: String?

    mutating func feed(_ bytes: Data, receive: (Snapshot) -> Void) throws {
        for byte in bytes {
            if byte == 10 {
                let snapshot = try Snapshot.parse(pending)
                guard origin == nil || (snapshot.dashboard == origin && snapshot.reveal_key == privateKey) else {
                    throw StreamError.invalid
                }
                privateKey = snapshot.reveal_key
                origin = snapshot.dashboard
                pending.removeAll(keepingCapacity: true)
                receive(snapshot)
            } else {
                guard pending.count < Self.limit else { throw StreamError.invalid }
                pending.append(byte)
            }
        }
    }
}
