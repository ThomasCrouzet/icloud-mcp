# Frequently asked questions

Short answers about ThomasCrouzet/icloud-mcp, the local MCP server for iCloud
Calendar, Contacts, Mail, Reminders, iCloud Drive, and Photos. Each answer
links to the page that has the details.

## Is there an MCP server for iCloud Calendar that works with Claude?

Yes. ThomasCrouzet/icloud-mcp gives Claude Code, Claude Desktop, and any other
MCP host access to iCloud Calendar over CalDAV. The host starts the server as
a local process. The agent can list calendars, search events, and find free
time. It can create, change, or delete an event only after you grant the
matching permission.

Start with the [Claude Code](quickstart/claude-code.md) or
[Claude Desktop](quickstart/claude-desktop.md) quickstart. The
[Calendar page](caldav-compatibility.md#calendar-tools) lists the tools.

## How do I give Claude Code access to my iCloud Reminders?

Use a Mac with macOS 14 or later. Install the server with Homebrew, select a
preset that enables Reminders, and grant access one time at the Mac:

```sh
brew install --cask thomascrouzet/tap/icloud-mcp
icloud-mcp setup --host claude-code --preset assistant --write
icloud-mcp helper authorize reminders
```

The server reads and changes reminders through EventKit, in a signed helper
app. It does not use CalDAV for this domain, because the Apple Reminders
application does not read tasks that a CalDAV client writes. Reminders are
not available on Linux.

The grant is per domain. Reminders, iCloud Drive, and Photos each need their
own macOS prompt, so name `reminders`, `drive`, or `photos` in the command, or
leave the name out to grant all three. See [Reminders](reminders.md) and
[macOS helper](macos-helper.md).

## Can an agent on a Linux server read my iCloud calendar and contacts?

Yes. Calendar, Contacts, and Mail work on Linux amd64 and arm64 without a
Mac. Download the release archive, or use Homebrew on Linux starting with
release v1.15.0 (`brew install --cask thomascrouzet/tap/icloud-mcp`). Then run `icloud-mcp setup`, and paste the block
into the configuration of your host. Setup stores the app-specific password in
the Secret Service when `secret-tool` is installed, or in a file with mode
0600.

See [install from a release archive](quickstart.md#release-archive-linux-or-macos)
and [platform support](platform-support.md). Reminders, iCloud Drive, and
Photos need a Mac.

## Is there a read-only iCloud MCP server?

ThomasCrouzet/icloud-mcp is read-only by default. The default preset of
`icloud-mcp setup` reads Calendar and Contacts and registers no tool that
changes data. Each kind of change needs a named permission, for example
`calendar.write` or `mail.send`. A tool without its permission does not exist
for the host, so the model cannot call it.

`ICLOUD_MCP_READ_ONLY=true` removes every change and send tool, whatever the
permission list says. See [presets](setup.md#presets) and the
[security implementation](security.md#read-only-and-capability-gates).

## Can it search and send my iCloud Mail?

Yes. Mail is optional and works over IMAP and SMTP on macOS and Linux. The
read tools list mailboxes, search messages, and read a message or a thread.
Drafts, flags, moves, and send each need their own permission.

Send has two more conditions. You must grant `mail.send`, and you must list
the permitted recipients in `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS`. The server
never retries a send. See
[Mail tools](mail-compatibility.md#mail-tools) and
[SMTP submission](mail-compatibility.md#smtp-submission).

## Is there an MCP server for iCloud Drive and Photos?

Yes, on a Mac with macOS 14 or later. ThomasCrouzet/icloud-mcp reads and
changes files in the iCloud Drive folder of the Mac. It searches the Photos
library of the Mac, exports a downscaled JPEG of a photo, and imports an image
or a video of at most 1 MiB. Both domains go
through the
signed helper app, with one macOS grant each. The server does not use the
iCloud web interface or a private Apple API.

These domains are not available on Linux. See [iCloud Drive](drive.md) and
[Photos](photos.md).

## How do I connect Hermes Agent to iCloud?

Install the server, then run:

```sh
icloud-mcp setup --host hermes
```

Setup checks the app-specific password, stores it, and prints a block for
`~/.hermes/config.yaml`. Paste the block and restart Hermes Agent. The
[Hermes Agent quickstart](quickstart/hermes.md) shows each step and the first
call.

## How do I use it with Cursor?

Run `icloud-mcp setup --host cursor --write` in the project folder. Setup
writes the server entry to `.cursor/mcp.json`. The Cursor app has the new name
Grok Build, and the steps are not tested under that name. See the
[Grok Build (formerly Cursor) quickstart](quickstart/cursor.md).

VS Code, Zed, Codex CLI, and other hosts each have a page in the
[quickstart index](quickstart.md#choose-your-host).

## Do I need an app-specific password?

Yes, for Calendar, Contacts, and Mail. Create it in your Apple Account
settings. Two-factor authentication must be on. Never give the server the
main password of the Apple Account. You can revoke an app-specific password
at any time, and the main password stays unchanged.

`icloud-mcp setup` stores the password in the macOS Keychain, in the Linux
Secret Service, or in a file with mode 0600. The host configuration names the
store and contains no secret. Reminders, iCloud Drive, and Photos use macOS
grants and no password. See [credential storage](setup.md#credential-storage).

## Which server does this page describe?

This documentation is for
[ThomasCrouzet/icloud-mcp](https://github.com/ThomasCrouzet/icloud-mcp). It is
the one written in Go that ships one binary, speaks stdio, and is listed in
the official MCP Registry as `io.github.ThomasCrouzet/icloud-mcp`. Other
repositories carry the same name and are separate projects. This page speaks
only for that one.

## Which Apple services are out of scope?

This is the one out-of-scope list of the project. Other pages link here. The
server does not support these services:

- Apple Notes. Apple publishes no Notes framework.
  [Decision 0008](decisions/0008-apple-notes-no-go.md) records the other
  reasons.
- Find My and Apple TV. Apple publishes no API for Find My or for the TV app
  data.
  [Decision 0014](decisions/0014-find-my-apple-tv-and-apple-events-no-go.md)
  records these reasons.
- Apple Maps and Apple Music. The license terms of Apple are the reason, not the
  code. Map data must appear with an Apple map, and an MCP tool returns text only.
  The MusicKit terms do not say that an app can give playlist data to an AI model.
  [Decision 0011](decisions/0011-maps-domain.md) and
  [decision 0012](decisions/0012-apple-music-no-go.md) record these reasons.
- Messages, Home, Hide My Email, Keychain passwords, and Health.

The project uses no AppleScript or Apple Events (decision 0014).

## Does it work on Windows?

No. There is no Windows release and no support claim. The code compiles for
Windows in CI, and nothing more is tested. macOS on Intel is not a release
target. See [Windows](quickstart.md#windows).

## Does it send my data to a third party?

Yes, to the AI app that you connect. Every tool result goes to your MCP host,
and the host can send it to an AI model that another company operates. The
policies of the host and of the model provider apply to that data.

The project itself receives nothing. The server has no telemetry and no crash
reporting, and it connects only to fixed iCloud hosts. See the
[privacy policy](privacy.md) and the [security policy](../SECURITY.md).

## Is it affiliated with Apple?

No. ThomasCrouzet/icloud-mcp is an independent open source project under the
MIT license. It is not affiliated with or endorsed by Apple.

iCloud and iCloud Drive are service marks of Apple Inc., registered in the U.S. and
other countries and regions. Apple, Mac, macOS, and Keychain are trademarks of
Apple Inc., registered in the U.S. and other countries and regions.
