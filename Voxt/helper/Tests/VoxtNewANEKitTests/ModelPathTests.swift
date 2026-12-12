@testable import VoxtNewANEKit
import XCTest

final class ModelPathTests: XCTestCase {
    let dir = URL(fileURLWithPath: "/models/2b-int8")
    let compiled = URL(fileURLWithPath: "/cache/ane")

    func resolve(_ present: [String], compiled: URL?) -> ModelPath? {
        ModelPath.resolve(dir: dir, name: "decoder", compiled: compiled) { present.contains($0.path) }
    }

    func testAnExportLoadsInPlace() {
        XCTAssertEqual(resolve(["/models/2b-int8/decoder.mlmodelc", "/models/2b-int8/decoder.mlpackage"], compiled: compiled),
                       .load(URL(fileURLWithPath: "/models/2b-int8/decoder.mlmodelc")))
    }

    func testAPackageCompilesOnceIntoTheCompiledFolder() {
        let package = URL(fileURLWithPath: "/models/2b-int8/decoder.mlpackage")
        let made = URL(fileURLWithPath: "/cache/ane/decoder.mlmodelc")
        XCTAssertEqual(resolve([package.path], compiled: compiled), .compile(package: package, into: made))
        XCTAssertEqual(resolve([package.path, made.path], compiled: compiled), .load(made))
        XCTAssertNil(resolve([package.path], compiled: nil))
        XCTAssertNil(resolve([], compiled: compiled))
    }

    /// The model library's packages link their files to blobs; the stage holds files.
    func testStageCopiesLinkedFiles() throws {
        let fm = FileManager.default
        let tmp = fm.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? fm.removeItem(at: tmp) }
        let blob = tmp.appendingPathComponent("blobs/abc")
        try fm.createDirectory(at: blob.deletingLastPathComponent(), withIntermediateDirectories: true)
        try Data("weights".utf8).write(to: blob)
        let package = tmp.appendingPathComponent("snapshot/decoder.mlpackage")
        let weights = package.appendingPathComponent("Data/com.apple.CoreML/weights/weight.bin")
        try fm.createDirectory(at: weights.deletingLastPathComponent(), withIntermediateDirectories: true)
        try fm.createSymbolicLink(at: weights, withDestinationURL: blob)
        let staged = try ModelPath.stage(package, in: tmp.appendingPathComponent("staging"))
        let copy = staged.appendingPathComponent("Data/com.apple.CoreML/weights/weight.bin")
        XCTAssertEqual(staged.lastPathComponent, "decoder.mlpackage")
        XCTAssertEqual(try fm.attributesOfItem(atPath: copy.path)[.type] as? FileAttributeType, .typeRegular)
        XCTAssertEqual(try String(contentsOf: copy, encoding: .utf8), "weights")
    }

    func testNamesDropTheExtensions() {
        XCTAssertEqual(ModelPath.names(["vocab.json", "encoder_1200_p0of6.mlpackage", "decoder_q1.mlmodelc", ".DS_Store"]),
                       ["encoder_1200_p0of6", "decoder_q1"])
    }
}
