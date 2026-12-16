# icloud-mcp

**iCloud MCP server for AI agents.** Calendar, Contacts, Mail, Reminders,
iCloud Drive, and Photos for Hermes Agent, Claude Code, and any MCP client.

[![CI status](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/ThomasCrouzet/icloud-mcp)](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest)
[![MIT license](https://img.shields.io/github/license/ThomasCrouzet/icloud-mcp)](LICENSE)
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/ThomasCrouzet/icloud-mcp)](https://securityscorecards.dev/viewer/?uri=github.com/ThomasCrouzet/icloud-mcp)
[![Glama](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp/badge)](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/17548/badge)](https://www.bestpractices.dev/projects/17548)

`icloud-mcp` is one local program with read-only defaults. Your MCP host
starts it as a local process and talks to it over stdin and stdout (stdio).
The program calls iCloud with an app-specific password. Calendar, Contacts,
and Mail work on macOS and Linux. Reminders, iCloud Drive, and Photos need a
Mac.

![Simulated chat with an agent that uses icloud-mcp. The agent finds a free evening with search_events and find_free_slots, books a dinner with create_event, adds a reminder with create_reminder, and saves a mail draft with create_draft. It does not send the mail, because the mail.send permission is not granted. Then update_reminder completes the reminder.](docs/assets/demo/icloud-mcp-chat-demo.svg)

The chat is a simulation with fictional data. The tool names and the
`mail.send` permission are real. The reminder tools need a Mac.

Full documentation: <https://thomascrouzet.github.io/icloud-mcp/>

## Why icloud-mcp

- **One Go binary.** There is no Node.js or Python runtime to install.
- **Linux works without a Mac.** Calendar, Contacts, and Mail use CalDAV,
  CardDAV, IMAP, and SMTP. They work the same on macOS and Linux.
- **A signed helper app, not UI scripting.** On macOS 14 or later, Reminders,
  iCloud Drive, and Photos go through `IcloudMcpHelper.app`. The app is signed
  with a Developer ID certificate and notarized by Apple. The server uses no
  browser automation and no private Apple API.
- **Read-only by default.** The default preset of `icloud-mcp setup` reads
  Calendar and Contacts and changes nothing. Each kind of change needs its
  own permission.
- **Releases that you can verify.** Each archive and each MCPB bundle of a
  current release has a SHA-256 checksum, a cosign signature from the release
  workflow, and a GitHub build provenance attestation. The release also
  carries a signed CycloneDX SBOM of the Go module. Releases before 1.10.0
  have no attestation, and releases before 1.12.1 have no SBOM. See
  [verify a release](docs/quickstart.md#release-archive-linux-or-macos).
- **Recorded evidence.** The
  [decision records](docs/decisions/0001-recurrence-and-invitations.md)
  state what a live iCloud account accepted in each probe. The
  [compatibility matrix](docs/compatibility-matrix.md) marks each behavior
  that is not verified.

## What it does

| Domain | Tools | Reached through | Platforms | Example request to your host |
|---|---|---|---|---|
| [Calendar](docs/caldav-compatibility.md#calendar-tools) | 13 | CalDAV | macOS, Linux | "What is on my calendar next week?" "Move my dentist visit to Friday." |
| [Contacts](docs/carddav-compatibility.md#contacts-tools) | 12 | CardDAV | macOS, Linux | "Find the phone number of Alex Martin." |
| [Mail](docs/mail-compatibility.md#mail-tools) | 16 | IMAP and SMTP | macOS, Linux | "Show unread messages from this week." "Draft a reply to this message." |
| [Reminders](docs/reminders.md) | 9 | EventKit, through the macOS helper app | macOS 14 or later | "Add a reminder to call the bank." |
| [iCloud Drive](docs/drive.md) | 9 | The iCloud Drive folder, through the macOS helper app | macOS 14 or later | "Read the file /Reports/q3.txt." |
| [Photos](docs/photos.md) | 7 | PhotoKit, through the macOS helper app | macOS 14 or later | "List my favorite photos from May." |
| [Change notifications](docs/change-notifications.md) | None | MCP resource subscriptions for a calendar or a mailbox | macOS, Linux | The host learns that a calendar or a mailbox changed. |
| [Prompts](docs/prompts.md) | None | Five MCP prompts: `daily_brief`, `plan_week`, `triage_inbox`, `schedule_meeting`, `capture_task` | macOS, Linux | A host that shows prompts shows each one as a command. |

Calendar is on by default. Every other domain is optional and off by default.
Every change needs an explicit permission. A host lists a prompt only when
each tool that the prompt needs is enabled. The repository also has an
[Agent Skill file](docs/agent-skill.md) for hosts that load Agent Skills.

## Install

<a id="quick-start"></a><a id="get-started"></a>

You need an Apple Account with two-factor authentication and an
[app-specific password](https://support.apple.com/en-us/102654). Never use
the main Apple Account password. On a Mac, use Homebrew:

```sh
brew install --cask thomascrouzet/tap/icloud-mcp
```

The command installs `icloud-mcp` and the helper app, `IcloudMcpHelper.app`.

Other methods:

- **Release archive, Linux or macOS.** Download the archive for
  `linux-amd64`, `linux-arm64`, or `darwin-arm64` from the
  [latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest),
  then [verify and extract it](docs/quickstart.md#release-archive-linux-or-macos).
- **From source.** `go install github.com/ThomasCrouzet/icloud-mcp/cmd/icloud-mcp@latest`
  builds Calendar, Contacts, and Mail.
  [A binary that you build cannot use the helper app](docs/quickstart.md#from-source-with-go-install).
- **Claude Desktop.** Download the `darwin-arm64` `.mcpb` file from the latest
  release and open it in Claude Desktop. Calendar, Contacts, and Mail need no
  terminal. Reminders, iCloud Drive, and Photos need one
  `icloud-mcp helper authorize` run at a terminal. See the
  [MCPB guide](docs/distribution/mcpb.md).
- **Windows.** There is no release archive and no support claim. See
  [Windows](docs/quickstart.md#windows).

All methods, the checksum and signature commands, upgrade, and removal are in
[Install methods](docs/quickstart.md#install-methods).

## Set up and connect

Run the setup command with the name of your host:

```sh
# Hermes Agent: print the block for ~/.hermes/config.yaml
icloud-mcp setup --host hermes

# Claude Code: write .mcp.json in the current folder
icloud-mcp setup --host claude-code --write
```

Setup does three things:

1. It asks for your Apple Account email and the app-specific password, and
   checks them with iCloud.
2. It stores the password in the macOS Keychain, in the Linux Secret Service,
   or in a file with mode `0600`. The host configuration never holds the
   password.
3. It prints the host configuration. The default preset gives read-only
   access to Calendar and Contacts, and to Mail if you confirm an iCloud Mail
   address.

For Hermes Agent, paste the printed block into `~/.hermes/config.yaml`. Setup
does not write a YAML or TOML host file: it prints the file location with the
block. See the [setup guide](docs/setup.md).

Restart the host after the change. Then ask: "Call `icloud_capabilities`,
then `list_calendars`." The first call must show `readOnly` as true and 14
tools, or 19 tools if you confirmed an iCloud Mail address during setup.

**Reminders, iCloud Drive, and Photos on a Mac.** These domains need macOS 14
or later and the signed release binary with its helper app. The `assistant`
and `full` presets enable them. Grant access once, at the Mac, in your
logged-in session:

```sh
icloud-mcp helper authorize    # or one domain: helper authorize reminders|photos|drive
icloud-mcp helper status       # prints each grant and asks for nothing
```

See the [macOS helper guide](docs/macos-helper.md).

**Other commands.** The subcommands are `setup`, `config`, `helper`, and
`reminders`. With no subcommand, the binary serves MCP on stdio. The checks
are flags: `icloud-mcp -doctor` and `icloud-mcp -version`. Any other first
argument prints the valid forms and exits with status 2.

To print a host block again without a new credential, run
`icloud-mcp config --host hermes --email you@example.com`. This command does
not reuse your setup answers: the preset is `read-only` unless you set
`--preset`, Mail needs `--mail-address`, and a password store that is not the
platform default needs `--credential-source`.

Each host has a guide from install to first call:
[Hermes Agent](docs/quickstart/hermes.md), [Claude Code](docs/quickstart/claude-code.md),
[Codex CLI](docs/quickstart/codex.md), [Claude Desktop](docs/quickstart/claude-desktop.md),
[VS Code](docs/quickstart/vscode.md), [Zed](docs/quickstart/zed.md),
[Grok Build (formerly Cursor)](docs/quickstart/cursor.md), and
[any other stdio host](docs/quickstart/generic.md). The
[quickstart index](docs/quickstart.md#choose-your-host) lists the `--host`
value and the configuration file of each host. To write the entry by hand,
see [host configuration](docs/agent-hosts.md#host-configuration) and the
files in [examples/profiles](examples/profiles).

## Permissions

<a id="configuration"></a><a id="mcp-tools"></a>

Reads are the default. No switch, flag, or missing setting grants an effect.
With no permission set, the server registers
**8 tools with the default read-only profile**, including
`icloud_capabilities`. It registers
**67 when explicit permissions and domain gates enable every capability**.
Of these, 25 belong to Reminders, iCloud Drive, and Photos and work on macOS
only: on another platform, each of their calls returns `unavailable`. A
disabled tool does not exist for the host. A wrong setting stops the server
at start, before any network access.

A preset is a named set of permissions. `icloud-mcp setup` and
`icloud-mcp config` take it in `--preset`:

- `read-only` (default): read Calendar and Contacts, and Mail after you
  confirm an iCloud Mail address. 14 tools, or 19 with Mail.
- `assistant`: the reads above, plus event create and update and, with
  Mail, draft creation. On macOS, it adds Reminders reads and writes, iCloud
  Drive reads, and Photos reads. 29 tools on macOS and 16 elsewhere, or 36
  and 23 with Mail.
- `full`: every effect, including each delete and Mail send. 67 tools on
  macOS and 42 elsewhere, because the preset leaves out the Mac-only domains
  there. Select it only with an explicit decision.
- `custom`: the exact permissions that you name in `--permissions`.

`ICLOUD_MCP_PERMISSIONS` holds the list. There are 29 permissions:

| Domain | Permissions |
|---|---|
| Calendar | `calendar.read`, `calendar.write`, `calendar.delete`, `calendar.schedule`, `calendar.collections`, `calendar.collections.delete` |
| Contacts | `contacts.read`, `contacts.write`, `contacts.delete` |
| Mail | `mail.read`, `mail.mutate`, `mail.trash`, `mail.send`, `mail.archive`, `mail.attachments.read`, `mail.attachments.send`, `mail.drafts`, `mail.mailboxes.write`, `mail.mailboxes.delete` |
| Reminders | `reminders.read`, `reminders.write`, `reminders.delete`, `reminders.lists`, `reminders.lists.delete` |
| iCloud Drive | `drive.read`, `drive.write`, `drive.delete` |
| Photos | `photos.read`, `photos.write` |

Three more controls limit the permissions: global read-only
(`ICLOUD_MCP_READ_ONLY`), resource scopes (`ICLOUD_MCP_RESOURCE_SCOPES`), and
confirmation of effects through the host (`ICLOUD_MCP_CONFIRM_EFFECTS`). Mail
send also needs `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS`: a list of exact
addresses, or `*` to allow any recipient. See
[presets](docs/setup.md#presets), the
[tools of each permission](docs/agent-hosts.md#permissions-and-tools), and the
[configuration reference](docs/agent-hosts.md#configuration-reference).

<details>
<summary>Environment variables (23)</summary>

The binary reads exactly **23 product environment variables** from its process
environment. It does not read `.env` files. [`.env.example`](.env.example)
lists them. Restart the process after a change. Pass every value as a string.

| Variable | Default | Purpose |
|---|---|---|
| `ICLOUD_EMAIL` | None | Calendar and Contacts identity; supports `file://` |
| `ICLOUD_MCP_CREDENTIAL_SOURCE` | None | Where the server reads the app-specific password: `keychain`, `secret-service`, or `file:PATH`. Needs `ICLOUD_EMAIL`; never combined with `ICLOUD_PASSWORD` |
| `ICLOUD_PASSWORD` | None | App-specific password; supports `file://` |
| `ICLOUD_MCP_READ_ONLY` | `false` | Remove every change and send tool |
| `ICLOUD_MCP_PERMISSIONS` | Reads only | Comma-separated permission list |
| `ICLOUD_MCP_CONFIRM_EFFECTS` | `off` | Opt-in user confirmation of effects: `off`, `destructive`, or `all` |
| `ICLOUD_MCP_RESOURCE_SCOPES` | All resources | Per-action resource allowlists |
| `ICLOUD_MCP_LOG_LEVEL` | `info` | Log level on stderr |
| `ICLOUD_MCP_DEFAULT_TZ` | `UTC` | IANA time zone for times without an offset |
| `ICLOUD_MCP_ENABLE_CONTACTS` | `false` | Enable Contacts reads |
| `ICLOUD_MCP_ENABLE_MAIL` | `false` | Enable Mail reads |
| `ICLOUD_MCP_ENABLE_WATCHER` | `false` | Opt-in change notifications: resource subscriptions that report a changed calendar or mailbox, URI only; needs Calendar or Mail reads |
| `ICLOUD_MAIL_ADDRESS` | None | Full iCloud Mail address; needed when Mail is on |
| `ICLOUD_MAIL_FROM` | `ICLOUD_MAIL_ADDRESS` | Sender address, for example an iCloud+ custom domain |
| `ICLOUD_MAIL_PASSWORD` | `ICLOUD_PASSWORD` | Separate Mail app-specific password |
| `ICLOUD_MCP_ENABLE_MAIL_WRITE` | `false` | Compatibility gate; `mail.mutate` or `mail.trash` is still needed |
| `ICLOUD_MCP_ENABLE_MAIL_SEND` | `false` | Compatibility gate; `mail.send` is still needed |
| `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` | None | Needed to send: a list of exact recipient addresses, or `*`, which allows any recipient and logs a warning |
| `ICLOUD_MCP_ENABLE_REMINDERS` | `false` | Enable Reminders on macOS 14 or later |
| `ICLOUD_MCP_ENABLE_DRIVE` | `false` | Enable iCloud Drive on macOS 14 or later |
| `ICLOUD_MCP_ENABLE_PHOTOS` | `false` | Enable Photos on macOS 14 or later |
| `ICLOUD_MCP_HELPER` | None | Optional absolute path of the macOS helper app, `IcloudMcpHelper.app`; the server also searches its own folder, `/Applications`, and `~/Applications` |
| `ICLOUD_MCP_DRAFTS_MAILBOX` | None | Drafts mailbox for `create_draft`; set `Drafts` for iCloud |

</details>

## Privacy and security

<a id="security-summary"></a>

- **No telemetry.** The server has no telemetry or crash reporting. It writes
  logs and change audit records to stderr. Your host controls retention.
- **Fixed destinations.** Calendar and Contacts use iCloud hosts on port 443.
  Mail uses `imap.mail.me.com:993` and `smtp.mail.me.com:587`. TLS 1.2 or
  later is required.
- **Secrets stay out of the host file and out of output.** The host
  configuration names the password store only. The server removes your email
  and passwords from errors, results, and logs.
- **The helper app is a separate boundary.** The helper reads Reminders,
  iCloud Drive, and Photos on your Mac, with no network connection. The
  helper and the server accept only each other's release signature.
- **Your host sees your data.** Results go to the MCP host and its model.
  Their policies govern what happens next. Remote text, such as a message or
  an event, can contain instructions that try to steer the model. Start
  read-only, and enable only what you need.
- **One process shares all credentials.** For stronger isolation, run
  separate processes with separate accounts.

Read the [threat model and reporting policy](SECURITY.md) and the
[security implementation](docs/security.md).

## Platform support

| Target | Published archive | Native release smoke | Status |
|--------|-------------------|----------------------|--------|
| Linux amd64 | Yes | Ubuntu GitHub-hosted runner | Supported |
| Linux arm64 | Yes | Ubuntu arm64 GitHub-hosted runner | Supported |
| macOS arm64 | Yes | macOS GitHub-hosted arm64 runner | Supported |
| Windows amd64 | No | None | Compile-only, explicit scope decision |

Reminders, iCloud Drive, and Photos exist on macOS only. macOS on Intel is
not a release target. Apple Notes, Find My, Messages, Home, and Apple TV are
out of scope. See the [platform support matrix](docs/platform-support.md).

## Troubleshooting

Run `icloud-mcp -doctor` to check your connection. It only reads. It never
creates, changes, or sends anything.

Then see
[troubleshooting by what you see](docs/quickstart.md#troubleshooting-by-what-you-see),
the [error codes](docs/error-codes.md),
[Mail network troubleshooting](docs/mail-network-troubleshooting.md), and
[macOS helper troubleshooting](docs/macos-helper.md#troubleshooting).

If you upgrade from 1.5.0 or earlier, macOS asks for Reminders access again,
one time, because the helper app has a new name. Run
`icloud-mcp helper authorize reminders`. See the
[upgrade steps](docs/macos-helper.md#upgrade-from-icloudmcpremindersapp).

To report a bug, use
[GitHub Issues](https://github.com/ThomasCrouzet/icloud-mcp/issues). Include
the version and redacted errors. Never post credentials.

## Documentation

The [documentation site](https://thomascrouzet.github.io/icloud-mcp/) is built
from the `docs/` folder.

- **Start:** [Quickstarts](docs/quickstart.md), [Setup](docs/setup.md),
  [Host integration](docs/agent-hosts.md), [FAQ](docs/faq.md),
  [En francais](docs/fr.md)
- **Domains:** [Calendar](docs/caldav-compatibility.md),
  [Contacts](docs/carddav-compatibility.md),
  [Mail](docs/mail-compatibility.md), [Reminders](docs/reminders.md),
  [iCloud Drive](docs/drive.md), [Photos](docs/photos.md),
  [macOS helper](docs/macos-helper.md),
  [Change notifications](docs/change-notifications.md),
  [Prompts](docs/prompts.md), [Agent skill](docs/agent-skill.md)
- **Reference:** [Error codes](docs/error-codes.md),
  [Platform support](docs/platform-support.md),
  [Compatibility matrix](docs/compatibility-matrix.md),
  [MCPB bundles](docs/distribution/mcpb.md),
  [Architecture](docs/architecture.md),
  [Security implementation](docs/security.md),
  [Decision records](docs/decisions/0001-recurrence-and-invitations.md),
  [Testing](docs/testing.md), [Changelog](CHANGELOG.md)

## Contributing and security policy

Read [CONTRIBUTING.md](CONTRIBUTING.md). Run `gofmt`, `make test`, and
`make lint` before you open a pull request. Build and test need no iCloud
account. The single Go module has 13 direct dependencies.
[Architecture](docs/architecture.md#direct-dependencies) gives the reason for
each one. Report vulnerabilities privately: see [SECURITY.md](SECURITY.md).

## License

MIT. Copyright (c) 2026 Thomas Crouzet. See [LICENSE](LICENSE) and the
[third-party notices](THIRD_PARTY_NOTICES.md). The Calendar tool shape was
inspired by
[mcp-icloud-calendar](https://github.com/roygabriel/mcp-icloud-calendar)
(MIT). The code was rewritten, not copied.

icloud-mcp is an independent project. It is not affiliated with or endorsed
by Apple.
