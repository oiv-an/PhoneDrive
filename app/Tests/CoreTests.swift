import Foundation

final class FakeLogin: LoginService {
    var status: LoginStatus = .notRegistered
    var registrations = 0
    var unregistrations = 0
    var fail = false
    func register() throws {
        if fail { throw NSError(domain: "test", code: 1) }
        registrations += 1
        status = .enabled
    }
    func unregister() throws {
        if fail { throw NSError(domain: "test", code: 2) }
        unregistrations += 1
        status = .notRegistered
    }
}

@main struct CoreTests {
    static func main() throws {
        let suite = "org.phonedrive.tests." + UUID().uuidString
        let preferences = UserDefaults(suiteName: suite)!
        defer { preferences.removePersistentDomain(forName: suite) }
        let service = FakeLogin()
        let controller = LoginController(service: service, preferences: preferences)
        controller.configureFirstLaunch()
        precondition(service.registrations == 1 && controller.requested)
        precondition(controller.setEnabled(false))
        precondition(!controller.requested && service.unregistrations == 1)
        LoginController(service: service, preferences: preferences).configureFirstLaunch()
        precondition(service.registrations == 1, "Relaunch must preserve the user's disabled setting")
        precondition(controller.setEnabled(true))
        service.status = .requiresApproval
        controller.configureFirstLaunch()
        precondition(service.registrations == 2, "System revocation must not be overridden")
        precondition(controller.setEnabled(false))
        service.fail = true
        precondition(!controller.setEnabled(true) && !controller.requested && controller.lastError != nil)
        let data = Data(#"{"pid":123,"status":"ready","mounts":[{"model":"Test Phone","mount_path":"/tmp/example","status":"mounted"}]}"#.utf8)
        let state = try JSONDecoder().decode(DriveState.self, from: data)
        precondition(state.availableMounts.count == 1)
        let path = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: path) }
        try data.write(to: path)
        precondition(DriveState.read(at: path, expectedPID: 999) == nil, "Ignore stale backend state")
        precondition(DriveState.read(at: path, expectedPID: 123)?.status == "ready")
        print("App core tests passed: login preference, system revocation, failure handling, stale state.")
    }
}
