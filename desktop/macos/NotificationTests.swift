#if AGENTVIEW_TESTS
import Foundation
import UserNotifications

private final class NotificationDefaults: UserDefaults {
    private var enabled = false
    override func bool(forKey defaultName: String) -> Bool { enabled }
    override func set(_ value: Bool, forKey defaultName: String) { enabled = value }
}

private final class MockAlerts: AlertDelivery {
    var category: UNNotificationCategory!
    var available = true
    var prompts = 0
    var allowed = true
    var deferPermission = false
    var permissionResult: ((Bool?) -> Void)?
    var restored: [String] = []
    var requests: [UNNotificationRequest] = []
    var removed = Set<String>()
    var clears = 0
    var didPost = true

    func register(_ delegate: UNUserNotificationCenterDelegate, category: UNNotificationCategory) -> Bool {
        self.category = category
        return available
    }
    func permission(prompt: Bool, completion: @escaping (Bool?) -> Void) {
        if prompt { prompts += 1 }
        if deferPermission { permissionResult = completion }
        else { completion(allowed) }
    }
    func existing(completion: @escaping ([String]) -> Void) { completion(restored) }
    func post(_ request: UNNotificationRequest, completion: @escaping (Bool) -> Void) {
        requests.append(request)
        completion(didPost)
    }
    func remove(_ identifiers: [String]) { removed.formUnion(identifiers) }
    func clear() { clears += 1 }
}

func runNotificationTests() {
    MainActor.assumeIsolated {
        let alerts = MockAlerts()
        let preferences = NotificationDefaults()
        var now: TimeInterval = 0
        let a = String(repeating: "a", count: 32)
        let b = String(repeating: "b", count: 32)
        let c = String(repeating: "c", count: 32)
        let unavailable = MockAlerts()
        unavailable.available = false
        let noBundle = FailureNotifications(delivery: unavailable, defaults: preferences, clock: { now })
        noBundle.register()
        noBundle.setEnabled(true)
        precondition(!noBundle.enabled && unavailable.prompts == 0)

        let subject = FailureNotifications(delivery: alerts, defaults: preferences, clock: { now })
        subject.register()
        subject.reconcile([a, b, c], available: [a, b, c], indexing: false)
        subject.deliver([a])
        precondition(alerts.requests.isEmpty && !subject.enabled && alerts.prompts == 0)
        precondition(alerts.category.actions.count == 2)
        alerts.allowed = false
        subject.setEnabled(true)
        precondition(alerts.prompts == 1 && !subject.enabled && subject.label.contains("Settings"))
        alerts.allowed = true
        subject.setEnabled(true)
        precondition(subject.enabled && alerts.prompts == 2 && alerts.requests.isEmpty)
        subject.deliver(["invalid", a, b])
        subject.deliver([b])
        precondition(alerts.requests.count == 1)
        let first = alerts.requests[0]
        precondition(first.identifier == a && first.trigger == nil && first.content.userInfo.isEmpty)
        let category = alerts.category.identifier
        precondition(first.content.categoryIdentifier == category)
        precondition(first.content.title == "New failure recorded")
        precondition(first.content.body == "Inspect the finding in AgentView. A later retry may have succeeded.")
        now = 30
        subject.deliver([a])
        subject.deliver([c])
        precondition(alerts.requests.map(\.identifier) == [a, c])
        subject.reconcile([b, c], available: [b, c], indexing: false)
        precondition(alerts.removed == [a])

        // A launch from Notification Center can precede the observer's first frame.
        let restored = MockAlerts()
        restored.restored = [a, c]
        let next = FailureNotifications(delivery: restored, defaults: preferences, clock: { now })
        var actions = [String]()
        next.onAction = { actions.append($0 + ($1 ? "review" : "inspect")) }
        next.register()
        precondition(next.enabled && restored.prompts == 0 && restored.removed.isEmpty)
        let inspect = restored.category.actions[0].identifier
        let review = restored.category.actions[1].identifier
        next.respond(id: c, category: category, action: UNNotificationDefaultActionIdentifier)
        precondition(actions.isEmpty)
        next.reconcile([b, c], available: [], indexing: true)
        precondition(actions.isEmpty)
        next.reconcile([b, c], available: [c], indexing: true)
        precondition(actions == [c + "inspect"])
        next.respond(id: b, category: category, action: review)
        next.reconcile([c], available: [c], indexing: false)
        next.reconcile([b, c], available: [b, c], indexing: false)
        next.respond(id: c, category: category, action: inspect)
        next.respond(id: c, category: category, action: review)
        next.respond(id: c, category: category, action: UNNotificationDismissActionIdentifier)
        next.respond(id: a, category: category, action: review)
        next.respond(id: "invalid", category: category, action: inspect)
        next.respond(id: b, category: "unexpected", action: inspect)
        precondition(actions == [c + "inspect", c + "inspect", c + "review"])
        precondition(restored.removed == [a])
        next.reconcile([b, c], available: [], indexing: false)
        next.respond(id: c, category: category, action: review)
        next.reconcile([b, c], available: [], indexing: true)
        next.respond(id: b, category: category, action: inspect)
        now += 181
        next.reconcile([b, c], available: [b, c], indexing: false)
        precondition(actions.count == 3)
        precondition(restored.category.actions.allSatisfy { $0.options.contains(.authenticationRequired) })
        restored.deferPermission = true
        next.deliver([b])
        next.reconcile([b, c], available: [], indexing: true)
        restored.permissionResult?(true)
        precondition(restored.requests.isEmpty)
        next.reconcile([b, c], available: [b, c], indexing: false)
        now += 30
        next.deliver([b])
        next.setEnabled(false)
        restored.permissionResult?(true)
        next.respond(id: c, category: category, action: review)
        precondition(!next.enabled && restored.requests.isEmpty && restored.clears == 1 && actions.count == 3)
        restored.deferPermission = false
        next.setEnabled(true)
        now += 30
        restored.didPost = false
        next.deliver([b])
        precondition(!next.enabled && next.label.contains("Retry"))
        let prompts = restored.prompts
        next.setEnabled(false)
        precondition(!next.enabled && restored.prompts == prompts, "A stale Turn Off must never enable alerts")
        restored.deferPermission = true
        next.setEnabled(true)
        precondition(!next.canChange)
        restored.permissionResult?(false)
        precondition(next.canChange && !next.enabled)
        print("Notification consent, private actions, cooldown and cleanup tests passed")
    }
}
#endif
