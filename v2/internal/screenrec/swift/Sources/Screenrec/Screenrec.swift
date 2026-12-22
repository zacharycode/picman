import AVFoundation
import AppKit
import CoreMedia
import Foundation
import IOKit.ps
import ScreenCaptureKit

// The implementation of package screenrec on macOS. See screenrec.go for the
// contract and Writer.swift for how a recording reaches the disk.

func makeRecorder() throws -> any Recorder { NativeRecorder() }

private func hostNow() -> CMTime { CMClockGetTime(CMClockGetHostTimeClock()) }

private var microphoneSupported: Bool {
    guard #available(macOS 15.0, *) else { return false }
    // Without a usage description, macOS ends the app at the first use of
    // the microphone (as under `go run`).
    return Bundle.main.object(forInfoDictionaryKey: "NSMicrophoneUsageDescription") != nil
}

final class NativeRecorder: NSObject, Recorder, SCStreamOutput, SCStreamDelegate, @unchecked Sendable {
    // Shared with the capture queue and Status: behind `lock`.
    private let lock = NSLock()
    private var state: State = .idle
    private var liveWriter: SegmentWriter?
    private var started = CMTime.invalid
    private var pausedAt: CMTime?
    private var pausedTotal = CMTime.zero
    private var info = Event(kind: .eventState, state: .idle, path: "", message: "", width: 0, height: 0, bitrate: 0, display: "")
    private var onEvent: (@Sendable (Event) -> Void)?
    private var finishDone: DispatchSemaphore?

    /// Samples arrive here, and the writer runs here.
    private let media = DispatchQueue(label: "picman.screenrec.media", qos: .userInteractive)

    // Main thread only.
    private var opts = Options(dir: "", baseName: "", fps: 30, maxLongEdge: 0, bitsPerPixel: 0.05, codec: .hevc, cursor: true, systemAudio: false, microphone: false, display: 0)
    private var displayID: CGDirectDisplayID = 0
    private var stream: SCStream?
    private var filter: SCContentFilter?
    private var streamConfig: SCStreamConfiguration?
    private var restarts = 0
    private var picker: AnyObject?
    private var areaFrame: AnyObject?
    private var indicator: AnyObject?
    private var monitor: DispatchSourceTimer?
    private var lowDiskWarned = false

    override init() {
        super.init()
        // Quitting saves the recording first; sleeping stops and saves it.
        NotificationCenter.default.addObserver(forName: NSApplication.willTerminateNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.finishBeforeExit() }
        }
        NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.currentWriter?.syncFiles(full: true)
                self?.autoStop("电脑进入睡眠，录制已自动停止并保存")
            }
        }
    }

    private var currentWriter: SegmentWriter? { lock.withLock { liveWriter } }
    private var currentState: State { lock.withLock { state } }

    // MARK: Events

    private func emit(_ kind: EventKind, state: State, path: String? = nil, message: String = "") {
        let (event, handler) = lock.withLock { () -> (Event, (@Sendable (Event) -> Void)?) in
            var e = info
            e.kind = kind
            e.state = state
            e.path = path ?? liveWriter?.paths.last?.path ?? ""
            e.message = message
            return (e, onEvent)
        }
        handler?(event)
    }

    private func setState(_ s: State, emitEvent: Bool = true) {
        lock.withLock { state = s }
        if emitEvent { emit(.eventState, state: s) }
    }

    // MARK: Recorder

    func caps() throws -> Caps {
        let probe = URL(fileURLWithPath: NSTemporaryDirectory()).appendingPathComponent("picman-caps-\(UUID().uuidString).mp4")
        var hevc = false
        if let writer = try? AVAssetWriter(outputURL: probe, fileType: .mp4) {
            let cfg = SegmentWriter.Config(dir: probe.deletingLastPathComponent(), baseName: "", width: 1920, height: 1080, fps: 30, bitrate: 4_000_000, codec: .hevc, systemAudio: false, microphone: false, realtime: true)
            hevc = writer.canApply(outputSettings: SegmentWriter.videoSettings(cfg), forMediaType: .video)
        }
        try? FileManager.default.removeItem(at: probe)
        return Caps(hevc: hevc, systemAudio: true, microphone: microphoneSupported)
    }

    func permission(request: Bool) throws -> Bool {
        if CGPreflightScreenCaptureAccess() { return true }
        if request { _ = CGRequestScreenCaptureAccess() }
        return false
    }

    @MainActor func displays() throws -> [Display] {
        let main = CGMainDisplayID()
        return NSScreen.screens
            .map { screen -> Display in
                let id = screen.displayID
                let scale = pixelScale(id)
                let size = screen.frame.size
                return Display(id: Int64(id), name: screen.localizedName, width: size.width, height: size.height,
                               pixelWidth: Int((size.width * scale).rounded()), pixelHeight: Int((size.height * scale).rounded()),
                               main: id == main)
            }
            .sorted { $0.main && !$1.main }
    }

    @MainActor func begin(opts: Options, onEvent: @escaping @Sendable (Event) -> Void) throws {
        guard currentState == .idle else { throw ScreenrecError.busy }
        guard CGPreflightScreenCaptureAccess() else {
            _ = CGRequestScreenCaptureAccess()
            throw ScreenrecError.noPermission
        }
        if opts.microphone {
            guard microphoneSupported else { throw ScreenrecError.noMicrophone }
            switch AVCaptureDevice.authorizationStatus(for: .audio) {
            case .denied, .restricted:
                throw ScreenrecError.noMicrophone
            case .notDetermined:
                AVCaptureDevice.requestAccess(for: .audio) { _ in }
            default:
                break
            }
        }
        self.opts = opts
        restarts = 0
        lowDiskWarned = false
        lock.withLock {
            self.onEvent = onEvent
            info = Event(kind: .eventState, state: .idle, path: "", message: "", width: 0, height: 0, bitrate: 0, display: "")
        }
        if opts.display != 0 {
            let id = CGDirectDisplayID(opts.display)
            guard NSScreen.screens.contains(where: { $0.displayID == id }) else { throw ScreenrecError.noDisplay }
            setState(.starting)
            startCapture(display: id, local: nil, global: nil)
            return
        }
        setState(.selecting)
        let picker = AreaPicker { [weak self] choice in self?.picked(choice) }
        self.picker = picker
        picker.show()
    }

    @MainActor private func picked(_ choice: AreaPicker.Choice) {
        picker = nil
        switch choice {
        case .cancel:
            setState(.idle, emitEvent: false)
            emit(.eventCancelled, state: .idle)
        case .display(let id):
            setState(.starting)
            // Let the picker leave the screen before the first frame.
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [self] in
                MainActor.assumeIsolated { startCapture(display: id, local: nil, global: nil) }
            }
        case let .area(id, local, global):
            setState(.starting)
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [self] in
                MainActor.assumeIsolated { startCapture(display: id, local: local, global: global) }
            }
        }
    }

    @MainActor private func startCapture(display id: CGDirectDisplayID, local: CGRect?, global: CGRect?) {
        displayID = id
        let opts = self.opts
        var codec: AVVideoCodecType = opts.codec == .h264 ? .h264 : .hevc
        let fps = min(max(opts.fps, 1), 120)
        let bounds = CGDisplayBounds(id)
        let source = local ?? CGRect(origin: .zero, size: bounds.size)
        let scale = pixelScale(id)

        func size(for codec: AVVideoCodecType) -> (Int, Int) {
            var pw = source.width * scale, ph = source.height * scale
            let limit: CGFloat = codec == .h264 ? 4096 : 8192
            let maxEdge = opts.maxLongEdge > 0 ? min(CGFloat(opts.maxLongEdge), limit) : limit
            let longest = max(pw, ph)
            if longest > maxEdge {
                pw *= maxEdge / longest
                ph *= maxEdge / longest
            }
            return (max(2, Int(pw.rounded()) & ~1), max(2, Int(ph.rounded()) & ~1))
        }

        let micOn: Bool = {
            guard opts.microphone, microphoneSupported else { return false }
            return AVCaptureDevice.authorizationStatus(for: .audio) == .authorized
        }()
        if opts.microphone && !micOn {
            emit(.eventWarning, state: .starting, message: "没有麦克风权限，本次录制不含麦克风声音")
        }

        // Make the writer first: settings the encoder refuses fail here, and
        // HEVC falls back to H.264.
        var writer: SegmentWriter?
        var lastError: Error?
        for candidate in codec == .hevc ? [AVVideoCodecType.hevc, .h264] : [.h264] {
            let (w, h) = size(for: candidate)
            let cfg = SegmentWriter.Config(
                dir: URL(fileURLWithPath: opts.dir), baseName: opts.baseName, width: w, height: h, fps: fps,
                bitrate: videoBitrate(width: w, height: h, fps: fps, bitsPerPixel: opts.bitsPerPixel),
                codec: candidate, systemAudio: opts.systemAudio, microphone: micOn, realtime: true)
            let w2 = SegmentWriter(cfg, queue: media)
            do {
                try media.sync { try w2.open() }
                writer = w2
                codec = candidate
                break
            } catch {
                lastError = error
            }
        }
        guard let writer else {
            failStart(lastError.map { "无法创建录屏文件：\($0.localizedDescription)" } ?? "无法创建录屏文件")
            return
        }
        writer.onWarning = { [weak self] message in
            guard let self else { return }
            emit(.eventWarning, state: currentState, message: message)
        }
        writer.onFatal = { [weak self] message in
            DispatchQueue.main.async { MainActor.assumeIsolated { self?.autoStop(message) } }
        }
        lock.withLock {
            liveWriter = writer
            info.width = writer.cfg.width
            info.height = writer.cfg.height
            info.bitrate = writer.cfg.bitrate
            info.display = displayName(id)
        }

        // The frame and the menu bar item come first, so that they can be
        // left out of the recording.
        if let global { areaFrame = AreaFrame(global: global) }
        let indicator = RecordingIndicator(
            elapsed: { [weak self] in self?.elapsed() ?? 0 },
            paused: { [weak self] in self?.currentState == .paused },
            onPause: { [weak self] paused in try? self?.setPaused(paused: paused) },
            onStop: { [weak self] in try? self?.stop() })
        self.indicator = indicator
        var excluded = Set<CGWindowID>()
        if let frame = areaFrame as? AreaFrame { excluded.insert(CGWindowID(frame.window.windowNumber)) }
        if let n = indicator.windowNumber { excluded.insert(CGWindowID(n)) }

        Task { @MainActor in
            do {
                let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
                guard let display = content.displays.first(where: { $0.displayID == id }) else { throw ScreenrecError.noDisplay }
                let filter = SCContentFilter(display: display, excludingWindows: content.windows.filter { excluded.contains($0.windowID) })
                let conf = SCStreamConfiguration()
                conf.width = writer.cfg.width
                conf.height = writer.cfg.height
                if let local { conf.sourceRect = local }
                conf.scalesToFit = true
                conf.minimumFrameInterval = CMTime(value: 1, timescale: CMTimeScale(fps))
                // 4:2:0 straight from the compositor: the encoder's own format,
                // so no conversion pass and a third of BGRA's memory traffic.
                conf.pixelFormat = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
                conf.colorMatrix = CGDisplayStream.yCbCrMatrix_ITU_R_709_2
                conf.colorSpaceName = CGColorSpace.sRGB
                conf.showsCursor = opts.cursor
                conf.queueDepth = 5
                if opts.systemAudio {
                    conf.capturesAudio = true
                    conf.sampleRate = 48_000
                    conf.channelCount = 2
                    conf.excludesCurrentProcessAudio = true
                }
                if micOn, #available(macOS 15.0, *) { conf.captureMicrophone = true }

                let stream = try makeStream(filter: filter, configuration: conf, micOn: micOn)
                try await stream.startCapture()
                self.stream = stream
                self.filter = filter
                self.streamConfig = conf
                lock.withLock {
                    started = hostNow()
                    pausedAt = nil
                    pausedTotal = .zero
                }
                setState(.recording)
                startMonitoring()
            } catch {
                failStart(friendly(error))
            }
        }
    }

    private func makeStream(filter: SCContentFilter, configuration conf: SCStreamConfiguration, micOn: Bool) throws -> SCStream {
        let stream = SCStream(filter: filter, configuration: conf, delegate: self)
        try stream.addStreamOutput(self, type: .screen, sampleHandlerQueue: media)
        if conf.capturesAudio {
            try stream.addStreamOutput(self, type: .audio, sampleHandlerQueue: media)
        }
        if micOn, #available(macOS 15.0, *) {
            try stream.addStreamOutput(self, type: .microphone, sampleHandlerQueue: media)
        }
        return stream
    }

    @MainActor private func failStart(_ message: String) {
        let writer = currentWriter
        tearDownUI()
        lock.withLock { liveWriter = nil }
        if let writer {
            media.sync { writer.abandon() }
            for url in writer.paths { try? FileManager.default.removeItem(at: url) }
        }
        setState(.idle, emitEvent: false)
        emit(.eventFailed, state: .idle, path: "", message: message)
    }

    private func friendly(_ error: Error) -> String {
        if let e = error as? ScreenrecError {
            switch e {
            case .noDisplay: return "要录制的屏幕已断开"
            case .noPermission: return "没有屏幕录制权限"
            default: return e.rawValue
            }
        }
        let ns = error as NSError
        if ns.domain == SCStreamErrorDomain && ns.code == SCStreamError.userDeclined.rawValue {
            return "没有屏幕录制权限：请在“系统设置 › 隐私与安全性 › 录屏与系统录音”中允许 Picman"
        }
        return ns.localizedDescription
    }

    private func elapsed() -> Double {
        lock.withLock {
            guard started.isValid else { return 0 }
            let now = hostNow()
            var paused = pausedTotal
            if let p = pausedAt { paused = paused + (now - p) }
            return max(0, (now - started - paused).seconds)
        }
    }

    @MainActor func setPaused(paused: Bool) throws {
        let s = currentState
        guard s == .recording || s == .paused, let writer = currentWriter else { throw ScreenrecError.notRecording }
        guard paused != (s == .paused) else { return }
        let now = hostNow()
        lock.withLock {
            if paused {
                pausedAt = now
            } else if let p = pausedAt {
                pausedTotal = pausedTotal + (now - p)
                pausedAt = nil
            }
        }
        media.async { writer.setPaused(paused, at: now) }
        // While paused, ask for one frame a second: the frames are dropped
        // anyway, and the compositor does less work.
        if let stream, let conf = streamConfig {
            conf.minimumFrameInterval = paused ? CMTime(value: 1, timescale: 1) : CMTime(value: 1, timescale: CMTimeScale(min(max(opts.fps, 1), 120)))
            stream.updateConfiguration(conf) { _ in }
        }
        setState(paused ? .paused : .recording)
        (indicator as? RecordingIndicator)?.refresh()
    }

    @MainActor func stop() throws {
        let s = currentState
        guard s == .recording || s == .paused else { throw ScreenrecError.notRecording }
        finishRecording(note: "")
    }

    @MainActor func cancel() throws {
        if let picker = picker as? AreaPicker { picker.finish(.cancel) }
    }

    func status() throws -> Status {
        let (s, writer) = lock.withLock { (state, liveWriter) }
        return Status(state: s, elapsed: elapsed(), bytes: writer?.bytes ?? 0, path: writer?.paths.last?.path ?? "", dropped: writer?.dropped ?? 0)
    }

    func repair(src: String, dst: String) async throws -> Probe {
        try await remux([URL(fileURLWithPath: src)], to: URL(fileURLWithPath: dst))
    }

    func probe(path: String) async throws -> Probe {
        try await probeMovie(URL(fileURLWithPath: path))
    }

    func writeSynthetic(opts: Synthetic) async throws -> String {
        try await writeSyntheticRecording(opts)
    }

    // MARK: Capture

    func stream(_ stream: SCStream, didOutputSampleBuffer sb: CMSampleBuffer, of type: SCStreamOutputType) {
        guard CMSampleBufferIsValid(sb), let writer = currentWriter else { return }
        switch type {
        case .screen:
            // Only complete frames: when nothing changes, ScreenCaptureKit
            // sends none, and the file grows by nothing.
            guard let atts = CMSampleBufferGetSampleAttachmentsArray(sb, createIfNecessary: false) as? [[SCStreamFrameInfo: Any]],
                  let raw = atts.first?[.status] as? Int,
                  SCFrameStatus(rawValue: raw) == .complete else { return }
            writer.appendVideo(sb)
        case .audio:
            writer.appendAudio(sb, microphone: false)
        default:
            if #available(macOS 15.0, *), type == .microphone {
                writer.appendAudio(sb, microphone: true)
            }
        }
    }

    func stream(_ stream: SCStream, didStopWithError error: Error) {
        DispatchQueue.main.async { MainActor.assumeIsolated { self.streamStopped(stream, error) } }
    }

    /// The system stopped the capture: start it again when the display is
    /// still there, else save what was recorded.
    @MainActor private func streamStopped(_ stopped: SCStream, _ error: Error) {
        guard stopped === stream else { return }
        let s = currentState
        guard s == .recording || s == .paused else { return }
        let ns = error as NSError
        if ns.domain == SCStreamErrorDomain && ns.code == SCStreamError.userStopped.rawValue {
            autoStop("已在系统菜单中停止共享，录制已保存")
            return
        }
        guard CGDisplayIsOnline(displayID) != 0, restarts < 3, let filter, let conf = streamConfig else {
            autoStop(CGDisplayIsOnline(displayID) == 0 ? "录制的屏幕已断开，已保存此前内容" : "录制被系统中断（\(ns.localizedDescription)），已保存此前内容")
            return
        }
        restarts += 1
        stream = nil
        let micOn = currentWriter?.cfg.microphone ?? false
        Task { @MainActor in
            do {
                let next = try makeStream(filter: filter, configuration: conf, micOn: micOn)
                try await next.startCapture()
                stream = next
                emit(.eventWarning, state: currentState, message: "录制被系统中断，已自动恢复")
            } catch {
                autoStop("录制被系统中断（\(ns.localizedDescription)），已保存此前内容")
            }
        }
    }

    // MARK: Ending

    /// Stops a recording on its own, saving it, and says why.
    @MainActor private func autoStop(_ note: String) {
        let s = currentState
        guard s == .recording || s == .paused || s == .starting else { return }
        if s == .starting {
            failStart(note)
            return
        }
        finishRecording(note: note)
    }

    @MainActor private func finishRecording(note: String) {
        guard let writer = currentWriter else { return }
        let now = hostNow()
        setState(.finishing)
        (indicator as? RecordingIndicator)?.showFinishing()
        (areaFrame as? AreaFrame)?.close()
        areaFrame = nil
        stopMonitoring()
        let done = DispatchSemaphore(value: 0)
        lock.withLock { finishDone = done }
        let stream = self.stream
        self.stream = nil

        var finished = false
        let finish = { [self] in
            guard !finished else { return }
            finished = true
            media.async {
                writer.finish(at: now) { outcome in
                    done.signal()
                    DispatchQueue.main.async { MainActor.assumeIsolated { self.saved(outcome, note: note) } }
                }
            }
        }
        if let stream {
            // Frames before `now` still in flight are written; later ones are
            // not. Never wait long on a capture that does not answer.
            stream.stopCapture { _ in DispatchQueue.main.async { finish() } }
            DispatchQueue.main.asyncAfter(deadline: .now() + 3) { finish() }
        } else {
            finish()
        }
    }

    @MainActor private func saved(_ outcome: SegmentWriter.Outcome, note: String) {
        tearDownUI()
        lock.withLock {
            liveWriter = nil
            started = .invalid
            finishDone = nil
        }
        setState(.idle, emitEvent: false)
        switch outcome {
        case .saved(let url):
            emit(.eventSaved, state: .idle, path: url.path, message: note)
        case .empty:
            emit(.eventFailed, state: .idle, path: "", message: note.isEmpty ? "没有录到画面" : note)
        case let .failed(message, kept):
            emit(.eventFailed, state: .idle, path: kept.first?.path ?? "", message: message)
        }
    }

    /// The app is quitting: save the recording before it goes, waiting a few
    /// seconds at most. Whatever is left is recovered at the next launch.
    @MainActor private func finishBeforeExit() {
        if let picker = picker as? AreaPicker { picker.finish(.cancel) }
        let s = currentState
        if s == .recording || s == .paused {
            finishRecording(note: "")
        }
        if let done = lock.withLock({ finishDone }) {
            _ = done.wait(timeout: .now() + 8)
        }
    }

    @MainActor private func tearDownUI() {
        (areaFrame as? AreaFrame)?.close()
        areaFrame = nil
        (indicator as? RecordingIndicator)?.close()
        indicator = nil
        stopMonitoring()
    }

    // MARK: Watching the machine

    @MainActor private func startMonitoring() {
        let dir = URL(fileURLWithPath: opts.dir)
        let timer = DispatchSource.makeTimerSource(queue: .global(qos: .utility))
        timer.schedule(deadline: .now() + 5, repeating: 10, leeway: .seconds(2))
        timer.setEventHandler { [weak self] in
            guard let self else { return }
            let free = (try? dir.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey]))?.volumeAvailableCapacityForImportantUsage ?? Int64.max
            if free < 1 << 30 {
                DispatchQueue.main.async { MainActor.assumeIsolated { self.autoStop("磁盘剩余空间不足 1 GB，录制已自动停止并保存") } }
                return
            }
            if free < 5 << 30 && !lowDiskWarned {
                lowDiskWarned = true
                emit(.eventWarning, state: currentState, message: "磁盘剩余空间不足 5 GB，低于 1 GB 时会自动停止并保存")
            }
            if let (onBattery, percent) = batteryLevel(), onBattery, percent <= 5 {
                DispatchQueue.main.async { MainActor.assumeIsolated { self.autoStop("电量低于 5%，录制已自动停止并保存") } }
            }
        }
        timer.resume()
        monitor = timer
    }

    @MainActor private func stopMonitoring() {
        monitor?.cancel()
        monitor = nil
    }
}

/// Whether the Mac runs on its battery, and the battery's charge in percent;
/// nil on a Mac without one.
private func batteryLevel() -> (Bool, Int)? {
    guard let info = IOPSCopyPowerSourcesInfo()?.takeRetainedValue(),
          let list = IOPSCopyPowerSourcesList(info)?.takeRetainedValue() as? [CFTypeRef] else { return nil }
    for source in list {
        guard let desc = IOPSGetPowerSourceDescription(info, source)?.takeUnretainedValue() as? [String: Any],
              desc[kIOPSTypeKey] as? String == kIOPSInternalBatteryType,
              let current = desc[kIOPSCurrentCapacityKey] as? Int,
              let max = desc[kIOPSMaxCapacityKey] as? Int, max > 0 else { continue }
        let onBattery = desc[kIOPSPowerSourceStateKey] as? String == kIOPSBatteryPowerValue
        return (onBattery, current * 100 / max)
    }
    return nil
}
