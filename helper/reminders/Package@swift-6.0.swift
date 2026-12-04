// swift-tools-version: 6.0
// Reminders helper for icloud-mcp. The core library holds every rule that does
// not need EventKit, so the tests run without a Reminders grant.
// Swift 6 tools read this manifest in Swift 6 language mode.

import PackageDescription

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
            path: "Sources/RemindersCore"
        ),
        .executableTarget(
            name: "icloud-mcp-reminders",
            dependencies: ["RemindersCore"],
            path: "Sources/icloud-mcp-reminders"
        ),
        .testTarget(
            name: "RemindersCoreTests",
            dependencies: ["RemindersCore"],
            path: "Tests/RemindersCoreTests"
        ),
    ],
    swiftLanguageModes: [.v6]
)
