// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 sdk/swift 引用同一份清单。
let swift = Context.packageDirectory.hasSuffix("/sdk/swift") ? "" : "sdk/swift/"

let package = Package(
    name: "LuminyraWard",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraWard", targets: ["LuminyraWard"])],
    targets: [
        .target(name: "LuminyraWard", path: swift + "Sources/LuminyraWard"),
        .testTarget(name: "LuminyraWardTests", dependencies: ["LuminyraWard"],
                    path: swift + "Tests/LuminyraWardTests"),
    ],
    swiftLanguageModes: [.v6]
)
