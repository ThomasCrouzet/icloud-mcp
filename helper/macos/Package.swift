// swift-tools-version: 5.9
// macOS helper for icloud-mcp. One app serves every macOS-only domain. The
// HelperCore library holds the launch, socket, and protocol rules, and one
// domain module holds each domain that needs a privacy grant, so the tests run
// without a Reminders grant.
// Xcode 15 and 16 read this manifest. Newer tools read Package@swift-6.0.swift.

import PackageDescription

let strict: [SwiftSetting] = [
    .enableExperimentalFeature("StrictConcurrency"),
]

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
            path: "Sources/HelperCore",
            swiftSettings: strict
        ),
        .target(
            name: "RemindersDomain",
            dependencies: ["HelperCore"],
            path: "Sources/RemindersDomain",
            swiftSettings: strict
        ),
        .executableTarget(
            name: "icloud-mcp-helper",
            dependencies: ["HelperCore", "RemindersDomain"],
            path: "Sources/icloud-mcp-helper",
            swiftSettings: strict
        ),
        .testTarget(
            name: "HelperTests",
            dependencies: ["HelperCore", "RemindersDomain"],
            path: "Tests/HelperTests",
            swiftSettings: strict
        ),
    ]
)
