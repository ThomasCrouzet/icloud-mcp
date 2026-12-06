# Choosing an iCloud MCP server

This page compares ThomasCrouzet/icloud-mcp with other MCP servers that reach
iCloud or the Apple apps, so that you can select the one that fits your setup.

Several repositories have the name `icloud-mcp`. This documentation is for
[ThomasCrouzet/icloud-mcp](https://github.com/ThomasCrouzet/icloud-mcp): the Go
server that an MCP host starts as a local process, with read-only defaults.
Each project below is named with its owner for that reason.

## How to read this page

- Each fact about another project comes from its GitHub README, read on
  2026-12-06. The [sources](#sources) section lists each URL.
- "Not stated" means that the README does not give the information. It does
  not mean that the feature is absent.
- Projects change. Read the README of a project before you select it.
- To correct a fact on this page, open an
  [issue](https://github.com/ThomasCrouzet/icloud-mcp/issues).

## Comparison table

| Server | Transport | Platforms | Domains | Default permissions | Credential storage | Language and install | Signing |
|---|---|---|---|---|---|---|---|
| ThomasCrouzet/icloud-mcp | stdio | macOS arm64, Linux amd64 and arm64 | Calendar, Contacts, Mail. On macOS 14 or later: Reminders, iCloud Drive, Photos | Read-only. Each kind of change needs a named permission | macOS Keychain, Linux Secret Service, or a file with mode 0600 | Go, one binary. Homebrew cask, release archive, `go install`, or `.mcpb` | Each release asset has a SHA-256 checksum and a cosign signature. The macOS binary and helper app are signed with a Developer ID and notarized |
| MrGo2/icloud-mcp | stdio | Local mode: macOS. Cloud mode: any OS | Both modes: Mail, Calendar, Contacts. Local mode only: Reminders, Notes, Messages, Safari | No read-only mode is stated. Tools carry read-only and destructive annotations | Local mode uses no password. Cloud mode: environment or `.env` file. The `.mcpb` bundle uses the macOS Keychain | Node.js 20 or later. npm package `mcp-icloud` through `npx`, or `.mcpb` | Not stated |
| mike-tih/icloud-mcp | stdio, or Streamable HTTP | Python 3.11 or later, or Docker | Calendar, Contacts, Mail | Full access. A setting can switch tool groups off. Tools carry read-only and destructive annotations | `.env` file or environment. In HTTP mode: request headers or HTTP Basic | Python. Git checkout with `uv` or `pip`, `uvx` from the Git URL, or Docker | Not stated |
| epinethrone/icloud-mcp | Local process that the client starts, or a hosted server over HTTPS with OAuth | Server: Python 3.11 or later, or Docker. A Mac helper serves the Mac-only domains | Mail, Calendar, Contacts. Through the Mac helper: Reminders, Notes, iCloud Drive, Maps, Messages, Health, Shortcuts | Changes are available. Outgoing mail waits for approval or goes to Drafts. Invitations to other people are off. `READ_ONLY=true` is an option | macOS Keychain, or an environment file with mode 600 | Python. `uvx icloud-mcp-server`, `pip`, Docker, or `.mcpb` | Not stated |
| eodozzy/icloud-mcp | stdio | Python 3.11 or later. macOS Keychain by default, other keyrings through the `keyring` library | Mail, Calendar, Contacts | Read-only. Changes need `ICLOUD_ENABLE_WRITES=1` and one confirmation for each action | OS keyring. Environment variable as fallback | Python. `pip install icloud-mcp` or `uvx icloud-mcp` | Not stated |
| sjdonado/icloud-headless-mcp | stdio | macOS and Linux (x86_64 and arm64). Needs Chrome or Chromium | Calendar, Contacts search, Mail, Notes, Reminders, iCloud Drive status. Optional Health extension | Changes are available. Deletes, sent mail, note rewrites, and changes that reach other people ask the user first | Environment variables. The server install uses a file with mode 400 that a service account owns | Go. `go install`, or an installer script for a Linux server | Not stated |
| supermemoryai/apple-mcp | Local process that the host starts | macOS | Messages, Notes, Contacts, Mail, Reminders, Calendar, Maps | No read-only mode is stated | Not stated. The README shows no credential setting | TypeScript on Bun. `bunx apple-mcp@latest`, or a `.dxt` file. The repository is archived | Not stated |
| Generic CalDAV or IMAP servers | See the examples below | See the examples below | One protocol for each server | See each project | See each project | See each project | See each project |

Two examples of generic servers, read on the same date:

- [langmail/caldav-mcp](https://github.com/langmail/caldav-mcp) serves the
  events and tasks of a CalDAV account over stdio or Streamable HTTP. It runs
  with `npx caldav-mcp` or a container image, and it takes the URL and the
  credentials from environment variables. Its README lists iCloud as "events
  only". The older address `dominik1001/caldav-mcp` redirects to this
  repository.
- [Wh1isper/mcp-email-server](https://github.com/Wh1isper/mcp-email-server)
  reads, searches, organizes, and sends email through IMAP and SMTP on
  Windows, macOS, and Linux. It runs with `uvx mcp-email-server@latest stdio`
  and serves several accounts. The older address
  `ai-zerolab/mcp-email-server` redirects to this repository.

## When to pick which

### ThomasCrouzet/icloud-mcp

Select it when these points matter to you:

- The first run must change nothing. The default preset reads Calendar and
  Contacts. Each kind of change needs its own permission, and a disabled tool
  does not exist for the host. See [presets](setup.md#presets).
- The agent runs on a Linux server without a Mac. Calendar, Contacts, and Mail
  use CalDAV, CardDAV, IMAP, and SMTP. See
  [platform support](platform-support.md).
- You do not want to install Node.js, Python, or a browser. The server is one
  Go binary.
- You want to verify what you install. See the
  [checksum and signature commands](quickstart.md#release-archive-linux-or-macos).
- You want Reminders, iCloud Drive, or Photos on a Mac through a signed helper
  app, not through UI scripting. See [macOS helper](macos-helper.md).

It is not the correct choice in these cases:

- You need Apple Notes, Messages, Find My, or Home. These are out of scope.
  See [decision 0008](decisions/0008-apple-notes-no-go.md) for Notes.
- You need a hosted server that a web or phone client reaches over HTTP. The
  server speaks stdio only.
- You need Reminders, iCloud Drive, or Photos without a Mac. These domains
  need macOS 14 or later.
- You use Windows or a Mac with an Intel processor. Neither is a release
  target. See [Windows](quickstart.md#windows).
- You need several accounts in one process. One process serves one account.
  See [multiple accounts](agent-hosts.md#multiple-accounts).

### MrGo2/icloud-mcp

Select it when you want Notes, Messages, or Safari on a Mac. Its local mode
drives the macOS apps through AppleScript and needs no app-specific password.
Its cloud mode covers Mail, Calendar, and Contacts on any OS.

### mike-tih/icloud-mcp

Select it when you want one HTTP endpoint for many users. Its server mode is
stateless, takes the credentials of each user in the request, and runs in
Docker or on a container platform. It also sends calendar invitations and
cancellations by email.

### epinethrone/icloud-mcp

Select it when a web or phone client must reach your account. You host the
server behind an HTTPS address, and clients sign in with OAuth. Outgoing mail
waits on an approval page. Its Mac helper adds Notes, Messages, Maps, and
Health, which ThomasCrouzet/icloud-mcp does not cover.

### eodozzy/icloud-mcp

Select it when you want a small Python server for Mail, Calendar, and Contacts
that is read-only until you set one switch. Each endpoint has an override, so
the server also works with other IMAP and CalDAV providers.

### sjdonado/icloud-headless-mcp

Select it when you need Notes or Reminders and have no Mac. It drives the
iCloud web apps in a headless Chrome that stays signed in. Its README states
the cost: a Notes or Reminders call takes 60 to 90 seconds, and a redesign of
the web apps can break these tools.

### supermemoryai/apple-mcp

This project covers Messages, Notes, and Maps on a Mac. The repository is
archived, so it gets no more changes. Many older answers and lists still
recommend it. Check the archive status before you depend on it.

### Generic CalDAV or IMAP servers

Select one when your account is not an iCloud account, or when you need only
one protocol. A generic server does not know the iCloud rules: for example,
iCloud Mail signs in with the mail address, and Apple Reminders does not read
tasks that a CalDAV client writes. See
[tasks over CalDAV](caldav-compatibility.md#tasks-vtodo).

## Sources

Each README below was read on 2026-12-06:

- <https://github.com/MrGo2/icloud-mcp>
- <https://github.com/mike-tih/icloud-mcp>
- <https://github.com/epinethrone/icloud-mcp>
- <https://github.com/eodozzy/icloud-mcp>
- <https://github.com/sjdonado/icloud-headless-mcp>
- <https://github.com/supermemoryai/apple-mcp>
- <https://github.com/langmail/caldav-mcp>
- <https://github.com/Wh1isper/mcp-email-server>

The facts about ThomasCrouzet/icloud-mcp come from this documentation:
[setup](setup.md), [platform support](platform-support.md),
[security](security.md), and the [security policy](../SECURITY.md).

ThomasCrouzet/icloud-mcp is an independent project. It is not affiliated with
or endorsed by Apple, and it has no link to the other projects on this page.
