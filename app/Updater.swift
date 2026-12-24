import AppKit
import Foundation

/// Self-updater backed by GitHub Releases.
/// - Checks `releases/latest` shortly after launch and then once a day, or on demand from the menu.
/// - Shows the release notes of every newer release.
/// - Install: download the zip, unpack, verify bundle id, version and the code-signing team,
///   quit normally (so the phone is unmounted), then a detached script swaps the app and reopens it.
@MainActor final class Updater: NSObject {
    static let shared = Updater()

    static let repo = "oiv-an/PhoneDrive"
    static let assetSuffix = "-universal.zip"
    /// Updates must be signed by the same Developer ID team as official builds.
    static let teamID = "DS7F734RRM"

    struct Release {
        let version: String
        let notes: String
        let assetURL: URL
    }

    struct UpdateError: LocalizedError {
        let message: String
        init(_ message: String) { self.message = message }
        var errorDescription: String? { message }
    }

    private static let checkInterval: TimeInterval = 24 * 60 * 60
    private static let lastCheckKey = "UpdaterLastCheck"
    private static let skippedKey = "UpdaterSkippedVersion"
    private static let announcedKey = "UpdaterAnnouncedVersion"

    /// Returns true while files are being copied; an update must not interrupt a transfer.
    var isBusy: () -> Bool = { false }
    private(set) var available: Release?
    private var checking = false
    private var timer: Timer?
    private var window: UpdateWindowController?

    nonisolated static var currentVersion: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
    }

    func start() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 15) { [weak self] in self?.check(userInitiated: false) }
        let t = Timer(timeInterval: 60 * 60, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.checkIfDue() }
        }
        RunLoop.main.add(t, forMode: .common)
        timer = t
    }

    /// Menu action: show the pending update, or look for one.
    func openOrCheck() {
        if let available { showWindow(for: available) } else { check(userInitiated: true) }
    }

    private func checkIfDue() {
        let last = UserDefaults.standard.double(forKey: Self.lastCheckKey)
        guard Date().timeIntervalSince1970 - last >= Self.checkInterval else { return }
        check(userInitiated: false)
    }

    func check(userInitiated: Bool) {
        guard !checking else { return }
        checking = true
        Task {
            defer { checking = false }
            do {
                let release = try await Self.fetchLatest()
                let defaults = UserDefaults.standard
                defaults.set(Date().timeIntervalSince1970, forKey: Self.lastCheckKey)
                guard Self.isNewer(release.version, than: Self.currentVersion) else {
                    available = nil
                    if userInitiated {
                        alert(text("Установлена последняя версия", "PhoneDrive is up to date"), "PhoneDrive " + Self.currentVersion)
                    }
                    return
                }
                available = release
                if userInitiated {
                    showWindow(for: release)
                } else if defaults.string(forKey: Self.skippedKey) != release.version,
                          defaults.string(forKey: Self.announcedKey) != release.version {
                    defaults.set(release.version, forKey: Self.announcedKey)
                    showWindow(for: release)
                }
            } catch {
                NSLog("PhoneDrive update check: %@", error.localizedDescription)
                if userInitiated {
                    alert(text("Не удалось проверить обновления", "Could not check for updates"), error.localizedDescription)
                }
            }
        }
    }

    private static func request(_ url: String) -> URLRequest {
        var r = URLRequest(url: URL(string: url)!)
        r.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        r.setValue("PhoneDrive/\(currentVersion)", forHTTPHeaderField: "User-Agent")
        r.timeoutInterval = 20
        return r
    }

    static func fetchLatest() async throws -> Release {
        let (data, response) = try await URLSession.shared.data(for: request("https://api.github.com/repos/\(repo)/releases/latest"))
        let code = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard code == 200 else {
            throw UpdateError(code == 404 ? text("Релизов пока нет", "No releases yet") : text("GitHub ответил кодом ", "GitHub returned status ") + "\(code)")
        }
        guard let json = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let tag = json["tag_name"] as? String,
              let assets = json["assets"] as? [[String: Any]] else {
            throw UpdateError(text("Не удалось разобрать ответ GitHub", "Unexpected GitHub response"))
        }
        let version = tag.hasPrefix("v") ? String(tag.dropFirst()) : tag
        let asset = assets.first { ($0["name"] as? String)?.hasSuffix(assetSuffix) == true }
        guard let link = asset?["browser_download_url"] as? String, let assetURL = URL(string: link) else {
            // An older release without an update archive is not an error for a current build.
            if !isNewer(version, than: currentVersion) {
                return Release(version: version, notes: "", assetURL: URL(string: "https://github.com/\(repo)/releases")!)
            }
            throw UpdateError(text("В релизе \(tag) нет архива для автообновления", "Release \(tag) has no update archive"))
        }
        let latestNotes = json["body"] as? String ?? ""
        let notes = (try? await changesSince(currentVersion)) ?? ""
        return Release(version: version, notes: notes.isEmpty ? latestNotes : notes, assetURL: assetURL)
    }

    /// Notes of every release newer than `installed`, newest first.
    static func changesSince(_ installed: String) async throws -> String {
        let (data, response) = try await URLSession.shared.data(for: request("https://api.github.com/repos/\(repo)/releases?per_page=100"))
        guard (response as? HTTPURLResponse)?.statusCode == 200,
              let list = try JSONSerialization.jsonObject(with: data) as? [[String: Any]] else { return "" }
        let items: [(String, String)] = list.compactMap { r in
            guard r["draft"] as? Bool != true, r["prerelease"] as? Bool != true,
                  let tag = r["tag_name"] as? String else { return nil }
            let v = tag.hasPrefix("v") ? String(tag.dropFirst()) : tag
            guard isNewer(v, than: installed) else { return nil }
            return (v, (r["body"] as? String ?? "").trimmingCharacters(in: .whitespacesAndNewlines))
        }
        .sorted { isNewer($0.0, than: $1.0) }
        return items.map { "## \($0.0)\n\n\($0.1.isEmpty ? "—" : $0.1)" }.joined(separator: "\n\n")
    }

    nonisolated static func isNewer(_ a: String, than b: String) -> Bool {
        func parts(_ s: String) -> [Int] { s.split(separator: ".").map { Int($0) ?? 0 } }
        let x = parts(a), y = parts(b)
        for i in 0..<max(x.count, y.count) {
            let l = i < x.count ? x[i] : 0
            let r = i < y.count ? y[i] : 0
            if l != r { return l > r }
        }
        return false
    }

    // MARK: Install

    func install(_ release: Release, progress: @escaping (String) -> Void) async throws {
        guard !isBusy() else {
            throw UpdateError(text("Идёт копирование файлов", "Files are being copied"))
        }
        let target = Bundle.main.bundleURL
        guard target.pathExtension == "app" else { throw UpdateError(text("Запущено не из .app", "Not running from an app bundle")) }
        let parent = target.deletingLastPathComponent()
        guard FileManager.default.isWritableFile(atPath: parent.path) else {
            throw UpdateError(text("Нет прав на запись в ", "No write access to ") + parent.path)
        }
        progress(text("Скачивание ", "Downloading ") + release.version + "…")
        let work = FileManager.default.temporaryDirectory.appendingPathComponent("PhoneDriveUpdate-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: work, withIntermediateDirectories: true)
        var handedOver = false
        defer { if !handedOver { try? FileManager.default.removeItem(at: work) } }
        let (downloaded, response) = try await URLSession.shared.download(from: release.assetURL)
        guard (response as? HTTPURLResponse)?.statusCode == 200 else {
            throw UpdateError(text("Скачивание не удалось", "Download failed"))
        }
        let zip = work.appendingPathComponent("update.zip")
        try FileManager.default.moveItem(at: downloaded, to: zip)
        progress(text("Проверка…", "Verifying…"))
        let unpacked = work.appendingPathComponent("unpacked")
        try Self.run("/usr/bin/ditto", ["-x", "-k", zip.path, unpacked.path])
        let newApp = unpacked.appendingPathComponent("PhoneDrive.app")
        guard let info = NSDictionary(contentsOf: newApp.appendingPathComponent("Contents/Info.plist")),
              info["CFBundleIdentifier"] as? String == Bundle.main.bundleIdentifier,
              info["CFBundleShortVersionString"] as? String == release.version else {
            throw UpdateError(text("Архив не прошёл проверку", "The archive failed verification"))
        }
        do {
            try Self.run("/usr/bin/codesign", ["--verify", "--deep", "--strict",
                "-R=anchor apple generic and certificate leaf[subject.OU] = \"\(Self.teamID)\"", newApp.path])
        } catch {
            throw UpdateError(text("Подпись обновления не прошла проверку", "The update signature failed verification"))
        }
        guard !isBusy() else {
            throw UpdateError(text("Идёт копирование файлов", "Files are being copied"))
        }
        progress(text("Перезапуск…", "Restarting…"))
        try Self.launchSwapScript(newApp: newApp, target: target, work: work)
        handedOver = true
        // A normal quit stops the backend and unmounts the phone before the swap.
        NSApp.terminate(nil)
    }

    private static func launchSwapScript(newApp: URL, target: URL, work: URL) throws {
        let script = """
            #!/bin/sh
            PID=\(ProcessInfo.processInfo.processIdentifier)
            NEW=\(q(newApp.path))
            DEST=\(q(target.path))
            WORK=\(q(work.path))
            i=0
            while kill -0 "$PID" 2>/dev/null && [ $i -lt 225 ]; do sleep 0.2; i=$((i+1)); done
            kill -9 "$PID" 2>/dev/null
            sleep 1
            rm -rf "$DEST.old"
            if mv "$DEST" "$DEST.old" && /usr/bin/ditto "$NEW" "$DEST"; then
              rm -rf "$DEST.old"
            else
              rm -rf "$DEST"; mv "$DEST.old" "$DEST"
            fi
            /usr/bin/open "$DEST"
            rm -rf "$WORK"
            """
        let url = work.appendingPathComponent("swap.sh")
        try script.write(to: url, atomically: true, encoding: .utf8)
        try run("/bin/sh", ["-c", "nohup /bin/sh \(q(url.path)) >/dev/null 2>&1 &"])
    }

    private static func q(_ s: String) -> String { "'" + s.replacingOccurrences(of: "'", with: "'\\''") + "'" }

    private static func run(_ tool: String, _ args: [String]) throws {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: tool)
        p.arguments = args
        p.standardOutput = FileHandle.nullDevice
        p.standardError = FileHandle.nullDevice
        try p.run()
        p.waitUntilExit()
        guard p.terminationStatus == 0 else { throw UpdateError("\(tool) exit \(p.terminationStatus)") }
    }

    // MARK: UI

    private func showWindow(for release: Release) {
        if window == nil { window = UpdateWindowController() }
        window?.present(release: release, current: Self.currentVersion,
                        onInstall: { [weak self] in self?.startInstall(release) },
                        onSkip: { [weak self] in
                            UserDefaults.standard.set(release.version, forKey: Self.skippedKey)
                            self?.window?.close()
                        },
                        onLater: { [weak self] in self?.window?.close() })
    }

    private func startInstall(_ release: Release) {
        window?.setBusy(true, status: text("Подготовка…", "Preparing…"))
        Task { [weak self] in
            guard let self else { return }
            do {
                try await self.install(release) { [weak self] status in self?.window?.setBusy(true, status: status) }
            } catch {
                self.window?.setBusy(false, status: error.localizedDescription)
            }
        }
    }

    private func alert(_ title: String, _ details: String) {
        NSApp.activate(ignoringOtherApps: true)
        let a = NSAlert()
        a.messageText = title
        a.informativeText = details
        a.runModal()
    }
}
