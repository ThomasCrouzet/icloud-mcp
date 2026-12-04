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

// The client requirement. A release build accepts only the signed
// icloud-mcp binary of the project team. The ICLOUDMCP_DEV_CLIENT_PIN
// condition, set only by `build-reminders-helper.sh --dev-client-cdhash`,
// accepts one local binary named by its cdhash in Info.plist instead.
#if ICLOUDMCP_DEV_CLIENT_PIN
let pinned = Bundle.main.object(forInfoDictionaryKey: ClientRequirement.developmentPinKey) as? String ?? ""
guard let clientRequirement = ClientRequirement.development(cdhash: pinned) else {
    fail(.usage("development build without a valid \(ClientRequirement.developmentPinKey) in Info.plist"))
}
FileHandle.standardError.write(Data(
    "icloud-mcp-reminders: WARNING: development build; the client check accepts only the local binary with cdhash \(pinned), not the signed release client\n".utf8
))
#else
let clientRequirement = ClientRequirement.release
#endif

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
    handler: router,
    verifier: CodeRequirementVerifier(requirement: clientRequirement)
)

do {
    try server.bind()
} catch let error as StartupError {
    fail(error)
} catch {
    fail(.system("cannot bind the socket"))
}

// SIGTERM and SIGINT stop the server, so it removes its own socket.
var signalSources: [DispatchSourceSignal] = []
for number in [SIGTERM, SIGINT] {
    signal(number, SIG_IGN)
    let source = DispatchSource.makeSignalSource(signal: number, queue: .global())
    source.setEventHandler { server.stop() }
    source.resume()
    signalSources.append(source)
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
