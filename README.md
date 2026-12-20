# icloud-mcp

**iCloud for AI agents.** Calendar, Contacts, Mail, Reminders, iCloud Drive, and Photos in one local Go binary, read-only by default. Works with Hermes Agent, Claude Code, and any MCP client.

[![CI status](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/ThomasCrouzet/icloud-mcp)](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest)
[![MIT license](https://img.shields.io/github/license/ThomasCrouzet/icloud-mcp)](LICENSE)
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/ThomasCrouzet/icloud-mcp)](https://securityscorecards.dev/viewer/?uri=github.com/ThomasCrouzet/icloud-mcp)

`icloud-mcp` runs as a local stdio process that your MCP host starts. It calls iCloud with an app-specific password. Calendar, Contacts, and Mail work on macOS and Linux; Reminders, iCloud Drive, and Photos need a Mac with macOS 14 or later.

![Simulated chat with an agent that uses icloud-mcp. The agent finds a free evening with search_events and find_free_slots, books a dinner with create_event, adds a reminder with create_reminder, and saves a mail draft with create_draft. It does not send the mail, because the mail.send permission is not granted. Then update_reminder completes the reminder.](docs/assets/demo/icloud-mcp-chat-demo.svg)

*The demo chat is a simulation with fictional data. The tool names and the `mail.send` permission are real; the reminder tools need a Mac.*

**Full documentation: <https://thomascrouzet.github.io/icloud-mcp/>**

## Quick start

<a id="quick-start"></a><a id="get-started"></a>

You need an Apple Account with two-factor authentication and an [app-specific password](https://support.apple.com/en-us/102654). Never use your main Apple Account password.

```sh
# macOS: install the server and the signed helper app
brew install --cask thomascrouzet/tap/icloud-mcp

# Connect your host (valid names: hermes, claude-code, codex, claude-desktop, vscode, zed, cursor)
icloud-mcp setup --host claude-code --write
```

Restart your host, then ask: "Call `icloud_capabilities`, then `list_calendars`." The first call must show `readOnly` as true and 14 tools, or 19 if you confirmed an iCloud Mail address during setup.

Setup stores the password in the macOS Keychain, the Linux Secret Service, or a file with mode `0600`. The host configuration never holds the password. Other install methods (Linux release archives, `go install`, Claude Desktop MCPB, Windows): see [Install methods](docs/quickstart.md#install-methods) and the [setup guide](docs/setup.md).

**Reminders, iCloud Drive, and Photos on a Mac.** Enable them with the `assistant` or `full` preset, then grant access once, in your logged-in session:

```sh
icloud-mcp helper authorize    # or one domain: helper authorize reminders|photos|drive
icloud-mcp helper status       # prints each grant and asks for nothing
```

See the [macOS helper guide](docs/macos-helper.md). Each host has a guide from install to first call: [Hermes Agent](docs/quickstart/hermes.md), [Claude Code](docs/quickstart/claude-code.md), [Codex CLI](docs/quickstart/codex.md), [Claude Desktop](docs/quickstart/claude-desktop.md), [VS Code](docs/quickstart/vscode.md), [Zed](docs/quickstart/zed.md), [Grok Build (formerly Cursor)](docs/quickstart/cursor.md), and [any other stdio host](docs/quickstart/generic.md).

## Why icloud-mcp

- **One Go binary.** There is no Node.js or Python runtime to install.
- **Linux works without a Mac.** Calendar, Contacts, and Mail use CalDAV, CardDAV, IMAP, and SMTP. They work the same on macOS and Linux.
- **A signed helper app, not UI scripting.** Reminders, iCloud Drive, and Photos go through `IcloudMcpHelper.app`, signed with a Developer ID certificate and notarized by Apple. No browser automation, no private Apple API.
- **Read-only by default.** The default preset reads Calendar and Contacts and changes nothing. Each kind of change needs its own permission.
- **Releases that you can verify.** Each archive and each MCPB bundle has a SHA-256 checksum, a cosign signature, and a GitHub build provenance attestation, plus a signed CycloneDX SBOM. See [verify a release](docs/quickstart.md#release-archive-linux-or-macos).
- **Recorded evidence.** The [decision records](docs/decisions/0001-recurrence-and-invitations.md) state what a live iCloud account accepted in each probe. The [compatibility matrix](docs/compatibility-matrix.md) marks each behavior that is not verified.

## What it does

| Domain | Tools | Platforms | Example request to your host |
|---|---|---|---|
| [Calendar](docs/caldav-compatibility.md#calendar-tools) | 13 | macOS, Linux | "What is on my calendar next week?" "Move my dentist visit to Friday." |
| [Contacts](docs/carddav-compatibility.md#contacts-tools) | 12 | macOS, Linux | "Find the phone number of Alex Martin." |
| [Mail](docs/mail-compatibility.md#mail-tools) | 16 | macOS, Linux | "Show unread messages from this week." "Draft a reply to this message." |
| [Reminders](docs/reminders.md) | 9 | macOS 14 or later | "Add a reminder to call the bank." |
| [iCloud Drive](docs/drive.md) | 9 | macOS 14 or later | "Read the file /Reports/q3.txt." |
| [Photos](docs/photos.md) | 7 | macOS 14 or later | "List my favorite photos from May." |
| [Change notifications](docs/change-notifications.md) | None | macOS, Linux | The host learns that a calendar or a mailbox changed. |
| [Prompts](docs/prompts.md) | None | macOS, Linux | Five MCP prompts, listed as commands by hosts that show prompts. |

Calendar uses CalDAV, Contacts CardDAV, and Mail IMAP and SMTP. The Mac-only domains go through the signed helper app. Calendar is on by default; every other domain is optional and off by default, and every change needs an explicit permission. A host lists a prompt only when each tool that the prompt needs is enabled. The repository also has an [Agent Skill file](docs/agent-skill.md) for hosts that load Agent Skills.

## Permissions

<a id="configuration"></a><a id="mcp-tools"></a>

Reads are the default. No switch, flag, or missing setting grants an effect. With no permission set, the server registers **8 read-only tools**, including `icloud_capabilities`. Explicit permissions and domain gates enable up to **67 tools**. A disabled tool does not exist for the host, and a wrong setting stops the server at start, before any network access.

| Preset | What it enables | Tools on macOS | Tools elsewhere |
|---|---|---|---|
| `read-only` (default) | Calendar and Contacts reads, plus Mail read after you confirm an iCloud Mail address | 14 (19 with Mail) | 14 (19 with Mail) |
| `assistant` | The reads above, plus event create and update and Mail drafts; on macOS also Reminders reads and writes, iCloud Drive reads, and Photos reads | 29 (36 with Mail) | 16 (23 with Mail) |
| `full` | Every effect, including each delete and Mail send. Select it only with an explicit decision | 67 | 42 |
| `custom` | The exact permissions you name in `--permissions` | depends | depends |

`ICLOUD_MCP_PERMISSIONS` holds the list of 29 permissions. Three more controls limit them: global read-only (`ICLOUD_MCP_READ_ONLY`), resource scopes (`ICLOUD_MCP_RESOURCE_SCOPES`), and confirmation of effects through the host (`ICLOUD_MCP_CONFIRM_EFFECTS`). Mail send also needs `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS`: a list of exact addresses, or `*` to allow any recipient.

Full references: [presets](docs/setup.md#presets), the [tools of each permission](docs/agent-hosts.md#permissions-and-tools), the [configuration reference and the 23 environment variables](docs/agent-hosts.md#configuration-reference), and [`.env.example`](.env.example).

## Privacy and security

<a id="security-summary"></a>

- **No telemetry.** The server has no telemetry or crash reporting. It writes logs and change audit records to stderr. Your host controls retention.
- **Fixed destinations.** Calendar and Contacts use iCloud hosts on port 443. Mail uses `imap.mail.me.com:993` and `smtp.mail.me.com:587`. TLS 1.2 or later is required.
- **Secrets stay out of the host file and out of output.** The host configuration names the password store only. The server removes your email and passwords from errors, results, and logs.
- **The helper app is a separate boundary.** The helper reads Reminders, iCloud Drive, and Photos on your Mac, with no network connection. The helper and the server accept only each other's release signature.
- **Your host sees your data.** Results go to the MCP host and its model. Their policies govern what happens next. Remote text, such as a message or an event, can contain instructions that try to steer the model. Start read-only, and enable only what you need.
- **One process shares all credentials.** For stronger isolation, run separate processes with separate accounts.

Read the [threat model and reporting policy](SECURITY.md) and the [security implementation](docs/security.md).

## Platform support

| Target | Published archive | Status |
|---|---|---|
| Linux amd64 | Yes | Supported |
| Linux arm64 | Yes | Supported |
| macOS arm64 | Yes | Supported |
| Windows amd64 | No | Compile-only, explicit scope decision |

Reminders, iCloud Drive, and Photos exist on macOS only. macOS on Intel is not a release target. Apple Notes, Find My, Messages, Home, and Apple TV are out of scope. See the [platform support matrix](docs/platform-support.md).

## Troubleshooting

Run `icloud-mcp -doctor` to check your connection. It only reads. It never creates, changes, or sends anything.

Then see [troubleshooting by what you see](docs/quickstart.md#troubleshooting-by-what-you-see), the [error codes](docs/error-codes.md), [Mail network troubleshooting](docs/mail-network-troubleshooting.md), and [macOS helper troubleshooting](docs/macos-helper.md#troubleshooting), including the [one-time Reminders re-authorization when upgrading from 1.5.0 or earlier](docs/macos-helper.md#upgrade-from-icloudmcpremindersapp).

To report a bug, use [GitHub Issues](https://github.com/ThomasCrouzet/icloud-mcp/issues). Include the version and redacted errors. Never post credentials.

## Documentation

The [documentation site](https://thomascrouzet.github.io/icloud-mcp/) is built from the `docs/` folder.

- **Start:** [Quickstarts](docs/quickstart.md), [Setup](docs/setup.md), [Host integration](docs/agent-hosts.md), [FAQ](docs/faq.md), [En français](docs/fr.md)
- **Domains:** [Calendar](docs/caldav-compatibility.md), [Contacts](docs/carddav-compatibility.md), [Mail](docs/mail-compatibility.md), [Reminders](docs/reminders.md), [iCloud Drive](docs/drive.md), [Photos](docs/photos.md), [macOS helper](docs/macos-helper.md), [Change notifications](docs/change-notifications.md), [Prompts](docs/prompts.md), [Agent skill](docs/agent-skill.md)
- **Reference:** [Error codes](docs/error-codes.md), [Platform support](docs/platform-support.md), [Compatibility matrix](docs/compatibility-matrix.md), [MCPB bundles](docs/distribution/mcpb.md), [Architecture](docs/architecture.md), [Security implementation](docs/security.md), [Decision records](docs/decisions/0001-recurrence-and-invitations.md), [Testing](docs/testing.md), [Changelog](CHANGELOG.md)

## Contributing and security policy

Read [CONTRIBUTING.md](CONTRIBUTING.md). Run `gofmt`, `make test`, and `make lint` before you open a pull request. Build and test need no iCloud account. The single Go module has 13 direct dependencies. [Architecture](docs/architecture.md#direct-dependencies) gives the reason for each one. Report vulnerabilities privately: see [SECURITY.md](SECURITY.md).

## License

MIT. Copyright (c) 2026 Thomas Crouzet. See [LICENSE](LICENSE) and the [third-party notices](THIRD_PARTY_NOTICES.md). The Calendar tool shape was inspired by [mcp-icloud-calendar](https://github.com/roygabriel/mcp-icloud-calendar) (MIT). The code was rewritten, not copied.

icloud-mcp is an independent project. It is not affiliated with or endorsed by Apple.
