import AppKit
import Darwin
import Foundation
import DomainSupport
import DriveDomain
import HelperCore
import MusicDomain
import PhotosDomain
import MapsDomain
import RemindersDomain

// icloud-mcp macOS helper. LaunchServices starts it with
// `--socket <path> --token-file <path> --domains <list> [--request-access]`.
// It serves the protocol on a 0600 Unix socket and exits after 60 s without a
// connection. Exit status: 0 idle exit, 1 system failure, 2 bad launch,
// 3 socket in use, 4 stuck worker (the client starts a new helper).

signal(SIGPIPE, SIG_IGN)

func fail(_ error: StartupError) -> Never {
    FileHandle.standardError.write(Data("icloud-mcp-helper: \(error.message)\n".utf8))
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
// condition, set only by `build-macos-helper.sh --dev-client-cdhash`,
// accepts one local binary named by its cdhash in Info.plist instead.
#if ICLOUDMCP_DEV_CLIENT_PIN
let pinned = Bundle.main.object(forInfoDictionaryKey: ClientRequirement.developmentPinKey) as? String ?? ""
guard let clientRequirement = ClientRequirement.development(cdhash: pinned) else {
    fail(.usage("development build without a valid \(ClientRequirement.developmentPinKey) in Info.plist"))
}
FileHandle.standardError.write(Data(
    "icloud-mcp-helper: WARNING: development build; the client check accepts only the local binary with cdhash \(pinned), not the signed release client\n".utf8
))
#else
let clientRequirement = ClientRequirement.release
#endif

/// Version values that every domain reports in its status.
let helperVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "dev"
let macOSVersion: String = {
    let version = ProcessInfo.processInfo.operatingSystemVersion
    return "\(version.majorVersion).\(version.minorVersion).\(version.patchVersion)"
}()
let routerContext = RouterContext(
    helperVersion: helperVersion,
    macOSVersion: macOSVersion,
    allowRequestAccess: options.requestAccess,
    defaultTimeZone: TimeZone.current.identifier
)
let domainContext = DomainContext(
    helperVersion: helperVersion,
    macOSVersion: macOSVersion,
    allowRequestAccess: options.requestAccess
)

/// Every domain module of this build. A new domain adds its module here.
let domains: [any DomainHandling] = [
    RemindersDomain(store: EventKitStore(), context: routerContext),
    DriveDomain(store: FileDriveStore(), context: domainContext),
    PhotosDomain(library: PhotoKitLibrary(), context: domainContext),
    MapsDomain(service: MapKitService(), context: domainContext),
    MusicDomain(library: RestMusicLibrary(transport: MusicKitTransport()), context: domainContext),
]

let registry = DomainRegistry(handlers: domains, enabled: Set(options.domains))
// A newer client can name a domain that this build does not serve. The helper
// starts anyway and answers unknown_domain for it, so the client can tell the
// user to update the helper. An exit here would look like any failed launch.
let unserved = registry.unserved(Set(options.domains))
if !unserved.isEmpty {
    let names = unserved.joined(separator: ",")
    FileHandle.standardError.write(Data("icloud-mcp-helper: this helper build does not serve: \(names)\n".utf8))
}
let server = SocketServer(
    config: ServerConfig(socketPath: options.socketPath, token: token),
    handler: DomainRouter(registry: registry),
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
    switch stop {
    case .failed(let message):
        FileHandle.standardError.write(Data("icloud-mcp-helper: \(message)\n".utf8))
    case .stuckWorker:
        FileHandle.standardError.write(Data("icloud-mcp-helper: a request did not end after the ceiling; exiting so the client starts a new helper\n".utf8))
    case .idle, .stopped:
        break
    }
    exit(stop.exitStatus)
}

// The main thread runs an accessory application, so that macOS can show
// the privacy consent prompts for this bundle.
let application = NSApplication.shared
application.setActivationPolicy(.accessory)
application.run()
