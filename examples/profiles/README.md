# Host profiles

Each file is a complete host block in the `mcpServers` stdio shape of Claude
Desktop. Merge exactly one `icloud` entry into your host configuration. Replace
the absolute command and the secret paths. The server does not expand `~` or
shell variables.

The command path of a profile is the install path that the profile assumes.
Install the server there before you use the file. See
[supported profiles](../../docs/agent-hosts.md#supported-profiles) for the
permissions of each one.

| Profile | Command path | Install path that it assumes |
|---|---|---|
| [assistant.json](assistant.json) | `/opt/homebrew/bin/icloud-mcp` | The Homebrew cask link. The cask also puts `IcloudMcpHelper.app` in `/Applications`, so Reminders, iCloud Drive and Photos can start. |
| [calendar-contacts-read-only.json](calendar-contacts-read-only.json) | `/Users/you/go/bin/icloud-mcp` | The `go install` path. Calendar and Contacts need no helper. |
| [calendar-read-only.json](calendar-read-only.json) | `/Users/you/go/bin/icloud-mcp` | The `go install` path. Calendar needs no helper. |
| [calendar-scoped-write.json](calendar-scoped-write.json) | `/Users/you/go/bin/icloud-mcp` | The `go install` path. Calendar needs no helper. |
| [full.json](full.json) | `/opt/homebrew/bin/icloud-mcp` | The Homebrew cask link. The cask also puts `IcloudMcpHelper.app` in `/Applications`, so Reminders, iCloud Drive and Photos can start. |
| [mail-exact-send.json](mail-exact-send.json) | `/Users/you/go/bin/icloud-mcp` | The `go install` path. Mail needs no helper. |
| [mail-read-only.json](mail-read-only.json) | `/Users/you/go/bin/icloud-mcp` | The `go install` path. Mail needs no helper. |
| [read-only.json](read-only.json) | `/Users/you/go/bin/icloud-mcp` | The `go install` path. The profile enables no helper domain. |

A profile that enables a helper domain names the Homebrew cask link, because the
helper accepts only the signed release binary. A release archive works as well:
use the absolute path of the extracted `icloud-mcp` binary and keep
`IcloudMcpHelper.app` next to it. Grant access once at the Mac with
`icloud-mcp helper authorize` before the first helper call.
