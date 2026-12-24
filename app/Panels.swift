import AppKit

func formatBytes(_ count: Int64) -> String {
    ByteCountFormatter.string(fromByteCount: max(count, 0), countStyle: .file)
}

/// A small floating panel under the menu bar: "phone connected" and transfer progress.
@MainActor final class HUDController: NSObject {
    private let panel: NSPanel
    private let effect = NSVisualEffectView()
    private let stack = NSStackView()

    private let connectBox = NSStackView()
    private let connectName = NSTextField(labelWithString: "")
    private var connectPath: String?
    private var connectHide: DispatchWorkItem?

    private let progressBox = NSStackView()
    private let fileLabel = NSTextField(labelWithString: "")
    private let detailLabel = NSTextField(labelWithString: "")
    private let bar = NSProgressIndicator()
    private var progressHide: DispatchWorkItem?
    private var wasActive = false
    private var sampleBytes: Int64 = 0
    private var sampleTime: Date?
    private var speed: Double = 0

    override init() {
        panel = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 340, height: 80),
                        styleMask: [.nonactivatingPanel, .borderless], backing: .buffered, defer: false)
        super.init()
        panel.level = .statusBar
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = true
        panel.hidesOnDeactivate = false
        panel.isMovableByWindowBackground = true
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.isReleasedWhenClosed = false

        effect.material = .hudWindow
        effect.blendingMode = .behindWindow
        effect.state = .active
        effect.wantsLayer = true
        effect.layer?.cornerRadius = 12
        effect.layer?.masksToBounds = true
        panel.contentView = effect

        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 12
        stack.edgeInsets = NSEdgeInsets(top: 14, left: 16, bottom: 14, right: 16)
        stack.translatesAutoresizingMaskIntoConstraints = false
        effect.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.leadingAnchor.constraint(equalTo: effect.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: effect.trailingAnchor),
            stack.topAnchor.constraint(equalTo: effect.topAnchor),
            stack.bottomAnchor.constraint(equalTo: effect.bottomAnchor),
            stack.widthAnchor.constraint(equalToConstant: 340)
        ])

        // Connection section.
        let icon = NSImageView()
        icon.image = NSImage(systemSymbolName: "iphone", accessibilityDescription: nil)?
            .withSymbolConfiguration(NSImage.SymbolConfiguration(pointSize: 24, weight: .regular))
        icon.contentTintColor = .labelColor
        icon.setContentHuggingPriority(.required, for: .horizontal)
        let connectTitle = NSTextField(labelWithString: text("Android подключён", "Android connected"))
        connectTitle.font = .systemFont(ofSize: 13, weight: .semibold)
        connectName.font = .systemFont(ofSize: 12)
        connectName.textColor = .secondaryLabelColor
        connectName.lineBreakMode = .byTruncatingMiddle
        connectName.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        let labels = NSStackView(views: [connectTitle, connectName])
        labels.orientation = .vertical
        labels.alignment = .leading
        labels.spacing = 2
        labels.setContentHuggingPriority(.defaultLow, for: .horizontal)
        let open = NSButton(title: text("Открыть папку", "Open folder"), target: self, action: #selector(openFolder))
        open.bezelStyle = .rounded
        open.setContentHuggingPriority(.required, for: .horizontal)
        connectBox.orientation = .horizontal
        connectBox.alignment = .centerY
        connectBox.spacing = 10
        connectBox.addArrangedSubview(icon)
        connectBox.addArrangedSubview(labels)
        connectBox.addArrangedSubview(open)
        connectBox.isHidden = true

        // Progress section.
        fileLabel.font = .systemFont(ofSize: 13, weight: .medium)
        fileLabel.lineBreakMode = .byTruncatingMiddle
        fileLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        detailLabel.font = .monospacedDigitSystemFont(ofSize: 11, weight: .regular)
        detailLabel.textColor = .secondaryLabelColor
        detailLabel.lineBreakMode = .byTruncatingTail
        detailLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        bar.style = .bar
        bar.minValue = 0
        bar.maxValue = 1
        bar.isIndeterminate = false
        progressBox.orientation = .vertical
        progressBox.alignment = .leading
        progressBox.spacing = 6
        progressBox.addArrangedSubview(fileLabel)
        progressBox.addArrangedSubview(bar)
        progressBox.addArrangedSubview(detailLabel)
        progressBox.isHidden = true

        for box in [connectBox, progressBox] {
            stack.addArrangedSubview(box)
            box.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -32).isActive = true
        }
        bar.widthAnchor.constraint(equalTo: progressBox.widthAnchor).isActive = true
    }

    func showConnected(name: String, path: String) {
        connectHide?.cancel()
        connectName.stringValue = name
        connectPath = path
        connectBox.isHidden = false
        let hide = DispatchWorkItem { [weak self] in self?.hideConnected() }
        connectHide = hide
        DispatchQueue.main.asyncAfter(deadline: .now() + 10, execute: hide)
        layout()
    }

    func hideConnected(path: String? = nil) {
        if let path, path != connectPath { return }
        guard !connectBox.isHidden else { return }
        connectHide?.cancel()
        connectBox.isHidden = true
        connectPath = nil
        layout()
    }

    @objc private func openFolder() {
        if let connectPath {
            NSWorkspace.shared.open(URL(fileURLWithPath: connectPath, isDirectory: true))
        }
        hideConnected()
    }

    /// Returns a short title for the menu bar item while files are being copied.
    @discardableResult func update(_ transfers: TransferState?) -> String? {
        let active = transfers?.active ?? []
        guard let transfers, let current = active.first else {
            if wasActive {
                wasActive = false
                sampleTime = nil
                speed = 0
                if let transfers {
                    showSummary(transfers)
                } else {
                    progressBox.isHidden = true
                    layout()
                }
            }
            return nil
        }
        progressHide?.cancel()
        wasActive = true
        let done = active.reduce(Int64(0)) { $0 + $1.done }
        let total = active.reduce(Int64(0)) { $0 + max($1.total, 0) }
        let known = total > 0 && active.allSatisfy { $0.total >= 0 }

        let overall = transfers.bytesDone + done
        let now = Date()
        if let last = sampleTime {
            let elapsed = now.timeIntervalSince(last)
            if elapsed >= 0.9 {
                let instant = Double(max(overall - sampleBytes, 0)) / elapsed
                speed = speed == 0 ? instant : speed * 0.6 + instant * 0.4
                sampleBytes = overall
                sampleTime = now
            }
        } else {
            sampleBytes = overall
            sampleTime = now
        }

        var name = (current.upload ? "↑ " : "↓ ") + current.name
        if active.count > 1 { name += "  +\(active.count - 1)" }
        fileLabel.stringValue = name
        fileLabel.toolTip = current.volume + current.path

        var title: String?
        if known {
            if bar.isIndeterminate {
                bar.stopAnimation(nil)
                bar.isIndeterminate = false
            }
            let fraction = min(Double(done) / Double(total), 1)
            bar.doubleValue = fraction
            title = "\(Int(fraction * 100))%"
        } else if !bar.isIndeterminate {
            bar.isIndeterminate = true
            bar.startAnimation(nil)
        }
        var parts = [known ? formatBytes(done) + " / " + formatBytes(total) : formatBytes(done)]
        if speed > 0 {
            parts.append(formatBytes(Int64(speed)) + text("/с", "/s"))
            if known {
                let seconds = Int(Double(total - done) / speed)
                parts.append(seconds >= 60 ? "\(seconds / 60):" + String(format: "%02d", seconds % 60) : "\(max(seconds, 1)) " + text("с", "s"))
            }
        }
        if transfers.filesDone > 0 {
            parts.append(text("готово: ", "done: ") + "\(transfers.filesDone)")
        }
        detailLabel.stringValue = parts.joined(separator: " · ")
        progressBox.isHidden = false
        layout()
        return title
    }

    private func showSummary(_ transfers: TransferState) {
        if bar.isIndeterminate {
            bar.stopAnimation(nil)
            bar.isIndeterminate = false
        }
        bar.doubleValue = 1
        let failed = transfers.filesFailed
        fileLabel.stringValue = failed > 0 && transfers.filesDone == 0
            ? text("Не скопировано", "Copy failed")
            : text("Скопировано", "Copied")
        var parts = [text("файлов: ", "files: ") + "\(transfers.filesDone)", formatBytes(transfers.bytesDone)]
        if failed > 0 { parts.append(text("ошибок: ", "failed: ") + "\(failed)") }
        detailLabel.stringValue = parts.joined(separator: " · ")
        progressBox.isHidden = false
        layout()
        let hide = DispatchWorkItem { [weak self] in
            self?.progressBox.isHidden = true
            self?.layout()
        }
        progressHide = hide
        DispatchQueue.main.asyncAfter(deadline: .now() + 5, execute: hide)
    }

    private func layout() {
        if connectBox.isHidden && progressBox.isHidden {
            panel.orderOut(nil)
            return
        }
        effect.layoutSubtreeIfNeeded()
        let size = stack.fittingSize
        let wasVisible = panel.isVisible
        if wasVisible {
            // Keep the top edge where the user left the panel.
            let top = panel.frame.maxY
            panel.setFrame(NSRect(x: panel.frame.minX, y: top - size.height, width: size.width, height: size.height), display: true)
        } else {
            let screen = (NSScreen.screens.first ?? NSScreen.main)?.visibleFrame ?? .zero
            panel.setFrame(NSRect(x: screen.maxX - size.width - 16, y: screen.maxY - size.height - 12,
                                  width: size.width, height: size.height), display: true)
            panel.orderFrontRegardless()
        }
    }
}
