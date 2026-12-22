# Listing copy

Ready-to-paste texts for MCP directories, checked against release `1.9.0`.
Paste each text without changes. When a fact changes (tool counts, platforms,
hosts), update this page first.

## Facts for every listing

- Name: `icloud-mcp`. Repository:
  `https://github.com/ThomasCrouzet/icloud-mcp`.
- Documentation: `https://thomascrouzet.github.io/icloud-mcp/`.
- Registry name: `io.github.ThomasCrouzet/icloud-mcp`.
- License: MIT. Language: Go. Transport: stdio.
- Platforms: macOS on Apple Silicon, Linux on amd64 and arm64.
- Logo: [400x400 PNG logo](../assets/brand/logo-400.png). Icon:
  [512x512 PNG icon](../assets/brand/icon-512.png). Social image:
  [1280x640 PNG preview](../assets/brand/social-preview.png).
- Suggested tags: `icloud`, `calendar`, `contacts`, `mail`, `reminders`,
  `icloud-drive`, `photos`, `caldav`, `carddav`, `imap`, `macos`, `linux`, `go`.

## Under 60 characters

iCloud MCP server for AI agents. Read-only by default.

## Under 100 characters

This is the `server.json` description, which the official MCP Registry shows.

iCloud Calendar, Contacts, Mail, plus Reminders, Drive, and Photos on macOS. Read-only by default.

## Under 160 characters

iCloud MCP server for AI agents: Calendar, Contacts, and Mail on macOS and Linux, plus Reminders, iCloud Drive, and Photos on a Mac. Read-only by default.

## Paragraph

icloud-mcp is a local stdio MCP server that gives AI agents access to one
iCloud account. Calendar, Contacts, and Mail use CalDAV, CardDAV, IMAP, and
SMTP on macOS and Linux. On macOS 14 or later, Reminders, iCloud Drive, and
Photos, Maps, and Apple Music go through one signed and notarized helper app.
Maps and Music are off by default, and each sends addresses, search text,
playlist names, or song identifiers to Apple. The server is one Go binary with
no Node.js or Python runtime. It is read-only by default: the default setup
registers 14 read-only Calendar and Contacts tools, and the maximum is 81.
Each capability, each kind of change included, needs one of 32 explicit permissions. It uses an app-specific password, fixed iCloud destinations (Maps
and Music send to Apple, only when you turn them on), and no telemetry. It
works with Hermes Agent, Claude Code, Codex CLI, Claude Desktop, and other
MCP hosts.

## Awesome MCP Servers

Target: a pull request to `punkpeye/awesome-mcp-servers`, section "Workplace &
Productivity". Entries are in alphabetical order by owner. On 2026-12-06, the
line goes between `terjetyl/formvault-mcp` and `timergy-app/timergy`.

This repository keeps ASCII text only. In the line below, replace each token
in braces with the emoji from the legend of that list:

| Token | Legend entry | Code points |
|---|---|---|
| `{go}` | Go codebase (racing car) | U+1F3CE U+FE0F |
| `{cloud}` | Cloud Service | U+2601 U+FE0F |
| `{local}` | Local Service (house) | U+1F3E0 |
| `{macos}` | For macOS (red apple) | U+1F34E |
| `{linux}` | For Linux (penguin) | U+1F427 |

```text
- [ThomasCrouzet/icloud-mcp](https://github.com/ThomasCrouzet/icloud-mcp) [![ThomasCrouzet/icloud-mcp MCP server](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp/badges/score.svg)](https://glama.ai/mcp/servers/ThomasCrouzet/icloud-mcp) {go} {cloud} {local} {macos} {linux} - iCloud Calendar, Contacts and Mail over CalDAV, CardDAV, IMAP and SMTP on macOS and Linux, plus Reminders, iCloud Drive and Photos on macOS through a signed helper app. One Go binary, read-only by default, one permission per effect.
```

The contribution rules of that list need a link from this project to its
Glama listing. The Glama badge at the top of the README is that link. Name it
in the pull request description.

## Glama

Glama indexes the repository. Use this text when the claimed listing accepts a
description:

```text
icloud-mcp is a local stdio MCP server for iCloud. Calendar, Contacts, and Mail work on macOS and Linux over CalDAV, CardDAV, IMAP, and SMTP. On macOS 14 or later, Reminders, iCloud Drive, and Photos work through one signed and notarized helper app. It is one Go binary, read-only by default, with one explicit permission for each kind of change and no telemetry.
```

## Cline MCP Marketplace

Field "Reason for addition" of the issue form in `cline/mcp-marketplace`:

```text
icloud-mcp gives Cline users access to their own iCloud data through one local Go binary: Calendar, Contacts, and Mail on macOS and Linux, plus Reminders, iCloud Drive, and Photos on macOS 14 or later. It is read-only by default, and each kind of change needs an explicit permission, so a user can start with a safe setup. Install is one Homebrew command or one release archive, and `icloud-mcp setup` checks the credential and stores the app-specific password in the macOS Keychain or the Linux Secret Service. `icloud-mcp config --host generic` prints the stdio entry. Release assets have checksums and cosign signatures. The project is MIT licensed, has a documentation site, and is in the official MCP Registry as io.github.ThomasCrouzet/icloud-mcp.
```

The form also asks for the repository URL, the 400x400 PNG logo, and a
confirmation that Cline completed the setup from the README. Do that test
before the submission, and do not confirm it without the test.

## Smithery, mcp.so, and MCP Market

Short description:

```text
iCloud MCP server for AI agents: Calendar, Contacts, and Mail on macOS and Linux, plus Reminders, iCloud Drive, and Photos on a Mac. Read-only by default.
```

Long description:

```text
icloud-mcp connects an MCP host to one iCloud account. It runs on your machine as a stdio server.

Domains:
- Calendar (CalDAV), Contacts (CardDAV), and Mail (IMAP and SMTP) on macOS and Linux.
- Reminders, iCloud Drive, Photos, Maps, and Apple Music on macOS 14 or later, through one signed and notarized helper app. Maps and Music are off by default and send data to Apple.

Safety:
- Read-only by default. The default setup registers 14 read-only Calendar and Contacts tools. The maximum is 81 tools.
- 32 permissions, one for each capability. A tool without its permission is not in the tool list.
- App-specific password only, stored in the macOS Keychain, the Linux Secret Service, or a 0600 file.
- Fixed iCloud destinations (Maps and Music, when turned on, send to Apple), TLS 1.2 or later, no telemetry.

Install:
- macOS: brew install --cask thomascrouzet/tap/icloud-mcp
- Linux (Homebrew, starting with the release after v1.14.0): the same command, binary only.
- Linux and macOS: signed release archives and MCPB bundles.
- Then run: icloud-mcp setup

Hosts: Hermes Agent, Claude Code, Codex CLI, Claude Desktop, VS Code, Zed, Grok Build (formerly Cursor), and any other stdio MCP host. The command icloud-mcp config --host NAME prints the configuration for each host.

Documentation: https://thomascrouzet.github.io/icloud-mcp/
```

For Smithery, publish the MCPB bundle of the release. For mcp.so, choose the
listing type "MCP Server". For MCP Market, the form takes the repository URL
and reads the README.

## Rules

- Use only the facts on this page and in the README. Do not name another
  project, and do not compare.
- Never write "first", "only", or "official Apple". The project has no
  affiliation with Apple.
- Always state that Reminders, iCloud Drive, and Photos need macOS 14 or
  later. Never imply that they work on Linux.
- Use app-specific passwords. Never describe the main Apple Account password.
- Do not claim live iCloud verification for the fixture-only test suite.
- Do not add Notes, Messages, Find My, Keychain, Home, or Apple TV to the scope.
