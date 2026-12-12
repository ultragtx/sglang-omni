import Foundation

/// A speech model voxtnew-ane recognises with: audio of at most `window`
/// seconds to greedy tokens, verifying `guess` (the previous refresh's tokens)
/// instead of decoding them again.
public protocol ANEEngine: AnyObject {
    var window: Double { get }
    func transcribe(_ audio: [Float], lang: String, guess: [Int], budget: Int) throws -> [Int]
    func text(_ ids: [Int]) -> String
}

/// One stream's live recognition. Each second of audio the open sentence is
/// recognised again (a partial); it is final (a piece) at a pause of
/// pauseCommit, and a sentence longer than maxSentence is cut at a pause in
/// its second half, else at its quietest frame.
public final class LiveStream {
    public static let tick = 1.0
    public static let maxSentence = 10.0
    public static let pauseCommit = 0.5
    static let minPause = 0.3
    /// Audio kept before a sentence's speech, for its first sound.
    static let lead = 0.3
    static let tokensPerSecond = 8.0
    static let tokenSlack = 12.0

    public let id: Int
    public let lang: String
    let engine: ANEEngine
    let emit: (ANEEvent) -> Void
    var track: SpeechTrack
    /// Where the open sentence starts, and the tokens of its last refresh.
    var start = 0.0
    var guess: [Int] = []
    /// The final sentences so far.
    var committed = ""
    public private(set) var refreshed = 0.0
    var busy = 0.0
    var latencies: [Double] = []

    public init(id: Int, lang: String, engine: ANEEngine, silero: Silero? = nil, emit: @escaping (ANEEvent) -> Void) {
        self.id = id
        track = SpeechTrack(silero: silero)
        self.lang = lang.isEmpty ? "zh" : lang
        self.engine = engine
        self.emit = emit
    }

    public var seconds: Double { track.seconds }
    /// How far the audio is past the last refresh.
    public var lag: Double { seconds - refreshed }

    public func append(pcm16 data: Data) { track.append(pcm16: data) }
    public func append(_ samples: [Float]) { track.append(samples) }

    func decode(_ from: Double, _ to: Double, _ guess: [Int]) throws -> [Int] {
        let to = min(to, from + engine.window - 0.02)
        let budget = Int(((to - from) * Self.tokensPerSecond + Self.tokenSlack).rounded(.up))
        let t0 = Date()
        defer { busy += Date().timeIntervalSince(t0) }
        return try autoreleasepool { try engine.transcribe(track.samples(from, to), lang: lang, guess: guess, budget: budget) }
    }

    /// Adds the sentence heard over [from, to) to the final text and says so.
    func commit(_ text: String, _ from: Double, _ to: Double) {
        let t = text.trimmingCharacters(in: .whitespaces)
        guard !t.isEmpty else { return }
        committed = joinSentences(committed, t)
        emit(.piece(stream: id, text: committed, start: from, end: to))
    }

    /// Commits the open sentence in pieces while it is longer than maxSentence.
    func cutLong(_ now: Double) throws {
        while now - start > Self.maxSentence {
            let cut = track.cut(start + Self.maxSentence / 2, start + Self.maxSentence, minPause: Self.minPause)
            // Audio that came at once (a file, a backlog) can hold silence a refresh would have skipped.
            if !track.hasSpeech(start, cut) {
                begin(at: cut - Self.lead)
                continue
            }
            commit(engine.text(try decode(start, cut, guess)), start, cut)
            begin(at: cut)
        }
    }

    func begin(at t: Double) {
        start = t
        guess = []
        track.drop(before: t)
    }

    /// Recognises the open sentence up to the audio so far.
    public func refresh() throws {
        let now = seconds
        refreshed = now
        if !track.hasSpeech(start, now) {
            begin(at: max(start, now - Self.lead))
            return
        }
        try cutLong(now)
        let t0 = Date()
        let tokens = try decode(start, now, guess)
        latencies.append(Date().timeIntervalSince(t0))
        let text = engine.text(tokens)
        let silence = track.trailingSilence(start, now)
        if silence >= Self.pauseCommit {
            commit(text, start, now - silence)
            begin(at: now - Self.lead)
            emit(.partial(stream: id, text: committed))
        } else {
            guess = tokens
            emit(.partial(stream: id, text: joinSentences(committed, text.trimmingCharacters(in: .whitespaces))))
        }
    }

    /// Commits the rest and ends the stream with its final event.
    public func finish() throws {
        let now = seconds
        if track.hasSpeech(start, now) {
            try cutLong(now)
            commit(engine.text(try decode(start, now, guess)), start, now)
        }
        emit(.final(stream: id, text: committed, lang: lang))
    }

    /// One log line: audio, refreshes, the model's busy time and the refreshes' p50/p90.
    public var summary: String {
        let l = latencies.sorted()
        let p50 = l.isEmpty ? 0 : l[l.count / 2], p90 = l.isEmpty ? 0 : l[l.count * 9 / 10]
        return String(format: "stream %d: audio=%.0fs refreshes=%d busy=%.1fs duty=%.1f%% p50=%.0fms p90=%.0fms",
                      id, seconds, l.count, busy, seconds > 0 ? busy / seconds * 100 : 0, p50 * 1000, p90 * 1000)
    }
}

/// The streams of one voxtnew-ane: commands in, events out. Streams share the
/// model, so one is recognised at a time: the one furthest behind.
public final class ANEServer {
    let engine: ANEEngine
    let silero: Silero?
    let emit: (ANEEvent) -> Void
    let log: (String) -> Void
    public private(set) var streams: [Int: LiveStream] = [:]

    public init(engine: ANEEngine, silero: Silero? = nil, emit: @escaping (ANEEvent) -> Void, log: @escaping (String) -> Void = { _ in }) {
        self.engine = engine
        self.silero = silero
        self.emit = emit
        self.log = log
    }

    public func apply(_ command: ANECommand) {
        switch command {
        case .open(let id, let lang):
            streams[id] = LiveStream(id: id, lang: lang, engine: engine, silero: silero, emit: emit)
        case .audio(let id, let pcm):
            streams[id]?.append(pcm16: pcm)
        case .finish(let id):
            guard let s = streams.removeValue(forKey: id) else { return }
            guarded(s) { try s.finish() }
            log(s.summary)
        case .abandon(let id):
            streams[id] = nil
        }
    }

    /// Refreshes the stream furthest behind, when one is a tick behind; false when none is.
    @discardableResult
    public func step() -> Bool {
        guard let s = streams.values.filter({ $0.lag >= LiveStream.tick }).max(by: { $0.lag < $1.lag }) else { return false }
        guarded(s) { try s.refresh() }
        return true
    }

    func guarded(_ s: LiveStream, _ body: () throws -> Void) {
        do {
            try body()
        } catch {
            streams[s.id] = nil
            emit(.error(stream: s.id, message: "\(error)"))
        }
    }
}
