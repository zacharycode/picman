import AppKit
import CoreGraphics

extension NSScreen {
    var displayID: CGDirectDisplayID {
        (deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber)?.uint32Value ?? 0
    }
}

/// Pixels per point of a display: what a full-resolution recording uses.
func pixelScale(_ id: CGDirectDisplayID) -> CGFloat {
    let bounds = CGDisplayBounds(id)
    if let mode = CGDisplayCopyDisplayMode(id), bounds.width > 0 {
        return CGFloat(mode.pixelWidth) / bounds.width
    }
    return NSScreen.screens.first { $0.displayID == id }?.backingScaleFactor ?? 2
}

func displayName(_ id: CGDirectDisplayID) -> String {
    if let screen = NSScreen.screens.first(where: { $0.displayID == id }) {
        return screen.localizedName
    }
    return CGDisplayIsBuiltin(id) != 0 ? "内建显示器" : "显示器 \(id)"
}

// MARK: Area picker

/// The area picker: a dimmed layer over every screen. Hovering a screen
/// highlights it with its name and size, so that with several screens the
/// right one is plain to see; a click records the whole screen, a drag an
/// area of it (confirmed with Return or the button), Esc cancels.
@MainActor
final class AreaPicker {
    enum Choice {
        case cancel
        case display(CGDirectDisplayID)
        /// The area in the display's points, top-left origin (as
        /// ScreenCaptureKit takes it), and in AppKit's global coordinates.
        case area(CGDirectDisplayID, local: CGRect, global: CGRect)
    }

    private var windows: [PickerWindow] = []
    private var views: [PickerView] = []
    private let done: (Choice) -> Void
    private var finished = false
    private(set) var hovered: CGDirectDisplayID = 0

    init(done: @escaping (Choice) -> Void) {
        self.done = done
    }

    func show() {
        let mouse = NSEvent.mouseLocation
        hovered = NSScreen.screens.first { NSMouseInRect(mouse, $0.frame, false) }?.displayID ?? CGMainDisplayID()
        for screen in NSScreen.screens {
            let window = PickerWindow(contentRect: screen.frame, styleMask: .borderless, backing: .buffered, defer: false)
            window.isOpaque = false
            window.backgroundColor = .clear
            window.hasShadow = false
            window.level = .screenSaver
            window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
            window.isReleasedWhenClosed = false
            window.acceptsMouseMovedEvents = true
            window.sharingType = .none
            let view = PickerView(frame: NSRect(origin: .zero, size: screen.frame.size), screen: screen, picker: self)
            window.contentView = view
            window.setFrame(screen.frame, display: false)
            windows.append(window)
            views.append(view)
        }
        if #available(macOS 14.0, *) {
            NSApp.activate()
        } else {
            NSApp.activate(ignoringOtherApps: true)
        }
        for (window, view) in zip(windows, views) {
            if view.displayID == hovered {
                window.makeKeyAndOrderFront(nil)
                window.makeFirstResponder(view)
            } else {
                window.orderFrontRegardless()
            }
        }
        NSCursor.crosshair.push()
        // PICMAN_SCREENREC_AUTOPICK=1 (development only): select an area on
        // the screen under the mouse and press 开始录制 through real window
        // events, to run the whole start without a person at the machine.
        if ProcessInfo.processInfo.environment["PICMAN_SCREENREC_AUTOPICK"] == "1",
           let i = views.firstIndex(where: { $0.displayID == hovered }) {
            let view = views[i], window = windows[i]
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) { view.autoPick(in: window) }
        }
    }

    func hover(_ id: CGDirectDisplayID) {
        guard id != hovered else { return }
        hovered = id
        for view in views { view.needsDisplay = true }
    }

    /// A drag began on `owner`: other screens drop their selection.
    func beganSelecting(on owner: PickerView) {
        for view in views where view !== owner { view.clearSelection() }
    }

    func finish(_ choice: Choice) {
        rlog("picker finish \(choice) finished=\(finished)")
        guard !finished else { return }
        finished = true
        NSCursor.pop()
        // finish runs inside a click or key event of one of these windows
        // (the 开始录制 button, a click on a screen, Return or Esc). Freeing
        // the window or its view there leaves AppKit, still returning through
        // that window's sendEvent, with freed objects: a crash. Hide them now;
        // close, free them and go on once the event has been handled.
        for window in windows { window.orderOut(nil) }
        rlog("picker windows hidden: \(windows.map { "\($0.windowNumber) visible=\($0.isVisible)" })")
        for view in views { view.detach() }
        let windows = self.windows, views = self.views
        self.windows = []
        self.views = []
        let done = self.done
        DispatchQueue.main.async {
            withExtendedLifetime((windows, views)) {
                for window in windows { window.close() }
                done(choice)
            }
        }
    }
}

final class PickerWindow: NSWindow {
    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }
}

final class PickerView: NSView {
    let screen: NSScreen
    let displayID: CGDirectDisplayID
    private weak var picker: AreaPicker?
    private var origin: NSPoint?
    private var selection: NSRect?
    private var confirming = false
    private var startButton: NSButton?
    private var cancelButton: NSButton?
    private let scale: CGFloat

    init(frame: NSRect, screen: NSScreen, picker: AreaPicker) {
        self.screen = screen
        self.displayID = screen.displayID
        self.picker = picker
        self.scale = pixelScale(screen.displayID)
        super.init(frame: frame)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override var acceptsFirstResponder: Bool { true }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override var isFlipped: Bool { false }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        for area in trackingAreas { removeTrackingArea(area) }
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.activeAlways, .mouseMoved, .mouseEnteredAndExited, .inVisibleRect, .cursorUpdate], owner: self))
    }

    override func cursorUpdate(with event: NSEvent) { NSCursor.crosshair.set() }

    @MainActor override func mouseEntered(with event: NSEvent) {
        picker?.hover(displayID)
        window?.makeKey()
        window?.makeFirstResponder(self)
    }

    @MainActor override func mouseMoved(with event: NSEvent) {
        picker?.hover(displayID)
    }

    func clearSelection() {
        origin = nil
        selection = nil
        setConfirming(false)
        needsDisplay = true
    }

    @MainActor override func mouseDown(with event: NSEvent) {
        picker?.hover(displayID)
        picker?.beganSelecting(on: self)
        window?.makeKey()
        window?.makeFirstResponder(self)
        origin = convert(event.locationInWindow, from: nil)
        selection = nil
        setConfirming(false)
        needsDisplay = true
    }

    override func mouseDragged(with event: NSEvent) {
        guard let origin else { return }
        let p = convert(event.locationInWindow, from: nil)
        let rect = NSRect(x: min(origin.x, p.x), y: min(origin.y, p.y), width: abs(p.x - origin.x), height: abs(p.y - origin.y))
        selection = rect.intersection(bounds).integral
        needsDisplay = true
    }

    @MainActor override func mouseUp(with event: NSEvent) {
        guard origin != nil else { return }
        origin = nil
        guard let sel = selection, sel.width >= 8, sel.height >= 8 else {
            // A click: the whole screen.
            selection = nil
            picker?.finish(.display(displayID))
            return
        }
        setConfirming(true)
        needsDisplay = true
    }

    @MainActor override func keyDown(with event: NSEvent) {
        switch event.keyCode {
        case 53: // Esc
            picker?.finish(.cancel)
        case 36, 76: // Return, Enter
            if confirming { confirm() }
        default:
            super.keyDown(with: event)
        }
    }

    @MainActor @objc private func confirm() {
        rlog("confirm selection=\(String(describing: selection)) bounds=\(bounds)")
        guard let sel = selection else { return }
        let local = CGRect(x: sel.minX, y: bounds.height - sel.maxY, width: sel.width, height: sel.height)
        let global = sel.offsetBy(dx: screen.frame.minX, dy: screen.frame.minY)
        picker?.finish(.area(displayID, local: local, global: global))
    }

    @MainActor @objc private func cancelPicking() {
        picker?.finish(.cancel)
    }

    /// Drags out an area and clicks 开始录制, as a person would.
    func autoPick(in window: NSWindow) {
        func event(_ type: NSEvent.EventType, _ p: NSPoint) -> NSEvent {
            NSEvent.mouseEvent(with: type, location: convert(p, to: nil), modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                               windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1)!
        }
        let a = NSPoint(x: bounds.midX - 300, y: bounds.midY - 180), b = NSPoint(x: bounds.midX + 301, y: bounds.midY + 183)
        rlog("autopick drag \(a) -> \(b)")
        window.sendEvent(event(.leftMouseDown, a))
        window.sendEvent(event(.leftMouseDragged, b))
        window.sendEvent(event(.leftMouseUp, b))
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { [self] in
            guard let button = startButton else { rlog("autopick: no 开始录制 button"); return }
            let p = button.convert(NSPoint(x: button.bounds.midX, y: button.bounds.midY), to: self)
            rlog("autopick click 开始录制 at \(p)")
            NSApp.postEvent(event(.leftMouseUp, p), atStart: false)
            window.sendEvent(event(.leftMouseDown, p))
            rlog("autopick click returned")
        }
    }

    /// Leaves the picker: buttons stop sending to this view.
    func detach() {
        picker = nil
        startButton?.target = nil
        cancelButton?.target = nil
    }

    private func setConfirming(_ on: Bool) {
        confirming = on
        if !on {
            startButton?.removeFromSuperview()
            cancelButton?.removeFromSuperview()
            startButton = nil
            cancelButton = nil
            return
        }
        guard let sel = selection else { return }
        let start = NSButton(title: "开始录制", target: self, action: #selector(confirm))
        start.bezelStyle = .rounded
        start.keyEquivalent = "\r"
        let cancel = NSButton(title: "取消", target: self, action: #selector(cancelPicking))
        cancel.bezelStyle = .rounded
        start.sizeToFit()
        cancel.sizeToFit()
        let gap: CGFloat = 8
        let width = start.frame.width + cancel.frame.width + gap
        let height = max(start.frame.height, 28)
        var x = sel.maxX - width
        x = max(bounds.minX + 8, min(x, bounds.maxX - width - 8))
        // Below the area when there is room, else inside its bottom edge.
        var y = sel.minY - height - 10
        if y < bounds.minY + 8 { y = sel.minY + 10 }
        cancel.frame = NSRect(x: x, y: y, width: cancel.frame.width, height: height)
        start.frame = NSRect(x: x + cancel.frame.width + gap, y: y, width: start.frame.width, height: height)
        addSubview(cancel)
        addSubview(start)
        startButton = start
        cancelButton = cancel
    }

    override func draw(_ dirtyRect: NSRect) {
        let hovered = picker?.hovered == displayID
        let dim = NSColor(white: 0, alpha: hovered ? 0.28 : 0.5)
        if let sel = selection {
            dim.setFill()
            // Dim everything but the selection.
            let path = NSBezierPath(rect: bounds)
            path.appendRect(sel)
            path.windingRule = .evenOdd
            path.fill()
            NSColor.white.setStroke()
            let border = NSBezierPath(rect: sel.insetBy(dx: -0.75, dy: -0.75))
            border.lineWidth = 1.5
            border.stroke()
            let label = "\(Int((sel.width * scale).rounded())) × \(Int((sel.height * scale).rounded()))"
            drawTag(label, at: NSPoint(x: sel.minX, y: min(sel.maxY + 6, bounds.maxY - 26)))
            return
        }
        dim.setFill()
        bounds.fill()
        if hovered {
            let ring = NSBezierPath(rect: bounds.insetBy(dx: 2, dy: 2))
            ring.lineWidth = 4
            NSColor.controlAccentColor.setStroke()
            ring.stroke()
        }
        drawCard(hovered: hovered)
    }

    private func drawTag(_ text: String, at point: NSPoint) {
        let attrs: [NSAttributedString.Key: Any] = [
            .font: NSFont.monospacedDigitSystemFont(ofSize: 12, weight: .medium),
            .foregroundColor: NSColor.white,
        ]
        let str = NSAttributedString(string: text, attributes: attrs)
        let size = str.size()
        let rect = NSRect(x: point.x, y: point.y, width: size.width + 12, height: size.height + 6)
        NSColor(white: 0, alpha: 0.7).setFill()
        NSBezierPath(roundedRect: rect, xRadius: 4, yRadius: 4).fill()
        str.draw(at: NSPoint(x: rect.minX + 6, y: rect.minY + 3))
    }

    private func drawCard(hovered: Bool) {
        let pw = Int((bounds.width * scale).rounded()), ph = Int((bounds.height * scale).rounded())
        let title = NSAttributedString(string: screen.localizedName, attributes: [
            .font: NSFont.systemFont(ofSize: hovered ? 20 : 16, weight: .semibold),
            .foregroundColor: NSColor.white,
        ])
        let detail = NSAttributedString(string: "\(pw) × \(ph)", attributes: [
            .font: NSFont.monospacedDigitSystemFont(ofSize: 13, weight: .regular),
            .foregroundColor: NSColor(white: 1, alpha: 0.75),
        ])
        let hint = NSAttributedString(string: hovered ? "单击录制整个屏幕 · 拖动框选区域 · Esc 取消" : "移到此屏幕以录制它", attributes: [
            .font: NSFont.systemFont(ofSize: 13, weight: .regular),
            .foregroundColor: NSColor(white: 1, alpha: 0.9),
        ])
        let lines = [title, detail, hint]
        let width = lines.map { $0.size().width }.max()! + 40
        let height = lines.map { $0.size().height }.reduce(0, +) + 16 + 28
        let card = NSRect(x: bounds.midX - width / 2, y: bounds.midY - height / 2, width: width, height: height)
        NSColor(white: 0.08, alpha: hovered ? 0.82 : 0.6).setFill()
        NSBezierPath(roundedRect: card, xRadius: 12, yRadius: 12).fill()
        var y = card.maxY - 14
        for line in lines {
            let size = line.size()
            y -= size.height
            line.draw(at: NSPoint(x: card.midX - size.width / 2, y: y))
            y -= 8
        }
    }
}

// MARK: While recording

/// A thin frame just outside a recorded area, so the user sees what is
/// being recorded. It lies outside the area and is excluded from capture.
@MainActor
final class AreaFrame {
    let window: NSWindow

    init(global: CGRect) {
        let inset: CGFloat = 4
        window = NSWindow(contentRect: global.insetBy(dx: -inset, dy: -inset), styleMask: .borderless, backing: .buffered, defer: false)
        window.isOpaque = false
        window.backgroundColor = .clear
        window.hasShadow = false
        window.ignoresMouseEvents = true
        window.level = .statusBar
        window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        window.isReleasedWhenClosed = false
        window.sharingType = .none
        window.contentView = FrameView(frame: NSRect(origin: .zero, size: window.frame.size), inset: inset)
        window.orderFrontRegardless()
    }

    func close() {
        window.orderOut(nil)
        let window = self.window
        DispatchQueue.main.async { window.close() }
    }

    private final class FrameView: NSView {
        let inset: CGFloat
        init(frame: NSRect, inset: CGFloat) {
            self.inset = inset
            super.init(frame: frame)
        }
        required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }
        override func draw(_ dirtyRect: NSRect) {
            let path = NSBezierPath(rect: bounds.insetBy(dx: 1.5, dy: 1.5))
            path.lineWidth = 2
            path.setLineDash([6, 4], count: 2, phase: 0)
            NSColor.systemRed.withAlphaComponent(0.9).setStroke()
            path.stroke()
        }
    }
}

/// The menu bar item shown while recording: the elapsed time, with a menu to
/// pause, resume and stop. It is excluded from the recording.
@MainActor
final class RecordingIndicator: NSObject {
    private let item: NSStatusItem
    private let pauseItem: NSMenuItem
    private var timer: Timer?
    private let elapsed: () -> Double
    private let paused: () -> Bool
    private let onPause: (Bool) -> Void
    private let onStop: () -> Void
    private var finishing = false

    init(elapsed: @escaping () -> Double, paused: @escaping () -> Bool, onPause: @escaping (Bool) -> Void, onStop: @escaping () -> Void) {
        self.elapsed = elapsed
        self.paused = paused
        self.onPause = onPause
        self.onStop = onStop
        item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        pauseItem = NSMenuItem(title: "暂停录制", action: nil, keyEquivalent: "")
        super.init()
        let menu = NSMenu()
        pauseItem.target = self
        pauseItem.action = #selector(togglePause)
        menu.addItem(pauseItem)
        let stop = NSMenuItem(title: "停止并保存", action: #selector(stopRecording), keyEquivalent: "")
        stop.target = self
        menu.addItem(stop)
        item.menu = menu
        item.button?.toolTip = "Picman 正在录屏"
        refresh()
        let timer = Timer(timeInterval: 0.5, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.refresh() }
        }
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer
    }

    /// The window of the menu bar item, to exclude from capture.
    var windowNumber: Int? { item.button?.window?.windowNumber }

    func showFinishing() {
        finishing = true
        refresh()
        // Called from this menu's own 停止并保存 item: change the menu once
        // it has closed.
        DispatchQueue.main.async { [item] in item.menu = nil }
    }

    func refresh() {
        let isPaused = paused()
        pauseItem.title = isPaused ? "继续录制" : "暂停录制"
        let t = Int(elapsed())
        let time = t >= 3600 ? String(format: "%d:%02d:%02d", t / 3600, t / 60 % 60, t % 60) : String(format: "%02d:%02d", t / 60, t % 60)
        let text = NSMutableAttributedString()
        let dot = finishing ? "◌ " : (isPaused ? "❚❚ " : "● ")
        text.append(NSAttributedString(string: dot, attributes: [
            .foregroundColor: finishing || isPaused ? NSColor.secondaryLabelColor : NSColor.systemRed,
            .font: NSFont.systemFont(ofSize: 11),
        ]))
        text.append(NSAttributedString(string: finishing ? "保存中" : time, attributes: [
            .font: NSFont.monospacedDigitSystemFont(ofSize: 12, weight: .medium),
        ]))
        item.button?.attributedTitle = text
    }

    @objc private func togglePause() { onPause(!paused()) }
    @objc private func stopRecording() { onStop() }

    func close() {
        timer?.invalidate()
        timer = nil
        // May run from this item's own menu: remove it after the menu closes.
        let item = self.item
        item.menu?.cancelTracking()
        DispatchQueue.main.async { NSStatusBar.system.removeStatusItem(item) }
    }
}
