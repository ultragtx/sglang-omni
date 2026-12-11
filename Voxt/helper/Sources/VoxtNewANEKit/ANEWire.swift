import Foundation

/// voxtnew-ane's input: frames of [op: 1 byte][stream: 1 byte][length: UInt32 LE][payload].
///
///   O  open the stream; payload: its language ("zh", "en", "ja"…; empty: zh)
///   A  audio for the stream: PCM16LE mono at 16 kHz
///   F  finish the stream: its final event follows
///   X  abandon the stream: nothing more is said of it
public enum ANECommand: Equatable, Sendable {
    case open(stream: Int, lang: String)
    case audio(stream: Int, pcm: Data)
    case finish(stream: Int)
    case abandon(stream: Int)
}

/// Cuts the input into commands as its bytes arrive; unknown ops are skipped.
public struct ANEFrameReader: Sendable {
    private var buffer = Data()

    public init() {}

    public mutating func feed(_ data: Data) -> [ANECommand] {
        buffer.append(data)
        var out: [ANECommand] = []
        var at = buffer.startIndex
        while buffer.endIndex - at >= 6 {
            let op = buffer[at], stream = Int(buffer[at + 1])
            let n = (0..<4).reduce(0) { $0 | Int(buffer[at + 2 + $1]) << (8 * $1) }
            guard buffer.endIndex - at - 6 >= n else { break }
            let payload = Data(buffer[(at + 6)..<(at + 6 + n)])
            at += 6 + n
            switch op {
            case UInt8(ascii: "O"): out.append(.open(stream: stream, lang: String(decoding: payload, as: UTF8.self)))
            case UInt8(ascii: "A"): out.append(.audio(stream: stream, pcm: payload))
            case UInt8(ascii: "F"): out.append(.finish(stream: stream))
            case UInt8(ascii: "X"): out.append(.abandon(stream: stream))
            default: break
            }
        }
        buffer = Data(buffer[at...])
        return out
    }

    /// A frame of op for stream (the host's side, for tests).
    public static func frame(_ op: Character, stream: Int, _ payload: Data = Data()) -> Data {
        var d = Data([op.asciiValue!, UInt8(stream)])
        withUnsafeBytes(of: UInt32(payload.count).littleEndian) { d.append(contentsOf: $0) }
        return d + payload
    }
}

/// voxtnew-ane's output, one JSON object per line:
///
///   {"ev":"ready",…}                          the models are loaded (with their details)
///   {"ev":"partial","stream":n,"text":…}      the whole text heard so far
///   {"ev":"piece","stream":n,"text":…,"start":s,"end":s}
///                                             a sentence is final: text is the final
///                                             sentences so far, start/end the sentence's
///                                             audio in seconds of the stream
///   {"ev":"final","stream":n,"text":…,"lang":…}   the stream's whole text, its last event
///   {"ev":"error","stream":n,"msg":…}         the stream failed, its last event
///
/// Every later partial, piece and final of a stream begins with its last piece's text.
public enum ANEEvent: Equatable, Sendable {
    case ready(info: [String: String])
    case partial(stream: Int, text: String)
    case piece(stream: Int, text: String, start: Double, end: Double)
    case final(stream: Int, text: String, lang: String)
    case error(stream: Int, message: String)

    /// The event's JSON line, without its newline.
    public var json: Data {
        var o: [String: Any]
        switch self {
        case .ready(let info): o = info.merging(["ev": "ready"]) { a, _ in a }
        case .partial(let s, let t): o = ["ev": "partial", "stream": s, "text": t]
        case .piece(let s, let t, let a, let b):
            o = ["ev": "piece", "stream": s, "text": t, "start": millis(a), "end": millis(b)]
        case .final(let s, let t, let l): o = ["ev": "final", "stream": s, "text": t, "lang": l]
        case .error(let s, let m): o = ["ev": "error", "stream": s, "msg": m]
        }
        return (try? JSONSerialization.data(withJSONObject: o, options: [.sortedKeys])) ?? Data()
    }

    /// Seconds to the millisecond, written as such ("0.7", not 0.7's binary expansion).
    private func millis(_ s: Double) -> NSDecimalNumber {
        NSDecimalNumber(string: String(format: "%.3f", s), locale: Locale(identifier: "en_US_POSIX"))
    }
}
