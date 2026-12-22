import AVFoundation
import CoreMedia
import Foundation
import VideoToolbox

/// The bit rate for a video of w×h pixels at fps. Keep in step with
/// Bitrate in estimate.go, which shows the user the same number.
func videoBitrate(width: Int, height: Int, fps: Int, bitsPerPixel: Double) -> Int {
    let bpp = bitsPerPixel > 0 ? bitsPerPixel : 0.05
    let rate = Double(width * height) * bpp * 30 * pow(Double(max(fps, 1)) / 30, 0.6)
    return Int(min(max(rate, 400_000), 80_000_000))
}

/// SegmentWriter writes a recording to fragmented MP4 files.
///
/// Crash safety: AVAssetWriter writes a movie fragment every two seconds, so a
/// file cut off at any point plays up to its last whole fragment; a timer
/// flushes the file to the disk (fsync, and F_FULLFSYNC every ten seconds) so
/// that a kernel panic or a power cut loses at most those seconds. If the
/// writer fails mid-recording (an encoder reset after sleep, say), the next
/// frame opens a new part file, and the parts are joined when the recording
/// is saved.
///
/// Every method but the init runs on `queue`, the queue the capture delivers
/// samples on, so appends, pauses and the end are ordered without locks.
final class SegmentWriter: @unchecked Sendable {
    struct Config {
        var dir: URL
        var baseName: String
        var width: Int
        var height: Int
        var fps: Int
        var bitrate: Int
        var codec: AVVideoCodecType
        var systemAudio: Bool
        var microphone: Bool
        /// Live capture: drop a frame when the encoder is busy rather than wait.
        var realtime: Bool
    }

    final class Part {
        let url: URL
        let writer: AVAssetWriter
        let video: AVAssetWriterInput
        let system: AVAssetWriterInput?
        let mic: AVAssetWriterInput?
        var started = false
        var startPTS = CMTime.invalid
        var lastVideo = CMTime.invalid
        var lastSample = CMTime.invalid
        var failed = false
        init(url: URL, writer: AVAssetWriter, video: AVAssetWriterInput, system: AVAssetWriterInput?, mic: AVAssetWriterInput?) {
            self.url = url
            self.writer = writer
            self.video = video
            self.system = system
            self.mic = mic
        }
    }

    let cfg: Config
    let queue: DispatchQueue
    private let io = DispatchQueue(label: "picman.screenrec.io", qos: .utility)
    private var parts: [Part] = []
    private var current: Part?
    private var pauseOffset = CMTime.zero
    private var pausedAt: CMTime?
    private var stopAt: CMTime?
    private var failures = 0
    private var syncTimer: DispatchSourceTimer?
    private var syncTicks = 0

    // Read from other threads (Status), so behind a lock.
    private let lock = NSLock()
    private var _paths: [URL] = []
    private var _fds: [Int32] = []
    private var _dropped = 0

    /// Called on `queue` when the writer had to start a new part, or gave up.
    var onWarning: ((String) -> Void)?
    /// Called on `queue` when the writer can no longer write at all.
    var onFatal: ((String) -> Void)?

    init(_ cfg: Config, queue: DispatchQueue) {
        self.cfg = cfg
        self.queue = queue
    }

    var dropped: Int { lock.withLock { _dropped } }
    var paths: [URL] { lock.withLock { _paths } }

    /// Bytes written so far, over every part.
    var bytes: Int64 {
        paths.reduce(Int64(0)) { sum, url in
            let size = (try? FileManager.default.attributesOfItem(atPath: url.path)[.size] as? NSNumber)?.int64Value ?? 0
            return sum + size
        }
    }

    /// Opens the first part, so that settings the encoder rejects fail now.
    func open() throws {
        try FileManager.default.createDirectory(at: cfg.dir, withIntermediateDirectories: true)
        current = try makePart()
        startSyncTimer()
    }

    // MARK: Parts

    private func partURL(_ index: Int) -> URL {
        let name = index == 1 ? "\(cfg.baseName)（录制中）.mp4" : "\(cfg.baseName)（录制中）-\(index).mp4"
        return cfg.dir.appendingPathComponent(name)
    }

    static func videoSettings(_ cfg: Config) -> [String: Any] {
        var compression: [String: Any] = [
            AVVideoAverageBitRateKey: cfg.bitrate,
            AVVideoExpectedSourceFrameRateKey: cfg.fps,
            // A key frame at least every 4 s: seeking stays quick, and the
            // GOP is long enough that still screens cost almost nothing.
            AVVideoMaxKeyFrameIntervalDurationKey: 4.0,
            AVVideoMaxKeyFrameIntervalKey: cfg.fps * 4,
            AVVideoAllowFrameReorderingKey: true,
        ]
        if cfg.codec == .hevc {
            compression[AVVideoProfileLevelKey] = kVTProfileLevel_HEVC_Main_AutoLevel as String
        } else {
            compression[AVVideoProfileLevelKey] = AVVideoProfileLevelH264HighAutoLevel
            compression[AVVideoH264EntropyModeKey] = AVVideoH264EntropyModeCABAC
        }
        return [
            AVVideoCodecKey: cfg.codec,
            AVVideoWidthKey: cfg.width,
            AVVideoHeightKey: cfg.height,
            AVVideoCompressionPropertiesKey: compression,
            AVVideoColorPropertiesKey: [
                AVVideoColorPrimariesKey: AVVideoColorPrimaries_ITU_R_709_2,
                AVVideoTransferFunctionKey: AVVideoTransferFunction_ITU_R_709_2,
                AVVideoYCbCrMatrixKey: AVVideoYCbCrMatrix_ITU_R_709_2,
            ],
        ]
    }

    static func audioSettings(bitrate: Int) -> [String: Any] {
        [
            AVFormatIDKey: kAudioFormatMPEG4AAC,
            AVSampleRateKey: 48_000,
            AVNumberOfChannelsKey: 2,
            AVEncoderBitRateKey: bitrate,
        ]
    }

    private func makePart() throws -> Part {
        let index = parts.count + 1
        let url = partURL(index)
        try? FileManager.default.removeItem(at: url)
        let writer = try AVAssetWriter(outputURL: url, fileType: .mp4)
        // The heart of the crash safety: fragments every 2 s.
        writer.movieFragmentInterval = CMTime(value: 2, timescale: 1)
        writer.shouldOptimizeForNetworkUse = false

        let vs = Self.videoSettings(cfg)
        guard writer.canApply(outputSettings: vs, forMediaType: .video) else {
            throw NSError(domain: "picman.screenrec", code: 1, userInfo: [NSLocalizedDescriptionKey: "编码器不支持 \(cfg.width)×\(cfg.height) 的 \(cfg.codec == .hevc ? "HEVC" : "H.264") 视频"])
        }
        let video = AVAssetWriterInput(mediaType: .video, outputSettings: vs)
        video.expectsMediaDataInRealTime = cfg.realtime
        writer.add(video)

        func audioInput(_ bitrate: Int) -> AVAssetWriterInput? {
            let settings = Self.audioSettings(bitrate: bitrate)
            guard writer.canApply(outputSettings: settings, forMediaType: .audio) else { return nil }
            let input = AVAssetWriterInput(mediaType: .audio, outputSettings: settings)
            input.expectsMediaDataInRealTime = cfg.realtime
            guard writer.canAdd(input) else { return nil }
            writer.add(input)
            return input
        }
        let system = cfg.systemAudio ? audioInput(128_000) : nil
        let mic = cfg.microphone ? audioInput(96_000) : nil

        guard writer.startWriting() else {
            throw writer.error ?? NSError(domain: "picman.screenrec", code: 2, userInfo: [NSLocalizedDescriptionKey: "无法创建录屏文件"])
        }
        let part = Part(url: url, writer: writer, video: video, system: system, mic: mic)
        parts.append(part)
        let fd = Darwin.open(url.path, O_RDONLY)
        lock.withLock {
            _paths.append(url)
            if fd >= 0 { _fds.append(fd) }
        }
        return part
    }

    /// The part to write into, opening a new one after a failure.
    private func livePart() -> Part? {
        if let part = current, !part.failed { return part }
        guard failures <= 8 else { return nil }
        do {
            current = try makePart()
            return current
        } catch {
            failures = 99
            onFatal?("无法继续写入录屏文件：\(error.localizedDescription)")
            return nil
        }
    }

    private func fail(_ part: Part) {
        guard !part.failed else { return }
        part.failed = true
        failures += 1
        let reason = part.writer.error?.localizedDescription ?? "未知错误"
        NSLog("picman screenrec: writer failed (%@), starting part %d", reason, parts.count + 1)
        if failures > 8 {
            onFatal?("编码器连续出错，录制已停止：\(reason)")
        } else {
            onWarning?("编码器出错（\(reason)），已自动续录到新分段，保存时会合并")
        }
    }

    // MARK: Samples

    /// Appends a video frame; call on `queue`.
    func appendVideo(_ sb: CMSampleBuffer, waitIfBusy: Bool = false) {
        guard pausedAt == nil else { return }
        let pts = CMSampleBufferGetPresentationTimeStamp(sb)
        if let stop = stopAt, pts > stop { return }
        let adjusted = pts - pauseOffset
        guard let part = livePart() else { return }
        if part.writer.status == .failed { fail(part); return }
        if part.lastVideo.isValid && adjusted <= part.lastVideo { return }
        if waitIfBusy {
            while !part.video.isReadyForMoreMediaData && part.writer.status == .writing { usleep(500) }
        } else if !part.video.isReadyForMoreMediaData {
            lock.withLock { _dropped += 1 }
            return
        }
        guard let buffer = pauseOffset == .zero ? sb : retimed(sb, by: pauseOffset) else { return }
        if !part.started {
            if let px = CMSampleBufferGetImageBuffer(sb) {
                rlog("first frame \(CVPixelBufferGetWidth(px))x\(CVPixelBufferGetHeight(px)) into \(part.url.lastPathComponent)")
            }
            part.writer.startSession(atSourceTime: adjusted)
            part.started = true
            part.startPTS = adjusted
        }
        if part.video.append(buffer) {
            part.lastVideo = adjusted
            part.lastSample = max(part.lastSample.isValid ? part.lastSample : adjusted, adjusted)
        } else {
            fail(part)
        }
    }

    /// Appends system or microphone audio; call on `queue`.
    func appendAudio(_ sb: CMSampleBuffer, microphone: Bool) {
        guard pausedAt == nil, let part = current, !part.failed, part.started else { return }
        guard let input = microphone ? part.mic : part.system, input.isReadyForMoreMediaData else { return }
        let pts = CMSampleBufferGetPresentationTimeStamp(sb)
        if let stop = stopAt, pts > stop { return }
        let adjusted = pts - pauseOffset
        guard adjusted >= part.startPTS else { return }
        guard let buffer = pauseOffset == .zero ? sb : retimed(sb, by: pauseOffset) else { return }
        if input.append(buffer) {
            let end = adjusted + CMSampleBufferGetDuration(sb)
            if !part.lastSample.isValid || end > part.lastSample { part.lastSample = end }
        } else if part.writer.status == .failed {
            fail(part)
        }
    }

    /// Pauses or resumes at the host time `now`; call on `queue`.
    func setPaused(_ paused: Bool, at now: CMTime) {
        if paused {
            if pausedAt == nil { pausedAt = now }
        } else if let since = pausedAt {
            pauseOffset = pauseOffset + (now - since)
            pausedAt = nil
        }
    }

    // MARK: Ending

    enum Outcome {
        case saved(URL)
        /// Nothing usable was recorded; the part files are gone.
        case empty
        /// Saving failed; `kept` lists the files left on disk.
        case failed(String, kept: [URL])
    }

    /// Ends the recording at host time `now` and saves it. Frames stamped
    /// after `now` are ignored. Call on `queue`; `done` runs on a background
    /// queue.
    func finish(at now: CMTime, done: @escaping (Outcome) -> Void) {
        stopAt = now
        let end = (pausedAt ?? now) - pauseOffset
        let group = DispatchGroup()
        for part in parts where !part.failed && part.writer.status == .writing {
            if part.started {
                // The last frame lasts until the end: a still screen keeps its
                // full length without repeating frames.
                var endTime = end
                if part.lastSample.isValid && endTime < part.lastSample { endTime = part.lastSample }
                part.writer.endSession(atSourceTime: endTime)
                part.video.markAsFinished()
                part.system?.markAsFinished()
                part.mic?.markAsFinished()
                group.enter()
                part.writer.finishWriting { group.leave() }
            } else {
                part.writer.cancelWriting()
                part.failed = true
                try? FileManager.default.removeItem(at: part.url)
            }
        }
        current = nil
        group.notify(queue: io) { [self] in
            stopSyncTimer()
            closeFiles()
            assemble(done: done)
        }
    }

    /// Leaves the files as a crash would, after flushing them to the disk.
    func abandon() {
        stopSyncTimer()
        syncFiles(full: true)
        closeFiles()
    }

    /// Throws the recording away: stops every part and deletes its file.
    /// Call on `queue`.
    func discard() {
        stopAt = .positiveInfinity
        stopSyncTimer()
        for part in parts where part.writer.status == .writing {
            part.writer.cancelWriting()
        }
        current = nil
        closeFiles()
        for url in paths { try? FileManager.default.removeItem(at: url) }
    }

    private func assemble(done: @escaping (Outcome) -> Void) {
        let fm = FileManager.default
        // Parts that finished normally, and failed ones that still hold video.
        var usable: [(url: URL, clean: Bool)] = []
        for part in parts where fm.fileExists(atPath: part.url.path) {
            let clean = !part.failed && part.writer.status == .completed
            if clean || part.started {
                usable.append((part.url, clean))
            } else {
                try? fm.removeItem(at: part.url)
            }
        }
        if usable.isEmpty {
            done(.empty)
            return
        }
        let final = uniqueURL(dir: cfg.dir, baseName: cfg.baseName, ext: "mp4")
        if usable.count == 1 && usable[0].clean {
            do {
                try fm.moveItem(at: usable[0].url, to: final)
                done(.saved(final))
            } catch {
                done(.failed("无法重命名录屏文件：\(error.localizedDescription)", kept: [usable[0].url]))
            }
            return
        }
        // Several parts, or one the writer did not finish: join them into a
        // regular movie without re-encoding.
        let urls = usable.map(\.url)
        Task.detached {
            do {
                _ = try await remux(urls, to: final)
                for url in urls { try? fm.removeItem(at: url) }
                done(.saved(final))
            } catch {
                done(.failed("合并录屏分段失败：\(error.localizedDescription)", kept: urls))
            }
        }
    }

    // MARK: Disk

    private func startSyncTimer() {
        let timer = DispatchSource.makeTimerSource(queue: io)
        timer.schedule(deadline: .now() + 2, repeating: 2, leeway: .milliseconds(500))
        timer.setEventHandler { [weak self] in
            guard let self else { return }
            syncTicks += 1
            syncFiles(full: syncTicks % 5 == 0)
        }
        timer.resume()
        syncTimer = timer
    }

    private func stopSyncTimer() {
        syncTimer?.cancel()
        syncTimer = nil
    }

    /// Flushes the files to the disk: fsync survives a crash of the system,
    /// F_FULLFSYNC (slower: it empties the drive's cache) a power cut.
    func syncFiles(full: Bool) {
        let fds = lock.withLock { _fds }
        for fd in fds {
            if full {
                if fcntl(fd, F_FULLFSYNC) != 0 { fsync(fd) }
            } else {
                fsync(fd)
            }
        }
    }

    private func closeFiles() {
        let fds = lock.withLock { () -> [Int32] in
            let fds = _fds
            _fds = []
            return fds
        }
        for fd in fds { Darwin.close(fd) }
    }
}

/// A copy of sb with its times moved back by offset.
func retimed(_ sb: CMSampleBuffer, by offset: CMTime) -> CMSampleBuffer? {
    var count: CMItemCount = 0
    CMSampleBufferGetSampleTimingInfoArray(sb, entryCount: 0, arrayToFill: nil, entriesNeededOut: &count)
    guard count > 0 else { return nil }
    var infos = [CMSampleTimingInfo](repeating: CMSampleTimingInfo(), count: count)
    CMSampleBufferGetSampleTimingInfoArray(sb, entryCount: count, arrayToFill: &infos, entriesNeededOut: &count)
    for i in infos.indices {
        infos[i].presentationTimeStamp = infos[i].presentationTimeStamp - offset
        if infos[i].decodeTimeStamp.isValid {
            infos[i].decodeTimeStamp = infos[i].decodeTimeStamp - offset
        }
    }
    var out: CMSampleBuffer?
    CMSampleBufferCreateCopyWithNewTiming(allocator: nil, sampleBuffer: sb, sampleTimingEntryCount: count, sampleTimingArray: &infos, sampleBufferOut: &out)
    return out
}

/// dir/baseName.ext, or dir/baseName 2.ext … when that exists.
func uniqueURL(dir: URL, baseName: String, ext: String) -> URL {
    var url = dir.appendingPathComponent("\(baseName).\(ext)")
    var n = 2
    while FileManager.default.fileExists(atPath: url.path) {
        url = dir.appendingPathComponent("\(baseName) \(n).\(ext)")
        n += 1
    }
    return url
}
