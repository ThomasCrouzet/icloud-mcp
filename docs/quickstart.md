# Quickstarts

One page for each MCP host: install the server, create the credential, write the
exact host block, and make the first call. A host page takes about three minutes
from the download to the first answer.

## Choose your host

| Host | `--host` value | Configuration file | Page |
|---|---|---|---|
| Claude Code | `claude-code` | `.mcp.json` at the project root | [Claude Code](quickstart/claude-code.md) |
| Claude Desktop | `claude-desktop` | `claude_desktop_config.json` | [Claude Desktop](quickstart/claude-desktop.md) |
| Hermes Agent | `hermes` | `~/.hermes/config.yaml` | [Hermes Agent](quickstart/hermes.md) |
| Codex CLI | `codex` | `~/.codex/config.toml` | [Codex CLI](quickstart/codex.md) |
| Grok Build (formerly Cursor) | `cursor` | `.cursor/mcp.json` | [Grok Build](quickstart/cursor.md) |
| VS Code | `vscode` | `~/.copilot/mcp-config.json` | [VS Code](quickstart/vscode.md) |
| Zed | `zed` | `~/.config/zed/settings.json` | [Zed](quickstart/zed.md) |
| Any other stdio host | `generic` | none | [Any stdio host](quickstart/generic.md) |

Every page uses the same three commands. Only the `--host` value changes.

## Install methods

Use one method. Each method needs an Apple Account with two-factor
authentication, and an app-specific password. See
[support.apple.com/102654](https://support.apple.com/102654).

### Homebrew, macOS arm64 and Linux

```bash
brew install --cask thomascrouzet/tap/icloud-mcp
```

The first install adds the tap. On macOS, the cask links `icloud-mcp` into
`/opt/homebrew/bin` and installs the macOS helper, `IcloudMcpHelper.app`, in `/Applications`. The helper
serves Reminders, iCloud Drive, and Photos. See [macOS helper](macos-helper.md).

Starting with release v1.15.0, the same command installs the Linux
`amd64` and `arm64` archives with [Homebrew on Linux](https://docs.brew.sh/Homebrew-on-Linux).
Homebrew picks the archive that fits the CPU, checks its SHA-256 against the
cask, and links `icloud-mcp` into the Homebrew `bin` folder, which is
`/home/linuxbrew/.linuxbrew/bin` for a default install. Run `icloud-mcp -version` to check the
result. The Linux archive holds no helper app, so Reminders, iCloud Drive, and
Photos stay macOS-only. The v1.14.0 cask and earlier casks install on macOS
only.

Homebrew checks the SHA-256 and nothing else. The cosign signature, the build
provenance attestation, and the SBOM belong to the release archive. To check them
for a Linux install, download the archive and follow
[Release archive](#release-archive-linux-or-macos).

To upgrade, run `brew upgrade --cask icloud-mcp`. To remove the server and the
helper, run `brew uninstall --cask icloud-mcp`.

### Release archive, Linux or macOS

Download the archive, the checksums file, and the signature files for your
platform from the [latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest).
Then verify and extract:

```bash
VERSION=v1.17.0          # the release tag you downloaded
PLATFORM=linux-arm64    # or linux-amd64, darwin-arm64
shasum -a 256 -c --ignore-missing "icloud-mcp-$VERSION-checksums.txt"
cosign verify-blob \
  --certificate "icloud-mcp-$VERSION-$PLATFORM.tar.gz.pem" \
  --signature "icloud-mcp-$VERSION-$PLATFORM.tar.gz.sig" \
  --certificate-identity "https://github.com/ThomasCrouzet/icloud-mcp/.github/workflows/ci.yml@refs/tags/$VERSION" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  "icloud-mcp-$VERSION-$PLATFORM.tar.gz"
tar -xzf "icloud-mcp-$VERSION-$PLATFORM.tar.gz"
sudo install -m 0755 icloud-mcp /usr/local/bin/icloud-mcp
```

Starting with 1.10.0, each archive, each MCPB bundle, and the
checksums file also has a GitHub build provenance attestation. The 1.9.0 assets have no
attestation, so use the checksum and the cosign signature for them. Check a
later download with the GitHub CLI:

```bash
gh attestation verify "icloud-mcp-$VERSION-$PLATFORM.tar.gz" -R ThomasCrouzet/icloud-mcp
```

Starting with 1.12.1, each release also publishes
`icloud-mcp-$VERSION-sbom.cdx.json`, a CycloneDX SBOM of the Go module and its
dependency graph. It is listed in the same checksums file, so the command above
verifies it, and it has its own cosign signature and provenance attestation.
To inspect it locally:

```bash
shasum -a 256 -c --ignore-missing "icloud-mcp-$VERSION-checksums.txt"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d["bomFormat"], len(d["components"]))' \
  "icloud-mcp-$VERSION-sbom.cdx.json"
```

The binary path is `/usr/local/bin/icloud-mcp`. Replace the Homebrew path of a
host page with that path. You can also keep the extracted binary where it is:
run `./icloud-mcp -version` to check it, and use its absolute path in the host
configuration.

The macOS archive also holds `IcloudMcpHelper.app`. Keep it next to the
binary, or move it to `/Applications`. The macOS binary is signed with a
Developer ID certificate and notarized by Apple.

### From source with `go install`

Use Go 1.26.0 or later:

```bash
go install github.com/ThomasCrouzet/icloud-mcp/cmd/icloud-mcp@latest
```

A binary that you build serves Calendar, Contacts, and Mail. It cannot use the
release helper app, because the helper accepts only the signed release binary.
For Reminders, iCloud Drive, and Photos, install with Homebrew or from a
release archive.

### Windows

Windows has no release archive and no runtime support claim. The code compiles
for Windows amd64 in CI, and nothing more is tested. If you build it with
`go install`, you use it without support. See
[platform support](platform-support.md#windows-decision-record) and
[decision 0002](decisions/0002-windows-support.md).

### Claude Desktop bundle, `.mcpb`

Claude Desktop can read one bundle instead of a JSON file. Download the `.mcpb`
file for your platform from the
[latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest)
and open it in Claude Desktop. Enter your email, the app-specific password, and
your time zone. Keep "Global read-only" at `true`. Leave "Capability list" and
"Resource scopes" blank.

Installation is verified for Claude Desktop on macOS arm64 only, and the
record covers the `v1.3.3` bundle. Other hosts and newer bundles are not
host-verified. See the [MCPB guide](distribution/mcpb.md).

## Create the credential

`icloud-mcp setup` walks through the first run:

```bash
icloud-mcp setup --host claude-code --preset read-only --default-tz Europe/Paris
```

It asks for the Apple Account email and an app-specific password, and checks
the credential with one read-only Calendar request. The `read-only` preset then
asks for the iCloud Mail address. Press Enter to keep the Apple Account email,
or answer `none` for no Mail. The `assistant`, `full`, and `custom` presets ask
the same question when they grant Mail. Without `--default-tz`, setup offers
the time zone of the host. Press Enter to accept it. Setup then stores the
password, runs the diagnostic, and offers the host block. Add `--write` to merge the block into the
documented JSON file. Setup asks the write question only for a JSON file: a
YAML or TOML host keeps the block as a paste.

For a script, send the password on standard input:

```bash
printf '%s\n' "$APP_PASSWORD" | icloud-mcp setup --non-interactive \
  --email owner@icloud.com --preset read-only --host claude-code --write
```

The password never appears in the argument list. See the
[setup guide](setup.md) for the three stores and the file fallback.

## Pick the tokens you need

The `read-only` preset grants `calendar.read` and `contacts.read`. Name each
effect yourself when you need more. A token never replaces a domain gate.

| I want to | Tokens to add | Domain gate or other variable |
|---|---|---|
| Read the calendar only | none, keep `calendar.read` | none |
| Read contacts | `contacts.read` | `ICLOUD_MCP_ENABLE_CONTACTS=true` |
| Read mail | `mail.read` | `ICLOUD_MCP_ENABLE_MAIL=true`, `ICLOUD_MAIL_ADDRESS` |
| Add and change events | `calendar.write` | none |
| Delete events | `calendar.delete` | none |
| Change events that have attendees | `calendar.schedule` | needs `calendar.write` or `calendar.delete` |
| Create and rename calendars | `calendar.collections` | needs `calendar.read` |
| Delete a calendar | `calendar.collections.delete` | needs `calendar.read` |
| Write contacts | `contacts.write`, `contacts.delete` | `ICLOUD_MCP_ENABLE_CONTACTS=true` |
| Change mail flags or move mail | `mail.mutate`, `mail.trash` | `ICLOUD_MCP_ENABLE_MAIL=true` |
| Send mail | `mail.send` | `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` with exact addresses |
| Read or send attachments | `mail.attachments.read`, `mail.attachments.send` | needs `mail.read` and, for sending, `mail.send` |
| Create drafts | `mail.drafts` | needs `mail.read` |
| Create or delete mailboxes | `mail.mailboxes.write`, `mail.mailboxes.delete` | needs `mail.read` |
| Read reminders | `reminders.read` | `ICLOUD_MCP_ENABLE_REMINDERS=true` on macOS 14 or later |
| Write or delete reminders | `reminders.write`, `reminders.delete` | the same gate |
| Create, rename, or delete reminder lists | `reminders.lists`, `reminders.lists.delete` | the same gate, and `reminders.read` |
| Read iCloud Drive files | `drive.read` | `ICLOUD_MCP_ENABLE_DRIVE=true` on macOS 14 or later |
| Write or delete iCloud Drive files | `drive.write`, `drive.delete` | the same gate, and `drive.read` |
| Read photos | `photos.read` | `ICLOUD_MCP_ENABLE_PHOTOS=true` on macOS 14 or later |
| Change favorites and albums, import a small image or video | `photos.write` | the same gate, and `photos.read` |

Reminders, iCloud Drive, and Photos also need one macOS grant each. Run
`icloud-mcp helper authorize` once at the Mac. See [macOS helper](macos-helper.md).

`ICLOUD_MCP_READ_ONLY=true` removes every effect, even from a list that names
one. The [host integration](agent-hosts.md#supported-profiles) page has complete
profile files.

## First call checklist

1. Call `icloud_capabilities`. It makes no account request. Check `readOnly` and
   the tool count.
2. Call `list_calendars`. Copy one exact path if you plan a resource scope.
3. Run the `daily_brief` prompt, or ask a plain question about tomorrow.
4. Run `icloud-mcp -doctor` when you want a check of each enabled domain. It
   reads only: the account probes are network reads, and the Reminders, Drive,
   and Photos check asks the local helper for its status without changing
   anything. See [authenticated diagnostics](agent-hosts.md#authenticated-diagnostics).

## Troubleshooting by what you see

| What you see | Cause and fix |
|---|---|
| The host shows no `icloud` server | The host did not read the file. Check the exact file for your host, then start the host again. |
| The server appears, but no tool is listed | The host started a wrong binary, or the process exited at boot. Run `icloud-mcp -version`, then check the `command` path. |
| `configuration error: ICLOUD_...` in the host log | A value is missing, empty, or invalid. A boolean accepts only `0`, `false`, `1`, `true`. In a JSON file the env value is a string. In YAML and TOML, quote it: `"true"`. |
| `authentication` on the first call | The app-specific password is wrong or revoked. Create a new one and run `icloud-mcp setup` again. |
| `authorization` on a call | The token or the domain gate is missing. A domain switch alone never grants an effect. |
| `confirmation_unsupported` | `ICLOUD_MCP_CONFIRM_EFFECTS` is on, and the host has no elicitation. Set it to `off`, or use a host with elicitation. |
| Mail fails while Calendar works | The network blocks IMAP or SMTP. See [Mail network troubleshooting](mail-network-troubleshooting.md). |
| `helper_not_found` for Reminders, iCloud Drive, or Photos | The server did not find `IcloudMcpHelper.app` at `ICLOUD_MCP_HELPER`, if set, or next to the binary, in `/Applications`, or in `~/Applications`. See [macOS helper](macos-helper.md). |
| No prompt in the host command list | The prompt needs the tools of its domain. Enable Calendar read, Mail read, or Reminders read. `capture_task` needs `reminders.write`. |
| `invalid params` when a prompt runs | An argument is outside its bound. See [prompts](prompts.md). |

## Next

- [Prompts](prompts.md): the five recipes, three read-only and two with a confirmation step.
- [Agent skill](agent-skill.md): the file that teaches an agent the contracts.
- [Setup guide](setup.md): presets, stores, and the generator.
- [Error codes](error-codes.md): the retry rule of each code.
