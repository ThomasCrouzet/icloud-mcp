// swift-tools-version: 6.0
// macOS helper for icloud-mcp. One app serves every macOS-only domain. The
// HelperCore library holds the launch, socket, and protocol rules, and one
// domain module holds each domain that needs a privacy grant.
// Swift 6 tools read this manifest in Swift 6 language mode.

import PackageDescription

let package = Package(
    name: "icloud-mcp-helper",
    platforms: [
        .macOS(.v14),
    ],
    products: [
        .executable(name: "icloud-mcp-helper", targets: ["icloud-mcp-helper"]),
        .library(name: "HelperCore", targets: ["HelperCore"]),
        .library(name: "RemindersDomain", targets: ["RemindersDomain"]),
    ],
    targets: [
        .target(
            name: "HelperCore",
            path: "Sources/HelperCore"
        ),
        .target(
            name: "RemindersDomain",
            dependencies: ["HelperCore"],
            path: "Sources/RemindersDomain"
        ),
        .executableTarget(
            name: "icloud-mcp-helper",
            dependencies: ["HelperCore", "RemindersDomain"],
            path: "Sources/icloud-mcp-helper"
        ),
        .testTarget(
            name: "HelperTests",
            dependencies: ["HelperCore", "RemindersDomain"],
            path: "Tests/HelperTests"
        ),
    ],
    swiftLanguageModes: [.v6]
)
