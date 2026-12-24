import Foundation

enum LoginStatus: String {
    case notRegistered, enabled, requiresApproval, notFound
}

protocol LoginService {
    var status: LoginStatus { get }
    func register() throws
    func unregister() throws
}

/// First launch opts in once. A later choice in macOS Settings is authoritative.
final class LoginController {
    private let service: LoginService
    private let preferences: UserDefaults
    private(set) var lastError: String?
    var status: LoginStatus { service.status }
    var requested: Bool { preferences.bool(forKey: "launchAtLoginRequested") }

    init(service: LoginService, preferences: UserDefaults) {
        self.service = service
        self.preferences = preferences
    }

    func configureFirstLaunch() {
        guard !preferences.bool(forKey: "loginItemInitialized") else { return }
        preferences.set(true, forKey: "loginItemInitialized")
        _ = setEnabled(true)
    }

    @discardableResult func setEnabled(_ enabled: Bool) -> Bool {
        do {
            if enabled {
                if status != .enabled && status != .requiresApproval {
                    try service.register()
                }
            } else if status == .enabled || status == .requiresApproval {
                try service.unregister()
            }
            preferences.set(enabled, forKey: "launchAtLoginRequested")
            lastError = nil
            return true
        } catch {
            lastError = error.localizedDescription
            return false
        }
    }
}

struct DriveMount: Decodable {
    let model: String
    let mountPath: String
    let status: String
    let url: String?
    enum CodingKeys: String, CodingKey {
        case model, status
        case mountPath = "mount_path"
        case url = "mount_url"
    }
}

struct DriveState: Decodable {
    let pid: Int32
    let status: String
    let mounts: [DriveMount]?

    static func read(at url: URL, expectedPID: Int32?) -> DriveState? {
        guard let data = try? Data(contentsOf: url),
              let state = try? JSONDecoder().decode(DriveState.self, from: data),
              state.pid == expectedPID else { return nil }
        return state
    }

    var availableMounts: [DriveMount] {
        (mounts ?? []).filter { $0.status == "mounted" }.sorted { $0.model < $1.model }
    }
}

struct TransferItem: Decodable {
    let id: Int64
    let name: String
    let path: String
    let volume: String
    let upload: Bool
    let done: Int64
    let total: Int64
}

/// Written by the backend while files are streaming to or from the phone.
struct TransferState: Decodable {
    let pid: Int32
    let active: [TransferItem]
    let filesDone: Int
    let filesFailed: Int
    let bytesDone: Int64
    enum CodingKeys: String, CodingKey {
        case pid, active
        case filesDone = "files_done"
        case filesFailed = "files_failed"
        case bytesDone = "bytes_done"
    }

    static func read(at url: URL, expectedPID: Int32?) -> TransferState? {
        guard let data = try? Data(contentsOf: url),
              let state = try? JSONDecoder().decode(TransferState.self, from: data),
              state.pid == expectedPID else { return nil }
        return state
    }
}

func text(_ ru: String, _ en: String) -> String {
    Locale.preferredLanguages.first?.hasPrefix("ru") == true ? ru : en
}
