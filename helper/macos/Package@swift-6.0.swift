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
        .library(name: "DomainSupport", targets: ["DomainSupport"]),
        .library(name: "DriveDomain", targets: ["DriveDomain"]),
        .library(name: "PhotosDomain", targets: ["PhotosDomain"]),
        .library(name: "MapsDomain", targets: ["MapsDomain"]),
        .library(name: "MusicDomain", targets: ["MusicDomain"]),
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
        .target(
            name: "DomainSupport",
            dependencies: ["HelperCore"],
            path: "Sources/DomainSupport"
        ),
        .target(
            name: "DriveDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/DriveDomain"
        ),
        .target(
            name: "PhotosDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/PhotosDomain"
        ),
        .target(
            name: "MapsDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/MapsDomain"
        ),
        .target(
            name: "MusicDomain",
            dependencies: ["HelperCore", "DomainSupport"],
            path: "Sources/MusicDomain"
        ),
        .executableTarget(
            name: "icloud-mcp-helper",
            dependencies: ["HelperCore", "RemindersDomain", "DriveDomain", "PhotosDomain", "MapsDomain", "MusicDomain"],
            path: "Sources/icloud-mcp-helper"
        ),
        .testTarget(
            name: "HelperTests",
            dependencies: ["HelperCore", "RemindersDomain", "DomainSupport", "DriveDomain", "PhotosDomain", "MapsDomain", "MusicDomain"],
            path: "Tests/HelperTests"
        ),
    ],
    swiftLanguageModes: [.v6]
)
