# MCP host integration

`icloud-mcp` is a stdio MCP server. A compatible host starts the process and
connects its standard input and output to JSON-RPC. The binary reads only its
process environment. It does not read `.env` files or host configuration files.

This page is the configuration reference: every environment variable, the
permission tokens, resource scopes, example profiles, diagnostics, and effect
confirmation. For a first install, start with the [quickstarts](quickstart.md)
or the [setup guide](setup.md).

## Common setup

1. Run `icloud-mcp setup`. It checks the credential, stores the password, and
   prints or writes the host block. See the [setup guide](setup.md).
2. Give the host the absolute path to `icloud-mcp`.
3. Pass each required environment variable as a string.
4. Use stdio as the transport.
5. Keep stdout exclusively for JSON-RPC.
6. Send stderr to the host log collector.
7. After an environment change, start the process again.

For the first deployment, choose one of the three read-only profiles below.
Use `icloud_capabilities` to show the enabled domains, capabilities, and tool list.
This call uses local configuration and makes no account request.

The local binary can return account data to the configured MCP host and model.
Their policies govern onward transmission. Stdio is not a privacy boundary
against that host or model. Review those policies before any account read.

## Configuration reference

The server also reads `ICLOUD_MCP_REMINDERS_HELPER`, the previous name of
`ICLOUD_MCP_HELPER`, for one release. See [macOS helper](macos-helper.md).

Exactly **25** product environment variables: 23 that the server uses, and 2 deprecated names (`ICLOUD_MCP_ENABLE_MAIL_WRITE`, `ICLOUD_MCP_ENABLE_MAIL_SEND`) that it reads and ignores:

| Variable | Default | Contract |
|----------|---------|----------|
| `ICLOUD_EMAIL` | none | Required Calendar/Contacts identity. `file://` supported (regular file, <=4 KiB, mode 0600+). |
| `ICLOUD_MCP_CREDENTIAL_SOURCE` | none | Where the server reads the app-specific password instead of `ICLOUD_PASSWORD`: `keychain` (macOS), `secret-service` (Linux), or `file:PATH`. Needs `ICLOUD_EMAIL` as the account. Never combined with `ICLOUD_PASSWORD`. See [credential storage](setup.md#credential-storage). |
| `ICLOUD_PASSWORD` | none | Calendar/Contacts app-specific password, or Mail fallback when no separate Mail password is set. `file://` as above. |
| `ICLOUD_MCP_READ_ONLY` | `false` | Global mutation kill switch. |
| `ICLOUD_MCP_PERMISSIONS` | reads only | Optional comma-separated capability list. Name every effect. |
| `ICLOUD_MCP_CONFIRM_EFFECTS` | `off` | Opt-in user confirmation for effects. `off`, `destructive`, or `all`. See [effect confirmation](#effect-confirmation). |
| `ICLOUD_MCP_RESOURCE_SCOPES` | all resources | Optional action resource allowlists for Calendar paths, Contacts address books, Mail mailboxes, and Reminders lists. |
| `ICLOUD_MCP_LOG_LEVEL` | `info` | Stderr level. See the accepted forms below. |
| `ICLOUD_MCP_DEFAULT_TZ` | `UTC` | IANA zone for offset-less Calendar inputs and recurring-write fallback. |
| `ICLOUD_MCP_ENABLE_CONTACTS` | `false` | Contacts reads. Writes require `contacts.write` or `contacts.delete`. |
| `ICLOUD_MCP_ENABLE_MAIL` | `false` | Mail reads. Requires a Mail address and password. |
| `ICLOUD_MCP_ENABLE_WATCHER` | `false` | Opt-in change notifications through MCP resource subscriptions. Reports the URI of a changed calendar or mailbox and no content. Needs Calendar or Mail reads. See [change notifications](change-notifications.md). |
| `ICLOUD_MAIL_ADDRESS` | none | Full IMAP/SMTP address when Mail is on. `file://` as above. |
| `ICLOUD_MAIL_FROM` | `ICLOUD_MAIL_ADDRESS` | Optional sender for From and `MAIL FROM`, such as an iCloud+ custom-domain address. Login stays on `ICLOUD_MAIL_ADDRESS`. ASCII only. `file://` as above; an empty file is an error. |
| `ICLOUD_MAIL_PASSWORD` | `ICLOUD_PASSWORD` | Optional dedicated Mail app password. `file://` as above. |
| `ICLOUD_MCP_ENABLE_MAIL_WRITE` | `false` | Ignored. Use the `mail.*` permissions. Deprecated: a set value logs one warning at start, and the next major release removes the variable. |
| `ICLOUD_MCP_ENABLE_MAIL_SEND` | `false` | Ignored. Use the `mail.*` permissions. Deprecated: a set value logs one warning at start, and the next major release removes the variable. |
| `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` | none | Required with `mail.send`. Use exact addresses or literal `*`. Literal `*` causes a boot warning. Use exact addresses when possible. |
| `ICLOUD_MCP_ENABLE_REMINDERS` | `false` | Reminders reads on macOS 14 or later through the local helper. Writes require `reminders.write` or `reminders.delete`. Needs no Apple ID variable. See [Reminders](reminders.md). |
| `ICLOUD_MCP_ENABLE_DRIVE` | `false` | iCloud Drive reads on macOS 14 or later through the local helper. Writes and deletes require `drive.write` or `drive.delete`. Needs no Apple ID variable. See [Drive](drive.md). |
| `ICLOUD_MCP_ENABLE_MAPS` | `false` | Maps tools on macOS 14 or later through the local helper. Each call sends its addresses, coordinates, or search text to Apple. With a permission list, also name `maps.read`. Needs no grant and no Apple ID variable. No preset sets it. See [Maps](maps.md). |
| `ICLOUD_MCP_ENABLE_PHOTOS` | `false` | Photos reads on macOS 14 or later through the local helper. Changes require `photos.write`. Needs no Apple ID variable. See [Photos](photos.md). |
| `ICLOUD_MCP_ENABLE_MUSIC` | `false` | Apple Music reads on macOS 14 or later through the local helper. Playlist changes require `music.write`. Each call contacts Apple Music servers. Needs no Apple ID variable. See [Apple Music](music.md). |
| `ICLOUD_MCP_HELPER` | none | Optional absolute path of the macOS helper app, `IcloudMcpHelper.app`. Without it the server searches the folder of its binary, `/Applications`, and `~/Applications`. Must name an `.app` bundle. See [macOS helper](macos-helper.md). |
| `ICLOUD_MCP_DRAFTS_MAILBOX` | none | Drafts mailbox for `create_draft`. The server uses it only when no mailbox has SPECIAL-USE `\Drafts`. Set `Drafts` for iCloud. Requires `mail.drafts`. |

Booleans accept only unset, `0`, `false`, `1`, or `true`. Invalid values cause a
boot failure. The server validates the configuration **before** network access.
Hosts must pass these values as strings. Quote a boolean in YAML, for example
`ICLOUD_MCP_READ_ONLY: "false"`. An unquoted YAML boolean fails host validation
before the server starts.

Mail write or send without Mail causes a boot error. Mail without an address or
password also causes a boot error. Send without a recipient policy causes a
boot error, including in read-only mode. The Mail write and send flags are
compatibility gates only: they never grant a tool. Global read-only can coexist
with them, but it prevents registration of any effect.

`ICLOUD_MCP_RESOURCE_SCOPES` uses `action=value[,value]` entries separated by
`;`. Actions are `calendar.read`, `calendar.write`, `calendar.delete`,
`contacts.read`, `contacts.write`, `contacts.delete`, `mail.read`,
`mail.mutate`, `mail.archive`, `mail.mailboxes.write`, `mail.mailboxes.delete`,
`reminders.read`, `reminders.write`, `reminders.delete`, `reminders.lists`,
`reminders.lists.delete`, `drive.read`, `drive.write`, `drive.delete`,
`photos.read`, `photos.write`, and `music.write`. A single value `*` means unrestricted.
Calendar values are paths. Contacts values are opaque identifiers or exact
display names. Mail values are exact mailbox names. Reminders values are list
identifiers, at most 50 for each action. Drive values are absolute folder paths
inside the iCloud Drive root. Photos values are album identifiers. A delete scope falls back to the write
scope, then to the read scope. A write, delete, or mutate
scope falls back to the domain read scope when unset. The Mail mailbox write
scope falls back to `mail.mutate`, then to `mail.read`. The Mail mailbox delete
scope falls back to the mailbox write scope first. The Reminders list scopes
are the exception: `reminders.lists` falls back to no other scope, and
`reminders.lists.delete` falls back to `reminders.lists` only. A
`reminders.read` or `reminders.write` scope therefore does not restrict
`update_reminder_list` or `delete_reminder_list`; name the two list scopes to
restrict them. Ambiguous or stale Contacts names fail closed. Unknown,
duplicate, empty, or malformed entries fail before network access.

`ICLOUD_MCP_PERMISSIONS` accepts `calendar.read`, `calendar.write`,
`calendar.delete`, `calendar.schedule`, `calendar.collections`,
`calendar.collections.delete`, `contacts.read`, `contacts.write`,
`contacts.delete`,
`mail.read`, `mail.mutate`, `mail.trash`, `mail.send`, `mail.archive`,
`mail.attachments.read`, `mail.attachments.send`, `mail.drafts`,
`mail.mailboxes.write`, `mail.mailboxes.delete`,
`reminders.read`, `reminders.write`, `reminders.delete`, `reminders.lists`,
`reminders.lists.delete`, `drive.read`, `drive.write`, `drive.delete`,
`photos.read`, `photos.write`, `maps.read`, `music.read`, and `music.write`.
`calendar.collections` adds `create_calendar` and `update_calendar`, and
`calendar.collections.delete` adds `delete_calendar`. Both need
`calendar.read`. Neither token is implied by `calendar.write` or
`calendar.delete`: a write permission names existing calendars, and creating a
calendar is outside such a name.
`drive.write` and `drive.delete` need `drive.read`, and `photos.write` needs
`photos.read`, and `music.write` needs `music.read`. Each Drive, Photos, Maps,
or Music token needs its domain switch.
The attachment and draft tokens need `mail.read`. `mail.attachments.send` also
needs `mail.send`. Both mailbox tokens need `mail.read` and the Mail domain
switch. The deprecated `ICLOUD_MCP_ENABLE_MAIL_WRITE` is ignored.
Unknown, duplicate, or empty tokens cause a boot error. A Contacts, Mail, or
Reminders token needs its domain switch. A list with only `reminders.*` tokens
needs no Apple ID email or password. An unset or empty value grants reads only for the
enabled domains. Name every effect. The deprecated Mail write and send
variables are ignored. Global read-only still removes every mutation and send tool.
`calendar.collections` cannot be combined with a `calendar.write` resource
scope. That scope lists existing calendars, so it cannot authorize a new one,
and `create_calendar` refuses before any request. `reminders.lists` adds
`create_reminder_list` and `update_reminder_list`, and
`reminders.lists.delete` adds `delete_reminder_list`. Both need
`reminders.read`; `reminders.write` and `reminders.delete` neither imply them
nor are implied by them. A `reminders.lists` resource scope names existing
lists, so `create_reminder_list` refuses under that scope. A
`reminders.lists.delete` scope falls back to `reminders.lists`.

`calendar.schedule` is a separate operator grant for group-scheduled mutations.
It requires `calendar.write` or `calendar.delete` and still needs the per-call
`acknowledge_scheduling` acknowledgement and a fresh strong ETag. A model with
only `calendar.write` cannot self-authorize those mutations.

The server trims log levels and ignores case. It accepts `debug` or `-4`,
`info`, `warn`, `warning`, or `2`, and `error` or `4`. Unset or unrecognized
values use `info`.

Enabled domains start independently. Calendar and Contacts discovery runs on the
first call for that domain. A temporary Calendar outage does not stop Mail or
Contacts. Mail-only operation does not require Calendar credentials or Calendar
discovery. The macOS helper domains start no helper at boot. The first tool
call of a helper domain starts it on demand, and so does `icloud_capabilities`
when Reminders is on.

Use `-version` to print the version. The optional
`-health 127.0.0.1:port` flag serves `/healthz` and `/status` on loopback. Both
endpoints return JSON with domains and rate limits. Enabled domains start as
`not_checked`; health polling does not create hidden network traffic. The
optional `-audit-format=json|text` flag selects the mutation audit format on
stderr. The default format is `json`.

## Permissions and tools

There are 32 permissions. Each one adds the tools or the effect of one row.
The server registers 8 tools with the default read-only profile, and 81 when
explicit permissions and domain gates enable every capability.
`icloud_capabilities` is always present. It shows the enabled domains and
tools, and it makes no account request. A disabled tool does not exist for the
host: the server does not put it in the tool list.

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
| `drive.read` | `list_drive_items`, `get_drive_item`, `read_drive_file`, `download_drive_item`, `list_drive_file_versions`, `read_drive_file_version` | Yes |
| `drive.write` | `create_drive_folder`, `write_drive_file`, `move_drive_item`, `evict_drive_item`, `restore_drive_file_version`. Needs `drive.read` | Yes |
| `drive.delete` | `delete_drive_item`. Needs `drive.read` | Yes |
| `photos.read` | `list_photo_albums`, `search_photos`, `get_photo_metadata`, `export_photo_jpeg` | Yes |
| `photos.write` | `update_photo`, `create_photo_album`, `add_photos_to_album`. Needs `photos.read` | Yes |
| `music.read` | `list_music_playlists`, `get_music_playlist`, `search_music_library`, `search_music_catalog`, `list_recently_played` | No |
| `music.write` | `create_music_playlist`, `add_tracks_to_music_playlist`. Needs `music.read`. Scope: playlist identifiers | Yes |
| `maps.read` | `get_travel_time`, `search_places`, `geocode_address`, `reverse_geocode`. Sends the query to Apple | No |

The "Resource scope" column shows the permissions that you can also use as an
action in `ICLOUD_MCP_RESOURCE_SCOPES`. The other permissions have no scope
action of their own. A scope limits a permission. It never grants one.

A permission is not sufficient for an optional domain. The domain switch must
also be on: `ICLOUD_MCP_ENABLE_CONTACTS`, `ICLOUD_MCP_ENABLE_MAIL`,
`ICLOUD_MCP_ENABLE_REMINDERS`, `ICLOUD_MCP_ENABLE_DRIVE`,
`ICLOUD_MCP_ENABLE_PHOTOS`, or `ICLOUD_MCP_ENABLE_MAPS`. A preset of `icloud-mcp setup` sets the switches
for you. See [presets](setup.md#presets).

## Supported profiles

These complete JSON files use Claude Desktop's `mcpServers` stdio shape.
Merge exactly one `icloud` entry into your host configuration.
Replace the absolute command and secret paths. Do not put passwords in JSON.
Each secret file must be regular, at most 4 KiB, and mode 0600 or stricter.
The file must belong to you or to root. The server resolves a symbolic link to
the secret file, so a projected secret mount applies.
The binary does not expand `~` or shell variables in paths.

### Recommended read-only first run

| Profile | Explicit permissions | Resources |
|---|---|---|
| [Calendar](../examples/profiles/calendar-read-only.json) | `calendar.read` | All calendars, reads only |
| [Calendar and Contacts](../examples/profiles/calendar-contacts-read-only.json) | `calendar.read,contacts.read` | All calendars and address books, reads only |
| [Mail](../examples/profiles/mail-read-only.json) | `mail.read` | Exact mailbox `INBOX` |

All three set `ICLOUD_MCP_READ_ONLY=true`. No mutation or send tool is registered.
They also set an explicit permission list. Unrelated optional gates cannot add
capabilities to that list. Contacts and Mail permission tokens still require
their domain gate; a missing gate causes a boot error, not implicit access.

Mail-only uses `ICLOUD_MAIL_ADDRESS` and a separate `ICLOUD_MAIL_PASSWORD`.
It needs neither `ICLOUD_EMAIL` nor `ICLOUD_PASSWORD`. It constructs no Calendar
or Contacts client. Calendar and Contacts share the configured identity but keep
separate credential copies and transports. Mail keeps its own credentials and transports.

Replace `INBOX` only with an exact authorized mailbox name.
Optional read scopes use the same grammar described above.

### Effectful opt-in, not a first-run recommendation

| Profile | Explicit permissions | Authorized effects |
|---|---|---|
| [Scoped Calendar writes](../examples/profiles/calendar-scoped-write.json) | `calendar.read,calendar.write` | Create and update in selected calendars; no delete |
| [Exact-recipient Mail send](../examples/profiles/mail-exact-send.json) | `mail.send` | Send only to the exact recipient policy; no reads, reply, IMAP mutation, or Sent APPEND |

Both deliberately set `ICLOUD_MCP_READ_ONLY=false`. Select one only after you
authorize its effects. A host approval prompt does not replace server-side scopes.

The Calendar example sets both read and write scopes to `/cal/allowed/`.
This synthetic path is not an account path. First obtain paths with the read-only
Calendar profile and an authorized `list_calendars` call. Copy the exact selected
paths into both scope entries. Use commas to select more than one calendar.
Do not use `*` for a mutation scope. A scope restricts an existing capability;
it never grants the capability. Global read-only still removes these write tools.

The send example uses the non-deliverable placeholder `recipient@example.invalid`.
Replace it with exact recipients that you explicitly authorize. Each To, Cc, and
Bcc recipient must match. Mixed allowed and forbidden recipients fail before SMTP
submission. Never use `*`. The profile does not enable `reply_message`, Mail reads,
or Sent archival. Render real mail with the canonical template workflow described
in [Mail compatibility](mail-compatibility.md) and authorize each submission.

The `mail.send` permission is the only send grant. The deprecated
`ICLOUD_MCP_ENABLE_MAIL_SEND` is ignored, so this example does not set it.
Remove the permission or enable global read-only to revoke the grant, then restart.

## Offline profile validation

Run these commands from a source checkout with the documented Go toolchain and Python 3.
Choose a new absolute evidence directory outside the checkout:

```bash
GOMAXPROCS=4 GOFLAGS=-p=4 python3 cmd/icloud-mcp/setup_profiles_test.py \
  --output /absolute/private/evidence/profiles-run-1
GOMAXPROCS=4 go test -p 4 -race -json ./internal/mcptools ./cmd/icloud-mcp \
  -run '^TestSetupProfiles' -count=1 -timeout=120s \
  > /absolute/private/evidence/profiles-tests.jsonl
```

The Python check builds the actual binary. It reads the committed JSON, substitutes
only synthetic secret paths and the test binary, then initializes MCP over stdio.
It checks `tools/list`, `icloud_capabilities`, disabled-tool calls, and clean exit.
It uses an isolated HOME and synthetic mode-0600 secret files. It never calls a
live account tool or `-doctor`. Dependencies must already be available for a
fully disconnected build. Keep the result JSON, transcripts, and fixture identities private.

The Go scenarios load the same files and clear inherited `ICLOUD_*` values.
They verify exact manifests, unrelated gates, missing domain gates, safe
read-only defaults, explicit profiles, and denied effects. Genuine handlers and services use counted synthetic DAV and
verified STARTTLS Mail peers. Allowed writes and send must act exactly once;
forbidden resources and recipients must fail before backend access without disclosure.

This validates offline host JSON, CLI startup, and MCP behavior. It does not prove
a desktop GUI installation, Apple compatibility, or distribution installation.
After configuring your real host, compare `tools/list` with `icloud_capabilities.tools`
before any account call. Verify the enabled domains and `capabilityGroups`, not
only the tool count. `icloud_capabilities` does not display resource paths or recipients;
review those exact values in your local configuration as well.

## Authenticated diagnostics

`-doctor` is a separate authenticated read-only **network operation**, not an
offline profile validator. It runs bounded probes and exits. Each enabled
network domain has a 10-second probe timeout. Each enabled helper domain has 30
seconds for the helper launch and the status exchange, the same bound as
`icloud-mcp helper status`: the LaunchServices open step and the helper socket
wait each get that whole 30 seconds, where a tool call keeps 10 seconds for the
open step and 5 seconds for the socket wait. Exit status is 0 when all enabled
domains are ready, 1 on a failed probe, and 2 for an invalid output format.

The diagnostic discovers Calendar collections and Contacts address books.
For Mail, it lists mailboxes and can select one read-only to inspect capabilities.
It does not apply MCP resource filtering to these discovery probes.
It never submits SMTP, verifies recipient delivery, or makes account changes.
It prints no identities, passwords, secret paths, or resource names.

Reminders, iCloud Drive, Photos, and Maps are checked locally when their gate and a
permission enable them. The Maps check reads the status only and sends no query to Apple. Doctor asks the installed helper for its status, which
proves that the app is present, that its signature is accepted, and that the
privacy grant exists. That exchange changes nothing, and a disabled domain is
never probed. A missing helper, a refused signature, or a missing grant makes
doctor exit 1. On a platform other than macOS these domains report `unavailable`
with reason `not_darwin`, not ready, and the text report adds the next steps:
disable Reminders, iCloud Drive, Photos and Maps, or use a setup preset that leaves
them out. The JSON report carries the reason and keeps its shape. The JSON
report lists every capability
token under `capabilities`, and each helper entry adds `helperVersion`,
`macOSVersion`, and `authorization`.

Only run it after separate authorization for those diagnostic reads.
For the unrestricted Calendar read-only profile, use the same identity and permissions:

```bash
env -i \
  ICLOUD_EMAIL=file:///Users/you/.config/icloud-mcp/email \
  ICLOUD_PASSWORD=file:///Users/you/.config/icloud-mcp/password \
  ICLOUD_MCP_READ_ONLY=true ICLOUD_MCP_PERMISSIONS=calendar.read \
  /Users/you/go/bin/icloud-mcp -doctor -doctor-format=json
```

Replace only the absolute paths. Contacts diagnostics also need the Contacts read
permission and domain gate. For scoped Calendar or Mail profiles, doctor can discover
outside the MCP resource allowlist. Do not treat its output as scope conformance.
Do not run doctor under the send-only profile: it would attempt IMAP diagnostics
despite the absence of `mail.read`. Validate send capabilities locally instead.
Use a separately authorized read configuration if broader network diagnostics are needed.
Do not remove scopes or add permissions merely to make a diagnostic pass.

## v1.0.0 default migration

The v1.0.0 default is read-only. With no `ICLOUD_MCP_PERMISSIONS`, an unset
`ICLOUD_MCP_READ_ONLY`, and any credential set, the server exposes no effectful
Calendar, Contacts, or Mail tool.

- A domain switch enables reads only. `ICLOUD_MCP_ENABLE_CONTACTS`,
  `ICLOUD_MCP_ENABLE_MAIL`, `ICLOUD_MCP_ENABLE_MAIL_WRITE`, and
  `ICLOUD_MCP_ENABLE_MAIL_SEND` never grant an effect.
- `ICLOUD_MCP_READ_ONLY=false` does not grant an effect.
- Name each effect in `ICLOUD_MCP_PERMISSIONS`, then keep the required domain
  gate and any exact recipient or resource scope.
- `ICLOUD_MCP_READ_ONLY=true` still removes every mutation and send, even when
  the permission list names one.

Migration from a v0.x configuration that relied on implicit writes:

```text
# before: write tools appeared without ICLOUD_MCP_PERMISSIONS
ICLOUD_MCP_READ_ONLY=false

# after: name the exact Calendar effects
ICLOUD_MCP_READ_ONLY=false
ICLOUD_MCP_PERMISSIONS=calendar.read,calendar.write,calendar.delete
```

Contacts add `contacts.write` or `contacts.delete`; Mail adds `mail.mutate`,
`mail.trash`, `mail.send`, or `mail.archive`. Keep `ICLOUD_MCP_READ_ONLY=true`
for read-only users. Validate the resulting manifest before an authorized
operation.

## Dates

- Calendar **input** `start` and `end` accept RFC3339 with an offset. They also
  accept wall-clock values without an offset in `ICLOUD_MCP_DEFAULT_TZ`. Use
  values without an offset for the user's local time. Recurring creates and
  creates with an explicit timezone write TZID and VTIMEZONE. Non-recurring
  timed creates default to UTC `Z` on the wire. All-day creates use
  `VALUE=DATE`.
- Calendar **output** uses RFC3339 for timed events. It always includes an
  explicit numeric offset in `ICLOUD_MCP_DEFAULT_TZ`, never bare `Z`. All-day
  dates use `YYYY-MM-DD`. See `calendar_capabilities.outputFormat`.
- Contacts birthdays: write `YYYY-MM-DD` only.
- Mail search: `since` inclusive, `before` exclusive (`YYYY-MM-DD`).

## Host configuration

Host field names differ. Use the host's custom stdio server option.
`icloud-mcp config --host <name> --preset <preset>` prints the exact block for
this binary, and `--write` merges it into the documented JSON file after a
timestamped backup. It supports `claude-code`, `claude-desktop`, `hermes`,
`codex`, `cursor`, `vscode`, `zed`, and `generic`. See the
[host configuration generator](setup.md#host-configuration-generator) for the file locations, the
formats, and the reason a YAML or TOML file stays a paste.

The following JSON object shows the required process configuration:

```json
{
  "mcpServers": {
    "icloud": {
      "command": "/Users/you/.local/bin/icloud-mcp",
      "env": {
        "ICLOUD_EMAIL": "file:///private/path/icloud-email",
        "ICLOUD_PASSWORD": "file:///private/path/icloud-password",
        "ICLOUD_MCP_READ_ONLY": "true",
        "ICLOUD_MCP_PERMISSIONS": "calendar.read",
        "ICLOUD_MCP_ENABLE_CONTACTS": "false",
        "ICLOUD_MCP_ENABLE_MAIL": "false",
        "ICLOUD_MCP_DEFAULT_TZ": "Europe/Paris"
      }
    }
  }
}
```

Use absolute paths for the binary and secret files. Each secret file must be a
regular file of 4 KiB or less. Its mode must be 0600 or stricter.

Pass boolean values as strings. For YAML hosts, quote every boolean:

```yaml
ICLOUD_MCP_READ_ONLY: "true"
ICLOUD_MCP_ENABLE_CONTACTS: "false"
```

An unquoted YAML boolean becomes a host-side boolean. Some hosts reject it
before the server starts. See the [configuration reference](#configuration-reference)
for all 25 product variables.

## Effect confirmation

`ICLOUD_MCP_CONFIRM_EFFECTS` makes the server ask the user before a covered
effect. It is off by default and it adds no capability: a covered tool stays
granted, and the confirmation only gates its effect.

| Value | Covered tools |
|-------|---------------|
| `off` | none |
| `destructive` | every tool whose annotations declare `destructiveHint=true`, plus `send_message` and `reply_message` |
| `all` | every tool that is not declared read-only |

Under `destructive`, these mutations run without a prompt, because their
annotations declare `destructiveHint=false`:

| Domain | Mutations without a prompt under `destructive` |
|--------|-----------------------------------------------|
| Calendar | `create_event`, `create_calendar` |
| Contacts | `create_contact`, `create_contact_group` |
| Mail | `set_message_flags`, `stage_attachment`, `create_draft`, `create_mailbox`, `rename_mailbox` |
| Reminders | `create_reminder`, `create_reminder_list` |
| iCloud Drive | `create_drive_folder`, `download_drive_item`, `evict_drive_item` |
| Photos | `update_photo`, `create_photo_album`, `add_photos_to_album` |
| Apple Music | `create_music_playlist`, `add_tracks_to_music_playlist` |

Select `all` to ask before each of them.

The server asks once per covered call, using the MCP elicitation feature. The
prompt carries a bounded summary built from the call arguments only: the tool
name, the identifying fields, a recipient count, and a body size. It never
quotes Calendar, Contacts, or Mail text that the server read from iCloud, so
remote data cannot address the person who answers. Allowed values are quoted on
one line and capped at 512 bytes.

The decision has three outcomes:

- Accept with the `confirm` field set to true runs the effect, and the tool
  returns its normal result. An accept without that field, or with any other
  value, counts as a decline: it returns `declined_by_user` and runs nothing.
- Decline returns `declined_by_user` and runs nothing.
- Cancel returns `canceled_by_user` and runs nothing.

A user who declines or cancels leaves no accepted confirmation. The next call
asks again.

### Host support

The server checks the elicitation capability on every request. It never infers
the capability from an earlier request.

- A host that declares no elicitation capability receives
  `confirmation_unsupported`. The message tells the operator to disable the
  setting or to use a host with elicitation. The server never skips the
  question, and it never runs a covered effect unconfirmed.
- A host on protocol `2026-07-28` or later receives one `input_required` result
  with an `elicitation/create` request and an opaque `requestState`. It answers
  the prompt, then retries the call with `inputResponses` and the same
  `requestState`. The server generates that state at random and binds it to
  those exact arguments. One state authorizes one attempt: the server retires it
  when the answer arrives, and an unknown, expired, reused, or differently bound
  state returns `confirmation_invalid`. The state expires with the confirmation
  bound. The host owns the wait for its user.
- A host on an earlier protocol receives one server-initiated
  `elicitation/create` request. The server waits at most 20 seconds, below the
  25 second tool deadline. No answer returns `confirmation_timeout` and runs
  nothing. The wait is not charged to the effect: after an accept the effect
  keeps the tool deadline it would have had, moved by the time the answer took.
  The server waits for that effect until its moved deadline plus the two second
  grace, and never past 45 seconds from the start of the call, then returns the
  real result to the host. A slow decision therefore leaves the effect with its
  whole budget and the host receives what the effect returned, not a synthetic
  `timeout`. An effect that outlasts that bound ends in the synthetic timeout,
  and the server then keeps its handler slot until the effect exits. A caller
  cancellation before the tool deadline ends the call after the grace and stops
  the effect.

### Replay and idempotency

A keyed call is not asked twice for the same effect. After an accept, the
server keeps that decision for the tool and `idempotency_key` pair for 15
minutes, and it keeps it for 24 hours when the outcome is uncertain. A
retry with the same key and unchanged arguments re-enters the tool without a
second prompt. When the effect completed, the tool answers that retry from its
replay cache.

These cases ask again: a changed argument, a different key, an expired
decision, a replayed multi round-trip answer, and every call without
`idempotency_key`. A decline or a cancel is never remembered. A replayed answer
cannot run the effect twice: the state is already retired, so the server returns
`confirmation_invalid` and asks nothing.

### Operator notes

- A covered call writes one audit record with `domain=confirmation`,
  `resourceType=effect`, and `status=denied` when the server runs no effect. The
  record names no argument.
- A dry run of a covered tool still asks. The server does not inspect
  tool-specific arguments to decide what a call will change.
- Confirmation is not an authorization boundary. Permissions, ETags, and
  recipient allowlists still apply to an accepted call.

## Logs and health

Stdio transports reserve stdout for MCP traffic. The server writes operational
logs and mutation audit records to stderr. Mutation audits use JSON by default.

A supervisor can enable the optional loopback health endpoint:

```bash
icloud-mcp -health 127.0.0.1:8797
curl --fail http://127.0.0.1:8797/healthz
```

The endpoint returns JSON status, enabled domains, and rate limits. The listener
accepts loopback addresses only. Give each process a different port.

## Multiple accounts

One process uses one iCloud identity. Start a separate process for each account.
Give each process a separate environment and server name.

Use separate secret files for each account. A host uses the server name to
identify each tool set.

## Caller behavior

- For Calendar writes, use wall-clock values without an offset. Set
  `ICLOUD_MCP_DEFAULT_TZ` to the owner's IANA time zone.
- Calendar responses use RFC3339 with an explicit offset in that zone. See
  `calendar_capabilities.outputFormat`.
- For `create_event`, use `idempotency_key` as the resource UID. For
  `create_contact`, use `client_uid` or its `idempotency_key` alias.
- For `update_event` and `update_contact`, use `idempotency_key` with a strong
  `etag`.
- For a Contact group, read `list_contact_groups` or `get_contact_group` first,
  then send a strong `etag` to `update_contact_group` or `delete_contact_group`.
  A group write changes only the group card, never a member contact.
- Keep the `syncToken` from `get_contact_changes` and send it back unchanged. It
  is process-local: after a restart, call the tool without `sync_token` to take a
  new baseline. Never edit or store it for another address book.
- A deleted entry in `get_contact_changes` carries only `resource` and no `uid`,
  because CardDAV reports no data for it. Match it against your own snapshot.
- An entry with `undecodable: true` is a changed card that did not decode. It
  carries `resource` and `etag` but no `uid`, so no read or write can address
  it. Keep the new token and ask the user to fix the card in Contacts.
- Known update results stay for 15 minutes. Uncertain results stay for 24
  hours. See the [update contract](architecture.md#update-idempotency).
- Match the structured `code` field. See the [error codes](error-codes.md).
- Obey `retry_after_seconds` for `rate_limited` and `unavailable` errors.
- After an `outcome_unknown` update, read the resource before you select a new key.
- If the update cache is full, an immediate retry fails again. Reconcile the
  resource. Capacity returns when an uncertain entry reaches 24 hours or after a
  restart.

## Tool annotations

MCP annotations are untrusted hints, not an authorization boundary. The server
still enforces permissions, ETag preconditions, and allowlists on every call.

- With `ICLOUD_MCP_CONFIRM_EFFECTS` set, the server requests the confirmation
  itself, before the effect. See [effect confirmation](#effect-confirmation).
- Treat `destructiveHint=true` as a request for explicit confirmation. This
  includes `update_event`, `update_contact`, `update_contact_group`,
  `update_reminder`, every delete, move, trash, and send tool, because a call can
  clear, replace, remove, or permanently deliver data.
- `destructiveHint=false` marks additive creates and the reversible flag delta.
- `idempotentHint=false` means a repeated call can have an additional effect.
  Calendar and Contact updates change `SEQUENCE`, `DTSTAMP`, ETag, or
  synchronization state. A repeated conditional write can also fail with
  `concurrent_modification`.
- Every delete tool is idempotent in outcome: `delete_calendar`, `delete_contact`,
  `delete_contact_group`, `delete_drive_item`, `delete_event`, `delete_mailbox`,
  `delete_reminder`, and `delete_reminder_list` leave the resource absent, so a
  repeated call has no additional effect. A repeated call can still return
  `not_found` or a precondition error.
- `send_message` and `reply_message` are never automatically retried, and their
  `idempotency_key` is process-local and time-bounded.
