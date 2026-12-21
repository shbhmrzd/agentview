import AppKit

#if AGENTVIEW_TESTS
runCompanionTests()
#else
MainActor.assumeIsolated {
    let app = NSApplication.shared
    let delegate = Companion()
    app.delegate = delegate
    withExtendedLifetime(delegate) { app.run() }
}
#endif
