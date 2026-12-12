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

    func testNamesDropTheExtensions() {
        XCTAssertEqual(ModelPath.names(["vocab.json", "encoder_1200_p0of6.mlpackage", "decoder_q1.mlmodelc", ".DS_Store"]),
                       ["encoder_1200_p0of6", "decoder_q1"])
    }
}
