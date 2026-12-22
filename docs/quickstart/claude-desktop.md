# Quickstart: Claude Desktop

Set up `icloud-mcp` for Claude Desktop in about three minutes, with read-only
Calendar and Contacts access, then ask your first question.

## 1. Install the server

On macOS arm64, use Homebrew:

```bash
brew install --cask thomascrouzet/tap/icloud-mcp
```

The cask links `icloud-mcp` into `/opt/homebrew/bin`. On Linux, the same
command installs `icloud-mcp` alone, starting with the release after v1.14.0.
Without Homebrew, or with an earlier release on Linux, install a release archive
instead. See [install methods](../quickstart.md#install-methods). The examples below use
`/opt/homebrew/bin/icloud-mcp` as the binary path.

## 2. Create the credential and the host block

```bash
icloud-mcp setup --host claude-desktop --preset read-only --default-tz Europe/Paris --write
```

`setup` asks for your Apple Account email and an app-specific password. It
checks the credential with one read-only Calendar request. A failed check
saves nothing. The `read-only` preset then asks for the iCloud Mail address.
Press Enter to keep the Apple Account email, or answer `none` for no Mail.
The `assistant`, `full`, and `custom` presets ask the same question when they
grant Mail. `--default-tz` replaces the time zone question. Setup then stores the password, runs the
diagnostic, and offers the host block. Use an app-specific password from
[support.apple.com/102654](https://support.apple.com/102654), never the Apple
Account password.

## 3. Write the host configuration

Print the block again without a new credential:

```bash
icloud-mcp config --host claude-desktop --preset read-only --email owner@icloud.com \
  --default-tz Europe/Paris --command /opt/homebrew/bin/icloud-mcp
```

The command prints this block:

```text
{
  "mcpServers": {
    "icloud": {
      "command": "/opt/homebrew/bin/icloud-mcp",
      "args": [],
      "env": {
        "ICLOUD_EMAIL": "owner@icloud.com",
        "ICLOUD_MCP_CREDENTIAL_SOURCE": "keychain",
        "ICLOUD_MCP_DEFAULT_TZ": "Europe/Paris",
        "ICLOUD_MCP_ENABLE_CONTACTS": "true",
        "ICLOUD_MCP_ENABLE_MAIL": "false",
        "ICLOUD_MCP_PERMISSIONS": "calendar.read,contacts.read",
        "ICLOUD_MCP_READ_ONLY": "true"
      }
    }
  }
}
```

The block is the macOS form. It sets `ICLOUD_MCP_CREDENTIAL_SOURCE` to
`keychain`, and the login keychain holds the password. On Linux,
`icloud-mcp config` sets the same value to `secret-service`, because the Secret
Service holds the password there. Keep the value that your own command prints.

`--write` on either command merges the entry into the Claude Desktop file after a timestamped backup. On macOS the file is `~/Library/Application Support/Claude/claude_desktop_config.json`. On Linux it is `~/.config/Claude/claude_desktop_config.json`. Only the `icloud` entry changes.

Use `--preset custom --permissions calendar.read` to keep Calendar reads only.
That block registers 8 tools instead of 14.

The `.mcpb` bundle is the shorter path for Claude Desktop: download it from the
[latest release](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest),
open it, and enter the email, the app-specific password, and the time zone. The
bundle installation is verified for macOS arm64 only, for the record of one
release. See the [MCPB guide](../distribution/mcpb.md).

## 4. Make the first call

Quit Claude Desktop and open it again. It reads the file at launch. Then ask:

```text
Call icloud_capabilities, then list_calendars.
```

The answer must show `readOnly` as true and `toolCount` 14, which are the
Calendar and Contacts reads of the `read-only` preset. Then ask "What is on my
calendar tomorrow?", or run the `daily_brief` prompt.

## 5. Troubleshooting

| What you see | What to do |
|---|---|
| The host lists no tool | The host did not start the server. Use the absolute path in `command`, then start the host again. `icloud-mcp -version` must print a version. |
| `configuration error` at boot | A value is missing or wrong. Fix it, then restart. A JSON env value is a string: write `"true"`, not `true`. |
| `authentication` | The app-specific password is wrong or revoked. Create a new one and store it again with `icloud-mcp setup`. |
| `authorization` | A permission token or a domain gate is missing. Add the token to `ICLOUD_MCP_PERMISSIONS` and restart. |
| Mail fails while Calendar works | Your network can block IMAP or SMTP. See [Mail network troubleshooting](../mail-network-troubleshooting.md). |
| No prompt in the command list | A prompt needs the tools of its domain. Enable Calendar read, Mail read, or Reminders read, then restart. `capture_task` needs `reminders.write`. |
| `confirmation_unsupported` | The host declares no MCP elicitation. Set `ICLOUD_MCP_CONFIRM_EFFECTS` to `off`, or use a host with elicitation. |

Every tool error carries a structured `code`. See the
[error codes](../error-codes.md) for the retry rule of each code.

## 6. Next

- [Prompts](../prompts.md): `daily_brief`, `plan_week`, `triage_inbox`,
  `schedule_meeting`, and `capture_task`.
- [Agent skill](../agent-skill.md): the file that teaches an agent the contracts.
- [MCP host integration](../agent-hosts.md): profiles, scopes, confirmation.
- [Setup guide](../setup.md): stores, presets, and non-interactive use.
