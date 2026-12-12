import Foundation

/// A stream's audio so far and which of its frames are speech. With Silero
/// (32 ms frames) a frame is speech from a probability of 0.5 until one under
/// 0.35, Silero's own hysteresis. Without it (20 ms frames) the gate follows
/// the recording's level: a frame is speech above three times the noise
/// floor (which falls at once and rises at most twofold in 5 s), so a quiet
/// system track is not taken for silence. Audio before the open sentence is
/// dropped (drop(before:)); times stay those of the whole stream.
public struct SpeechTrack: @unchecked Sendable {
    public static let sampleRate = 16000
    static let minLevel: Float = 3e-4
    static let onProb: Float = 0.5, offProb: Float = 0.35

    let frame: Int
    let silero: Silero?
    private var vad = Silero.State()
    private var inSpeech = false

    /// The audio and its frames from frame `dropped` of the stream on.
    private var pcm: [Float] = []
    private var speech: [Bool] = []
    private var rms: [Float] = []
    private var dropped = 0
    private var floor: Float = 1

    public init(silero: Silero? = nil) {
        self.silero = silero
        frame = silero == nil ? 320 : Silero.chunk
    }

    public var seconds: Double { seconds(ofFrames: dropped) + Double(pcm.count) / Double(Self.sampleRate) }

    /// Forgets the whole frames before sec.
    public mutating func drop(before sec: Double) {
        let n = min(speech.count, index(sec) - dropped)
        guard n > 0 else { return }
        pcm.removeFirst(n * frame)
        speech.removeFirst(n)
        rms.removeFirst(n)
        dropped += n
    }

    public mutating func append(pcm16 data: Data) {
        data.withUnsafeBytes { raw in
            for s in raw.bindMemory(to: Int16.self) { pcm.append(Float(Int16(littleEndian: s)) / 32768) }
        }
        flag()
    }

    public mutating func append(_ samples: [Float]) {
        pcm += samples
        flag()
    }

    private mutating func flag() {
        while (speech.count + 1) * frame <= pcm.count {
            let o = speech.count * frame
            var s: Float = 0
            for j in 0..<frame { s += pcm[o + j] * pcm[o + j] }
            let r = (s / Float(frame)).squareRoot()
            rms.append(r)
            if let silero {
                let p = silero.probability(pcm[o..<(o + frame)], &vad)
                inSpeech = p >= (inSpeech ? Self.offProb : Self.onProb)
                speech.append(inSpeech)
                continue
            }
            floor = r < floor ? r : min(1, floor * 1.00278)
            speech.append(r > max(Self.minLevel, 3 * floor))
        }
    }

    /// The frame at sec of the stream.
    func index(_ sec: Double) -> Int { Int(sec * Double(Self.sampleRate)) / frame }
    func seconds(ofFrames n: Int) -> Double { Double(n * frame) / Double(Self.sampleRate) }

    public func samples(_ from: Double, _ to: Double) -> [Float] {
        let base = dropped * frame
        let a = max(0, min(pcm.count, Int(from * Double(Self.sampleRate)) - base))
        let b = max(a, min(pcm.count, Int(to * Double(Self.sampleRate)) - base))
        return Array(pcm[a..<b])
    }

    public func hasSpeech(_ from: Double, _ to: Double) -> Bool {
        let lo = max(0, index(from) - dropped), hi = min(speech.count, index(to) - dropped)
        return lo < hi && speech[lo..<hi].contains(true)
    }

    /// The silence at the end of [from, to).
    public func trailingSilence(_ from: Double, _ to: Double) -> Double {
        var i = min(speech.count, index(to) - dropped) - 1, n = 0
        while i >= max(0, index(from) - dropped) && !speech[i] { n += 1; i -= 1 }
        return seconds(ofFrames: n)
    }

    /// The middle of the longest pause of at least minPause in [from, to), else its quietest frame.
    public func cut(_ from: Double, _ to: Double, minPause: Double) -> Double {
        let lo = max(0, index(from) - dropped), hi = min(speech.count, index(to) - dropped)
        guard lo < hi else { return to }
        var best = -1, bestLen = 0, run = 0
        for i in lo..<hi {
            if speech[i] { run = 0; continue }
            run += 1
            if run > bestLen { bestLen = run; best = i - run / 2 }
        }
        if best >= 0 && seconds(ofFrames: bestLen) >= minPause { return seconds(ofFrames: dropped + best) }
        var q = lo
        for i in lo..<hi where rms[i] < rms[q] { q = i }
        return seconds(ofFrames: dropped + q)
    }
}
