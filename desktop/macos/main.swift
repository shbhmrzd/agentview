import AppKit

#if AGENTVIEW_TESTS
runCompanionTests()
runNotificationTests()
MainActor.assumeIsolated { try! runInboxTests() }
#else
MainActor.assumeIsolated {
    let app = NSApplication.shared
    let delegate = Companion(inbox: InvestigationInbox(file: InvestigationInbox.defaultFile))
    app.delegate = delegate
    withExtendedLifetime(delegate) { app.run() }
}
#endif
