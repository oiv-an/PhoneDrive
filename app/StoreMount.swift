import Foundation
import NetFS

/// Mac App Store build only. App Sandbox forbids /sbin/mount_webdav, and NetFS mounts
/// only from the app process itself (a helper process gets error -6607), so the app
/// mounts the backend's loopback volume into its own container.
@MainActor final class StoreMounter {
    private var busy: Set<String> = []
    private var retryAfter: [String: Date] = [:]

    func mount(url: String, at path: String) {
        guard !busy.contains(path), Date() >= (retryAfter[path] ?? .distantPast),
              let source = URL(string: url) else { return }
        busy.insert(path)
        let directory = URL(fileURLWithPath: path, isDirectory: true)
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let openOptions = NSMutableDictionary()
            openOptions["UIOption"] = "NoUI"
            openOptions["Guest"] = true
            let mountOptions = NSMutableDictionary()
            mountOptions["MountAtMountDir"] = true
            mountOptions["SoftMount"] = true
            mountOptions["MountFlags"] = NSNumber(value: MNT_NODEV | MNT_NOSUID)
            var mountPoints: Unmanaged<CFArray>?
            let status = NetFSMountURLSync(source as CFURL, directory as CFURL, nil, nil,
                                           openOptions as CFMutableDictionary, mountOptions as CFMutableDictionary, &mountPoints)
            mountPoints?.release()
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    self?.busy.remove(path)
                    if status != 0 {
                        self?.retryAfter[path] = Date().addingTimeInterval(15)
                        NSLog("PhoneDrive: NetFS mount failed: %d", status)
                    }
                }
            }
        }
    }
}
