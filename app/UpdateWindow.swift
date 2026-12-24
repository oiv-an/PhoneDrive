import AppKit

/// "A new version is available" window with release notes.
@MainActor final class UpdateWindowController: NSWindowController {
    private let titleLabel = NSTextField(labelWithString: "")
    private let subtitleLabel = NSTextField(labelWithString: "")
    private let notesView = NSTextView()
    private let statusLabel = NSTextField(labelWithString: "")
    private let spinner = NSProgressIndicator()
    private let installButton = NSButton(title: text("Обновить и перезапустить", "Update and Restart"), target: nil, action: nil)
    private let laterButton = NSButton(title: text("Позже", "Later"), target: nil, action: nil)
    private let skipButton = NSButton(title: text("Пропустить версию", "Skip This Version"), target: nil, action: nil)
    private var onInstall: (() -> Void)?
    private var onSkip: (() -> Void)?
    private var onLater: (() -> Void)?

    init() {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 560, height: 440),
                              styleMask: [.titled, .closable], backing: .buffered, defer: false)
        window.title = text("Обновление PhoneDrive", "PhoneDrive Update")
        window.isReleasedWhenClosed = false
        window.level = .floating
        super.init(window: window)
        build(in: window.contentView!)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    private func build(in content: NSView) {
        titleLabel.font = .systemFont(ofSize: 17, weight: .semibold)
        titleLabel.frame = NSRect(x: 20, y: 392, width: 520, height: 26)
        content.addSubview(titleLabel)
        subtitleLabel.textColor = .secondaryLabelColor
        subtitleLabel.frame = NSRect(x: 20, y: 370, width: 520, height: 18)
        content.addSubview(subtitleLabel)
        let scroll = NSScrollView(frame: NSRect(x: 20, y: 80, width: 520, height: 278))
        scroll.hasVerticalScroller = true
        scroll.borderType = .bezelBorder
        notesView.isEditable = false
        notesView.textContainerInset = NSSize(width: 8, height: 8)
        notesView.autoresizingMask = [.width]
        notesView.frame = NSRect(origin: .zero, size: scroll.contentSize)
        scroll.documentView = notesView
        content.addSubview(scroll)
        spinner.style = .spinning
        spinner.controlSize = .small
        spinner.isDisplayedWhenStopped = false
        spinner.frame = NSRect(x: 20, y: 52, width: 16, height: 16)
        content.addSubview(spinner)
        statusLabel.textColor = .secondaryLabelColor
        statusLabel.lineBreakMode = .byTruncatingTail
        statusLabel.frame = NSRect(x: 42, y: 51, width: 498, height: 18)
        content.addSubview(statusLabel)
        for (button, x, width, action) in [(skipButton, 14.0, 180.0, #selector(skipTapped)),
                                           (laterButton, 224.0, 90.0, #selector(laterTapped)),
                                           (installButton, 316.0, 230.0, #selector(installTapped))] {
            button.frame = NSRect(x: x, y: 12, width: width, height: 32)
            button.bezelStyle = .rounded
            button.target = self
            button.action = action
            content.addSubview(button)
        }
        installButton.keyEquivalent = "\r"
    }

    func present(release: Updater.Release, current: String,
                 onInstall: @escaping () -> Void, onSkip: @escaping () -> Void, onLater: @escaping () -> Void) {
        self.onInstall = onInstall
        self.onSkip = onSkip
        self.onLater = onLater
        titleLabel.stringValue = text("Вышла новая версия PhoneDrive ", "PhoneDrive ") + release.version
            + text("", " is available")
        subtitleLabel.stringValue = text("Установлена версия ", "Installed version: ") + current
        notesView.textStorage?.setAttributedString(Self.render(release.notes))
        setBusy(false, status: "")
        window?.center()
        NSApp.activate(ignoringOtherApps: true)
        showWindow(nil)
        window?.makeKeyAndOrderFront(nil)
    }

    func setBusy(_ busy: Bool, status: String) {
        statusLabel.stringValue = status
        installButton.isEnabled = !busy
        laterButton.isEnabled = !busy
        skipButton.isEnabled = !busy
        if busy { spinner.startAnimation(nil) } else { spinner.stopAnimation(nil) }
    }

    private static func render(_ markdown: String) -> NSAttributedString {
        let body = NSMutableAttributedString()
        let baseFont = NSFont.systemFont(ofSize: 13)
        for rawLine in markdown.components(separatedBy: .newlines) {
            var line = rawLine
            var font = baseFont
            if let match = line.range(of: #"^#{1,6}\s+"#, options: .regularExpression) {
                line.removeSubrange(match)
                font = .systemFont(ofSize: 14, weight: .semibold)
            } else if let match = line.range(of: #"^\s*[-*]\s+"#, options: .regularExpression) {
                line.replaceSubrange(match, with: "•  ")
            }
            let rendered = (try? AttributedString(markdown: line, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)))
                .map { NSMutableAttributedString($0) } ?? NSMutableAttributedString(string: line)
            let range = NSRange(location: 0, length: rendered.length)
            rendered.addAttribute(.font, value: font, range: range)
            rendered.addAttribute(.foregroundColor, value: NSColor.labelColor, range: range)
            body.append(rendered)
            body.append(NSAttributedString(string: "\n", attributes: [.font: baseFont]))
        }
        return body
    }

    @objc private func installTapped() { onInstall?() }
    @objc private func laterTapped() { onLater?() }
    @objc private func skipTapped() { onSkip?() }
}
