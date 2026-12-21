import Foundation

// Only the write end of the private lifecycle pipe is kept by the shell.
// Restart, quit and parent death all deliver EOF to the bundled observer.
final class Observer {
    private let child = Process()
    private let input = Pipe()

    init(helper: URL) {
        // Leave environment unset. Assigning nil can clear HOME and the
        // provider roots when Foundation launches a bundled process.
        child.executableURL = helper
        child.arguments = ["serve", "--companion"]
        child.standardInput = input
        child.standardError = FileHandle.nullDevice
    }

    func start(receive: @escaping (Snapshot?) -> Void) throws {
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
