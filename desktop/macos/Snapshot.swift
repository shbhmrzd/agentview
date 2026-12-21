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
        enum Provider: String, Decodable {
            case codex, claude
            var label: String { self == .claude ? "Claude Code" : "Codex" }
        }
        enum Kind: String, Decodable {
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

    let version: Int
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

    private static func hex(_ value: String, length: Int) -> Bool {
        value.utf8.count == length && value.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }

    static func parse(_ data: Data) throws -> Snapshot {
        let snapshot = try JSONDecoder().decode(Snapshot.self, from: data)
        guard snapshot.version == 1, snapshot.dashboard != nil,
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
    static let limit = 16 * 1024
    private var pending = Data()
    private var origin: URL?

    mutating func feed(_ bytes: Data, receive: (Snapshot) -> Void) throws {
        for byte in bytes {
            if byte == 10 {
                let snapshot = try Snapshot.parse(pending)
                guard origin == nil || snapshot.dashboard == origin else { throw StreamError.invalid }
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
