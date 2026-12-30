// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 clients/apple 引用同一份清单。
let apple = Context.packageDirectory.hasSuffix("/clients/apple") ? "" : "clients/apple/"

let package = Package(
    name: "LuminyraWard",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraWard", targets: ["LuminyraWard"])],
    targets: [
        .target(name: "LuminyraWard", path: apple + "Sources/LuminyraWard"),
        .testTarget(name: "LuminyraWardTests", dependencies: ["LuminyraWard"],
                    path: apple + "Tests/LuminyraWardTests"),
    ],
    swiftLanguageModes: [.v6]
)
