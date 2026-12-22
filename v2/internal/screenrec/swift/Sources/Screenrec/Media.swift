import AVFoundation
import CoreMedia
import CoreVideo
import Foundation

/// Reads a movie's duration and tracks.
func probeMovie(_ url: URL) async throws -> Probe {
    guard FileManager.default.fileExists(atPath: url.path) else { throw ScreenrecError.unreadable }
    let asset = AVURLAsset(url: url)
    let duration = try await asset.load(.duration)
    let video = try await asset.loadTracks(withMediaType: .video)
    let audio = try await asset.loadTracks(withMediaType: .audio)
    var width = 0, height = 0
    if let track = video.first {
        let size = try await track.load(.naturalSize)
        width = Int(size.width.rounded())
        height = Int(size.height.rounded())
    }
    let seconds = duration.isNumeric ? duration.seconds : 0
    return Probe(duration: seconds, videoTracks: video.count, audioTracks: audio.count, width: width, height: height)
}

/// Writes urls, one after the other, into a regular (unfragmented) MP4 at
/// dst without re-encoding: how parts are joined, and how a file a crash cut
/// off becomes an ordinary movie.
func remux(_ urls: [URL], to dst: URL) async throws -> Probe {
    let source: AVAsset
    if urls.count == 1 {
        let asset = AVURLAsset(url: urls[0])
        let duration = try await asset.load(.duration)
        guard duration.isNumeric, duration > .zero else { throw ScreenrecError.unreadable }
        source = asset
    } else {
        let composition = AVMutableComposition()
        var cursor = CMTime.zero
        for url in urls {
            let asset = AVURLAsset(url: url)
            guard let duration = try? await asset.load(.duration), duration.isNumeric, duration > .zero else { continue }
            do {
                try await composition.insertTimeRange(CMTimeRange(start: .zero, duration: duration), of: asset, at: cursor)
                cursor = cursor + duration
            } catch {
                NSLog("picman screenrec: skipping unreadable part %@: %@", url.lastPathComponent, error.localizedDescription)
            }
        }
        guard cursor > .zero else { throw ScreenrecError.unreadable }
        source = composition
    }
    try? FileManager.default.removeItem(at: dst)
    guard let export = AVAssetExportSession(asset: source, presetName: AVAssetExportPresetPassthrough) else {
        throw ScreenrecError.unreadable
    }
    export.outputURL = dst
    export.outputFileType = .mp4
    export.shouldOptimizeForNetworkUse = false
    await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
        export.exportAsynchronously { done.resume() }
    }
    guard export.status == .completed else {
        try? FileManager.default.removeItem(at: dst)
        throw export.error ?? ScreenrecError.unreadable
    }
    return try await probeMovie(dst)
}

// MARK: Synthetic recordings (tests)

/// A 4:2:0 frame with a gradient and a bar that moves with i, so that the
/// encoder has something to encode.
private func syntheticFrame(width: Int, height: Int, index: Int) -> CVPixelBuffer? {
    var pb: CVPixelBuffer?
    let attrs = [kCVPixelBufferIOSurfacePropertiesKey: [String: Any]()] as CFDictionary
    guard CVPixelBufferCreate(nil, width, height, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, attrs, &pb) == kCVReturnSuccess,
          let pb else { return nil }
    CVPixelBufferLockBaseAddress(pb, [])
    defer { CVPixelBufferUnlockBaseAddress(pb, []) }
    let bar = (index * 12) % max(width, 1)
    if let y = CVPixelBufferGetBaseAddressOfPlane(pb, 0) {
        let stride = CVPixelBufferGetBytesPerRowOfPlane(pb, 0)
        let p = y.assumingMemoryBound(to: UInt8.self)
        for row in 0..<height {
            let line = p + row * stride
            for col in 0..<width {
                line[col] = abs(col - bar) < 24 ? 235 : UInt8(16 + (col + row) * 200 / max(width + height, 1))
            }
        }
    }
    if let uv = CVPixelBufferGetBaseAddressOfPlane(pb, 1) {
        let stride = CVPixelBufferGetBytesPerRowOfPlane(pb, 1)
        memset(uv, 128, stride * CVPixelBufferGetHeightOfPlane(pb, 1))
    }
    return pb
}

func writeSyntheticRecording(_ o: Synthetic) async throws -> String {
    let fps = max(o.fps, 1)
    let codec: AVVideoCodecType = o.codec == .h264 ? .h264 : .hevc
    let cfg = SegmentWriter.Config(
        dir: URL(fileURLWithPath: o.dir), baseName: o.baseName,
        width: o.width, height: o.height, fps: fps,
        bitrate: videoBitrate(width: o.width, height: o.height, fps: fps, bitsPerPixel: o.bitsPerPixel),
        codec: codec, systemAudio: false, microphone: false, realtime: false)
    let queue = DispatchQueue(label: "picman.screenrec.synthetic")
    let writer = SegmentWriter(cfg, queue: queue)
    try queue.sync { try writer.open() }

    let base = CMClockGetTime(CMClockGetHostTimeClock())
    let frameTime = CMTime(value: 1, timescale: CMTimeScale(fps))
    var format: CMVideoFormatDescription?
    for i in 0..<o.frames {
        guard let pb = syntheticFrame(width: o.width, height: o.height, index: i) else { throw ScreenrecError.unreadable }
        if format == nil {
            CMVideoFormatDescriptionCreateForImageBuffer(allocator: nil, imageBuffer: pb, formatDescriptionOut: &format)
        }
        var timing = CMSampleTimingInfo(duration: frameTime, presentationTimeStamp: base + CMTimeMultiply(frameTime, multiplier: Int32(i)), decodeTimeStamp: .invalid)
        var sb: CMSampleBuffer?
        CMSampleBufferCreateReadyWithImageBuffer(allocator: nil, imageBuffer: pb, formatDescription: format!, sampleTiming: &timing, sampleBufferOut: &sb)
        guard let sb else { throw ScreenrecError.unreadable }
        queue.sync { writer.appendVideo(sb, waitIfBusy: true) }
    }
    if o.abandon {
        // Give the encoder a moment to hand its last frames to the file, as a
        // live recording would have, then flush and walk away.
        try await Task.sleep(nanoseconds: 300_000_000)
        queue.sync { writer.abandon() }
        return writer.paths.first?.path ?? ""
    }
    let end = base + CMTimeMultiply(frameTime, multiplier: Int32(o.frames))
    let outcome: SegmentWriter.Outcome = await withCheckedContinuation { done in
        queue.async { writer.finish(at: end) { done.resume(returning: $0) } }
    }
    switch outcome {
    case .saved(let url):
        return url.path
    case .empty:
        throw ScreenrecError.unreadable
    case .failed(let message, _):
        throw NSError(domain: "picman.screenrec", code: 3, userInfo: [NSLocalizedDescriptionKey: message])
    }
}
