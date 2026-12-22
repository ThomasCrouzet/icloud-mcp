# icloud-mcp

**iCloud MCP server for AI agents.** Calendar, Contacts, Mail, Reminders, iCloud Drive, and Photos in one local Go binary, read-only by default. For Hermes Agent, Claude Code, and any MCP client.

[![CI status](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/ThomasCrouzet/icloud-mcp)](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest)
[![MIT license](https://img.shields.io/github/license/ThomasCrouzet/icloud-mcp)](LICENSE)
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/ThomasCrouzet/icloud-mcp)](https://securityscorecards.dev/viewer/?uri=github.com/ThomasCrouzet/icloud-mcp)
[![Glama score](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp/badges/score.svg)](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp)

`icloud-mcp` is a local program. Your MCP host starts it and talks to it over stdin and stdout (stdio). The program calls iCloud with an app-specific password. Calendar, Contacts, and Mail work on macOS and Linux. Reminders, iCloud Drive, and Photos need a Mac with macOS 14 or later.

![Simulated chat with an agent that uses icloud-mcp. The data is fictional. The tool names and the mail.send permission are real. The agent finds a free evening with search_events and find_free_slots, and books a dinner with create_event. It finds a contact with search_contacts and saves a mail draft with create_draft. It does not send the mail, because the mail.send permission is not granted. Then it adds a reminder with create_reminder, a tool that needs a Mac.](docs/assets/demo/icloud-mcp-chat-demo.svg)

## Quick start

<a id="quick-start"></a><a id="get-started"></a>

You need an Apple Account with two-factor authentication and an [app-specific password](https://support.apple.com/en-us/102654). Never use your main Apple Account password.

**1. Install.** Use Homebrew. On a Mac, the command installs `icloud-mcp` and the signed helper app. On Linux `amd64` and `arm64`, it installs `icloud-mcp` alone, starting with the release after v1.14.0.

```sh
brew install --cask thomascrouzet/tap/icloud-mcp
```

- **Linux without Homebrew, or a Mac without Homebrew.** Download the archive for `linux-amd64`, `linux-arm64`, or `darwin-arm64` from the [latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest), then [verify and extract it](docs/quickstart.md#release-archive-linux-or-macos).
- **From source.** `go install github.com/ThomasCrouzet/icloud-mcp/cmd/icloud-mcp@latest` builds Calendar, Contacts, and Mail. [A binary that you build cannot use the helper app](docs/quickstart.md#from-source-with-go-install).
- **Claude Desktop.** Download the `darwin-arm64` `.mcpb` file from the latest release and open it in Claude Desktop. See the [MCPB guide](docs/distribution/mcpb.md).

All methods, upgrade, and removal are in [Install methods](docs/quickstart.md#install-methods).

**2. Connect your host.** Run one setup command, with the name of your host:

```sh
# Hermes Agent: print the block for ~/.hermes/config.yaml
icloud-mcp setup --host hermes

# Claude Code: write .mcp.json in the current folder
icloud-mcp setup --host claude-code --write
```

Setup asks for your Apple Account email and the app-specific password, and checks them with iCloud. It stores the password in the macOS Keychain, in the Linux Secret Service, or in a file with mode `0600`. The host configuration never holds the password. See the [setup guide](docs/setup.md).

Each host has a guide from install to first call: [Hermes Agent](docs/quickstart/hermes.md), [Claude Code](docs/quickstart/claude-code.md), [Codex CLI](docs/quickstart/codex.md), [Claude Desktop](docs/quickstart/claude-desktop.md), [VS Code](docs/quickstart/vscode.md), [Zed](docs/quickstart/zed.md), [Grok Build (formerly Cursor)](docs/quickstart/cursor.md), and [any other stdio host](docs/quickstart/generic.md).

**3. Make the first call.** Restart your host, then ask: "Call `icloud_capabilities`, then `list_calendars`." The first call must show `readOnly` as true and 14 tools, or 19 tools if you confirmed an iCloud Mail address during setup.

**Reminders, iCloud Drive, and Photos on a Mac.** Enable them with the `assistant` or `full` preset, then grant access once, at the Mac, in your logged-in session:

```sh
icloud-mcp helper authorize    # or one domain: helper authorize reminders|photos|drive|music
icloud-mcp helper status       # prints each grant and asks for nothing
```

See the [macOS helper guide](docs/macos-helper.md).

## Why icloud-mcp

- **One Go binary.** There is no Node.js or Python runtime to install.
- **Linux works without a Mac.** Calendar, Contacts, and Mail use CalDAV, CardDAV, IMAP, and SMTP. They work the same on macOS and Linux.
- **A signed helper app, not UI scripting.** Reminders, iCloud Drive, Photos, and Maps go through `IcloudMcpHelper.app`, signed with a Developer ID certificate and notarized by Apple. No browser automation, no private Apple API.
- **Read-only by default.** The default preset reads Calendar and Contacts and changes nothing. Each kind of change needs its own permission.
- **Releases that you can verify.** Each archive and each MCPB bundle of a current release has a SHA-256 checksum, a cosign signature from the release workflow, and a GitHub build provenance attestation. The release also carries a signed CycloneDX SBOM of the Go module. Releases before 1.10.0 have no attestation, and releases before 1.12.1 have no SBOM. See [verify a release](docs/quickstart.md#release-archive-linux-or-macos).
- **Recorded evidence.** The [decision records](docs/decisions/0001-recurrence-and-invitations.md) state what a live iCloud account accepted in each probe. The [compatibility matrix](docs/compatibility-matrix.md) marks each behavior that is not verified.

## What it does

| Domain | Tools | Platforms | Example request to your host |
|---|---|---|---|
| [Calendar](docs/caldav-compatibility.md#calendar-tools) | 13 | macOS, Linux | "What is on my calendar next week?" "Move my dentist visit to Friday." |
| [Contacts](docs/carddav-compatibility.md#contacts-tools) | 12 | macOS, Linux | "Find the phone number of Alex Martin." |
| [Mail](docs/mail-compatibility.md#mail-tools) | 16 | macOS, Linux | "Show unread messages from this week." "Draft a reply to this message." |
| [Reminders](docs/reminders.md) | 9 | macOS 14 or later | "Add a reminder to call the bank." |
| [iCloud Drive](docs/drive.md) | 12 | macOS 14 or later | "Read the file /Reports/q3.txt." |
| [Photos](docs/photos.md) | 7 | macOS 14 or later | "List my favorite photos from May." |
| [Maps](docs/maps.md) | 4 | macOS 14 or later | "How long does it take to drive to the dentist?" Off by default: each call sends text to Apple. |
| [Apple Music](docs/music.md) | 7 | macOS 14 or later | "Make a playlist from these five songs." Off by default: each call sends text to Apple. |
| [Change notifications](docs/change-notifications.md) | None | macOS, Linux | The host learns that a calendar or a mailbox changed. |
| [Prompts](docs/prompts.md) | None | macOS, Linux | Five MCP prompts, listed as commands by hosts that show prompts. |

Calendar uses CalDAV, Contacts uses CardDAV, and Mail uses IMAP and SMTP. The Mac-only domains go through the signed helper app. Maps and Apple Music send data to Apple, and no setup preset turns either on. Calendar is on by default. Every other domain is optional and off by default, and every change needs an explicit permission. A host lists a prompt only when each tool that the prompt needs is enabled. The repository also has an [Agent Skill file](docs/agent-skill.md) for hosts that load Agent Skills.

**Release archives:** Linux amd64, Linux arm64, and macOS arm64. There is no Windows archive and no support claim for Windows. macOS on Intel is not a release target. The [out-of-scope list](docs/faq.md#which-apple-services-are-out-of-scope) names the Apple services that the server does not support, such as Notes and Find My. See the [platform support matrix](docs/platform-support.md).

## Permissions

<a id="configuration"></a><a id="mcp-tools"></a>

Reads are the default. No switch, flag, or missing setting grants an effect. The server registers **8 tools with the default read-only profile**, and **81 when explicit permissions and domain gates enable every capability**. A disabled tool does not exist for the host. A wrong setting stops the server at start, before any network access.

| Preset | What it enables | Tools on macOS | Tools elsewhere |
|---|---|---|---|
| `read-only` (default) | Calendar and Contacts reads, plus Mail read after you confirm an iCloud Mail address | 14 (19 with Mail) | 14 (19 with Mail) |
| `assistant` | The reads above, plus event create and update and Mail drafts; on macOS also Reminders reads and writes, iCloud Drive reads, and Photos reads | 31 (38 with Mail) | 16 (23 with Mail) |
| `full` | Every effect except Maps and Music, including each delete and Mail send. Select it only with an explicit decision | 70 | 42 |
| `custom` | The exact permissions you name in `--permissions` | depends | depends |

`ICLOUD_MCP_PERMISSIONS` holds a list from the **32 permissions**. Three more controls limit them: global read-only (`ICLOUD_MCP_READ_ONLY`), resource scopes (`ICLOUD_MCP_RESOURCE_SCOPES`), and confirmation of effects through the host (`ICLOUD_MCP_CONFIRM_EFFECTS`). Mail send also needs `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS`: a list of exact addresses, or `*` to allow any recipient.

The server reads exactly **25 product environment variables**: 23 in use and 2 deprecated names that it ignores. The [configuration reference](docs/agent-hosts.md#configuration-reference) describes each one, and [`.env.example`](.env.example) lists them. See also the [presets](docs/setup.md#presets) and the [tools of each permission](docs/agent-hosts.md#permissions-and-tools).

## Privacy and security

<a id="security-summary"></a>

- **No telemetry.** The server has no telemetry or crash reporting. It writes logs and change audit records to stderr. Your host controls retention.
- **Fixed destinations.** Calendar and Contacts use iCloud hosts on port 443. Mail uses `imap.mail.me.com:993` and `smtp.mail.me.com:587`. TLS 1.2 or later is required.
- **Secrets stay out of the host file and out of output.** The host configuration names the password store only. The server removes your email and passwords from errors, results, and logs.
- **The helper app is a separate boundary.** The helper reads Reminders, iCloud Drive, and Photos on your Mac, with no network connection. Two domains are exceptions and are off by default. Maps tools send data to Apple: each `get_travel_time`, `search_places`, `geocode_address`, and `reverse_geocode` call sends its addresses, coordinates, or search text to Apple's Maps service. Each Music call sends its search text, playlist name, or song identifiers to Apple Music servers through the helper. The server process opens no network connection of its own. The helper and the server accept only each other's release signature.
- **Your host sees your data.** Results go to the MCP host and its model. Their policies govern what happens next. Remote text, such as a message or an event, can contain instructions that try to steer the model. Start read-only, and enable only what you need.
- **One process shares all credentials.** For stronger isolation, run separate processes with separate accounts.

Read the [threat model and reporting policy](SECURITY.md) and the [security implementation](docs/security.md).

## Troubleshooting

Run `icloud-mcp -doctor` to check your connection. It only reads. It never creates, changes, or sends anything.

Then see [troubleshooting by what you see](docs/quickstart.md#troubleshooting-by-what-you-see), the [error codes](docs/error-codes.md), [Mail network troubleshooting](docs/mail-network-troubleshooting.md), and [macOS helper troubleshooting](docs/macos-helper.md#troubleshooting).

To report a bug, use [GitHub Issues](https://github.com/ThomasCrouzet/icloud-mcp/issues). Include the version and redacted errors. Never post credentials.

## Documentation

The [documentation site](https://thomascrouzet.github.io/icloud-mcp/) has every page, built from the `docs/` folder. Start with one of these:

- [Quickstarts](docs/quickstart.md) and the [setup guide](docs/setup.md)
- [Host integration](docs/agent-hosts.md): configuration, permissions, and tools
- [Security implementation](docs/security.md) and [architecture](docs/architecture.md)
- [FAQ](docs/faq.md), [French page](docs/fr.md), and [changelog](CHANGELOG.md)

## Contributing and security policy

Read [CONTRIBUTING.md](CONTRIBUTING.md). Run `gofmt`, `make test`, and `make lint` before you open a pull request. Build and test need no iCloud account. The single Go module has 13 direct dependencies. [Architecture](docs/architecture.md#direct-dependencies) gives the reason for each one. Report vulnerabilities privately: see [SECURITY.md](SECURITY.md).

## License

MIT. Copyright (c) 2026 Thomas Crouzet. See [LICENSE](LICENSE) and the [third-party notices](THIRD_PARTY_NOTICES.md). The Calendar tool shape was inspired by [mcp-icloud-calendar](https://github.com/roygabriel/mcp-icloud-calendar) (MIT). The code was rewritten, not copied.

icloud-mcp is an independent project. It is not affiliated with or endorsed by Apple.
