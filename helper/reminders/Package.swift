// swift-tools-version: 5.9
// Reminders helper for icloud-mcp. The core library holds every rule that does
// not need EventKit, so the tests run without a Reminders grant.
// Xcode 15 and 16 read this manifest. Newer tools read Package@swift-6.0.swift.

import PackageDescription

let strict: [SwiftSetting] = [
    .enableExperimentalFeature("StrictConcurrency"),
]

let package = Package(
    name: "icloud-mcp-reminders",
    platforms: [
        .macOS(.v14),
    ],
    products: [
        .executable(name: "icloud-mcp-reminders", targets: ["icloud-mcp-reminders"]),
        .library(name: "RemindersCore", targets: ["RemindersCore"]),
    ],
    targets: [
        .target(
            name: "RemindersCore",
            path: "Sources/RemindersCore",
            swiftSettings: strict
        ),
        .executableTarget(
            name: "icloud-mcp-reminders",
            dependencies: ["RemindersCore"],
            path: "Sources/icloud-mcp-reminders",
            swiftSettings: strict
        ),
        .testTarget(
            name: "RemindersCoreTests",
            dependencies: ["RemindersCore"],
            path: "Tests/RemindersCoreTests",
            swiftSettings: strict
        ),
    ]
)
