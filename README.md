# icloud-mcp

[![CI status](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/ThomasCrouzet/icloud-mcp/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/ThomasCrouzet/icloud-mcp)](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest)
[![MIT license](https://img.shields.io/github/license/ThomasCrouzet/icloud-mcp)](LICENSE)
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/ThomasCrouzet/icloud-mcp)](https://securityscorecards.dev/viewer/?uri=github.com/ThomasCrouzet/icloud-mcp)
[![Glama](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp/badge)](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/17548/badge)](https://www.bestpractices.dev/projects/17548)

**iCloud MCP server for AI agents.** Calendar, Contacts, Mail, Reminders,
iCloud Drive, and Photos for Hermes Agent, Claude Code, and any MCP client.

`icloud-mcp` is one local program with read-only defaults. Calendar, Contacts,
and Mail work on macOS and Linux. Reminders, iCloud Drive, and Photos need a
Mac. It also works with Codex CLI, Claude Desktop, and any other MCP host that
can start a local stdio server.

![Terminal demo: icloud-mcp prints version v1.9.0, shows the setup options, prints a read-only Hermes Agent configuration block, and lists the eight default Calendar tools](docs/assets/demo/icloud-mcp-demo.svg)

The demo shows real output of a 1.9.0 build on Linux, with placeholder values
and no Apple Account. Read the
[text transcript of the demo](docs/assets/demo/icloud-mcp-demo.txt).

## Why icloud-mcp

- **One Go binary.** There is no Node.js or Python runtime to install. Your
  host starts the program as a local process.
- **Linux works without a Mac.** Calendar, Contacts, and Mail use CalDAV,
  CardDAV, IMAP, and SMTP. They work the same on macOS and Linux.
- **A signed helper app, not UI scripting.** On macOS 14 or later, Reminders,
  iCloud Drive, and Photos go through `IcloudMcpHelper.app`. The app is signed
  with a Developer ID certificate and notarized by Apple.
- **Read-only by default.** With no permission set, the server registers
  eight read-only Calendar tools. The default preset of `icloud-mcp setup`
  adds Contacts reads, for 14 read-only tools. Each kind of change needs its
  own permission, and there are 29 permissions.
- **Releases that you can verify.** Each release asset has a SHA-256 checksum
  and a cosign signature from the release workflow. Starting with the
  release after 1.9.0, each asset also has a GitHub build provenance
  attestation.
- **Recorded evidence.** The
  [decision records](https://thomascrouzet.github.io/icloud-mcp/decisions/0001-recurrence-and-invitations/)
  state what a live iCloud account accepted in each probe. The
  [compatibility matrix](https://thomascrouzet.github.io/icloud-mcp/compatibility-matrix/)
  marks each behavior that is not verified.

## Quick install on a Mac

You need an Apple Account with two-factor authentication and an
[app-specific password](https://support.apple.com/en-us/102654).

```sh
brew install --cask thomascrouzet/tap/icloud-mcp
icloud-mcp setup
```

The first command installs `icloud-mcp` and the helper app. The second command
asks for your Apple Account email and the app-specific password, checks the
credential, and stores the password in the macOS Keychain. The default preset
gives read-only access to Calendar and Contacts.

Then connect your host. Replace the email with your Apple Account email:

```sh
# Hermes Agent: print the block for ~/.hermes/config.yaml, then paste it
icloud-mcp config --host hermes --email you@example.com

# Claude Code: write .mcp.json in the current project
icloud-mcp config --host claude-code --email you@example.com --write
```

Restart the host after the change. Other hosts have their own guide:
[Codex CLI](docs/quickstart/codex.md),
[Claude Desktop](docs/quickstart/claude-desktop.md),
[VS Code](docs/quickstart/vscode.md),
[Zed](docs/quickstart/zed.md),
[Grok Build (formerly Cursor)](docs/quickstart/cursor.md), and
[any other stdio host](docs/quickstart/generic.md).

**Claude Desktop without a terminal:** download the `darwin-arm64` `.mcpb`
file from the
[latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest)
and open it in Claude Desktop. See
[Claude Desktop bundle](#claude-desktop-bundle-mcpb).

**Linux:** Calendar, Contacts, and Mail are supported on amd64 and arm64.
Start at
[Linux or macOS from a release archive](#linux-or-macos-from-a-release-archive).

## How it works

The host starts `icloud-mcp` as a local process and talks to it over stdin and
stdout (stdio). The program calls iCloud with an app-specific password. It does
not use browser automation or private Apple APIs. It has no telemetry.

It is for people who use an MCP host, such as Claude Desktop, Claude Code, or
VS Code, and want that host to work with their own iCloud data. You decide
which data the host can read and which effects it can cause.

Full documentation: <https://thomascrouzet.github.io/icloud-mcp/>

## What you can do

| Domain | How the server reaches it | Platforms | Example request to your host |
|---|---|---|---|
| Calendar | CalDAV | macOS, Linux | "What is on my calendar next week?" "Move my dentist visit to Friday." |
| Contacts | CardDAV | macOS, Linux | "Find the phone number of Alex Martin." |
| Mail | IMAP and SMTP | macOS, Linux | "Show unread messages from this week." "Draft a reply to this message." |
| Reminders | EventKit, through the macOS helper app | macOS 14 or later | "Add a reminder to call the bank." |
| iCloud Drive | The iCloud Drive folder, through the macOS helper app | macOS 14 or later | "Read the file /Reports/q3.txt." |
| Photos | PhotoKit, through the macOS helper app | macOS 14 or later | "List my favorite photos from May." |
| Change notifications | MCP resource subscriptions for a calendar or a mailbox | macOS, Linux | The host learns that a calendar or a mailbox changed. |

Calendar is on by default. Every other domain is optional and off by default.
Every change needs an explicit permission. See
[Features by domain](#features-by-domain) and
[Choose what the server may do](#choose-what-the-server-may-do).

## Requirements

- An Apple Account with two-factor authentication, and an
  [app-specific password](https://support.apple.com/en-us/102654). Never use
  the main Apple Account password.
- An MCP host that can start a local stdio server.
- macOS on Apple Silicon, or Linux on amd64 or arm64. Windows is not
  supported. See [Platform support](#platform-support).
- For Reminders, iCloud Drive, and Photos: macOS 14 or later, and the signed
  release binary with its helper app. These three domains need no Apple
  Account password, but every preset also enables Calendar, which needs one.

## Install

Use one method.

### macOS with Homebrew

```sh
brew install --cask thomascrouzet/tap/icloud-mcp
```

The first install adds the tap. The cask links `icloud-mcp` into the Homebrew
bin directory (`/opt/homebrew/bin/icloud-mcp`) and installs
`IcloudMcpHelper.app` in `/Applications`. To upgrade, run
`brew upgrade --cask icloud-mcp`. To remove it, run
`brew uninstall --cask icloud-mcp`.

### Linux or macOS from a release archive

Download the archive and the checksums, signature, and certificate files for
your platform from the
[latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest).
Verify them, then extract the archive:

```sh
VERSION=v1.9.0          # the release tag you downloaded
PLATFORM=linux-amd64    # or linux-arm64, darwin-arm64
shasum -a 256 -c --ignore-missing "icloud-mcp-$VERSION-checksums.txt"
cosign verify-blob \
  --certificate "icloud-mcp-$VERSION-$PLATFORM.tar.gz.pem" \
  --signature "icloud-mcp-$VERSION-$PLATFORM.tar.gz.sig" \
  --certificate-identity "https://github.com/ThomasCrouzet/icloud-mcp/.github/workflows/ci.yml@refs/tags/$VERSION" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  "icloud-mcp-$VERSION-$PLATFORM.tar.gz"
tar -xzf "icloud-mcp-$VERSION-$PLATFORM.tar.gz"
./icloud-mcp -version
```

Starting with the release after 1.9.0, each archive, each MCPB bundle, and the
checksums file also has a GitHub build provenance attestation. The 1.9.0 assets have no
attestation, so use the checksum and the cosign signature for them. Check a
later download with the GitHub CLI:

```sh
gh attestation verify "icloud-mcp-$VERSION-$PLATFORM.tar.gz" -R ThomasCrouzet/icloud-mcp
```

Use the absolute path of the extracted `icloud-mcp` in your host
configuration. The macOS archive also contains `IcloudMcpHelper.app`. Keep
it next to the binary, or move it to `/Applications`. The macOS binary is
signed with a Developer ID certificate and notarized by Apple.

### From source with go install

Use Go 1.26.0 or later:

```sh
go install github.com/ThomasCrouzet/icloud-mcp/cmd/icloud-mcp@latest
```

A binary that you build serves Calendar, Contacts, and Mail. It cannot use the
release helper app, because the helper accepts only the signed release binary.
For Reminders, iCloud Drive, and Photos, install with Homebrew or from a
release archive.

### Windows

Windows has no release archive and no runtime support claim. The code compiles
for Windows amd64 in CI, and nothing more is tested. If you build it with
`go install`, you use it without support. The
[Windows decision](https://thomascrouzet.github.io/icloud-mcp/decisions/0002-windows-support/)
gives the reasons.

### Claude Desktop bundle (.mcpb)

Download the `.mcpb` file for your platform from the
[latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest).
Open it in Claude Desktop. Enter your email, the app-specific password, and
your time zone. Keep "Global read-only" at `true`. Leave "Capability list" and
"Resource scopes" blank.

Installation is verified for Claude Desktop on macOS arm64 only, and the
record covers the `v1.3.3` bundle. Other hosts and newer bundles are not
host-verified. See the
[MCPB guide](https://thomascrouzet.github.io/icloud-mcp/distribution/mcpb/).

## Quick start

<a id="get-started"></a>

This first run takes about two minutes. It gives the host read-only access to
Calendar and Contacts.

1. Create an
   [app-specific password](https://support.apple.com/en-us/102654).
2. Run the setup command. Replace `claude-desktop` with the value for
   [your host](#connect-your-host).

   ```sh
   icloud-mcp setup --host claude-desktop --preset read-only --default-tz Europe/Paris --write
   ```

   The command asks for your Apple Account email and the app-specific
   password. It checks the credential with one read-only Calendar request
   before it saves anything. Then it stores the password, runs a read-only
   diagnostic, and writes the host configuration. The host file contains no
   secret.
3. Quit and reopen the host. Then ask: "Call `icloud_capabilities`, then
   `list_calendars`." The first call must show `readOnly` as true and 14
   tools, or 19 tools if you confirmed an iCloud Mail address during setup.

Without `--write`, the command prints the configuration and you paste it
yourself. For a script, see
[non-interactive setup](https://thomascrouzet.github.io/icloud-mcp/setup/#non-interactive-use).

### Choose a preset

A preset is a named set of permissions. `icloud-mcp setup` and
`icloud-mcp config` take it in `--preset`.

| Preset | What the host can do | Global read-only | Tools on macOS | Tools on Linux |
|---|---|---|---|---|
| `read-only` (default) | Read Calendar and Contacts. Read Mail after you confirm an iCloud Mail address. | On | 14, or 19 with Mail | 14, or 19 with Mail |
| `assistant` | The reads above. Create and update events. On macOS: read and write reminders, read iCloud Drive, read Photos. With Mail: create drafts. | Off | 29, or 36 with Mail | 16, or 23 with Mail |
| `full` | Everything, including each delete and Mail send. | Off | 67 | 42 |
| `custom` | The exact permissions that you name in `--permissions`. | On when no permission grants an effect | Depends | Depends |

`full` grants every effect. Select it only with an explicit decision. Mail
send always needs an exact recipient list. Many Apple Accounts have no iCloud
Mail address, so `read-only` and `assistant` add Mail only after you confirm
the address. See [presets](https://thomascrouzet.github.io/icloud-mcp/setup/#presets).

### Reminders, iCloud Drive, and Photos on a Mac

These domains use the signed helper app, `IcloudMcpHelper.app`. The
`assistant` and `full` presets enable them on macOS. Grant access once, at
the Mac, in your logged-in session:

```sh
icloud-mcp helper authorize    # or one domain: helper authorize reminders|photos|drive
icloud-mcp helper status       # prints each grant and asks for nothing
```

macOS asks for one grant for each domain. No tool call can grant access.
The host must start the server in the logged-in user session of that Mac.
See the [macOS helper guide](https://thomascrouzet.github.io/icloud-mcp/macos-helper/).

### Connect your host

`icloud-mcp setup --host NAME` and `icloud-mcp config --host NAME` print the
exact configuration for one host. With `--write`, they merge the `icloud`
entry into a JSON host file after a backup with a timestamp.

| Host | `--host` value | Configuration file | Guide |
|---|---|---|---|
| Claude Desktop | `claude-desktop` | `claude_desktop_config.json` | [Claude Desktop quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/claude-desktop/) |
| Claude Code | `claude-code` | `.mcp.json` at the project root | [Claude Code quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/claude-code/) |
| VS Code | `vscode` | `~/.copilot/mcp-config.json` | [VS Code quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/vscode/) |
| Grok Build (formerly Cursor) | `cursor` | `.cursor/mcp.json` at the project root | [Grok Build quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/cursor/) |
| Zed | `zed` | `~/.config/zed/settings.json` | [Zed quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/zed/) |
| Codex CLI | `codex` | `~/.codex/config.toml` | [Codex CLI quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/codex/) |
| Hermes Agent | `hermes` | `~/.hermes/config.yaml` | [Hermes Agent quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/hermes/) |
| Any other stdio host | `generic` | None | [Generic stdio quickstart](https://thomascrouzet.github.io/icloud-mcp/quickstart/generic/) |

For Codex CLI and Hermes Agent, the command prints the block and you paste
it. `--write` does not edit a TOML or YAML file.

### Configure a host by hand

You can also write the entry yourself. This example gives Claude Desktop
read-only Calendar access. Put the Apple Account email and the app-specific
password in two files. Each file must be a regular file of at most 4 KiB with
mode `0600` or stricter. Use absolute paths: the server does not expand `~`.

```json
{
  "mcpServers": {
    "icloud": {
      "command": "/opt/homebrew/bin/icloud-mcp",
      "env": {
        "ICLOUD_EMAIL": "file:///Users/you/.config/icloud-mcp/email",
        "ICLOUD_PASSWORD": "file:///Users/you/.config/icloud-mcp/password",
        "ICLOUD_MCP_READ_ONLY": "true",
        "ICLOUD_MCP_PERMISSIONS": "calendar.read",
        "ICLOUD_MCP_DEFAULT_TZ": "Europe/Paris"
      }
    }
  }
}
```

This entry registers eight tools. Complete files are in
[examples/profiles](examples/profiles), for example
[calendar-read-only.json](examples/profiles/calendar-read-only.json),
[assistant.json](examples/profiles/assistant.json), and
[full.json](examples/profiles/full.json). For all profiles, see
[MCP host integration](https://thomascrouzet.github.io/icloud-mcp/agent-hosts/).

## Features by domain

The server registers at most 67 tools. Each list below gives the complete
set for one domain. The tools that a host sees depend on your permissions.

### Calendar

Platforms: macOS and Linux. Protocol: CalDAV. 13 tools.

- Read: list calendars, search events, get one event, and find free slots.
  `find_free_slots` never returns the details of a busy event.
- Sync: `get_calendar_changes` returns the events that changed or were
  deleted since a sync token.
- Write: create, update, and delete events. An event can have alarms, a
  recurrence rule, a structured location, and an availability value.
- Calendars: create, update, and delete a calendar. A delete needs the exact
  calendar name as confirmation. With `delete_events=true`, it also deletes
  every event in the calendar.
- Local checks: `validate_event` and `calendar_capabilities` use no network.
- Not available: replies to invitations. iCloud Mail accepts an external
  invitation, but CalDAV does not record it and sends no reply (decision 0005).

Details: [CalDAV compatibility](https://thomascrouzet.github.io/icloud-mcp/caldav-compatibility/).

### Contacts

Platforms: macOS and Linux. Protocol: CardDAV. 12 tools.

- Read: list address books, search contacts, and get one contact.
- Sync: `get_contact_changes` returns the contacts that changed since a sync
  token.
- Write: create, update, and delete contacts. The fields include related
  names, custom dates, social profiles, the nickname, the job title, a note,
  and a JPEG or PNG photo.
- Groups: list, get, create, update, and delete contact groups.
  `search_contacts` takes a group filter.

Details: [CardDAV compatibility](https://thomascrouzet.github.io/icloud-mcp/carddav-compatibility/).

### Mail

Platforms: macOS and Linux. Protocols: IMAP and SMTP. 16 tools.

- Read: list mailboxes, search messages, get one message, get the thread of
  a message, read an attachment, and read the storage quota.
- Organize: set flags, move a message, and move a message to Trash.
- Mailboxes: create, rename, and delete a mailbox. A delete needs an empty
  mailbox and the exact name as confirmation.
- Drafts: stage an attachment and create a draft.
- Send: send a message or a reply, only to the recipients that you list in
  `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS`.

Details: [Mail compatibility](https://thomascrouzet.github.io/icloud-mcp/mail-compatibility/).

### Reminders

Platform: macOS 14 or later, through the helper app. 9 tools.

- Read: list the Reminders lists, search reminders, and get one reminder.
- Write: create, update, and delete reminders. A reminder can have alarms, a
  recurrence rule, a location, and a completion date.
- Lists: create, update, and delete a list. A delete needs the exact title
  as confirmation.
- Not available: subtasks, tags, sections, smart lists, flags, and images.

Details: [Reminders](https://thomascrouzet.github.io/icloud-mcp/reminders/).

### iCloud Drive

Platform: macOS 14 or later, through the helper app. 9 tools.

- Read: list a folder, get the metadata of an item, read a text file, and
  download an item that is in iCloud only.
- Write: create a folder, write a file, move or rename an item, and remove
  the local copy of an item.
- Delete: move an item to the Trash after an exact name confirmation.
- Limits: a text read returns at most 256 KiB, a file above 4 MiB is refused,
  and a write carries at most 256 KiB. A path cannot leave the iCloud Drive folder or go through a
  symbolic link.
- Not available: public share links.

Details: [iCloud Drive](https://thomascrouzet.github.io/icloud-mcp/drive/).

### Photos

Platform: macOS 14 or later, through the helper app. 7 tools.

- Read: list albums, search photos by date range, album, media type, and
  favorite flag, get the metadata of a photo, and export one downscaled JPEG
  of at most 128 KiB.
- Write: set the favorite or hidden flag, create an album, and add a photo
  to an album.
- Privacy: an answer contains a location only when the call asks for it. The
  helper never downloads a full original.
- Not available: search by person, scene, or text; caption, keyword, and
  rating edits; import; delete.

Details: [Photos](https://thomascrouzet.github.io/icloud-mcp/photos/).

### Change notifications

Platforms: macOS and Linux. Off by default. No added tool.

With `ICLOUD_MCP_ENABLE_WATCHER=true`, a host can subscribe to one calendar
(`icloud://calendar/<path>`) or one mailbox (`icloud://mail/<mailbox>`). The
server then reports that the collection changed. The report carries the
resource URI only. The host reads the change with the usual read tools. One
server process watches at most four collections. Not every host supports
MCP resource subscriptions.

Details: [Change notifications](https://thomascrouzet.github.io/icloud-mcp/change-notifications/).

### Prompts and agent skill

The server offers five MCP prompts: `daily_brief`, `plan_week`,
`triage_inbox`, `schedule_meeting`, and `capture_task`. A host lists a prompt
only when each tool that the prompt needs is enabled. The repository also
has an Agent Skill file in [skills/icloud-mcp](skills/icloud-mcp/SKILL.md).
See [Prompts](https://thomascrouzet.github.io/icloud-mcp/prompts/) and
[Agent skill](https://thomascrouzet.github.io/icloud-mcp/agent-skill/).

## Choose what the server may do

<a id="configuration"></a>

The rules are short:

- **Reads are the default.** No switch, flag, or missing setting grants an
  effect.
- **One permission for each kind of effect.** You name each permission in
  `ICLOUD_MCP_PERMISSIONS`, a comma-separated list. There are 29 permissions.
- **A disabled tool does not exist for the host.** The server does not put it
  in the tool list.
- **A wrong setting stops the server.** An unknown permission or a bad value
  is an error at start, before any network access.

<a id="mcp-tools"></a>

The server registers **8 tools with the default read-only profile**, including
`icloud_capabilities`. It registers **67 when explicit permissions and domain gates enable every capability**.
`icloud_capabilities` is always present. It shows the enabled domains and
tools, and it makes no account request.

| Permission | Tools or effect that it adds | Resource scope |
|---|---|---|
| `calendar.read` | `list_calendars`, `search_events`, `get_event`, `get_calendar_changes`, `find_free_slots`, `validate_event`, `calendar_capabilities` | Yes |
| `calendar.write` | `create_event`, `update_event` | Yes |
| `calendar.delete` | `delete_event` | Yes |
| `calendar.schedule` | No tool. Allows changes to events that have attendees. Needs `calendar.write` or `calendar.delete` | No |
| `calendar.collections` | `create_calendar`, `update_calendar`. Needs `calendar.read`; `calendar.write` does not imply it | No |
| `calendar.collections.delete` | `delete_calendar`. Needs `calendar.read`; `calendar.delete` does not imply it | No |
| `contacts.read` | `list_address_books`, `search_contacts`, `get_contact`, `get_contact_changes`, `list_contact_groups`, `get_contact_group` | Yes |
| `contacts.write` | `create_contact`, `update_contact`, `create_contact_group`, `update_contact_group` | Yes |
| `contacts.delete` | `delete_contact`, `delete_contact_group` | Yes |
| `mail.read` | `list_mailboxes`, `search_messages`, `get_message`, `get_thread`, `get_mail_quota` | Yes |
| `mail.mutate` | `set_message_flags`, `move_message` | Yes |
| `mail.trash` | `trash_message` | No |
| `mail.send` | `send_message`, and `reply_message` when `mail.read` is also set. Needs `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` | No |
| `mail.archive` | No tool. Saves a copy of a sent message in the Sent mailbox. Needs `mail.send` | Yes |
| `mail.attachments.read` | `get_attachment`. Needs `mail.read` | No |
| `mail.attachments.send` | No tool. Allows attachments on a sent message. Needs `mail.read` and `mail.send` | No |
| `mail.drafts` | `stage_attachment`, `create_draft`. Needs `mail.read` | No |
| `mail.mailboxes.write` | `create_mailbox`, `rename_mailbox`. Needs `mail.read` | Yes |
| `mail.mailboxes.delete` | `delete_mailbox`. Needs `mail.read` | Yes |
| `reminders.read` | `list_reminder_lists`, `search_reminders`, `get_reminder` | Yes |
| `reminders.write` | `create_reminder`, `update_reminder` | Yes |
| `reminders.delete` | `delete_reminder` | Yes |
| `reminders.lists` | `create_reminder_list`, `update_reminder_list`. Needs `reminders.read`; `reminders.write` does not imply it | Yes |
| `reminders.lists.delete` | `delete_reminder_list`. Needs `reminders.read`; `reminders.delete` does not imply it | Yes |
| `drive.read` | `list_drive_items`, `get_drive_item`, `read_drive_file`, `download_drive_item` | Yes |
| `drive.write` | `create_drive_folder`, `write_drive_file`, `move_drive_item`, `evict_drive_item`. Needs `drive.read` | Yes |
| `drive.delete` | `delete_drive_item`. Needs `drive.read` | Yes |
| `photos.read` | `list_photo_albums`, `search_photos`, `get_photo_metadata`, `export_photo_jpeg` | Yes |
| `photos.write` | `update_photo`, `create_photo_album`, `add_photos_to_album`. Needs `photos.read` | Yes |

A permission is not sufficient for an optional domain. The domain switch must
also be on: `ICLOUD_MCP_ENABLE_CONTACTS`, `ICLOUD_MCP_ENABLE_MAIL`,
`ICLOUD_MCP_ENABLE_REMINDERS`, `ICLOUD_MCP_ENABLE_DRIVE`, or
`ICLOUD_MCP_ENABLE_PHOTOS`. A preset sets the switches for you.

Three more controls limit the permissions:

- **Global read-only.** `ICLOUD_MCP_READ_ONLY=true` removes every tool that
  changes or sends something. It never enables a disabled domain.
- **Resource scopes.** `ICLOUD_MCP_RESOURCE_SCOPES` limits one permission to
  named resources, for example `calendar.write=/path/to/calendar/`. The
  "Resource scope" column shows the names that you can use as a scope
  action. The other permissions have no scope action of their own. The
  values are calendar paths, address book identifiers or names, mailbox
  names, Reminders list identifiers, iCloud Drive folder paths, and Photos
  album identifiers. A scope limits a permission. It never grants one.
- **Confirmation.** `ICLOUD_MCP_CONFIRM_EFFECTS` set to `destructive` or
  `all` makes the server ask you, through the host, before an effect. A host
  that cannot ask gets an error, and the effect does not run.

Tool errors carry a JSON `code`. See the
[tool inventory](https://thomascrouzet.github.io/icloud-mcp/architecture/#tool-inventory),
the [error codes](https://thomascrouzet.github.io/icloud-mcp/error-codes/), and
the [effect confirmation rules](https://thomascrouzet.github.io/icloud-mcp/agent-hosts/#effect-confirmation).

### Configuration reference

The binary reads exactly **23 product environment variables** from its process
environment. It does not read `.env` files. [`.env.example`](.env.example)
lists them. Restart the process after a change.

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
| `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` | None | Exact recipient addresses; needed to send. The value `*` allows any recipient and logs a warning |
| `ICLOUD_MCP_ENABLE_REMINDERS` | `false` | Enable Reminders on macOS 14 or later |
| `ICLOUD_MCP_ENABLE_DRIVE` | `false` | Enable iCloud Drive on macOS 14 or later |
| `ICLOUD_MCP_ENABLE_PHOTOS` | `false` | Enable Photos on macOS 14 or later |
| `ICLOUD_MCP_HELPER` | None | Optional absolute path of the macOS helper app, `IcloudMcpHelper.app`; the server also searches its own folder, `/Applications`, and `~/Applications` |
| `ICLOUD_MCP_DRAFTS_MAILBOX` | None | Drafts mailbox for `create_draft`; set `Drafts` for iCloud |

Booleans accept only unset, `0`, `false`, `1`, and `true`. Pass every value as
a string, including booleans in YAML. See the
[full configuration reference](https://thomascrouzet.github.io/icloud-mcp/agent-hosts/#configuration-reference)
for time rules and examples.

## Privacy and security

<a id="security-summary"></a>

- **No telemetry.** The server has no telemetry or crash reporting. It writes
  logs and change audit records to stderr. Your host controls retention.
- **Fixed destinations.** Calendar and Contacts use iCloud hosts on port 443.
  Mail uses `imap.mail.me.com:993` and `smtp.mail.me.com:587`. TLS 1.2 or
  later is required. The server ignores proxy settings for Calendar and
  Contacts.
- **The password can stay out of the host file.** `icloud-mcp setup` stores it
  in the macOS Keychain, in the Linux Secret Service, or in a file with mode
  `0600`. The host configuration names the store only.
- **Secrets stay out of output.** The server removes your email and passwords
  from errors, results, and logs.
- **The helper app is a separate boundary.** For Reminders, iCloud Drive,
  and Photos, the server makes no network connection: the helper reads them
  on your Mac. The helper accepts only the signed `icloud-mcp`
  binary, and the server accepts only the signed helper. The macOS grant
  belongs to the helper. To remove the access, use System Settings, Privacy
  and Security.
- **Your host sees your data.** Results go to the MCP host and its model. Their
  policies govern what happens next.
- **Remote text is untrusted.** A message, an event, a file, or an album title
  can contain instructions that try to steer the model. Assume a manipulated
  host can call every enabled tool. Start read-only, and enable only what you
  need.
- **One process shares all credentials.** For stronger isolation, run separate
  processes with separate accounts.

Read the [threat model and reporting policy](SECURITY.md) and the
[security implementation](https://thomascrouzet.github.io/icloud-mcp/security/).

## Platform support

| Target | Published archive | Native release smoke | Status |
|--------|-------------------|----------------------|--------|
| Linux amd64 | Yes | Ubuntu GitHub-hosted runner | Supported |
| Linux arm64 | Yes | Ubuntu arm64 GitHub-hosted runner | Supported |
| macOS arm64 | Yes | macOS GitHub-hosted arm64 runner | Supported |
| Windows amd64 | No | None | Compile-only, explicit scope decision |

Reminders, iCloud Drive, and Photos exist on macOS only. On Linux and
Windows, the server reports these domains as unavailable. macOS on Intel is
not a release target. See the
[platform support matrix](https://thomascrouzet.github.io/icloud-mcp/platform-support/).

Apple Notes, Find My, Messages, and Home are out of scope.

## Upgrade from 1.5.0 or earlier

- The helper app is now `IcloudMcpHelper.app`. It replaces
  `IcloudMcpReminders.app` and has a new bundle identifier, so macOS asks for
  Reminders access again, one time. Run `icloud-mcp helper authorize reminders`
  and accept the prompt.
- The Homebrew cask removes the old app from `/Applications`. Remove a manual
  copy in `~/Applications` yourself.
- `icloud-mcp reminders authorize` and `ICLOUD_MCP_REMINDERS_HELPER` still
  work for one release and print a deprecation warning.

See the [upgrade steps](https://thomascrouzet.github.io/icloud-mcp/macos-helper/#upgrade-from-icloudmcpremindersapp)
and the [changelog](CHANGELOG.md).

## Troubleshooting

Run `icloud-mcp -doctor` to check your connection. It only reads. It never
creates, changes, or sends anything.

| Symptom | What to do |
|---|---|
| The server stops with `invalid ICLOUD_EMAIL` or `configuration error` | A setting is missing or wrong. Fix it, then restart the host. In Claude Desktop, this is expected until you save the settings. |
| `authentication` error | Create a new app-specific password, then run `icloud-mcp setup` again. Never use the main password. |
| `authorization` error | A permission or a domain switch is missing. Add it, then restart the host. |
| Mail fails but Calendar works | Your network can block IMAP or SMTP. See [Mail network troubleshooting](https://thomascrouzet.github.io/icloud-mcp/mail-network-troubleshooting/). |
| `unavailable` with reason `helper_not_found` | The server cannot find the helper app. See the [macOS helper guide](https://thomascrouzet.github.io/icloud-mcp/macos-helper/#troubleshooting). |
| `unavailable` with reason `not_darwin` | Reminders, iCloud Drive, and Photos need macOS. |

For all other codes, see the
[error codes](https://thomascrouzet.github.io/icloud-mcp/error-codes/). To
report a bug, use [GitHub Issues](https://github.com/ThomasCrouzet/icloud-mcp/issues).
Include the version and redacted errors. Never post credentials.

## Documentation

The [documentation site](https://thomascrouzet.github.io/icloud-mcp/) is built
from the `docs/` folder.

| Guide | Contents |
|---|---|
| [Quickstarts](https://thomascrouzet.github.io/icloud-mcp/quickstart/) | Install to first call, for each host |
| [Setup](https://thomascrouzet.github.io/icloud-mcp/setup/) | The setup command, presets, password stores, host file generator |
| [Host integration](https://thomascrouzet.github.io/icloud-mcp/agent-hosts/) | Profiles, all settings, dates, effect confirmation, health checks |
| [macOS helper](https://thomascrouzet.github.io/icloud-mcp/macos-helper/) | Helper app install, grants, upgrade, limits |
| [Reminders](https://thomascrouzet.github.io/icloud-mcp/reminders/) | Reminders fields, lists, limits |
| [iCloud Drive](https://thomascrouzet.github.io/icloud-mcp/drive/) | Paths, limits, write and conflict rules |
| [Photos](https://thomascrouzet.github.io/icloud-mcp/photos/) | Search, export, scopes, limits |
| [Change notifications](https://thomascrouzet.github.io/icloud-mcp/change-notifications/) | Subscriptions, limits, host support |
| [Prompts](https://thomascrouzet.github.io/icloud-mcp/prompts/) | Daily brief, week plan, inbox triage, meeting, and task prompts |
| [Agent skill](https://thomascrouzet.github.io/icloud-mcp/agent-skill/) | Skill file for hosts that load Agent Skills |
| [Architecture](https://thomascrouzet.github.io/icloud-mcp/architecture/) | Boundaries, tool inventory, limits |
| [Security implementation](https://thomascrouzet.github.io/icloud-mcp/security/) | Allowlists, redaction, helper boundary, audit |
| [Error codes](https://thomascrouzet.github.io/icloud-mcp/error-codes/) | Errors, retry rules, recovery |
| [MCPB bundles](https://thomascrouzet.github.io/icloud-mcp/distribution/mcpb/) | Bundle contents and verification |
| [Testing](https://thomascrouzet.github.io/icloud-mcp/testing/) | Local checks, CI, release verification |
| [Decision records](https://thomascrouzet.github.io/icloud-mcp/decisions/0001-recurrence-and-invitations/) | Recurrence, invitations, Windows scope, deferred features |

Protocol details: [CalDAV](https://thomascrouzet.github.io/icloud-mcp/caldav-compatibility/),
[CardDAV](https://thomascrouzet.github.io/icloud-mcp/carddav-compatibility/),
[Mail](https://thomascrouzet.github.io/icloud-mcp/mail-compatibility/). Version
history: [Changelog](CHANGELOG.md).

## Contributing and security policy

Read [CONTRIBUTING.md](CONTRIBUTING.md). Run `gofmt`, `make test`, and
`make lint` before you open a pull request. Build and test need no iCloud
account. Report vulnerabilities privately: see [SECURITY.md](SECURITY.md).

## License

MIT. Copyright (c) 2026 Thomas Crouzet. See [LICENSE](LICENSE) and the
[third-party notices](THIRD_PARTY_NOTICES.md). The Calendar tool shape was
inspired by
[mcp-icloud-calendar](https://github.com/roygabriel/mcp-icloud-calendar)
(MIT). The code was rewritten, not copied.

icloud-mcp is an independent project. It is not affiliated with or endorsed
by Apple.

<details>
<summary>Direct Go dependencies (13) and why each exists</summary>

The single Go module has **13 direct requirements**. All are runtime
dependencies. [go.mod](go.mod) has the versions.

| Dependency | Purpose |
|---|---|
| `github.com/emersion/go-webdav` | CalDAV primitives; custom discovery and conditional requests preserve iCloud behavior |
| `github.com/emersion/go-ical` | iCalendar parsing and encoding |
| `github.com/mark3labs/mcp-go` | MCP stdio transport, schemas, and JSON-RPC |
| `github.com/teambition/rrule-go` | Bounded recurrence expansion with timezone preservation |
| `golang.org/x/time` | Independent domain rate limiters |
| `golang.org/x/text` | RFC 5051-compatible Unicode collation for local Contacts matching; already present transitively |
| `golang.org/x/sys` | macOS socket peer credentials and process lookup for the macOS helper check; linked into the macOS binary only |
| `github.com/emersion/go-vcard` | vCard 3.0 and 4.0 reads and 3.0 writes |
| `github.com/emersion/go-imap/v2` | IMAP through the narrow `internal/mail/imapadapter` boundary |
| `github.com/emersion/go-message` | MIME parsing and bounded plain-text handling |
| `github.com/emersion/go-smtp` | SMTP submission with STARTTLS |
| `github.com/emersion/go-sasl` | SASL PLAIN authentication after STARTTLS |
| `github.com/santhosh-tekuri/jsonschema/v6` | Names the failed arguments of an input schema refusal, and checks published schemas and actual outputs in tests; the validator already exists transitively through the MCP SDK |

</details>
