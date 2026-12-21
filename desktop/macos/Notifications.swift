import Foundation
import UserNotifications

// Keep the system center out of the headless test executable. The app uses
// local notifications only, and only for failures in its investigation inbox.
protocol AlertDelivery {
    func register(_ delegate: UNUserNotificationCenterDelegate, category: UNNotificationCategory) -> Bool
    func permission(prompt: Bool, completion: @escaping (Bool?) -> Void)
    func existing(completion: @escaping ([String]) -> Void)
    func post(_ request: UNNotificationRequest, completion: @escaping (Bool) -> Void)
    func remove(_ identifiers: [String])
    func clear()
}

private struct SystemAlerts: AlertDelivery {
    private var center: UNUserNotificationCenter { .current() }

    func register(_ delegate: UNUserNotificationCenterDelegate, category: UNNotificationCategory) -> Bool {
        // A standalone command line executable has no notification identity.
        guard Bundle.main.bundleIdentifier != nil, Bundle.main.bundleURL.pathExtension == "app" else {
            return false
        }
        center.delegate = delegate
        center.setNotificationCategories([category])
        return true
    }

    func permission(prompt: Bool, completion: @escaping (Bool?) -> Void) {
        if prompt {
            center.requestAuthorization(options: [.alert]) { granted, error in
                DispatchQueue.main.async { completion(error == nil ? granted : nil) }
            }
        } else {
            center.getNotificationSettings { settings in
                let allowed = settings.authorizationStatus == .authorized
                DispatchQueue.main.async { completion(allowed) }
            }
        }
    }

    func existing(completion: @escaping ([String]) -> Void) {
        center.getDeliveredNotifications { alerts in
            let ids = alerts.map { $0.request.identifier }
            DispatchQueue.main.async { completion(ids) }
        }
    }

    func post(_ request: UNNotificationRequest, completion: @escaping (Bool) -> Void) {
        center.add(request) { error in
            DispatchQueue.main.async { completion(error == nil) }
        }
    }

    func remove(_ identifiers: [String]) {
        center.removePendingNotificationRequests(withIdentifiers: identifiers)
        center.removeDeliveredNotifications(withIdentifiers: identifiers)
    }

    func clear() {
        center.removeAllPendingNotificationRequests()
        center.removeAllDeliveredNotifications()
    }
}

private enum FailureAlert {
    static let category = "agentview.failure"
    static let inspect = "agentview.inspect"
    static let review = "agentview.review"

    static func valid(_ id: String) -> Bool { Snapshot.hex(id, length: 32) }

    static func request(_ id: String) -> UNNotificationRequest {
        let content = UNMutableNotificationContent()
        content.categoryIdentifier = category
        content.title = "New failure recorded"
        content.body = "Inspect the finding in AgentView. A later retry may have succeeded."
        // Never put an observer URL, bearer, path or transcript data on the lock screen.
        return UNNotificationRequest(identifier: id, content: content, trigger: nil)
    }
}

@MainActor
final class FailureNotifications: NSObject, UNUserNotificationCenterDelegate {
    var onAction: ((String, Bool) -> Void)?
    var changed: (() -> Void)?
    private(set) var enabled = false
    private(set) var label = "Enable Failure Notifications…"

    private let delivery: AlertDelivery
    private let defaults: UserDefaults
    private let clock: () -> TimeInterval
    private let preference = "agentview.failureNotifications"
    private var registered = false
    private var checking = false
    private var generation = 0
    private var active: Set<String>?
    private var available = Set<String>()
    private var indexing = true
    private var waiting: [(id: String, review: Bool, expires: TimeInterval)] = []
    private var posted = Set<String>()
    private var nextAlert: TimeInterval = 0

    override convenience init() {
        self.init(delivery: SystemAlerts(), defaults: .standard, clock: { ProcessInfo.processInfo.systemUptime })
    }

    init(delivery: AlertDelivery, defaults: UserDefaults, clock: @escaping () -> TimeInterval) {
        self.delivery = delivery
        self.defaults = defaults
        self.clock = clock
    }

    func register() {
        let actions = [
            UNNotificationAction(identifier: FailureAlert.inspect, title: "Inspect Failure",
                                 options: [.foreground, .authenticationRequired]),
            UNNotificationAction(identifier: FailureAlert.review, title: "Mark Reviewed",
                                 options: [.authenticationRequired])
        ]
        let category = UNNotificationCategory(identifier: FailureAlert.category, actions: actions,
                                              intentIdentifiers: [], options: [])
        registered = delivery.register(self, category: category)
        guard registered else {
            label = "Notifications require AgentView.app"
            return
        }
        guard defaults.bool(forKey: preference) else { return }
        authorize(prompt: false)
        delivery.existing { [weak self] ids in
            guard let self, self.defaults.bool(forKey: self.preference) else { return }
            self.posted.formUnion(ids.filter(FailureAlert.valid))
            self.prune()
        }
    }

    var canChange: Bool { registered && !checking }

    func setEnabled(_ desired: Bool) {
        // A menu may still show Turn Off after access was revoked.
        guard canChange, desired != enabled else { return }
        if desired { authorize(prompt: true) }
        else { disable("Enable Failure Notifications…") }
    }

    private func authorize(prompt: Bool) {
        checking = true
        label = "Checking Notification Access…"
        changed?()
        delivery.permission(prompt: prompt) { [weak self] allowed in
            guard let self else { return }
            self.checking = false
            if allowed == true {
                self.defaults.set(true, forKey: self.preference)
                self.enabled = true
                self.label = "Turn Off Failure Notifications"
                self.routeActions()
                self.changed?()
            } else {
                self.disable(allowed == nil ? "Notifications Unavailable · Retry" : "Allow Notifications in System Settings · Retry")
            }
        }
    }

    private func disable(_ message: String) {
        generation += 1
        defaults.set(false, forKey: preference)
        enabled = false
        waiting.removeAll()
        posted.removeAll()
        delivery.clear()
        label = message
        changed?()
    }

    func reconcile(_ activeIDs: Set<String>, available: Set<String>, indexing: Bool) {
        active = activeIDs
        self.available = available
        self.indexing = indexing
        prune()
        routeActions()
    }

    // A click can launch the app before authorization and indexing finish.
    // Wait briefly for the same finding. Never follow a saved observer URL or
    // transfer an action to another failure from the same source.
    private func routeActions() {
        guard enabled, let active, !waiting.isEmpty else { return }
        let current = clock()
        let valid = waiting.filter { $0.expires > current && active.contains($0.id) }
        waiting = indexing ? valid.filter { !available.contains($0.id) } : []
        for click in valid where available.contains(click.id) {
            onAction?(click.id, click.review)
        }
    }

    private func prune() {
        guard let active else { return }
        let obsolete = posted.subtracting(active)
        guard !obsolete.isEmpty else { return }
        delivery.remove(Array(obsolete))
        posted.subtract(obsolete)
    }

    // The inbox supplies only newly observed failures, newest first. Limit
    // bursts without queuing reminders for older events or hiding inbox rows.
    func deliver(_ ids: [String]) {
        guard enabled, let active, clock() >= nextAlert,
              let id = ids.first(where: { active.contains($0) && FailureAlert.valid($0) && !posted.contains($0) })
        else { return }
        nextAlert = clock() + 30
        let epoch = generation
        delivery.permission(prompt: false) { [weak self] allowed in
            guard let self, self.enabled, self.generation == epoch,
                  self.active?.contains(id) == true, self.available.contains(id) else { return }
            guard allowed == true else { return self.disable("Allow Notifications in System Settings · Retry") }
            guard self.posted.insert(id).inserted else { return }
            self.delivery.post(FailureAlert.request(id)) { [weak self] success in
                guard let self else { return }
                if !self.enabled || self.active?.contains(id) != true {
                    self.delivery.remove([id])
                } else if self.generation == epoch && !success {
                    self.disable("Notifications Unavailable · Retry")
                }
            }
        }
    }

    func respond(id: String, category: String, action: String) {
        guard defaults.bool(forKey: preference),
              category == FailureAlert.category, FailureAlert.valid(id),
              active?.contains(id) != false else { return }
        let review: Bool
        switch action {
        case UNNotificationDefaultActionIdentifier, FailureAlert.inspect: review = false
        case FailureAlert.review: review = true
        default: return
        }
        waiting.removeAll { $0.id == id }
        if waiting.count >= 8 { waiting.removeFirst() }
        waiting.append((id, review, clock() + 180))
        routeActions()
    }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter,
                                             willPresent notification: UNNotification,
                                             withCompletionHandler completion: @escaping (UNNotificationPresentationOptions) -> Void) {
        let id = notification.request.identifier
        DispatchQueue.main.async {
            completion(self.enabled && self.posted.contains(id) ? [.banner, .list] : [])
        }
    }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter,
                                             didReceive response: UNNotificationResponse,
                                             withCompletionHandler completion: @escaping () -> Void) {
        let id = response.notification.request.identifier
        let category = response.notification.request.content.categoryIdentifier
        let action = response.actionIdentifier
        DispatchQueue.main.async {
            self.respond(id: id, category: category, action: action)
            completion()
        }
    }
}
