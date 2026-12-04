import AppKit
import Darwin
import Foundation
import RemindersCore

// icloud-mcp Reminders helper. LaunchServices starts it with
// `--socket <path> --token-file <path> [--request-access]`. It serves the
// protocol on a 0600 Unix socket and exits after 60 s without a connection.
// Exit status: 0 idle exit, 1 system failure, 2 bad launch, 3 socket in use.

signal(SIGPIPE, SIG_IGN)

func fail(_ error: StartupError) -> Never {
    FileHandle.standardError.write(Data("icloud-mcp-reminders: \(error.message)\n".utf8))
    exit(error.exitStatus)
}

let options: LaunchOptions
do {
    options = try LaunchOptions.parse(Array(CommandLine.arguments.dropFirst()))
} catch let error as StartupError {
    fail(error)
} catch {
    fail(.usage("cannot read the arguments"))
}

let token: String
do {
    token = try TokenFile.readOnce(path: options.tokenFilePath)
} catch let error as StartupError {
    fail(error)
} catch {
    fail(.tokenFile("cannot read the token"))
}

let version = ProcessInfo.processInfo.operatingSystemVersion
let context = RouterContext(
    helperVersion: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "dev",
    macOSVersion: "\(version.majorVersion).\(version.minorVersion).\(version.patchVersion)",
    allowRequestAccess: options.requestAccess,
    defaultTimeZone: TimeZone.current.identifier
)
let router = RequestRouter(store: EventKitStore(), context: context)
let server = SocketServer(
    config: ServerConfig(socketPath: options.socketPath, token: token),
    handler: router
)

do {
    try server.bind()
} catch let error as StartupError {
    fail(error)
} catch {
    fail(.system("cannot bind the socket"))
}

Thread.detachNewThread {
    let stop = server.run()
    if case .failed(let message) = stop {
        FileHandle.standardError.write(Data("icloud-mcp-reminders: \(message)\n".utf8))
        exit(1)
    }
    exit(0)
}

// The main thread runs an accessory application, so that macOS can show
// the Reminders consent prompt for this bundle.
let application = NSApplication.shared
application.setActivationPolicy(.accessory)
application.run()
