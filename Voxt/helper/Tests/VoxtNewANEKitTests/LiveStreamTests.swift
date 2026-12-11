@testable import VoxtNewANEKit
import XCTest

/// A model that hears the length of its audio: one token, its tenths of a
/// second, written "w<tenths>"; failing when told to.
final class FakeEngine: ANEEngine {
    var window = 12.0
    var calls: [(seconds: Double, guess: [Int])] = []
    var fail = false

    func transcribe(_ audio: [Float], lang: String, guess: [Int], budget: Int) throws -> [Int] {
        struct Failed: Error {}
        if fail { throw Failed() }
        calls.append((Double(audio.count) / 16000, guess))
        return [Int((Double(audio.count) / 1600).rounded())]
    }

    func text(_ ids: [Int]) -> String { ids.map { "w\($0)" }.joined(separator: " ") }
}

func silence(_ s: Double) -> [Float] { [Float](repeating: 0, count: Int(s * 16000)) }
func speech(_ s: Double) -> [Float] { (0..<Int(s * 16000)).map { 0.1 * sin(Float($0) * 0.2) } }

final class LiveStreamTests: XCTestCase {
    var events: [ANEEvent] = []
    let engine = FakeEngine()

    func stream(_ id: Int = 1) -> LiveStream { LiveStream(id: id, lang: "en", engine: engine) { self.events.append($0) } }

    /// Feeds audio a second at a time, refreshing whenever a tick is due.
    func play(_ s: LiveStream, _ audio: [Float]) throws {
        var at = 0
        while at < audio.count {
            let n = min(16000, audio.count - at)
            s.append(Array(audio[at..<(at + n)]))
            at += n
            if s.lag >= LiveStream.tick { try s.refresh() }
        }
    }

    var pieces: [(text: String, start: Double, end: Double)] {
        events.compactMap { if case .piece(_, let t, let a, let b) = $0 { return (t, a, b) } else { return nil } }
    }

    func testAPauseEndsASentence() throws {
        let s = stream()
        try play(s, silence(1) + speech(2) + silence(1))
        XCTAssertEqual(pieces.count, 1)
        let p = try XCTUnwrap(pieces.first)
        XCTAssertEqual(p.start, 0.7, accuracy: 0.05, "the sentence starts a lead before its speech")
        XCTAssertEqual(p.end, 3.0, accuracy: 0.05, "and ends where its speech does")
        XCTAssertEqual(p.text, "w33", "the sentence's last refresh, up to the pause")
        try play(s, speech(1) + silence(1))
        XCTAssertEqual(pieces.last?.text, "w33 w23", "each piece carries the final text so far")
        try s.finish()
        XCTAssertEqual(events.last, .final(stream: 1, text: "w33 w23", lang: "en"))
    }

    func testARefreshVerifiesTheLastOne() throws {
        let s = stream()
        try play(s, silence(1) + speech(3))
        XCTAssertEqual(engine.calls.map(\.guess), [[], [13], [23]])
        XCTAssertEqual(events.last, .partial(stream: 1, text: "w33"))
    }

    func testALongSentenceIsCut() throws {
        let s = stream()
        try play(s, silence(1) + speech(25))
        try s.finish()
        let p = pieces
        XCTAssertGreaterThanOrEqual(p.count, 3)
        for (a, b) in zip(p, p.dropFirst()) { XCTAssertEqual(a.end, b.start, accuracy: 0.001, "pieces follow on") }
        for x in p { XCTAssertLessThanOrEqual(x.end - x.start, LiveStream.maxSentence + 0.001) }
        XCTAssertEqual(p.last?.end ?? 0, 26, accuracy: 0.05)
        XCTAssertLessThanOrEqual(engine.calls.map(\.seconds).max() ?? 0, LiveStream.maxSentence + 0.01)
    }

    func testAudioAtOnceSkipsItsSilence() throws {
        let s = stream()
        s.append(silence(1) + speech(3) + silence(25) + speech(3))
        try s.finish()
        XCTAssertFalse(engine.calls.contains { $0.seconds > 9 }, "no 10 s of silence is decoded: \(engine.calls.map(\.seconds))")
        XCTAssertEqual(pieces.count, 2)
        XCTAssertEqual(pieces.last?.end ?? 0, 32, accuracy: 0.05)
    }

    func testSilenceSaysNothing() throws {
        let s = stream()
        try play(s, silence(5))
        try s.finish()
        XCTAssertTrue(engine.calls.isEmpty)
        XCTAssertEqual(events, [.final(stream: 1, text: "", lang: "en")])
    }

    func testAQuietTrackIsHeard() throws {
        let s = stream()
        try play(s, silence(1) + speech(2).map { $0 / 50 } + silence(1)) // -48 dBFS
        XCTAssertEqual(pieces.count, 1)
    }

    func testTheServerRefreshesTheStreamFurthestBehind() {
        let server = ANEServer(engine: engine) { self.events.append($0) }
        server.apply(.open(stream: 1, lang: "en"))
        server.apply(.open(stream: 2, lang: "zh"))
        let pcm = Data((silence(1) + speech(2)).flatMap { v -> [UInt8] in
            let i = Int16(v * 32767)
            return [UInt8(truncatingIfNeeded: i), UInt8(truncatingIfNeeded: i >> 8)]
        })
        server.apply(.audio(stream: 1, pcm: pcm))
        server.apply(.audio(stream: 2, pcm: pcm.prefix(32000)))
        XCTAssertTrue(server.step())
        XCTAssertEqual(server.streams[1]?.lag, 0, "stream 1 was 3 s behind, stream 2 only 1 s")
        XCTAssertTrue(server.step())
        XCTAssertEqual(server.streams[2]?.lag, 0)
        XCTAssertFalse(server.step(), "nothing is due")
        server.apply(.finish(stream: 2))
        XCTAssertEqual(events.last, .final(stream: 2, text: "", lang: "zh"))
        XCTAssertNil(server.streams[2])
        server.apply(.abandon(stream: 1))
        XCTAssertTrue(server.streams.isEmpty)
    }

    func testAFailedStreamEndsWithItsError() {
        let server = ANEServer(engine: engine) { self.events.append($0) }
        server.apply(.open(stream: 3, lang: ""))
        engine.fail = true
        server.apply(.audio(stream: 3, pcm: Data(count: 64000)))
        server.apply(.audio(stream: 3, pcm: Data((speech(1)).flatMap { v -> [UInt8] in
            let i = Int16(v * 32767)
            return [UInt8(truncatingIfNeeded: i), UInt8(truncatingIfNeeded: i >> 8)]
        })))
        server.step()
        guard case .error(3, _) = events.last else { return XCTFail("no error: \(events)") }
        XCTAssertNil(server.streams[3])
    }
}

final class ANEWireTests: XCTestCase {
    func testFramesSplitAnywhere() {
        let input = ANEFrameReader.frame("O", stream: 2, Data("ja".utf8))
            + ANEFrameReader.frame("A", stream: 2, Data([1, 2, 3, 4]))
            + ANEFrameReader.frame("?", stream: 2, Data([9]))
            + ANEFrameReader.frame("F", stream: 2)
            + ANEFrameReader.frame("X", stream: 7)
        var r = ANEFrameReader()
        var got: [ANECommand] = []
        for b in input { got += r.feed(Data([b])) }
        XCTAssertEqual(got, [.open(stream: 2, lang: "ja"), .audio(stream: 2, pcm: Data([1, 2, 3, 4])), .finish(stream: 2), .abandon(stream: 7)])
    }

    func testEventLines() {
        XCTAssertEqual(String(decoding: ANEEvent.piece(stream: 1, text: "Hi.", start: 0.7, end: 3.0004).json, as: UTF8.self),
                       #"{"end":3,"ev":"piece","start":0.7,"stream":1,"text":"Hi."}"#)
        XCTAssertEqual(String(decoding: ANEEvent.ready(info: ["model": "cohere"]).json, as: UTF8.self), #"{"ev":"ready","model":"cohere"}"#)
    }

    func testJoinAndPieceText() {
        XCTAssertEqual(joinSentences("Hello.", "World."), "Hello. World.")
        XCTAssertEqual(joinSentences("你好。", "Next"), "你好。Next")
        XCTAssertEqual(pieceText([1, 2, 3, 4, 5, 6], vocab: [1: "▁Hi", 2: "<|en|>", 3: "<0xE4>", 4: "<0xBD>", 5: "<0xA0>", 6: "▁ok"]), "Hi你 ok")
    }
}

final class SpeechTrackTests: XCTestCase {
    func testDroppingKeepsTheStreamsTimes() {
        var t = SpeechTrack()
        t.append(silence(1) + speech(1) + silence(1))
        XCTAssertTrue(t.hasSpeech(1, 2))
        XCTAssertEqual(t.trailingSilence(0, 3), 1, accuracy: 0.03)
        t.drop(before: 1.5)
        XCTAssertEqual(t.seconds, 3, accuracy: 0.001)
        XCTAssertTrue(t.hasSpeech(1.5, 2))
        XCTAssertFalse(t.hasSpeech(0, 1.5), "dropped audio is no longer heard")
        XCTAssertEqual(t.samples(1.5, 2).count, 8000)
        XCTAssertEqual(t.cut(2, 3, minPause: 0.3), 2.5, accuracy: 0.03)
    }
}
