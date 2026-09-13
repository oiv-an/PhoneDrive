import AppKit
import ServiceManagement

final class SystemLoginService: LoginService {
    var status: LoginStatus {
        switch SMAppService.mainApp.status {
        case .enabled: return .enabled
        case .requiresApproval: return .requiresApproval
        case .notFound: return .notFound
        default: return .notRegistered
        }
    }
    func register() throws { try SMAppService.mainApp.register() }
    func unregister() throws { try SMAppService.mainApp.unregister() }
}

@MainActor final class ServiceSupervisor {
    let stateDirectory: URL
    private(set) var process: Process?
    private(set) var error: String?
    private var stopped = false
    private var stopping = false
    private var callbacks: [() -> Void] = []
    private var log: FileHandle?
    var onChange: (() -> Void)?

    init(stateDirectory: URL) { self.stateDirectory = stateDirectory }

    func start() {
        guard process == nil, !stopped, !stopping else { return }
        do {
            let fm = FileManager.default
            let logs = stateDirectory.appendingPathComponent("logs", isDirectory: true)
            try fm.createDirectory(at: logs, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
            let logURL = logs.appendingPathComponent("service.log")
            if let size = (try? fm.attributesOfItem(atPath: logURL.path)[.size]) as? NSNumber, size.intValue > 4 * 1024 * 1024 {
                let previous = logs.appendingPathComponent("service.previous.log")
                try? fm.removeItem(at: previous)
                try? fm.moveItem(at: logURL, to: previous)
            }
            if !fm.fileExists(atPath: logURL.path) {
                fm.createFile(atPath: logURL.path, contents: nil, attributes: [.posixPermissions: 0o600])
            }
            log = try FileHandle(forWritingTo: logURL)
            try log?.seekToEnd()
            let helpers = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers", isDirectory: true)
            let child = Process()
            child.executableURL = helpers.appendingPathComponent("phonedrive")
            child.arguments = ["run", "--state-dir", stateDirectory.path, "--adb", helpers.appendingPathComponent("adb").path,
                               "--parent-pid", String(ProcessInfo.processInfo.processIdentifier)]
            child.standardInput = FileHandle.nullDevice
            child.standardOutput = log
            child.standardError = log
            child.terminationHandler = { [weak self] terminated in
                DispatchQueue.main.async { self?.didTerminate(terminated) }
            }
            try child.run()
            process = child
            error = nil
        } catch {
            self.error = error.localizedDescription
            try? log?.close()
            log = nil
            DispatchQueue.main.asyncAfter(deadline: .now() + 5) { [weak self] in self?.start() }
        }
        onChange?()
    }

    private func didTerminate(_ child: Process) {
        guard process === child else { return }
        process = nil
        try? log?.close()
        log = nil
        let intentional = stopping
        stopping = false
        let completed = callbacks
        callbacks.removeAll()
        completed.forEach { $0() }
        if !stopped && !intentional {
            error = text("Соединение восстанавливается…", "Restoring the connection…")
            DispatchQueue.main.asyncAfter(deadline: .now() + 3) { [weak self] in self?.start() }
        }
        onChange?()
    }

    func stop(permanently: Bool, completion: @escaping () -> Void) {
        if permanently { stopped = true }
        guard let child = process else { completion(); return }
        callbacks.append(completion)
        guard !stopping else { return }
        stopping = true
        child.terminate()
        DispatchQueue.main.asyncAfter(deadline: .now() + 25) { [weak self, weak child] in
            guard let self, let child, self.process === child, child.isRunning else { return }
            kill(child.processIdentifier, SIGKILL)
        }
    }

    func restart() { stop(permanently: false) { [weak self] in self?.start() } }
}

@MainActor final class AppDelegate: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private var statusItem: NSStatusItem!
    private let login = LoginController(service: SystemLoginService(), preferences: .standard)
    private let support = FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/Application Support/PhoneDrive", isDirectory: true)
    private lazy var supervisor = ServiceSupervisor(stateDirectory: support)
    private var timer: Timer?
    private var state: DriveState?
    private var isTerminating = false
    private var settingsWindow: NSWindow?
    private var loginCheckbox: NSButton?
    private var connectionLabel: NSTextField?
    private var loginHint: NSTextField?

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.accessory)
        if let id = Bundle.main.bundleIdentifier,
           NSRunningApplication.runningApplications(withBundleIdentifier: id).contains(where: { $0.processIdentifier != getpid() }) {
            NSApp.terminate(nil)
            return
        }
        umask(0o077)
        migrateLegacyService()
        let mainMenu = NSMenu()
        let applicationItem = NSMenuItem()
        let applicationMenu = NSMenu(title: "PhoneDrive")
        item(text("О программе PhoneDrive", "About PhoneDrive"), #selector(showAbout), in: applicationMenu)
        let settingsCommand = item(text("Настройки…", "Settings…"), #selector(showSettings), in: applicationMenu)
        settingsCommand.keyEquivalent = ","
        applicationMenu.addItem(.separator())
        let quitCommand = item(text("Завершить PhoneDrive", "Quit PhoneDrive"), #selector(quit), in: applicationMenu)
        quitCommand.keyEquivalent = "q"
        applicationItem.submenu = applicationMenu
        mainMenu.addItem(applicationItem)
        NSApp.mainMenu = mainMenu
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        statusItem.button?.image = NSImage(systemSymbolName: "iphone", accessibilityDescription: "PhoneDrive")
        statusItem.button?.image?.isTemplate = true
        statusItem.button?.setAccessibilityLabel("PhoneDrive")
        let menu = NSMenu()
        menu.delegate = self
        statusItem.menu = menu
        login.configureFirstLaunch()
        supervisor.onChange = { [weak self] in self?.refresh() }
        supervisor.start()
        timer = Timer.scheduledTimer(withTimeInterval: 2, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.refresh() }
        }
        refresh()
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        showSettings()
        return true
    }

    // The initial CLI prototype installed this exact per-user job. Do not touch
    // other launch items, ADB keys, or anything inside the phone mount directory.
    private func migrateLegacyService() {
        let plist = FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/LaunchAgents/com.ivol.phonedrive.plist")
        guard let bytes = try? Data(contentsOf: plist),
              let job = try? PropertyListSerialization.propertyList(from: bytes, format: nil) as? [String: Any],
              job["Label"] as? String == "com.ivol.phonedrive",
              let arguments = job["ProgramArguments"] as? [String],
              arguments.first == support.appendingPathComponent("bin/phonedrive").path else { return }
        let command = Process()
        command.executableURL = URL(fileURLWithPath: "/bin/launchctl")
        command.arguments = ["bootout", "gui/\(getuid())/com.ivol.phonedrive"]
        command.standardOutput = FileHandle.nullDevice
        command.standardError = FileHandle.nullDevice
        try? command.run()
        command.waitUntilExit()
        // Keep a recoverable copy outside LaunchAgents.
        let backup = support.appendingPathComponent("legacy-launch-agent.plist")
        try? bytes.write(to: backup, options: .atomic)
        try? FileManager.default.removeItem(at: plist)
    }

    private func refresh() {
        state = DriveState.read(at: support.appendingPathComponent("status.json"), expectedPID: supervisor.process?.processIdentifier)
        statusItem?.button?.toolTip = "PhoneDrive — " + summary()
        loginCheckbox?.state = login.status == .enabled ? .on : (login.status == .requiresApproval ? .mixed : .off)
        connectionLabel?.stringValue = summary()
        loginHint?.stringValue = login.status == .requiresApproval
            ? text("Разрешите автозапуск в настройках входа macOS.", "Approve automatic startup in macOS Login Items.")
            : text("После входа в macOS PhoneDrive будет работать в фоне. Вы можете отключить автозапуск в любой момент.", "PhoneDrive runs in the background after you log in. You can turn automatic startup off at any time.")
        let report: [String: Any] = [
            "version": Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "",
            "app_pid": getpid(), "backend_pid": supervisor.process?.processIdentifier ?? 0,
            "login_status": login.status.rawValue, "login_requested": login.requested,
            "login_error": login.lastError ?? "", "backend_error": supervisor.error ?? "",
            "status": state?.status ?? "starting"
        ]
        if let data = try? JSONSerialization.data(withJSONObject: report, options: [.prettyPrinted, .sortedKeys]) {
            try? data.write(to: support.appendingPathComponent("app-status.json"), options: .atomic)
        }
    }

    private func summary() -> String {
        if supervisor.error != nil { return text("Не удалось подключить телефон", "Unable to connect the phone") }
        switch state?.status {
        case "ready": return text("Телефон подключён", "Phone connected")
        case "allow_usb_debugging_on_phone": return text("Разрешите подключение на телефоне", "Allow this Mac on your phone")
        case "unlock_phone_to_access_storage": return text("Разблокируйте телефон", "Unlock your phone")
        case "phone_protocol_unavailable": return text("Телефон не поддерживает нужный режим", "Phone protocol is not supported")
        case "mount_failed": return text("Не удалось открыть память телефона", "Unable to open phone storage")
        case "ejected": return text("Телефон извлечён", "Phone ejected")
        case "adb_unavailable": return text("Восстанавливаем соединение…", "Restoring connection…")
        case "waiting_for_phone": return text("Подключите телефон по USB", "Connect your phone with USB")
        default: return text("Подключение…", "Connecting…")
        }
    }

    @discardableResult private func item(_ title: String, _ action: Selector? = nil, in menu: NSMenu) -> NSMenuItem {
        let entry = NSMenuItem(title: title, action: action, keyEquivalent: "")
        entry.target = self
        menu.addItem(entry)
        return entry
    }

    func menuWillOpen(_ menu: NSMenu) {
        guard menu === statusItem.menu else { return }
        refresh()
        menu.removeAllItems()
        item("PhoneDrive", in: menu)
        item(summary(), in: menu)
        menu.addItem(.separator())
        let volumes = state?.availableMounts ?? []
        if volumes.isEmpty {
            item(text("Открыть телефон в Finder", "Open phone in Finder"), in: menu)
        } else {
            for volume in volumes {
                let entry = item(text("Открыть ", "Open ") + volume.model, #selector(openPhone(_:)), in: menu)
                entry.representedObject = volume.mountPath
            }
        }
        item(text("Подключить заново", "Reconnect phone"), #selector(reconnect), in: menu)
        item(text("Настройки…", "Settings…"), #selector(showSettings), in: menu)
        menu.addItem(.separator())
        item(text("Как подключить телефон…", "How to connect a phone…"), #selector(showHelp), in: menu)
        item(text("О программе PhoneDrive", "About PhoneDrive"), #selector(showAbout), in: menu)
        menu.addItem(.separator())
        item(text("Завершить PhoneDrive", "Quit PhoneDrive"), #selector(quit), in: menu)
    }

    @objc private func openPhone(_ sender: NSMenuItem) {
        guard let path = sender.representedObject as? String,
              state?.availableMounts.contains(where: { $0.mountPath == path }) == true else { return }
        NSWorkspace.shared.open(URL(fileURLWithPath: path, isDirectory: true))
    }
    @objc private func reconnect() { supervisor.restart() }
    @objc private func showSettings() {
        if settingsWindow == nil {
            let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 440, height: 330),
                                  styleMask: [.titled, .closable], backing: .buffered, defer: false)
            window.title = text("Настройки PhoneDrive", "PhoneDrive Settings")
            window.isReleasedWhenClosed = false
            let stack = NSStackView()
            stack.orientation = .vertical
            stack.alignment = .leading
            stack.spacing = 16
            stack.translatesAutoresizingMaskIntoConstraints = false
            let title = NSTextField(labelWithString: "PhoneDrive")
            title.font = .systemFont(ofSize: 25, weight: .semibold)
            stack.addArrangedSubview(title)
            let description = NSTextField(labelWithString: text("Память Android прямо в Finder", "Android storage, directly in Finder"))
            description.textColor = .secondaryLabelColor
            stack.addArrangedSubview(description)
            let connection = NSTextField(labelWithString: summary())
            connection.font = .systemFont(ofSize: 13, weight: .medium)
            stack.addArrangedSubview(connection)
            connectionLabel = connection
            let separator = NSBox()
            separator.boxType = .separator
            stack.addArrangedSubview(separator)
            let checkbox = NSButton(checkboxWithTitle: text("Автозапуск при входе", "Launch at login"), target: self, action: #selector(toggleLogin))
            checkbox.allowsMixedState = true
            stack.addArrangedSubview(checkbox)
            loginCheckbox = checkbox
            let hint = NSTextField(wrappingLabelWithString: "")
            hint.textColor = .secondaryLabelColor
            hint.font = .systemFont(ofSize: 12)
            hint.preferredMaxLayoutWidth = 376
            stack.addArrangedSubview(hint)
            loginHint = hint
            let settings = NSButton(title: text("Настройки входа macOS…", "macOS Login Items…"), target: self, action: #selector(systemLoginSettings))
            settings.bezelStyle = .rounded
            stack.addArrangedSubview(settings)
            let content = window.contentView!
            content.addSubview(stack)
            NSLayoutConstraint.activate([
                stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 32),
                stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -32),
                stack.topAnchor.constraint(equalTo: content.topAnchor, constant: 26),
                separator.widthAnchor.constraint(equalTo: stack.widthAnchor),
                hint.widthAnchor.constraint(equalTo: stack.widthAnchor)
            ])
            window.center()
            settingsWindow = window
        }
        refresh()
        NSApp.activate(ignoringOtherApps: true)
        settingsWindow?.makeKeyAndOrderFront(nil)
    }
    @objc private func toggleLogin() {
        let enabled = login.status != .enabled && login.status != .requiresApproval
        if !login.setEnabled(enabled) {
            let alert = NSAlert()
            alert.messageText = text("Не удалось изменить автозапуск", "Could not change launch at login")
            alert.informativeText = login.lastError ?? ""
            alert.runModal()
        }
        refresh()
    }
    @objc private func systemLoginSettings() { SMAppService.openSystemSettingsLoginItems() }
    @objc private func showHelp() {
        let alert = NSAlert()
        alert.messageText = text("Телефон в Finder", "Your phone in Finder")
        alert.informativeText = text(
            "1. Подключите Android кабелем USB с передачей данных.\n2. Включите «Отладку по USB» в настройках разработчика телефона.\n3. Разблокируйте телефон и разрешите этому Mac подключение.\n4. Выберите «Открыть телефон» в этом меню.\n\nКопируйте файлы в Finder как обычно. Перед отключением дождитесь окончания копирования и извлеките диск. Автозапуск отключается в меню «Настройки».\n\nДоступна общая память телефона. Закрытые данные приложений Android недоступны.",
            "1. Connect Android using a USB data cable.\n2. Enable USB debugging in the phone’s Developer options.\n3. Unlock your phone and allow this Mac to connect.\n4. Choose Open phone in this menu.\n\nCopy files normally in Finder. Wait for transfers to finish and eject the drive before disconnecting. Turn off Launch at login in Settings.\n\nShared phone storage is available. Private Android app data is not accessible.")
        NSApp.activate(ignoringOtherApps: true)
        alert.runModal()
    }
    @objc private func showAbout() {
        NSApp.activate(ignoringOtherApps: true)
        NSApp.orderFrontStandardAboutPanel(options: [
            .credits: NSAttributedString(string: text("Android в Finder. Без облака и подписки.\nОткрытый исходный код · MIT", "Android in Finder. No cloud or subscription.\nOpen source · MIT"))
        ])
    }
    @objc private func quit() { NSApp.terminate(nil) }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if supervisor.process == nil { return .terminateNow }
        if !isTerminating {
            isTerminating = true
            timer?.invalidate()
            supervisor.stop(permanently: true) { NSApp.reply(toApplicationShouldTerminate: true) }
        }
        return .terminateLater
    }
}

@main struct PhoneDriveApplication {
    @MainActor static func main() {
        if CommandLine.arguments.contains("--disable-login") {
            let login = LoginController(service: SystemLoginService(), preferences: .standard)
            if !login.setEnabled(false) { fputs((login.lastError ?? "Login registration failed") + "\n", stderr); exit(1) }
            return
        }
        if CommandLine.arguments.contains("--login-status") {
            print(SystemLoginService().status.rawValue)
            return
        }
        let application = NSApplication.shared
        let delegate = AppDelegate()
        application.delegate = delegate
        withExtendedLifetime(delegate) { application.run() }
    }
}
