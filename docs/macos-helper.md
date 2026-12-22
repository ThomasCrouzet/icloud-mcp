# macOS helper

The macOS helper is one signed app, `IcloudMcpHelper.app`. It serves every
domain that needs a macOS privacy grant: Reminders, iCloud Drive, and Photos.
It also serves Maps, which needs no grant and is the one domain that sends
data to Apple. A user installs one app, and macOS asks for one grant per
domain that needs one.

The helper works only on macOS 14 or later, in the logged-in user session of
the Mac that runs `icloud-mcp`. It needs no Apple ID email or app-specific
password. The macOS privacy grant (TCC) belongs to the helper, not to the
server.

On Linux and Windows the helper domains stay unavailable:
`icloud_capabilities` reports reason `not_darwin`, and their tools return
`unavailable`.

## Setup

1. Get the signed helper. Each darwin release asset carries
   `IcloudMcpHelper.app`, signed with the project Developer ID, notarized, and
   stapled. Use one of these ways:

   - Homebrew installs the binary and puts the app in `/Applications`:

     ```bash
     brew install --cask thomascrouzet/tap/icloud-mcp
     ```

   - The `icloud-mcp-<version>-darwin-arm64.tar.gz` archive holds `icloud-mcp`
     and `IcloudMcpHelper.app` side by side.
   - The `icloud-mcp-<version>-darwin-arm64.mcpb` bundle holds the app in
     `server/IcloudMcpHelper.app`, next to `server/icloud-mcp`.

   To build the helper yourself, see [Development builds](#development-builds).
   A self-built helper is ad hoc signed unless you set `CODESIGN_IDENTITY`, and
   the release client does not accept it.

2. Check that the app is where the server looks for it. The server tries these
   places in order:

   - the path in `ICLOUD_MCP_HELPER` (an absolute path to the app bundle),
   - the path in `ICLOUD_MCP_REMINDERS_HELPER` (deprecated, one release, prints
     a warning),
   - the folder of the `icloud-mcp` binary,
   - `/Applications`,
   - `~/Applications`.

   The server looks for `IcloudMcpHelper.app` first and still accepts
   `IcloudMcpReminders.app` for one release, with a warning on stderr. The
   Homebrew cask and the archive need no setting. Copy the app from an archive
   to `/Applications` if the binary is somewhere else.

   ```bash
   export ICLOUD_MCP_HELPER="/Applications/IcloudMcpHelper.app"
   ```

3. Grant access once, in the user session, at the Mac:

   ```bash
   icloud-mcp helper authorize reminders
   ```

   Use `icloud-mcp helper authorize music` for the Apple Music prompt,
   `icloud-mcp helper authorize photos` for the Photos prompt and
   `icloud-mcp helper authorize drive` for the iCloud Drive prompt. The Drive
   prompt needs iCloud Drive on for this Mac. To change an answer later, use
   System Settings, Privacy and Security (Reminders, Photos, Media and Apple
   Music, or Files and Folders).

   The command starts the helper with `--request-access`. macOS shows two
   dialogs on the first launch of a downloaded app: the confirmation to open an
   app from the Internet, then the privacy prompt, for example "Allow
   IcloudMcpHelper to access your reminders?". Accept both.

   The command prints the status of each domain as JSON. It exits 0 only when
   Reminders, iCloud Drive, and Photos report `full_access` and Apple Music
   reports `authorized`, or when the one that you name does. Maps has no grant: it reports `not_required`, shows no
   dialog, and does not change the exit status when the helper answers.
   It waits up to 120 seconds, so the person at the Mac has time to answer.
   While it waits, it prints one line on stderr and asks for an answer. If
   nobody answers, the dialog can stay open; answer it, then run the command
   again.

   The domain argument is optional. Without it, the command runs for every
   domain that the helper serves.

4. Check the result without a prompt:

   ```bash
   icloud-mcp helper status
   ```

   This prints `helper_version`, `macos_version`, and `authorization` for each
   domain. It never asks for access.

5. Configure the server for the domain you want. See [Reminders](reminders.md),
   [iCloud Drive](drive.md), [Photos](photos.md), and [Maps](maps.md) for the
   tools and limits of each domain.

`icloud-mcp reminders authorize` still works and prints a deprecation line on
stderr. Use `icloud-mcp helper authorize reminders` instead.

The helper serves five domains. Four have their own grant, and Maps has none:

| Domain | Gate | Grant |
|--------|------|-------|
| Reminders | `ICLOUD_MCP_ENABLE_REMINDERS` | Prompt of the authorize command |
| iCloud Drive | `ICLOUD_MCP_ENABLE_DRIVE` | Prompt of the authorize command |
| Photos | `ICLOUD_MCP_ENABLE_PHOTOS` | Prompt of the authorize command |
| Apple Music | `ICLOUD_MCP_ENABLE_MUSIC` | Prompt of the authorize command. See [Apple Music](music.md) |
| Maps | `ICLOUD_MCP_ENABLE_MAPS` | None. `helper status` and `helper authorize` report `not_required` |

Maps and Music tools send data to Apple. Each `get_travel_time`, `search_places`, `geocode_address`, and `reverse_geocode` call sends its addresses, coordinates, or search text to Apple's Maps service, which answers through the signed helper. Each Music call sends its search text, playlist name, or song identifiers to Apple Music servers. The server process opens no network connection of its own. The other three domains read local data. See [Maps](maps.md) and [Apple Music](music.md).

The helper app is not sandboxed, so its `Info.plist` carries the usage strings
that macOS shows, and the entitlement file holds no App Sandbox key.
`icloud-mcp helper authorize drive` reads the iCloud Drive root once with
`--request-access`, so macOS shows the iCloud Drive prompt. If the person at
the Mac dismisses the prompt, set the grant in System Settings.

The grant is tied to the helper code signature. A new release keeps the same
Developer ID signature identity. A rebuilt ad hoc helper is a new app for macOS:
run the authorize command again after you change the helper. To remove access,
use System Settings, Privacy and Security.

## Requirements and limits

- The MCP host must start `icloud-mcp` in the logged-in user session. An SSH
  session of the same user works when that user is logged in at the Mac. A
  launch daemon or another user cannot use the grant.
- The prompt needs a person at the Mac. No tool call can grant access.
- The server starts no helper at boot. The first tool call of a domain or
  `icloud_capabilities` starts it. The helper exits after 60 seconds without a
  connection.
- Each `icloud-mcp` process starts its own helper, with a new random socket name
  and its own session token. The socket directory is
  `<user temp dir>/icloud-mcp-helper-<uid>/`, mode 0700, from
  `getconf DARWIN_USER_TEMP_DIR`. There is no fallback to `TMPDIR` or `/tmp`.
- The helper serves the domains that the launching client enables. When the
  client names a domain that this build does not serve, the helper starts and
  refuses that domain with `validation` and reason `unknown_domain`. A helper
  from a release before this change exits with status 2 instead, and the server
  reports `unavailable` with reason `launch_failed`. A request for a domain that
  the client did not enable returns `authorization` with reason
  `domain_not_enabled`.

## Slow requests and recovery

The helper gives each request a work budget: 10 seconds, 95 seconds for
`request_access`, 12 seconds for a Music call, 35 seconds for a Maps call, or
135 seconds for `restore_version` (the restore of a Drive file version, with an
upload wait of 120 seconds). A restore holds the single
change slot for that time, so other helper changes get `busy` until it ends. When the budget ends, the helper replies `timeout` with
reason `work_timeout` and stops waiting. The client reports a read as
`timeout` and a change as `outcome_unknown`. It never repeats a change. Read
the item again before a new change.

The work can continue after the reply. EventKit and PhotoKit calls cannot be
stopped. An iCloud Drive call can wait on a file coordination, for example
while another app holds the file. The helper cancels that coordination when
the budget ends, so the call returns. A coordination that was still blocked
makes no change. A write that was already inside the file write can land, so
the caller keeps `outcome_unknown`.

A Reminders, iCloud Drive, or Photos change that starts late does not run. The
helper checks the abandon signal right before the change request. For a Photos
change this is after the reads of the call (the asset and the album) and
immediately before the PhotoKit change request. When the signal is set, the
helper makes no change and replies `timeout` with reason `work_timeout`.

A request that still runs after its reply is a late request. While a late
change runs, the helper refuses each other change with `unavailable` and
reason `busy`. Reads continue. The helper does not exit on idle while a late
request runs.

The helper stops itself when a late request runs 10 times its budget (100
seconds for a normal request), or when late requests hold all 16 connection
slots. It removes its socket, lets the other open connections get their
replies, writes one line to standard error, and exits with status 4. The next
tool call finds no socket and starts a new helper. You do not need to stop the
helper by hand. A change that was late at the exit can have been made or not:
it already returned `outcome_unknown`.

## Older helper and new tools

The server and the helper app ship together. A helper app older than the server
does not know a newer operation, and answers `validation` with reason
`unknown_op`. The three file version tools (`list_drive_file_versions`,
`read_drive_file_version`, `restore_drive_file_version`) need the helper of the
same release. Update `IcloudMcpHelper.app` when a call returns `unknown_op`.

## Upgrade from IcloudMcpReminders.app

Version 1.9 renames the helper app to `IcloudMcpHelper.app`, with the bundle
identifier `io.github.thomascrouzet.icloud-mcp.helper`. The new app is a new
privacy principal for macOS, so you need one new Reminders grant:

1. Upgrade with Homebrew or replace the app from the release archive. The
   Homebrew cask removes `/Applications/IcloudMcpReminders.app` on upgrade.
   Remove a manual copy in `~/Applications` yourself.
2. Run `icloud-mcp helper authorize reminders` and accept the prompt again.
3. Optional: remove the stale `IcloudMcpReminders` entry in System Settings,
   Privacy and Security, Reminders.

The server keeps reading `ICLOUD_MCP_REMINDERS_HELPER` and
`IcloudMcpReminders.app` for one release and prints a deprecation warning.

## Troubleshooting

Start with `icloud-mcp -doctor`. It reports the status of each enabled helper
domain and exits 1 when one of them is not ready.

- `unavailable` with reason `helper_not_found`: the app is not in any place
  from step 2. Copy it to `/Applications` or set `ICLOUD_MCP_HELPER`.
- `unavailable` with reason `launch_failed`: macOS did not start the app, or its
  socket did not appear in time. The first launch of a quarantined copy waits
  for the confirmation to open the app. Accept it. If the command still fails,
  run `icloud-mcp helper authorize reminders` again. A helper from an older
  release also fails this way for a domain that it does not serve, for example
  Maps: it exits with status 2 at start. Install the helper from the same
  release as the binary.
- `validation` with reason `unknown_domain` or `unknown_op`: the installed
  helper is older than the binary. Install the helper from the same release.
- `unavailable` with reason `helper_identity_mismatch`: the client refuses the
  app, because its signature is not the project Developer ID or the app name
  does not match. Install the signed helper from a release asset.
- `unavailable` with reason `insecure_socket_dir`: the per-user temporary
  directory is not available, or the socket directory or token file is not
  private to the current user. Check `getconf DARWIN_USER_TEMP_DIR` and remove
  `<user temp dir>/icloud-mcp-helper-<uid>/` when no server runs.
- `protocol_error` with reason `helper_version_mismatch`: the client and the
  helper speak different protocol versions. Install the helper from the same
  release as the binary.
- `unavailable` with reason `helper_filter_unsupported`: `list_photo_albums`
  got a `kind` filter, and the installed helper is older than the filter. The
  client sets this reason, and a retry cannot clear it. Install the helper from
  the same release as the binary, or list without `kind`.
- `authorization` with reason `tcc_not_determined`: nobody answered the prompt
  yet. Run the authorize command again.
- `authorization` with reason `tcc_denied`: the grant is off in System Settings,
  Privacy and Security. Turn it on for `IcloudMcpHelper`.

See [error codes](error-codes.md) for every reason.

## Boundaries

The helper accepts only the signed `icloud-mcp` binary as its client:
identifier `io.github.thomascrouzet.icloud-mcp` and a Developer ID certificate
of team `7LJSG2GM3X`. Any other client gets no reply: the helper closes the
connection, so that client sees `unavailable` with reason `helper_closed` on a
read and `outcome_unknown` on a write. The helper checks the client signature
before it reads the request. The client checks the helper signature before it
sends the session token.

The macOS grant belongs to the helper, not to one MCP host. After the grant, any
process of the same user that can run the signed `icloud-mcp` gets the domain
access through its own helper. `ICLOUD_MCP_PERMISSIONS`,
`ICLOUD_MCP_RESOURCE_SCOPES`, and `ICLOUD_MCP_READ_ONLY` bind only the MCP caller
of one server process. To remove that access, remove the grant in System
Settings.

## Development builds

The client checks the helper code signature before it sends the session token.
The default requirement is the bundle identifier
`io.github.thomascrouzet.icloud-mcp.helper` and a Developer ID certificate of
team `7LJSG2GM3X`. An ad hoc signed helper does not meet it, and the tools
return `unavailable` with reason `helper_identity_mismatch`. The release helper
also refuses an ad hoc signed client.

A development pair pins each side to one local binary by its cdhash:

```bash
# 1. The client, with the development tag.
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -tags icloudmcp_dev_adhoc_helper -o bin/icloud-mcp-dev ./cmd/icloud-mcp
client=$(codesign -dvvv bin/icloud-mcp-dev 2>&1 | sed -n 's/^CDHash=//p')
# 2. The helper, pinned to that client.
app=$(scripts/build-macos-helper.sh --dev-client-cdhash "$client" | tail -n 1)
# 3. Run the client with the helper pin.
export ICLOUD_MCP_DEV_HELPER_CDHASH=$(codesign -dvvv "$app" 2>&1 | sed -n 's/^CDHash=//p')
export ICLOUD_MCP_HELPER="$app"
```

The helper flag sets the Swift condition `ICLOUDMCP_DEV_CLIENT_PIN` and writes
the client cdhash to the helper `Info.plist`. That helper accepts only this
client and prints a warning at start. The client reads the helper cdhash from
`ICLOUD_MCP_DEV_HELPER_CDHASH`. Only a build with the development tag reads that
variable; it is not a product variable. The client pin is part of the signed
helper, so the helper pin cannot be part of the client binary. A rebuilt client
needs a rebuilt helper and a new macOS grant.

A development client without a valid `ICLOUD_MCP_DEV_HELPER_CDHASH` starts no
helper and returns `unavailable` with reason `dev_helper_not_pinned`. It prints a
warning at start. Never ship or install either development binary. The Makefile,
the Swift manifests, and the workflows never set the tag, the Swift condition,
or the flag, and tests keep it that way.
