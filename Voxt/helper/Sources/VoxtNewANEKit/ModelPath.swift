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

    /// A copy of package in staging with every file a file: the model library links a
    /// snapshot's files to its blobs, and Core ML's compiler fails on links. On one APFS
    /// volume the copies are clones.
    public static func stage(_ package: URL, in staging: URL) throws -> URL {
        let fm = FileManager.default
        let root = package.standardizedFileURL.path
        let out = staging.appendingPathComponent(package.lastPathComponent)
        try? fm.removeItem(at: out) // a stage an interrupted compile left
        try fm.createDirectory(at: out, withIntermediateDirectories: true)
        guard let walk = fm.enumerator(atPath: root) else { throw CocoaError(.fileReadNoSuchFile) }
        for case let rel as String in walk {
            let real = URL(fileURLWithPath: root).appendingPathComponent(rel).resolvingSymlinksInPath()
            let dst = out.appendingPathComponent(rel)
            if (try real.resourceValues(forKeys: [.isDirectoryKey])).isDirectory == true {
                try fm.createDirectory(at: dst, withIntermediateDirectories: true)
            } else {
                try fm.createDirectory(at: dst.deletingLastPathComponent(), withIntermediateDirectories: true)
                try fm.copyItem(at: real, to: dst)
            }
        }
        return out
    }

    /// The model names in a folder's listing: those of its .mlmodelc and .mlpackage entries.
    public static func names(_ listing: [String]) -> Set<String> {
        Set(listing.compactMap { n in
            [".mlmodelc", ".mlpackage"].first { n.hasSuffix($0) }.map { String(n.dropLast($0.count)) }
        })
    }
}
