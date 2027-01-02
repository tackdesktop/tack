// tack-listen turns a call's sound, or a clip's, into text, on this Mac: Apple's
// on-device transcription (macOS 26 or later), so no sound leaves it. Tack starts
// it when a call's transcript is turned on and it ends with it.
//
//   tack-listen LANGUAGE        e.g. pt-BR
//   tack-listen LANGUAGE FILE   what is said in a clip, and it ends
//   tack-listen --can           whether this Mac does it at all
//
// stdin: frames of a channel (one byte: 0 the viewer, 1 the others), a length
// in bytes (UInt32, little-endian) and 16-bit little-endian mono sound at
// 16 kHz. stdout: a JSON object per line.
import AVFoundation
import Foundation
import Speech

let out = FileHandle.standardOutput
let lock = NSLock()

func tell(_ m: [String: Any]) {
    guard var line = try? JSONSerialization.data(withJSONObject: m) else { return }
    line.append(10)
    lock.lock()
    defer { lock.unlock() }
    do { try out.write(contentsOf: line) } catch { exit(0) }  // Tack is gone
}

func fail(_ code: String, _ why: String = "") -> Never {
    tell(["error": code, "detail": why])
    exit(1)
}

func read(_ n: Int) -> Data? {
    var got = Data()
    while got.count < n {
        guard let more = try? FileHandle.standardInput.read(upToCount: n - got.count), !more.isEmpty else { return nil }
        got.append(more)
    }
    return got
}

@available(macOS 26.0, *)
final class Channel: @unchecked Sendable {
    let id: Int
    let analyzer: SpeechAnalyzer
    let transcriber: SpeechTranscriber
    let input: AsyncStream<AnalyzerInput>.Continuation
    let from = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: 16000, channels: 1, interleaved: true)!
    let to: AVAudioFormat
    let converter: AVAudioConverter?
    var results: Task<Void, Never>?
    var heard = false

    init(_ id: Int, _ locale: Locale) async throws {
        self.id = id
        transcriber = SpeechTranscriber(locale: locale, preset: .timeIndexedProgressiveTranscription)
        analyzer = SpeechAnalyzer(modules: [transcriber])
        to = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) ?? from
        converter = to == from ? nil : AVAudioConverter(from: from, to: to)
        let (stream, input) = AsyncStream<AnalyzerInput>.makeStream()
        self.input = input
        let transcriber = self.transcriber
        results = Task {
            do {
                for try await r in transcriber.results {
                    let text = String(r.text.characters).trimmingCharacters(in: .whitespacesAndNewlines)
                    let start = r.range.start.seconds
                    tell(["ch": id, "text": text, "final": r.isFinal, "start": start.isFinite ? start : 0])
                }
            } catch {
                fail("results", error.localizedDescription)
            }
        }
        try await analyzer.start(inputSequence: stream)
    }

    func hear(_ pcm: Data) {
        let n = AVAudioFrameCount(pcm.count / 2)
        heard = true
        guard n > 0, let b = AVAudioPCMBuffer(pcmFormat: from, frameCapacity: n) else { return }
        b.frameLength = n
        _ = pcm.withUnsafeBytes { memcpy(b.int16ChannelData![0], $0.baseAddress!, Int(n) * 2) }
        guard let converter else {
            input.yield(AnalyzerInput(buffer: b))
            return
        }
        let most = AVAudioFrameCount(Double(n) * to.sampleRate / from.sampleRate) + 64
        guard let c = AVAudioPCMBuffer(pcmFormat: to, frameCapacity: most) else { return }
        var given = false
        var err: NSError?
        converter.convert(to: c, error: &err) { _, status in
            if given {
                status.pointee = .noDataNow
                return nil
            }
            given = true
            status.pointee = .haveData
            return b
        }
        if err == nil && c.frameLength > 0 { input.yield(AnalyzerInput(buffer: c)) }
    }

    func end() async {
        input.finish()
        if !heard {  // with nothing heard there is no end to wait for
            results?.cancel()
            await analyzer.cancelAndFinishNow()
            return
        }
        try? await analyzer.finalizeAndFinishThroughEndOfInput()
        await results?.value
    }
}

@available(macOS 26.0, *)
func run(_ language: String) async {
    guard SpeechTranscriber.isAvailable else { fail("unsupported") }
    guard let locale = await SpeechTranscriber.supportedLocale(equivalentTo: Locale(identifier: language)) else {
        fail("language", language)
    }
    do {
        let probe = SpeechTranscriber(locale: locale, preset: .timeIndexedProgressiveTranscription)
        if let request = try await AssetInventory.assetInstallationRequest(supporting: [probe]) {
            tell(["state": "downloading"])  // Apple's model for the language, once
            try await request.downloadAndInstall()
        }
        let channels = [try await Channel(0, locale), try await Channel(1, locale)]
        tell(["state": "ready", "language": locale.identifier(.bcp47)])
        let end = AsyncStream<Void>.makeStream()
        Thread.detachNewThread {
            while let head = read(5) {
                let n = Int(head[1]) | Int(head[2]) << 8 | Int(head[3]) << 16 | Int(head[4]) << 24
                guard n > 0, n <= 1 << 20, head[0] < 2, let pcm = read(n) else { break }
                channels[Int(head[0])].hear(pcm)
            }
            end.continuation.finish()
        }
        for await _ in end.stream {}
        for c in channels { await c.end() }
    } catch {
        fail("start", error.localizedDescription)
    }
}

/// A clip's sound, as the transcriber takes it, a piece at a time.
@available(macOS 26.0, *)
func sound(of path: String, in to: AVAudioFormat) async throws -> AsyncThrowingStream<AnalyzerInput, Error> {
    let asset = AVURLAsset(url: URL(fileURLWithPath: path))
    guard let track = try await asset.loadTracks(withMediaType: .audio).first else { fail("silent") }
    let reader = try AVAssetReader(asset: asset)
    let floats = to.commonFormat == .pcmFormatFloat32
    guard floats || to.commonFormat == .pcmFormatInt16 else { fail("format") }
    let out = AVAssetReaderTrackOutput(track: track, outputSettings: [
        AVFormatIDKey: kAudioFormatLinearPCM, AVSampleRateKey: to.sampleRate, AVNumberOfChannelsKey: to.channelCount,
        AVLinearPCMBitDepthKey: floats ? 32 : 16, AVLinearPCMIsFloatKey: floats, AVLinearPCMIsBigEndianKey: false,
        AVLinearPCMIsNonInterleaved: !to.isInterleaved,
    ])
    reader.add(out)
    guard reader.startReading() else { throw reader.error ?? CocoaError(.fileReadCorruptFile) }
    return AsyncThrowingStream(unfolding: {  // read as it is asked for: an hour of sound isn't held
        while let s = out.copyNextSampleBuffer() {
            let n = CMSampleBufferGetNumSamples(s)
            guard n > 0, let b = AVAudioPCMBuffer(pcmFormat: to, frameCapacity: AVAudioFrameCount(n)) else { continue }
            b.frameLength = AVAudioFrameCount(n)
            guard CMSampleBufferCopyPCMDataIntoAudioBufferList(s, at: 0, frameCount: Int32(n), into: b.mutableAudioBufferList) == noErr else { continue }
            return AnalyzerInput(buffer: b)
        }
        if reader.status == .failed { throw reader.error ?? CocoaError(.fileReadCorruptFile) }
        return nil
    })
}

@available(macOS 26.0, *)
func run(_ language: String, clip path: String) async {
    guard SpeechTranscriber.isAvailable else { fail("unsupported") }
    guard let locale = await SpeechTranscriber.supportedLocale(equivalentTo: Locale(identifier: language)) else {
        fail("language", language)
    }
    do {
        let transcriber = SpeechTranscriber(locale: locale, transcriptionOptions: [], reportingOptions: [], attributeOptions: [.audioTimeRange])
        if let request = try await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
            tell(["state": "downloading"])
            try await request.downloadAndInstall()
        }
        guard let to = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) else { fail("format") }
        let input = try await sound(of: path, in: to)
        tell(["state": "ready", "language": locale.identifier(.bcp47)])
        let analyzer = SpeechAnalyzer(modules: [transcriber])
        let lines = Task {
            for try await r in transcriber.results {
                // a phrase can be the whole clip: each piece of it with its time, for whoever
                // makes lines of them
                let words = r.text.runs.map { run -> [String: Any] in
                    let at = run.audioTimeRange ?? r.range
                    let start = at.start.seconds, end = at.end.seconds
                    return ["text": String(r.text[run.range].characters), "start": start.isFinite ? start : 0, "end": end.isFinite ? end : 0]
                }
                tell(["words": words])
            }
        }
        if let last = try await analyzer.analyzeSequence(input) {
            try await analyzer.finalizeAndFinish(through: last)
        } else {
            await analyzer.cancelAndFinishNow()
        }
        try await lines.value
        tell(["state": "done"])
    } catch {
        fail("start", error.localizedDescription)
    }
}

let language = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "en-US"
if #available(macOS 26.0, *) {
    if language == "--can" {
        tell(["can": SpeechTranscriber.isAvailable])
    } else if CommandLine.arguments.count > 2 {
        await run(language, clip: CommandLine.arguments[2])
    } else {
        await run(language)
    }
} else {
    fail("system")
}
