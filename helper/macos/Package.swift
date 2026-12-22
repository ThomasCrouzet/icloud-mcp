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
        .library(name: "DomainSupport", targets: ["DomainSupport"]),
        .library(name: "DriveDomain", targets: ["DriveDomain"]),
        .library(name: "PhotosDomain", targets: ["PhotosDomain"]),
        .library(name: "MapsDomain", targets: ["MapsDomain"]),
        .library(name: "MusicDomain", targets: ["MusicDomain"]),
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
        .target(
            name: "DomainSupport",
            dependencies: ["HelperCore"],
            path: "Sources/DomainSupport",
            swiftSettings: strict
        ),
        .target(
            name: "DriveDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/DriveDomain",
            swiftSettings: strict
        ),
        .target(
            name: "PhotosDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/PhotosDomain",
            swiftSettings: strict
        ),
        .target(
            name: "MapsDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/MapsDomain",
            swiftSettings: strict
        ),
        .target(
            name: "MusicDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/MusicDomain",
            swiftSettings: strict
        ),
        .executableTarget(
            name: "icloud-mcp-helper",
            dependencies: ["HelperCore", "RemindersDomain", "DriveDomain", "PhotosDomain", "MapsDomain", "MusicDomain"],
            path: "Sources/icloud-mcp-helper",
            swiftSettings: strict
        ),
        .testTarget(
            name: "HelperTests",
            dependencies: ["HelperCore", "RemindersDomain", "DomainSupport", "DriveDomain", "PhotosDomain", "MapsDomain", "MusicDomain"],
            path: "Tests/HelperTests",
            swiftSettings: strict
        ),
    ]
)
