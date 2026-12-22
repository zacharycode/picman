import AppKit

/// The floating recording controls: elapsed time, pause or resume, stop and
/// save, and discard. A small dark capsule in the spirit of 芦笋录屏's bar:
/// it floats over every app and space (full screen ones too), can be dragged
/// anywhere, never takes focus from the app being recorded, and is left out
/// of the recording (see NativeRecorder.startCapture).
@MainActor
final class ControlBar: NSObject {
    let panel: NSPanel
    private let dot = NSView()
    private let time = NSTextField(labelWithString: "00:00")
    private let pauseButton: NSButton
    private let stopButton: NSButton
    private let discardButton: NSButton
    private let controls: NSStackView
    private let confirm: NSStackView
    private var timer: Timer?
    private var finishing = false
    private var ticks = 0

    private let elapsed: () -> Double
    private let paused: () -> Bool
    private let onPause: (Bool) -> Void
    private let onStop: () -> Void
    private let onDiscard: () -> Void

    static let height: CGFloat = 40

    init(display: CGDirectDisplayID, area: CGRect?, elapsed: @escaping () -> Double, paused: @escaping () -> Bool,
         onPause: @escaping (Bool) -> Void, onStop: @escaping () -> Void, onDiscard: @escaping () -> Void) {
        self.elapsed = elapsed
        self.paused = paused
        self.onPause = onPause
        self.onStop = onStop
        self.onDiscard = onDiscard

        func iconButton(_ symbol: String, _ tip: String, tint: NSColor = .white) -> NSButton {
            let image = NSImage(systemSymbolName: symbol, accessibilityDescription: tip)?
                .withSymbolConfiguration(.init(pointSize: 13, weight: .semibold))
            let b = NSButton(image: image ?? NSImage(), target: nil, action: nil)
            b.isBordered = false
            b.bezelStyle = .regularSquare
            b.imagePosition = .imageOnly
            b.contentTintColor = tint
            b.toolTip = tip
            b.translatesAutoresizingMaskIntoConstraints = false
            b.widthAnchor.constraint(equalToConstant: 30).isActive = true
            b.heightAnchor.constraint(equalToConstant: 28).isActive = true
            return b
        }
        pauseButton = iconButton("pause.fill", "暂停录制")
        stopButton = iconButton("stop.fill", "停止并保存（⌘⇧R）", tint: NSColor(red: 1, green: 0.32, blue: 0.3, alpha: 1))
        discardButton = iconButton("trash", "放弃本次录制", tint: NSColor(white: 1, alpha: 0.7))

        dot.wantsLayer = true
        dot.layer?.cornerRadius = 4.5
        dot.layer?.backgroundColor = NSColor.systemRed.cgColor
        dot.translatesAutoresizingMaskIntoConstraints = false
        dot.widthAnchor.constraint(equalToConstant: 9).isActive = true
        dot.heightAnchor.constraint(equalToConstant: 9).isActive = true

        time.font = .monospacedDigitSystemFont(ofSize: 13, weight: .semibold)
        time.textColor = .white

        let divider = NSBox()
        divider.boxType = .custom
        divider.borderWidth = 0
        divider.fillColor = NSColor(white: 1, alpha: 0.18)
        divider.translatesAutoresizingMaskIntoConstraints = false
        divider.widthAnchor.constraint(equalToConstant: 1).isActive = true
        divider.heightAnchor.constraint(equalToConstant: 18).isActive = true

        controls = NSStackView(views: [dot, time, divider, pauseButton, stopButton, discardButton])
        controls.orientation = .horizontal
        controls.alignment = .centerY
        controls.spacing = 6
        controls.setCustomSpacing(8, after: dot)
        controls.setCustomSpacing(10, after: time)
        controls.setCustomSpacing(6, after: divider)

        let question = NSTextField(labelWithString: "放弃本次录制？")
        question.font = .systemFont(ofSize: 13, weight: .medium)
        question.textColor = .white
        let yes = NSButton(title: "放弃", target: nil, action: nil)
        yes.bezelStyle = .rounded
        yes.controlSize = .small
        yes.hasDestructiveAction = true
        let no = NSButton(title: "继续录制", target: nil, action: nil)
        no.bezelStyle = .rounded
        no.controlSize = .small
        no.keyEquivalent = "\u{1b}"
        confirm = NSStackView(views: [question, yes, no])
        confirm.orientation = .horizontal
        confirm.alignment = .centerY
        confirm.spacing = 8
        confirm.isHidden = true

        panel = NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        super.init()

        pauseButton.target = self
        pauseButton.action = #selector(togglePause)
        stopButton.target = self
        stopButton.action = #selector(stop)
        discardButton.target = self
        discardButton.action = #selector(askDiscard)
        yes.target = self
        yes.action = #selector(discard)
        no.target = self
        no.action = #selector(keepRecording)

        let blur = NSVisualEffectView()
        blur.material = .hudWindow
        blur.state = .active
        blur.blendingMode = .behindWindow
        blur.wantsLayer = true
        blur.layer?.cornerRadius = Self.height / 2
        blur.layer?.masksToBounds = true
        blur.layer?.borderWidth = 0.5
        blur.layer?.borderColor = NSColor(white: 1, alpha: 0.14).cgColor
        blur.appearance = NSAppearance(named: .darkAqua)
        for stack in [controls, confirm] {
            stack.translatesAutoresizingMaskIntoConstraints = false
            blur.addSubview(stack)
            NSLayoutConstraint.activate([
                stack.leadingAnchor.constraint(equalTo: blur.leadingAnchor, constant: 16),
                stack.trailingAnchor.constraint(equalTo: blur.trailingAnchor, constant: -10),
                stack.centerYAnchor.constraint(equalTo: blur.centerYAnchor),
            ])
        }

        panel.contentView = blur
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = true
        panel.level = .statusBar
        panel.isFloatingPanel = true
        panel.hidesOnDeactivate = false
        panel.becomesKeyOnlyIfNeeded = true
        panel.isMovableByWindowBackground = true
        panel.isReleasedWhenClosed = false
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .ignoresCycle]
        // Other screen sharing apps leave it out too; Picman's own capture
        // excludes it by window (macOS 15 no longer honours this for
        // ScreenCaptureKit).
        panel.sharingType = .none
        panel.appearance = NSAppearance(named: .darkAqua)

        refresh()
        let size = NSSize(width: max(controls.fittingSize.width, confirm.fittingSize.width) + 26, height: Self.height)
        panel.setFrame(NSRect(origin: Self.place(size, display: display, area: area), size: size), display: false)
        panel.orderFrontRegardless()

        let timer = Timer(timeInterval: 0.5, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.refresh() }
        }
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer
    }

    /// Below a recorded area (above it when there is no room, inside it at
    /// the bottom when neither fits); for a whole screen, its bottom middle.
    private static func place(_ size: NSSize, display: CGDirectDisplayID, area: CGRect?) -> NSPoint {
        let screen = NSScreen.screens.first { $0.displayID == display } ?? NSScreen.main ?? NSScreen.screens[0]
        let vf = screen.visibleFrame
        var p: NSPoint
        if let area {
            p = NSPoint(x: area.midX - size.width / 2, y: area.minY - 14 - size.height)
            if p.y < vf.minY + 8 {
                p.y = area.maxY + 14
                if p.y + size.height > vf.maxY - 8 { p.y = area.minY + 16 }
            }
        } else {
            p = NSPoint(x: vf.midX - size.width / 2, y: vf.minY + 28)
        }
        p.x = min(max(p.x, vf.minX + 8), vf.maxX - size.width - 8)
        p.y = min(max(p.y, vf.minY + 8), vf.maxY - size.height - 8)
        return p
    }

    var windowNumber: Int { panel.windowNumber }

    func refresh() {
        ticks += 1
        let isPaused = paused()
        let t = Int(elapsed())
        time.stringValue = finishing ? "保存中…" : (t >= 3600 ? String(format: "%d:%02d:%02d", t / 3600, t / 60 % 60, t % 60) : String(format: "%02d:%02d", t / 60, t % 60))
        // A slow pulse while recording; grey while paused.
        dot.layer?.backgroundColor = (finishing || isPaused ? NSColor.systemGray : NSColor.systemRed).cgColor
        dot.alphaValue = finishing || isPaused || ticks % 2 == 0 ? 1 : 0.45
        let symbol = isPaused ? "play.fill" : "pause.fill"
        pauseButton.image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)?
            .withSymbolConfiguration(.init(pointSize: 13, weight: .semibold))
        pauseButton.toolTip = isPaused ? "继续录制" : "暂停录制"
        for b in [pauseButton, stopButton, discardButton] { b.isEnabled = !finishing }
    }

    func showFinishing() {
        finishing = true
        confirm.isHidden = true
        controls.isHidden = false
        refresh()
    }

    func close() {
        timer?.invalidate()
        timer = nil
        panel.orderOut(nil)
        let panel = self.panel
        DispatchQueue.main.async { panel.close() }
    }

    @objc private func togglePause() { onPause(!paused()) }
    @objc private func stop() { onStop() }

    @objc private func askDiscard() {
        controls.isHidden = true
        confirm.isHidden = false
    }

    @objc private func keepRecording() {
        confirm.isHidden = true
        controls.isHidden = false
    }

    @objc private func discard() {
        confirm.isHidden = true
        controls.isHidden = false
        onDiscard()
    }
}
