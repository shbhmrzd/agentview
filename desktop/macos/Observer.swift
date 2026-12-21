import Darwin
import Foundation

// Only the write end of the private lifecycle pipe is kept by the shell.
// Restart, quit and parent death all deliver EOF to the bundled observer.
final class Observer {
    private let child = Process()
    private let input = Pipe()
    private var sent: [String: Bool]?

    init(helper: URL) {
        // Leave environment unset. Assigning nil can clear HOME and the
        // provider roots when Foundation launches a bundled process.
        child.executableURL = helper
        child.arguments = ["serve", "--companion"]
        child.standardInput = input
        child.standardError = FileHandle.nullDevice
    }

    func start(receive: @escaping (Snapshot?) -> Void) throws {
        // Reviews travel back on the same lifecycle pipe. Never block the
        // main thread or deliver SIGPIPE when the helper exits unexpectedly.
        let fd = input.fileHandleForWriting.fileDescriptor
        guard fcntl(fd, F_SETNOSIGPIPE, 1) == 0, fcntl(fd, F_SETFL, O_NONBLOCK) == 0 else {
            throw StreamError.invalid
        }
        let output = Pipe()
        child.standardOutput = output
        try child.run()
        DispatchQueue.global(qos: .utility).async {
            let handle = output.fileHandleForReading
            defer { try? handle.close() }
            var reader = FrameReader()
            do {
                while true {
                    let bytes = handle.availableData
                    if bytes.isEmpty { break }
                    try reader.feed(bytes) { snapshot in
                        // Backpressure bounds queued updates even if the UI stalls.
                        DispatchQueue.main.sync { receive(snapshot) }
                    }
                }
            } catch {
                // Never emit the launch URL, invalid data, or decoding diagnostics.
            }
            DispatchQueue.main.sync { receive(nil) }
        }
    }

    // Called only on the main thread. A short write leaves an incomplete
    // frame, so the caller disconnects rather than appending another line.
    func publish(_ state: ReviewState) -> Bool {
        if state.ack == nil && state.states == sent { return true }
        guard var bytes = try? JSONEncoder().encode(state) else { return false }
        bytes.append(10)
        let fd = input.fileHandleForWriting.fileDescriptor
        let count = bytes.withUnsafeBytes { Darwin.write(fd, $0.baseAddress, $0.count) }
        guard count == bytes.count else { return false }
        sent = state.states
        return true
    }

    func stop() {
        try? input.fileHandleForWriting.close()
    }
}

struct Feed {
    private(set) var snapshot: Snapshot?
    private var lastUpdate: TimeInterval

    init(now: TimeInterval) {
        lastUpdate = now
    }

    mutating func accept(_ update: Snapshot, now: TimeInterval) {
        snapshot = update
        lastUpdate = now
    }

    func expired(now: TimeInterval) -> Bool { now - lastUpdate >= 15 }
}
