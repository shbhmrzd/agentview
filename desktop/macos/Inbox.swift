import Combine
import Darwin
import Foundation

// Deliberately exclude the bearer, launch targets and any transcript text.
// Only the latest recorded failure per source is eligible for this inbox.
struct InboxEntry: Codable, Identifiable, Equatable {
    let id: String
    let source: String
    let agent: Snapshot.Finding.Provider
    let kind: Snapshot.Finding.Kind
    let worker: Bool
    let at: Int64
    var reviewed: Bool

    init(_ signal: Snapshot.Signal, reviewed: Bool) {
        id = signal.id
        source = signal.source
        agent = signal.agent
        kind = signal.kind
        worker = signal.worker
        at = signal.at
        self.reviewed = reviewed
    }
}

private struct InboxFile: Codable {
    let version: Int
    let entries: [InboxEntry]

    static func read(_ url: URL) throws -> [InboxEntry] {
        let fd = Darwin.open(url.path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK)
        if fd < 0 && errno == ENOENT { return [] }
        guard fd >= 0 else { throw CocoaError(.fileReadUnknown) }
        let handle = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        defer { try? handle.close() }
        var info = stat()
        let limit = 128 * 1024
        guard fstat(fd, &info) == 0, (info.st_mode & S_IFMT) == S_IFREG,
              info.st_size <= limit, let data = try handle.read(upToCount: limit + 1),
              data.count == info.st_size else { throw CocoaError(.fileReadCorruptFile) }
        let file = try JSONDecoder().decode(InboxFile.self, from: data)
        guard file.version == 1, file.entries.count <= Snapshot.inboxLimit,
              Set(file.entries.map(\.source)).count == file.entries.count,
              Set(file.entries.map(\.id)).count == file.entries.count,
              file.entries.allSatisfy({
                Snapshot.hex($0.id, length: 32) && Snapshot.hex($0.source, length: 32)
                    && $0.at > 0 && $0.at <= 253402300799
              }) else { throw CocoaError(.fileReadCorruptFile) }
        return file.entries
    }

    func save(_ url: URL) throws {
        let fm = FileManager.default
        let directory = url.deletingLastPathComponent()
        try fm.createDirectory(at: directory, withIntermediateDirectories: true,
                               attributes: [.posixPermissions: 0o700])
        let temp = directory.appendingPathComponent(".inbox-" + UUID().uuidString)
        let data = try JSONEncoder().encode(self)
        let fd = Darwin.open(temp.path, O_CREAT | O_EXCL | O_WRONLY, 0o600)
        guard fd >= 0 else { throw CocoaError(.fileWriteUnknown) }
        defer { try? fm.removeItem(at: temp) }
        let handle = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        try handle.write(contentsOf: data)
        try handle.synchronize()
        try handle.close()
        guard rename(temp.path, url.path) == 0 else { throw CocoaError(.fileWriteUnknown) }
    }
}

// Only opaque finding IDs and review flags cross the private return pipe.
// ack and ok are present together, only in response to an explicit action.
struct ReviewState: Encodable {
    let states: [String: Bool]
    let ack: String?
    let ok: Bool?
}

@MainActor
final class InvestigationInbox: ObservableObject {
    static var defaultFile: URL {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("AgentView/inbox.json")
    }

    @Published private(set) var entries: [InboxEntry] = []
    @Published private(set) var available: Set<String> = []
    @Published private(set) var status = "Starting observer…"
    @Published private(set) var warning: String?
    var pending: Set<String> { Set(entries.filter { !$0.reviewed }.map(\.id)) }
    var onChange: (() -> Void)?

    private let file: URL
    private var needsReload = false
    private var edits: [String: Bool] = [:]

    init(file: URL, now: Date = Date()) {
        self.file = file
        load(now)
    }

    private func load(_ now: Date) {
        do {
            let previous = try InboxFile.read(file)
            let reviewed = Set(previous.filter(\.reviewed).map(\.id))
            var bySource = Dictionary(uniqueKeysWithValues: previous.map { ($0.source, $0) })
            // If a read failed earlier, retry without discarding new in-memory
            // evidence or the user's explicit decisions during that outage.
            for var entry in entries {
                entry.reviewed = edits[entry.id] ?? reviewed.contains(entry.id)
                bySource[entry.source] = entry
            }
            entries = Self.recent(bySource.values, now: now)
            needsReload = false
            warning = nil
            if entries != previous { save() }
            edits.removeAll()
        } catch {
            needsReload = true
            warning = "Couldn’t read inbox.json. Reviews are temporary. Restore the file or move it aside, then retry."
        }
    }

    private static func recent(_ rows: Dictionary<String, InboxEntry>.Values, now: Date) -> [InboxEntry] {
        let seconds = Int64(now.timeIntervalSince1970)
        let sorted = rows.filter { $0.at >= seconds - 7 * 86400 && $0.at <= seconds }.sorted {
            $0.at == $1.at ? $0.source < $1.source : $0.at > $1.at
        }
        return Array(sorted.prefix(Snapshot.inboxLimit))
    }

    private func save() {
        guard !needsReload else { return }
        do {
            try InboxFile(version: 1, entries: entries).save(file)
            warning = nil
        } catch {
            warning = "Changes are only in memory. Check available space and folder permissions, then retry."
        }
    }

    func retrySave() {
        if needsReload { load(Date()) } else { save() }
        onChange?()
    }

    func disconnect(_ reason: String) {
        available = []
        status = reason
    }

    func review(_ id: String, reviewed: Bool) {
        guard let index = entries.firstIndex(where: { $0.id == id }),
              entries[index].reviewed != reviewed else { return }
        entries[index].reviewed = reviewed
        if needsReload { edits[id] = reviewed }
        save()
        onChange?()
    }

    // Accept the frame first. A replacement, an expired row or a disconnected
    // source must invalidate a pending dashboard command, even on the same path.
    func reviewState(_ command: Snapshot.Review? = nil) -> ReviewState {
        let ok = command.map(commitReview)
        var states: [String: Bool] = [:]
        if warning == nil {
            for entry in entries where available.contains(entry.id) {
                states[entry.id] = entry.reviewed
            }
        }
        return ReviewState(states: states, ack: command?.nonce, ok: ok)
    }

    private func commitReview(_ command: Snapshot.Review) -> Bool {
        guard warning == nil, available.contains(command.id),
              let index = entries.firstIndex(where: { $0.id == command.id }) else { return false }
        if entries[index].reviewed == command.reviewed { return true }
        // A browser caller needs a durable answer. Unlike a native edit, a
        // failed remote write must not silently take effect on a future retry.
        var next = entries
        next[index].reviewed = command.reviewed
        do {
            try InboxFile(version: 1, entries: next).save(file)
            entries = next
            return true
        } catch {
            warning = "Dashboard review wasn’t saved. Check available space and folder permissions, then retry."
            return false
        }
    }

    // The caller may alert only on these newly committed live observations.
    // A restored, reviewed, replayed or expired finding never triggers an alert.
    func accept(_ snapshot: Snapshot, now: Date = Date()) -> [String] {
        var rows = Dictionary(uniqueKeysWithValues: entries.map { ($0.source, $0) })
        var fresh = Set<String>()
        let seconds = Int64(now.timeIntervalSince1970)
        for signal in snapshot.inbox {
            let previous = rows[signal.source]
            let same = previous?.id == signal.id
            rows[signal.source] = InboxEntry(signal, reviewed: same && previous?.reviewed == true)
            if !same && signal.live && signal.at <= seconds && signal.at >= seconds - 300 {
                fresh.insert(signal.id)
            }
        }
        let next = Self.recent(rows.values, now: now)
        let ids = Set(next.map(\.id))
        if entries != next {
            entries = next
            edits = edits.filter { ids.contains($0.key) }
            save()
        }
        let valid = ids.intersection(snapshot.inbox.map(\.id))
        if valid != available { available = valid }
        var parts = [snapshot.status.label]
        if snapshot.omitted > 0 { parts.append("\(snapshot.omitted) omitted") }
        if snapshot.undated > 0 { parts.append("\(snapshot.undated) without usable time") }
        let message = parts.joined(separator: " · ")
        if status != message { status = message }
        guard warning == nil else { return [] }
        return entries.compactMap { fresh.contains($0.id) && !$0.reviewed ? $0.id : nil }
    }
}
