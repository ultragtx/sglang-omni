import Foundation

/// Where a Core ML model of a model folder loads from: name.mlmodelc in the
/// folder (an export on this Mac), else name.mlmodelc in the compiled folder,
/// made there from the folder's name.mlpackage (a download holds packages;
/// its folder is the model library's, never written to).
public enum ModelPath: Equatable {
    case load(URL)
    case compile(package: URL, into: URL)

    public static func resolve(dir: URL, name: String, compiled: URL?, exists: (URL) -> Bool) -> ModelPath? {
        let here = dir.appendingPathComponent(name + ".mlmodelc")
        if exists(here) { return .load(here) }
        let package = dir.appendingPathComponent(name + ".mlpackage")
        guard let compiled, exists(package) else { return nil }
        let made = compiled.appendingPathComponent(name + ".mlmodelc")
        return exists(made) ? .load(made) : .compile(package: package, into: made)
    }

    /// The model names in a folder's listing: those of its .mlmodelc and .mlpackage entries.
    public static func names(_ listing: [String]) -> Set<String> {
        Set(listing.compactMap { n in
            [".mlmodelc", ".mlpackage"].first { n.hasSuffix($0) }.map { String(n.dropLast($0.count)) }
        })
    }
}
