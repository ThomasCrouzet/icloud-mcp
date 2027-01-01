# Setup

`icloud-mcp setup` creates a first configuration. It asks for the Apple ID and
an app-specific password, checks the credential before it saves anything, stores
the password, runs the diagnostic, and offers the host configuration.
`icloud-mcp config` prints or writes the host block on its own.

The binary still reads only its process environment. Neither command edits the
repository, installs a bundle, or restarts a host.

## First run

1. Create an app-specific password at
   [support.apple.com/102654](https://support.apple.com/102654). Never use the
   main Apple ID password.
2. Run `icloud-mcp setup`.
3. Restart the MCP host.

The flow is:

```text
Apple ID, then the app-specific password without echo
  -> read-only Calendar credential check (a failed check saves nothing)
  -> capability preset, then the iCloud Mail address, then the time zone
  -> password storage
  -> read-only diagnostic of the selected domains
  -> host configuration, with a write offer for a JSON host file
```

Setup offers the time zone of the host as the default answer, such as
`Time zone [Europe/Paris]`. It reads `TZ` first, then the target of
`/etc/localtime`, then the local zone name. Press Enter to accept the default,
or type another IANA zone name. Setup asks again after an answer that is not an
IANA zone name. The block then contains `ICLOUD_MCP_DEFAULT_TZ`. When the host
names no zone, setup asks no question and the block has no time zone.
`--default-tz` replaces the question. Non-interactive setup uses only the flag.

The exit status is 0 on success, 1 when the credential check or the diagnostic
fails, and 2 for a usage error. Ctrl-C at the password prompt restores the
terminal echo and ends the command with status 130, so the shell keeps its
normal echo setting.

### Non-interactive use

```bash
printf '%s\n' "$APP_PASSWORD" | icloud-mcp setup --non-interactive \
  --email owner@example.com \
  --preset read-only \
  --host claude-code \
  --write
```

`--non-interactive` reads no answer. The flags and the environment supply the
values, and the password is the first line of standard input. The password never
appears in the argument list, so `ps` cannot show it.

Other flags: `--permissions` for the custom preset, `--mail-address` for the
Mail capability, `--smtp-allowed-recipients` when the token list contains
`mail.send`, `--default-tz`, `--store`, and `--password-file`.
`--permissions` needs `--preset custom`. With another preset, or with no
`--preset`, setup and config refuse it and exit with status 2.

## Presets

One Go table defines the presets. Setup, the generator, and this page read the
same table. Each preset also sets the domain gates its tokens need.

| Preset | Capability tokens | Read-only switch | Tools (macOS / other) |
|---|---|---|---|
| `read-only` (default) | `calendar.read` and `contacts.read`, plus `mail.read` after the Mail address confirmation | true | 14 / 14, or 19 / 19 with Mail |
| `assistant` | `calendar.read`, `calendar.write` and `contacts.read`, the `reminders.read`, `reminders.write`, `drive.read`, and `photos.read` tokens on macOS, plus `mail.read` and `mail.drafts` after the Mail address confirmation | false | 31 / 16, or 38 / 23 with Mail |
| `full` | every token, including `calendar.delete`, `calendar.schedule`, `contacts.write`, `contacts.delete`, `mail.mutate`, `mail.trash`, `mail.send`, `mail.archive`, `mail.attachments.read`, `mail.attachments.send`, `mail.mailboxes.write`, `mail.mailboxes.delete`, `calendar.collections`, `calendar.collections.delete`, and on macOS `reminders.delete`, `reminders.lists`, `reminders.lists.delete`, `drive.read`, `drive.write`, `drive.delete`, `photos.read`, and `photos.write` | false | 70 / 42 |
| `custom` | the exact tokens you name | true when no token grants an effect | depends |

Many Apple IDs have no iCloud Mail address. In interactive setup, every preset
that grants Mail asks `iCloud Mail address, or none for no Mail`. This applies
to `read-only`, `assistant`, `full`, and `custom` when its tokens name Mail. The
Apple ID is the default answer. Press Enter when the Apple ID is the iCloud Mail
address. Name another address when it differs. Answer `none` for no Mail.
After the answer `none`, the block carries no Mail token, no
`ICLOUD_MAIL_ADDRESS`, and no recipient list, and `ICLOUD_MCP_ENABLE_MAIL` is
false. Setup asks no recipient question. After the answer `none`, `full`
registers 54 tools on macOS and 26 on other platforms. A `custom` list of Mail
tokens only has no capability after the answer `none`, so setup refuses it.
`--mail-address` skips the question.

Without `--mail-address`, non-interactive setup and the generator act per
preset. `read-only` and `assistant` keep every Mail token out. `full` and
`custom` name their Mail tokens, so they use the Apple ID as the Mail address.
In that case, setup and config print one note on standard error. The note names
no address, and the printed block does not change.

`full` grants every effect. The server keeps the global read-only switch off for
that preset, so a mistake in a host file can change an account. Select it only
with an explicit decision.

`mail.send` needs an exact recipient policy. Setup asks for the recipients. The
generator refuses the block while `--smtp-allowed-recipients` is empty.

Shipped profile files use the same presets:
[read-only](../examples/profiles/read-only.json),
[assistant](../examples/profiles/assistant.json), and
[full](../examples/profiles/full.json).

On macOS, `assistant` and `full` enable Reminders, iCloud Drive, and Photos.
These domains use the signed helper app and one macOS grant each. Run
`icloud-mcp helper authorize` once at the Mac, then check the result with
`icloud-mcp helper status`. See [macOS helper](macos-helper.md).

### Tool list size

A host reads the whole tool list before any work, so every tool definition costs
context on every turn. These are the serialized `tools/list` sizes, measured by
`TestToolListSizesStayWithinTheCeiling` in `internal/mcptools`:

| Surface | Tools | Bytes |
|---|---|---|
| Default profile, without any optional domain | 8 | 16,318 |
| Calendar, Contacts, and Mail through explicit permissions | 33 | 82,383 |
| Preset `read-only` on macOS, Mail address confirmed | 19 | 41,349 |
| Preset `assistant` on macOS, Mail address confirmed | 38 | 90,796 |
| Preset `full` on macOS | 70 | 151,182 |

`TestSetupPageStatesTheToolListSizes` fails when a value in this table differs
from the measured size by more than 0.2 percent.

The full profile must stay below 158,014 bytes: 5 percent above its size when
the ceiling was set. The read-only preset has a ceiling of 43,138 bytes and the
assistant preset has a ceiling of 94,999 bytes, each 5 percent above its
measured size when the ceiling was set. A change that takes a preset past its
ceiling fails the size test. A new tool also fails the check of the tool counts
in the table, so the list cannot grow without a decision. Descriptions state every limit, enum, and safety rule, so the way to
make the list smaller is a shorter sentence, never a dropped rule.

## Credential storage

The password goes to one of three stores. The generated host configuration
contains no secret: it names the store.

| Platform | Store | Location |
|---|---|---|
| macOS | Keychain through `/usr/bin/security` | generic password, service `io.github.thomascrouzet.icloud-mcp`, account = the Apple ID |
| Linux | Secret Service through `secret-tool`, when installed | item `service io.github.thomascrouzet.icloud-mcp`, `account` = the Apple ID |
| Fallback | mode 0600 file | `<user config dir>/icloud-mcp/password`, for example `~/.config/icloud-mcp/password` |

The Keychain and Secret Service commands read the password on standard input.
`security add-generic-password` takes `-w` as its last argument with no value,
so it asks for the password, and the answer arrives on standard input. The
secret therefore never appears in the argument list. The file fallback writes an
exclusive temporary file with mode 0600, renames it into place, and checks the
final mode.

The store account is the Apple ID, which appears in the argument list of a
lookup, so a process list shows the Apple ID while setup or the server reads the
store.

Setup prints the store it used. A store failure falls back to the password file
with a warning, so a missing `secret-tool` cannot block a first run.

### Server side

`ICLOUD_MCP_CREDENTIAL_SOURCE` tells the server where to read the password:

- `keychain` reads the macOS Keychain item.
- `secret-service` reads the Secret Service item.
- `file:PATH` requires an absolute path, because the MCP host chooses the
  working directory. It resolves the path, then reads one regular file of
  4 KiB or less with mode 0600 or stricter. The file must belong to you or to
  root. A symbolic link to that file works, so a Kubernetes or systemd secret
  mount applies.

The variable needs `ICLOUD_EMAIL`, because the Apple ID is the account. It never
combines with `ICLOUD_PASSWORD`: both set is a boot error. `ICLOUD_PASSWORD`
alone keeps working, and `file://` values keep working.

A Keychain read can show a macOS prompt at server start. A host that starts the
server before the login keychain unlocks then fails closed with a reason code.
Use the `file:` source when the host starts without an unlocked session.

The resolved password is redacted exactly like `ICLOUD_PASSWORD`. Errors carry a
reason code only: never the secret, the path, or command output.

## Host configuration generator

```bash
icloud-mcp config --host claude-code --preset assistant --email owner@example.com
```

The command prints the exact block for the current binary path and the selected
preset. It validates the generated environment with the same loader as the
server, so an unusable configuration is never printed.

| Host | `--host` | Documented file | Format |
|---|---|---|---|
| Claude Code | `claude-code` | `.mcp.json` at the project root | `mcpServers` JSON, plus a `claude mcp add` command |
| Claude Desktop | `claude-desktop` | `~/Library/Application Support/Claude/claude_desktop_config.json` on macOS, `~/.config/Claude/claude_desktop_config.json` on Linux | `mcpServers` JSON |
| Hermes Agent | `hermes` | `~/.hermes/config.yaml` | `mcp_servers` YAML |
| Codex CLI | `codex` | `~/.codex/config.toml` | `[mcp_servers.icloud]` TOML |
| Grok Build (formerly Cursor) | `cursor` | `.cursor/mcp.json` at the project root | `mcpServers` JSON |
| VS Code | `vscode` | `~/.copilot/mcp-config.json`, or `$COPILOT_HOME/mcp-config.json` when it is set | `mcpServers` JSON with `type: stdio` |
| Zed | `zed` | `~/.config/zed/settings.json` | `context_servers` JSON |
| Any other stdio host | `generic` | none | `mcpServers` JSON |

The VS Code entry follows the Copilot harness, which reads a top-level
`mcpServers` object. The `servers` shape in `.vscode/mcp.json` belongs to the
deprecated Local harness, which is removed in February 2027.

The formats follow the public documentation of each host:

- Claude Code: [code.claude.com/docs/en/mcp](https://code.claude.com/docs/en/mcp)
- Claude Desktop: [modelcontextprotocol.io quickstart](https://modelcontextprotocol.io/quickstart/user)
- Hermes Agent: [MCP configuration reference](https://hermes-agent.nousresearch.com/docs/reference/mcp-config-reference)
- Codex CLI: `[mcp_servers.<name>]` tables in `~/.codex/config.toml`
- Cursor: [cursor.com/docs/context/mcp](https://cursor.com/docs/context/mcp)
- VS Code: [MCP configuration reference](https://code.visualstudio.com/docs/agents/reference/mcp-configuration)
- Zed: [zed.dev/docs/ai/mcp](https://zed.dev/docs/ai/mcp)

Other flags: `--preset`, `--permissions`, `--credential-source`,
`--password-file`, `--default-tz`, `--command` to select another binary path, and
`--write`.

### Explain the effective capabilities

`--explain` prints the effective capability plan of the generated configuration
instead of the host block:

```bash
icloud-mcp config --host claude-code --preset custom \
  --permissions calendar.read,calendar.write --email owner@example.com --explain
```

The preflight reads no credential store, opens no connection, and writes no
file. It exits before any host file change. `--explain` with `--write` is a
usage error with exit status 2. An invalid configuration exits with status 1
and the loader reason, as without `--explain`.

The output lists the granted tokens, the enabled domains with their capability
groups, the possible effects (create, update, delete, send), the implied
permissions and missing dependencies, the resource scopes, the Mail recipient
policy, the platform warnings, the registered tool names with their count, and
the serialized `tools/list` size. It prints no account identity, no recipient
address, and no resource value. On a platform that is not macOS, it warns about
the tokens that a preset reserves for macOS and about a helper domain that the
configuration grants but that cannot run there.

`--resource-scopes VALUE` adds `ICLOUD_MCP_RESOURCE_SCOPES` to the generated
configuration, with or without `--explain`. The server loader validates the
value, so an invalid scope exits with status 1.

The byte count is the sum of the serialized tool objects in the `tools/list`
result. The preflight measures them on a server with the same construction as
the running server. This count can differ from the table in
[Presets](#presets), which measures a bare server.

### Writing the file

`--write` merges the entry into the documented file:

- The command copies an existing file to
  `<file>.icloud-mcp-<UTC timestamp>.bak` before it writes. The file keeps its
  mode, and the backup gets the same mode. A new file is mode 0600.
- The group and other write bits are always removed. A host file that another
  user could change becomes owner-only for writing.
- The merge replaces only the `icloud` entry. Every other key keeps its value.
- A file that does not parse stops the command before the backup and before any
  write. A section that is not an object is refused.
- The new file replaces the old one through a rename, so no reader sees a
  partial file.

`--write` refuses a YAML or TOML host: Hermes and Codex keep the printed block
for you to paste. A merge without a parser could corrupt those files, and this
project adds no parser dependency for it.

Interactive setup asks the write question only for a JSON host. For Hermes and
Codex it prints the block with the file location, and the block stays a paste.

A host without a documented file, such as `generic`, always prints the block.

## Diagnostics

Setup runs the same read-only diagnostic as `-doctor` and prints its result. A
helper domain that is not ready is reported here and does not change the setup
exit status, because setup writes the profile before the signed helper is
installed and authorized. Run `icloud-mcp helper authorize` for each of those
domains. Run the diagnostic again later with the generated configuration:

```bash
env ICLOUD_EMAIL=owner@example.com ICLOUD_MCP_CREDENTIAL_SOURCE=keychain \
  icloud-mcp -doctor
```

The diagnostic makes bounded read-only account requests. See
[authenticated diagnostics](agent-hosts.md#authenticated-diagnostics) for the exit status
and the limits.

### Scheduled diagnostic with systemd

The MCP host starts the server and talks to it on stdin and stdout. The server
stops when stdin closes, so do not run it as a long-running service. On Linux,
a `systemd --user` timer can run the read-only diagnostic instead. A failed
probe makes the unit fail, and `systemctl --user --failed` shows it.

Save this unit as `~/.config/systemd/user/icloud-mcp-doctor.service`. Replace
the Apple ID, and keep the binary path of your installation:

```ini
[Unit]
Description=icloud-mcp read-only diagnostic
Documentation=https://thomascrouzet.github.io/icloud-mcp/setup/#diagnostics

[Service]
Type=oneshot
Environment=ICLOUD_EMAIL=owner@example.com
Environment=ICLOUD_MCP_CREDENTIAL_SOURCE=secret-service
ExecStart=/usr/local/bin/icloud-mcp -doctor
```

Save this timer as `~/.config/systemd/user/icloud-mcp-doctor.timer`:

```ini
[Unit]
Description=Daily icloud-mcp read-only diagnostic

[Timer]
OnCalendar=daily
RandomizedDelaySec=1h
Persistent=true

[Install]
WantedBy=timers.target
```

Start the timer and read the last result:

```bash
systemctl --user daemon-reload
systemctl --user enable --now icloud-mcp-doctor.timer
journalctl --user -u icloud-mcp-doctor.service -n 20
```

The Secret Service item must be readable in your user session. Do not put the
password in the unit. [Decision 0017](decisions/0017-linux-packaging.md)
records why the project has no deb or rpm package.

## What setup does not do

- It does not write a secret to the host configuration.
- It does not enable an effect that the selected preset omits.
- It does not install an MCPB bundle or edit a host that has no documented file.
- It does not store a password before the credential check succeeds.
