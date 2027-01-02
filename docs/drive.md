# iCloud Drive

iCloud Drive tools read and change the files of the iCloud Drive folder of the
logged-in user. They run on macOS 14 or later, in the user session, through the
signed [macOS helper](macos-helper.md). The helper reads the folder directly
with Foundation, and it owns the macOS grant. The server never contacts iCloud
and never reads a file outside the iCloud Drive folder.

On Linux and Windows the domain reads nothing. The capability plan has no
platform switch, so an explicit `ICLOUD_MCP_ENABLE_DRIVE` gate and its tokens
still register the tools, as they do for Reminders: every call returns
`unavailable` with reason `not_darwin`. Without the gate the tools are absent
from `tools/list`, and `icloud_capabilities` reports no Drive domain.

## Setup

1. Install the signed helper, as [macOS helper](macos-helper.md) describes.
2. Grant access once, in the user session, at the Mac:
   `icloud-mcp helper authorize drive`. The helper reads the iCloud Drive
   folder once, and macOS asks "IcloudMcpHelper would like to access files in
   your iCloud Drive". Accept it. iCloud Drive must be on for this Mac
   (System Settings, Apple Account, iCloud, iCloud Drive). To change the
   answer later, use System Settings, Privacy and Security, Files and Folders.
3. Set `ICLOUD_MCP_ENABLE_DRIVE=true`, or name the Drive tokens in
   `ICLOUD_MCP_PERMISSIONS`. The gate alone grants reads only.
4. Optional: restrict the folders with `ICLOUD_MCP_RESOURCE_SCOPES`.

`icloud-mcp helper status` prints the Drive status without asking for access.
The `authorization` value is `full_access` when the helper can list the folder,
and `denied` otherwise.

## Tools

| Tool | Token | Effect |
|------|-------|--------|
| `list_drive_items` | `drive.read` | One folder, sorted by name, with `next_after` for the next page |
| `search_drive_items` | `drive.read` | Searches the names and metadata below one folder, in path order, with `next_after` for the next page |
| `get_drive_item` | `drive.read` | Metadata of one item, including the `modified` token |
| `read_drive_file` | `drive.read` | UTF-8 text of one file, at most 262,144 bytes |
| `download_drive_item` | `drive.read` | Downloads an iCloud-only item to the local disk. It does not wait |
| `list_drive_file_versions` | `drive.read` | Lists the earlier versions of one file that are stored on this Mac, at most 50 rows |
| `read_drive_file_version` | `drive.read` | UTF-8 text of one earlier version, at most 262,144 bytes |
| `create_drive_folder` | `drive.write` | Creates one folder |
| `write_drive_file` | `drive.write` | Creates a file, or replaces one only with its `modified` token |
| `move_drive_item` | `drive.write` | Moves or renames one item. The target must not exist |
| `evict_drive_item` | `drive.write` | Removes the local copy to free space. The item stays in iCloud |
| `restore_drive_file_version` | `drive.write` | Destructive. Replaces the current text of a file with an earlier version, only with the current `modified` token. Waits at most 120 seconds until iCloud reports the file as uploaded, and does not wait when macOS says that the file is not an iCloud item. A success proves the text on this Mac (`local_restored`), and `upload_state` is always `unconfirmed` |
| `delete_drive_item` | `drive.delete` | Moves one item to the Trash after an exact name confirmation. A folder that holds entries needs `recursive` |

Global read-only removes every write and delete tool. A write or delete token
needs `drive.read`: the server cannot name an item without it.

## Paths

A path is absolute inside the iCloud Drive root, for example
`/Reports/q3.txt`. `/` is the root. A relative path is accepted and becomes
absolute. The server and the helper apply the same rules:

- Empty segments collapse, so `//a//b` is `/a/b`.
- `.` and `..` are refused, and a path above 64 components or 1,024 bytes is
  refused.
- Each component is Unicode NFC and at most 255 bytes.
- A path that goes through a symbolic link is refused. A symbolic link itself
  is reported with kind `symlink`, and the helper never follows it.
- A control character is refused.

The server checks these rules before any helper call, and the helper checks
them again.

## Listing

`list_drive_items` reports one folder, sorted by name:

- A hidden entry, whose name starts with `.`, is not reported.
- An item that iCloud keeps as a stand-in file, `<name>.icloud`, is reported
  under the real name `<name>`, with `size` null and `download_state`
  `not_downloaded`. Call `download_drive_item` to make it local.
- A package folder, for example an app or a presentation, is reported with
  kind `file`. A listing never walks into it.
- `truncated` is true when the folder holds more entries after `next_after`.
  The helper keeps only the rows of one page in memory, so a folder of any
  size lists in bounded memory, and the pages stay exact by name.

`get_drive_item` and `read_drive_file` take the real name. A hidden item is
reachable by its path even when a listing does not show it.

## Limits

| Limit | Value |
|-------|-------|
| Rows of one listing | 100 by default, 200 maximum |
| Text of one read | 65,536 bytes by default, 262,144 maximum |
| File size that one read opens | 4 MiB; a larger file returns `payload_too_large` |
| Text of one write | 262,144 bytes |
| Value of one item | 1 MiB per helper reply |

`read_drive_file` never downloads an item. It returns at most `max_bytes` bytes
of text and stops at a character boundary. A longer file reports
`truncated: true`, also when the file system reports no size for the item. A
file that is in iCloud only returns `unavailable` with reason
`not_downloaded`: call `download_drive_item` first, then read again. A binary
file returns reason `not_text`.

The helper bounds a reply by its encoded size, and JSON escapes some text
longer than its bytes: a control character takes six bytes, and a quote or a
backslash takes two. A read of such a text, above roughly 174,000 control
characters, would exceed the 1 MiB reply. The helper then returns
`payload_too_large` with reason `field_too_large`, before it builds the reply,
instead of losing it to the frame. Read a smaller range with `max_bytes`, or
open the file on the Mac.

`write_drive_file` sends the whole text in one request line, and the server and
the helper accept 2 MiB there, so a 262,144-byte text fits even when every byte
escapes to six bytes.

## Conflict and write rules

`get_drive_item` returns `modified`, a UTC timestamp with nanoseconds, for
example `2026-12-05T20:54:06.389100400Z`. This is the full precision of the
file system, so a change in the same millisecond as the read still changes the
value. Treat the value as opaque and pass it back unchanged. A replace needs
that value in `if_modified`:

- The file exists and `if_modified` is absent: `conflict` with reason
  `already_exists`.
- The file changed since the read: `conflict` with reason `stale` and
  `details.current_last_modified`.
- The file is absent and `if_modified` is present: `not_found`.
- `if_modified` holds a millisecond value from an earlier release: the
  value cannot prove that the file is unchanged, so the reply is `conflict`
  with reason `stale`. Read the item again and retry with the new value.

The helper checks the existence and the `modified` token inside the
coordinated write, so a change that lands after the read is a conflict and
never a silent lost update, and a create uses an exclusive open, so it never
replaces a file that another writer put there.

A create, write, move, delete, or evict is never replayed. A reply that is lost
after dispatch returns `outcome_unknown`, and the caller reads the item again
before a retry.

`delete_drive_item` needs `confirm_name`, the exact last path segment. A
different value returns `validation` and reaches no file. The helper moves the
item to the Trash with `trashItem`. When a write would replace content, the
call declares `destructiveHint`.

A folder that holds entries is refused with `validation` and reason
`directory_not_empty`, unless the call passes `recursive: true`. With
`recursive: true` the helper moves the folder and its whole content to the
Trash in one `trashItem` call. It is the only recursive effect of the domain,
and `confirm_name` still has to repeat the folder name exactly.

`download_drive_item` writes the local copy on the Mac and changes nothing in
iCloud Drive, so `drive.read` is enough. It declares `readOnlyHint=false`,
because a tool that writes the disk is not a read. `evict_drive_item` declares
`readOnlyHint=false` for the same reason.

## Search

`search_drive_items` finds items below one folder by their metadata. It never
reads the content of a file, and it starts no download.
[Decision 0020](decisions/0020-drive-search.md) records the design, and
[research note 0012](research/0012-drive-search-live-20270102.md) the live
measurements.

| Argument | Meaning |
|---|---|
| `root` | Required. The folder to search. `/` is the whole iCloud Drive. The folder itself is not a row |
| `name_contains` | A part of the item name, 1 to 255 bytes. Case does not count, accents do |
| `kind` | `file` or `folder`. Without it, the rows also hold links |
| `modified_from`, `modified_to` | RFC 3339 moments with an offset. Both ends are part of the range |
| `limit` | Rows of one page. The default is 100 and the maximum is 200 |
| `after` | The `next_after` of the page before. Keep the other arguments equal |

A row has the fields of `list_drive_items`. The order is the path, compared
component by component: a folder, then its content, then the next name.

**Read every page.** `truncated` is true exactly when `next_after` is present. One
call stops at its row limit, after 8 seconds, or after 200,000 new names. A later
page reads the names of the folders above the cursor again. Only the time limit
counts these names. Each stop gives a cursor, or an error when the call reached no
new item. So a page can be empty and still have `truncated: true`. Repeat the call
with `next_after` until `truncated` is false. You have then seen every match. An
item that is added, moved, or renamed during the paging can be missed or stale.

`skipped` counts the items of the page that the helper could not look at: a
folder that macOS refuses, or a path above the limits of this page. A result with
`skipped` above 0 can miss items. An item counts on one page only, so you can add
the values of all pages.

One folder with more than 200,000 items, hidden items included, returns
`payload_too_large` with reason `too_many_results`. Search a folder below it, or
list it with `list_drive_items`.

When a link takes the place of a folder during the walk, or the folder is moved
or renamed, the helper drops the names and the rows of that folder and counts
the folder in `skipped`. It checks the real path of a folder after it reads the
names, and again after each group of rows: before it enters a child folder, at
the end of the folder, and at the end of the page. A local process that puts a
link in place and removes it between two checks is not detected. Such a row can
hold the name, size, and date of an item outside the folder, but never its
content.

The search reports a symbolic link and never follows it. It reports a package as
a file and never looks inside. A `root` that is a link is refused with reason
`symlink_refused`. A `root` that is a package, or a folder inside one, returns
`not_found`. `list_drive_items` has no such rule.

With `ICLOUD_MCP_RESOURCE_SCOPES`, `root` can be inside an allowed folder or above
one. A search above returns only the items of the allowed folders, and the
helper does not read the names of the other folders. Any other `root` returns
`authorization` with reason `out_of_scope`.

## File versions

Three tools work on the earlier versions of one file. Decision 0013 records the
design, and probe 0009 records the measurements.

The list shows the versions that are stored on this Mac. A normal write stores
none there, so an empty list is not a fault. iCloud can keep the text that a
write or a restore replaced. macOS reports such a version through another call,
and these tools do not list it, read it, or restore it. So the list is not a
full history, and this server cannot undo a write.

- `list_drive_file_versions` takes `path`. It returns `versions` and
  `truncated`. The current file is the first row, with `current: true`. The
  other rows follow, newest first. A row has `version_id`, `modified`, `local`,
  and `conflict`. The list holds at most 50 rows. A longer list is cut, and
  `truncated` is `true`. The tool does not name the computer that saved a
  version.
- `read_drive_file_version` takes `path` and `version_id`. It returns the UTF-8
  text of that version with `truncated`, in the form of `read_drive_file`. The
  limit is 262,144 bytes and cannot change. A version that is not local
  downloads first, so the reply can come after a delay. A version that is not
  UTF-8 text returns `unavailable` with reason `not_text`.
- `restore_drive_file_version` takes `path`, `version_id`, and `modified`, the
  current `modified` token from `get_drive_item`. It returns `item`, the new
  state of the file, and `bytes`, the number of bytes written. `local_restored`
  is `true`: the helper read the file back on this Mac, and it holds exactly the
  content of the version. `upload_state` is always `unconfirmed`: no macOS signal
  proves that this change reached iCloud.

`version_id` is opaque. Pass the value back unchanged. It has at most 1,024
characters, and the server and the helper check the length and the alphabet
only. The helper looks the value up among the versions of the named file. A
value that matches no version of the file returns `not_found` with reason
`version_not_found`. A value that belongs to another file returns `validation`
with reason `version_not_for_item`. A value that names the current file returns
`validation` with reason `version_is_current`. A restore of a conflict version
returns `validation` with reason `version_is_conflict` before any write. List
and read still show a conflict version, with `conflict: true`, because ADR 0013
ships no conflict resolution.

A file that was renamed can have a version with another file name extension, for
example `notes.md` that became `notes.txt`. The macOS call would give the file
the old extension, and it would replace a file that already has that name. A
restore of such a version returns `validation` with reason
`version_type_differs` before any write. Read the version with
`read_drive_file_version`, then write its text with `write_drive_file`.

The helper matches a `version_id` against the versions of the named file. When
nothing matches, it checks at most 64 visible files of the same folder. A
`version_id` of a file outside that check, or of a file in another folder,
therefore returns `version_not_found`, and `version_not_found` can stand for a
version of another file.

The path rules of this page apply to all three tools: a path through a symbolic
link is refused, and the root is not a file. Resource scopes apply to all
three: `drive.read` covers the list and the read, and `drive.write` covers the
restore. Global read-only keeps the list and the read, and removes the restore.

A restore replaces the current text with the text of the version. This server
cannot undo it, so the tool declares `destructiveHint`. The helper compares `modified` inside the file
coordination, and a changed file returns `conflict` with reason `stale` and
`details.current_last_modified`. The coordination can be abandoned, as for the
other writes. After the write, the helper waits at most 120 seconds until
iCloud reports the file as uploaded. That report can be older than the restore,
so `upload_state` stays `unconfirmed` (see below). When iCloud does not report the file as uploaded in that time, the
call returns `outcome_unknown` with reason `unconfirmed`. The local file may
already hold the restored text. The server does not repeat the write. Read the
item with `get_drive_item`, and restore again only with its new `modified`.

After the replace call, the helper reads the state of the file again in the same
coordination, and that state decides.

- The replace call fails and the file is proven unchanged: the call returns
  `internal_error` with reason `file_error`, and the file keeps its text. The
  file is proven unchanged only when its inode, size, modification date, and
  change date equal the values from before the call. The change date moves on
  every write, so any sign of a write after a failure is not "unchanged".
- The replace call fails and the file changed, or its state cannot be read: the
  call returns `outcome_unknown` with reason `unconfirmed`.
- The replace call returns without an error: the bytes decide. A file that holds
  exactly the content of the version is a success, with `local_restored: true`.
  Any other bytes give `outcome_unknown`, never a success.
- The file changes during the read-back or during the upload wait: the call
  returns `outcome_unknown`, because the file can hold another text than the
  helper read back. After the compare, the inode, size, and modification date must
  equal the values from before it.

The read-back runs on each restore. The coordination blocks other writers for a
time that grows with the file size. The compare stops when the work budget
ends, except for a package, which is a folder. A writer that ignores file
coordination and sets the old modification date again is not detected. For a
package, the check covers the folder itself, not each file in it.

A file that macOS does not report as an iCloud item has nothing to upload. The
expected cases are a Mac with iCloud Drive turned off or signed out, and a name
that iCloud does not sync, such as `*.nosync`. No signed-out Mac was tested. A
restore of such a file still writes the text. Then the wait runs for the full
120 seconds, the helper holds the single change slot for that time (see below),
and the call ends as `outcome_unknown` with reason `unconfirmed`. The restored
text is already in the file, and no upload follows, so the upload part of the
unknown outcome does not apply. Read the item with `get_drive_item` to see the
result. The helper does not skip this wait for such a file. The system can give
the same answer for "not an iCloud item" and for "unknown", and only an explicit
answer ends the wait at once.

The 120 second wait sits inside longer deadlines, so the inner layer reports
the real result first:

| Layer | Deadline |
|-------|----------|
| Upload wait in the helper | 120 s |
| Helper work budget | 135 s |
| Connector exchange | 140 s |
| Tool deadline of the restore | 150 s |

A restore holds the single change slot of the helper for up to 135 seconds. In
that time the helper refuses each other change that goes through the same
helper, with `unavailable` and reason `busy`. Each server process starts its
own helper, so only the changes of this server process wait. Reads continue.
Wait for the restore to end before the next write.

A helper that is older than the server answers `validation` with reason
`unknown_op` to a tool that it does not know.

Update the server and `IcloudMcpHelper.app` together. The reply of a restore has
the fields `local_restored` and `upload_state` since the release that added
`search_drive_items`. When only one of the two programs has that release, each
restore replaces the file and then returns `outcome_unknown`:

- A new server with an older helper: the reply has no read-back, so the server
  does not report a success.
- An older server with a new helper: the server refuses a reply with fields that
  it does not know.

Nothing refuses such a pair before the write, because the protocol version did
not change. The server does not retry the call. Read the item with
`get_drive_item`, then update the older program.

What the upload wait proves, and what it does not. The helper reads
`ubiquitousItemIsUploaded` of the file. Apple documents the key
(`NSURLUbiquitousItemIsUploadedKey`, Foundation) as "a Boolean value that
indicates whether the system uploads the item's data to iCloud storage", and
says the value "is `true` if the system uploads this item to iCloud; otherwise,
`false`" (Apple Developer Documentation, read 2026-12-22,
https://developer.apple.com/documentation/foundation/urlresourcekey/ubiquitousitemisuploadedkey).
The flag belongs to the item. It does not belong to one change. Right after the
replace, the flag still holds its value from before the restore, and the
wait can end early. So the server does not claim that the flag proves the
upload of the restored content.

The same Apple page says not to poll this key inside a coordination block, and
to use `NSMetadataQuery` or an `NSFilePresenter` delegate to be notified when
the status changes. The helper polls outside any coordination block. A later
version could wait with `NSMetadataQuery`. The page ties that notification to
the status of the item, and it names no signal for the content of one change,
so the limit stays. A state that cannot be read, or that has no value, is never
a confirmed upload: the wait keeps polling and ends as `outcome_unknown`. Only an
explicit answer that the file is not an iCloud item skips the wait.

The live measurements of 2027-01-02 (macOS 27.3.1) settle the question. The flag
kept its old value for 0.03 to 0.75 seconds after a restore. The two macOS calls
that upload or fetch a named version do not work for iCloud Drive, or return the
local version. [Decision 0013](decisions/0013-drive-file-versions.md) holds the
values. `upload_state` is therefore `unconfirmed` on each success. To be sure,
look at the file on another device or on iCloud.com.

Every other Drive tool keeps the 25 second tool deadline. The server has no
tool to resolve a conflicted file and no tool to delete a version.

## Scopes

`ICLOUD_MCP_RESOURCE_SCOPES` restricts Drive to folders:

```bash
ICLOUD_MCP_RESOURCE_SCOPES='drive.read=/Reports,/Shared;drive.write=/Reports;drive.delete=/Reports'
```

A value is an absolute path inside the root. `*` means no restriction. The
server refuses a path outside every allowed folder with `authorization` and
reason `out_of_scope` before the helper runs. `drive.write` and
`drive.delete` fall back to `drive.read` when they are not set. A restricted
read scope refuses a listing of the root without a path. `search_drive_items`
also accepts a root above an allowed folder (see [Search](#search)).

## Error codes

Drive uses the public codes and adds `details.reason`. See
[error codes](error-codes.md). The frequent ones are:

| Code | Reason | Next action |
|------|--------|-------------|
| `authorization` | `root_unavailable` | The helper cannot list iCloud Drive. Grant it in System Settings, Privacy and Security, Files and Folders. |
| `authorization` | `tcc_denied` | macOS refused the folder. Same fix. |
| `authorization` | `out_of_scope` | The path is outside `ICLOUD_MCP_RESOURCE_SCOPES`. |
| `unavailable` | `not_downloaded` | The file is in iCloud only. Run `download_drive_item`. |
| `unavailable` | `not_text` | The file is binary or not UTF-8. |
| `conflict` | `already_exists`, `stale` | Read the item again. Retry a replace only with its new `modified`. |
| `not_found` | `version_not_found` | The `version_id` matches no version. List the versions again. |
| `validation` | `version_not_for_item`, `version_is_current` | The `version_id` belongs to another file, or names the current file. List the versions of this file again. |
| `validation` | `version_is_conflict` | A restore refuses a conflict version before any write. Pick a version with `conflict: false`. |
| `validation` | `version_type_differs` | A restore refuses a version with another file name extension before any write. Read the version with `read_drive_file_version`, then write its text with `write_drive_file`. |
| `validation` | `unknown_op` | The helper app is older than the server and does not know the search or the version tools. Update `IcloudMcpHelper.app` to the version of the server. |
| `outcome_unknown` | `unconfirmed` | iCloud did not report the restored file as uploaded in 120 seconds (a file that macOS does not report as an iCloud item always waits the full time), or it was cancelled or failed after the file was replaced, or the replace failed on a changed file, or returned and left content that is not equal to the version, or the file changed again during the read-back or the wait, or the server and the helper are not of the same release (see [File versions](#file-versions)). Read the item before any retry. |
| `validation` | `outside_root`, `symlink_refused`, `not_ubiquitous` | Fix the path, or the item has no download state. |
| `validation` | `directory_not_empty` | The folder holds entries. Pass `recursive: true` to move it and its content to the Trash. |
| `payload_too_large` | `too_many_results` | One folder holds more than 200,000 items. Search a folder below it, or list it with `list_drive_items`. |
| `timeout` | `work_timeout` | The search reached no new item in 8 seconds, or a call did not end in the work budget. Search a smaller folder. |
| `payload_too_large` | `field_too_large` | The file is above 4 MiB, the text is above 256 KiB, or the escaped text of a read does not fit the 1 MiB reply. |
| `internal_error` | `file_error` | A file system call failed. Report it with redacted logs. Read the item before a retry. |

## Known limits

- The helper serves only the iCloud Drive folder. It cannot read an arbitrary
  folder, and no tool takes a security-scoped bookmark.
- Public share links are not available: `url(forPublishingUbiquitousItemAt:)`
  works only inside the app own ubiquity container, not for iCloud Drive.
- The Trash destination of an iCloud Drive item is not documented by Apple. It
  is the local Trash or Recently Deleted in iCloud Drive. The item stays
  recoverable in both cases. A live probe is still needed and is listed in the
  campaign evidence.
- No tool resolves a conflicted item, and no tool deletes a version. The live behavior
  of `NSFileVersion` for iCloud Drive files outside an app container is
  measured on 2026-12-10 (probe 0009) and on 2027-01-02. The version tools
  show only the versions stored on this Mac. iCloud can keep the text that a
  write or a restore replaced, and no tool shows it. A conflict needs two
  devices and was not produced.
  See [decision 0013](decisions/0013-drive-file-versions.md).
- No tool proves an upload. `upload_state` of a restore is always `unconfirmed`.
- A listed version without local content was not produced, so the download
  inside `read_drive_file_version` is not verified live.
- A search looks at names and metadata only. There is no search in the text of
  the files.
- A search of a folder whose names were never on this Mac was not measured.
  macOS can contact iCloud to read them, and the call can end with `timeout`.
- `list_drive_items` sorts by name only. It has no modification-date order.
- A call can wait on a file coordination while another app or iCloud holds
  the item. When the work budget of 10 seconds ends, the helper cancels the
  coordination and replies `timeout`. A write, move, or delete then returns
  `outcome_unknown` and is never repeated. A coordination that was still
  blocked makes no change; a write that was already inside the file write can
  land. The write slot is free again at once, so the next change does not
  get `busy`. A call that does not return stops the helper after 10 times its
  budget (100 seconds, or 950 seconds for `request_access`), and the next call
  starts a new one. See
  [slow requests and recovery](macos-helper.md#slow-requests-and-recovery).

## Evidence

The path rules, the store calls, and the router have Swift tests that run on
macOS without iCloud Drive, with a temporary folder. The wire client, the
bounds, and the error mapping have Go tests. A live check needs a real grant
for `IcloudMcpHelper.app` and a test folder named `icloud-mcp-test-*`; it is
recorded in the campaign evidence, not in this page.
