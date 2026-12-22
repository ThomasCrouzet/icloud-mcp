# MCP error codes and retry semantics

Domain errors use a JSON object inside an MCP text content item.
The MCP result sets `isError` to `true`:

```json
{
  "code": "rate_limited",
  "message": "op: iCloud is rate limiting requests...",
  "retryable": true,
  "retry_after_seconds": 5
}
```

These field names are stable: `code`, `message`, `retryable`,
`retry_after_seconds`, `reconciliation`, and optional `details`. Calendar,
Contacts, Mail, Reminders, and Maps use the same public codes.

## Codes and agent policy

| Code | Retryable | Guidance |
|------|-----------|----------|
| `validation` | no | Fix arguments; do not retry unchanged. |
| `authentication` | no | Refresh app-specific password; do not retry. |
| `authorization` | no | Check permission or quota. Do not retry without a change. A group-scheduled event mutation also uses this code until the operator grant, acknowledgement, and current strong ETag are present. |
| `not_found` | no | The resource is gone. List resources again if necessary. |
| `conflict` | no | The create UID exists or the resource state conflicts. Key conflicts, a full cache, a calendar that changed during a `delete_calendar` preflight, and an `update_event` call that would replace stored notes above the write limit also use this code. See the recovery rules below. |
| `concurrent_modification` | no | Re-read with `get_*`, then patch with fresh `etag`. |
| `sync_token_invalid` | no | The CardDAV sync token is not one this process sealed for that address book, or the server no longer accepts it. Call `get_contact_changes` again without `sync_token` to take a new baseline. |
| `rate_limited` | yes | For reads, wait `retry_after_seconds` (default 5) before retry. For keyed updates, use the recovery rules below. |
| `timeout` | no after dispatch; yes before the handler starts | A mutation can still finish after the caller times out. Read the resource again. A waiting duplicate does not release the original claim. `search_contacts`, `search_messages`, `search_events`, `find_free_slots`, `list_mailboxes`, and `get_message` also return this code when the client cancels the request; they return no data and keep no cursor. If the request context is already done when the tool starts, they make no request to iCloud. A call whose deadline expires before its handler starts, either because the context is already done or because every handler slot is busy, returns `retryable: true` with no `reconciliation`: no handler ran, so the call is safe to retry. Argument, scope, and cursor errors keep priority over it. |
| `unavailable` | yes | For reads, wait `retry_after_seconds` (default 2) before retry. For keyed updates, use the recovery rules below. |
| `partial_failure` | no | Inspect warnings; do not assume full success. |
| `protocol_error` | no | The library or server has a protocol gap. CONDSTORE flags are one example. Stored Calendar event data that iCalendar cannot encode for a write is another. A Mail command that the tool deadline or a cancel ends reports `timeout`, not this code. |
| `payload_too_large` | no | Narrow read queries, ranges, or calendar selections: use a cursor, a smaller `limit`, or a smaller `max_body_bytes` or `max_text_bytes`. For a write result that exceeds the limit, read the resource before another update. A calendar change set above the sync response limit follows `details.recovery`: take a new baseline. |
| `sync_token_invalid` | no | The sync token is malformed, was not issued by this process, belongs to another collection, or iCloud no longer accepts it. Follow `details.recovery`: call the same change tool without a token to take a new baseline, then do one full read. |
| `outcome_unknown` | no | The mutation might already have succeeded. Follow `reconciliation`. Read the resource before choosing a new update key. |
| `internal_error` | no | Report the failure with redacted logs. If a mutation was possible, read the resource before another update. |
| `declined_by_user` | no | The user declined the confirmation prompt, or the answer came back without a ticked confirm field, which includes an accept that carries no form content. No effect ran. Do not retry the same call; ask the user what to change. |
| `canceled_by_user` | no | The user cancelled the confirmation prompt, so the decision is unknown. No effect ran. Do not retry automatically; ask the user first. |
| `confirmation_unsupported` | no | `ICLOUD_MCP_CONFIRM_EFFECTS` is enabled but the host declared no MCP elicitation capability. No effect ran. Disable the setting, or use a host with elicitation. |
| `confirmation_timeout` | no | The host did not answer the confirmation request in time. No effect ran. The server waits at most 20 seconds, below the tool deadline. |
| `confirmation_invalid` | no | The confirmation answer was missing, carried an unknown, an expired, or an already used `requestState`, or did not match these arguments. No effect ran. Retry the call and answer the new prompt. |
| `confirmation_failed` | no | The confirmation request failed before a user decision, or the server could not issue a confirmation state. No effect ran. Check the host transport, then retry. |

Each argument check that a tool makes before a request returns `validation`
with `retryable: false`. The message names the field or argument group and
the rule that failed. It does not repeat the rejected value. A failure after a
request, such as a failed calendar listing, keeps its own code. The MCP input
schema check runs before the tool and returns the same payload. Its message
names only declared arguments and says `unknown argument` for an undeclared key.
It does not state the schema rule. Above 64 KiB of arguments, it names only
missing and unknown arguments.

`get_calendar_changes` returns `sync_token_invalid`, and so does a Contacts
change tool that uses the same token envelope. The check runs before any
request for a malformed token, a token sealed for another collection, and a
token a previous process issued: the server seals a server token with a process
key, so a restart invalidates every token. iCloud refusing a token, with 403
and `DAV:valid-sync-token` for Calendar, or 412 and the same element for
Contacts, returns the same code with the same `recovery` detail. Every
response carries no raw server token, no path, and no UID in the message. A truncated change set returns no token at all, so the caller cannot
skip the omitted changes. A page that leaves changes behind returns
`continuation` and no token; sending `continuation` alone reads the next page.
A change set above the sync response limit, 4000 responses in one report,
returns `payload_too_large` with the same `recovery` detail, because no token
can deliver it.

`search_events` cursor failures use `validation` with a bounded
`details.cursor` reason. The reasons are `malformed`, `signature`, `expired`,
`query_mismatch`, `stale`, `selection_required`, and `offset_not_allowed`.
Malformed, forged, expired, cross-query, cross-calendar, and cross-scope tokens
fail before Calendar access. A stale anchor needs one normal bounded fetch. No
cursor error echoes the token or a raw query, path, UID, or title. These are not
new public error codes.

A Calendar `update_event` that would replace a stored DESCRIPTION above the
notes write limit returns `conflict` before any PUT. Its
`details.reconciliation` says to omit `notes` to keep the stored text or to
pass an empty string to clear it.

## Effect confirmation

`ICLOUD_MCP_CONFIRM_EFFECTS` asks the user before a covered effect runs. It is
off by default. See [the configuration
reference](agent-hosts.md#effect-confirmation) for which tools each value
covers.

The confirmation codes above are separate from domain errors. They never carry
`retryable: true`, because a refused decision ran no effect. A confirmation that
the user accepts returns the normal tool result or its normal domain error.

A retry with the same `idempotency_key` and unchanged arguments is not asked a
second time for 15 minutes after an accept. It re-enters the tool, which answers
from its replay cache. A changed argument, a different key, an expired decision,
a replayed multi round-trip answer, and a call without `idempotency_key` ask
again or return `confirmation_invalid`.

## Reminders

Reminders errors use the public codes above and add `details.reason`. A
`conflict` also has `details.current_last_modified`. See
[Reminders](reminders.md) for the tool limits and
[macOS helper](macos-helper.md) for setup.

| Code | Reason | Meaning and next action |
|------|--------|-------------------------|
| `unavailable` | `not_darwin` | This build is not for macOS. Reminders need the macOS binary. |
| `unavailable` | `helper_not_found` | No `IcloudMcpHelper.app` next to the binary, in `/Applications`, in `~/Applications`, or at `ICLOUD_MCP_HELPER`. The server still accepts `IcloudMcpReminders.app` and `ICLOUD_MCP_REMINDERS_HELPER`, with a warning. |
| `unavailable` | `helper_identity_mismatch` | The socket file, the peer uid, or the helper code signature failed the check. The client sent no token. Install a correctly signed helper. |
| `unavailable` | `insecure_socket_dir` | The per-user temporary directory is not available, the socket directory or token file is not a 0700 directory or 0600 file of the current user, or a file already exists at the new socket path. Check `getconf DARWIN_USER_TEMP_DIR`, remove `<user temp dir>/icloud-mcp-helper-<uid>/` when no server runs, and try again. |
| `unavailable` | `busy` | An earlier create, update, or delete still runs in the helper, also after it ran past the helper time limit. The helper runs one write at a time and refused this write before it ran it. Retry later. |
| `unavailable` | `dev_helper_not_pinned` | A development build has no valid `ICLOUD_MCP_DEV_HELPER_CDHASH`. Set it to the helper cdhash, see [Development builds](macos-helper.md#development-builds). |
| `unavailable` | `launch_failed` | LaunchServices did not start the helper, or its socket did not appear in time: 5 seconds for a tool call, the whole authorize budget for `icloud-mcp helper authorize`. The first launch of a copy downloaded from the Internet waits for the macOS confirmation, so accept it and run the authorize command again. Check that the user session is logged in. A helper from an older release can also exit at start: install the helper from the same release as the binary. |
| `unavailable` | `helper_unreachable`, `helper_closed`, `bad_token` | The helper is not running, closed the connection without a reply to a read, or has another session token. For an unreachable helper or a token mismatch, the client already started a new helper and tried once more. Retry later. A write that lost its reply after dispatch returns `outcome_unknown` instead. |
| `authorization` | `tcc_not_determined`, `tcc_denied`, `tcc_restricted`, `tcc_write_only` | The helper has no full access for the domain. Reminders, iCloud Drive, Photos, and Apple Music each need their own grant: run `icloud-mcp helper authorize` at the Mac, which asks for these four domains, or name one. System Settings, Privacy and Security also changes an answer. |
| `authorization` | `out_of_scope` | The list is outside `ICLOUD_MCP_RESOURCE_SCOPES`. The server refused the call before the helper. |
| `authorization` | `list_read_only` | The list does not allow changes. |
| `authorization` | `not_allowed` | The helper got `request_access` without `--request-access`. Use the authorize command. |
| `authorization` | `domain_not_enabled` | The request names a domain that the launching client did not enable. The helper refuses it before the domain runs. |
| `validation` | `unknown_domain`, `unknown_op` | The request names a domain or an operation that this helper build does not serve. Install the helper from the same release as the binary. |
| `conflict` | `stale` | `if_last_modified` does not match, or another write took part in the save. The reminder stays as EventKit stored it. Re-read it, then retry with its new `last_modified`. |
| `not_found` | `missing`, `list_missing` | The reminder or list does not exist, for example after a full sync. |
| `validation` | `list_exists` | Another list of the same source uses this title. Choose another title. |
| `validation` | `default_list`, `list_not_empty` | The default list cannot be deleted. A list that still holds reminders needs `delete_reminders=true`. |
| `validation` | `unknown_field`, `missing_field`, `invalid_field`, `field_too_large` | The helper refused an argument. The server checks the same rules first, so this is rare. |
| `payload_too_large` | `request_too_large`, `response_too_large`, `too_many_results` | Narrow the search or shorten the text. |
| `timeout` | `deadline`, `read_timeout`, `work_timeout` | A read, or a write before dispatch, ran out of the tool deadline or a helper bound. Retry later. A write never gets this code after dispatch: it gets `outcome_unknown`. |
| `protocol_error` | `bad_response` | The helper reply does not match protocol version 3. |
| `protocol_error` | `helper_version_mismatch` | The helper speaks another protocol version, for example the old `IcloudMcpReminders.app`. Install `IcloudMcpHelper.app` from the same release as the binary. |
| `outcome_unknown` | `unconfirmed` | A create, update, or delete lost its reply after dispatch: a client timeout, a helper `timeout` reply (the helper cannot stop EventKit work that ran out of time), a closed connection, or a reply that is too large or not valid. The write can have happened. Not retryable. The client never repeats it. Read the reminder, or search for a created one, before a retry. |
| `internal_error` | `eventkit_error` | An EventKit call failed. Only Reminders uses this reason. Report it with redacted logs. Read the reminder before another update. |

## iCloud Drive

Drive errors use the public codes above and add `details.reason`. A `conflict`
also has `details.current_last_modified`. See [iCloud Drive](drive.md) for the
tool limits and [macOS helper](macos-helper.md) for setup.

| Code | Reason | Meaning and next action |
|------|--------|-------------------------|
| `authorization` | `root_unavailable` | The helper cannot list the iCloud Drive folder. Grant iCloud Drive access to `IcloudMcpHelper` in System Settings, Privacy and Security, Files and Folders. |
| `authorization` | `tcc_denied` | macOS refused the folder. Same fix. |
| `authorization` | `out_of_scope` | The path is outside `ICLOUD_MCP_RESOURCE_SCOPES`. The server refused the call before the helper. |
| `authorization` | `not_allowed` | The helper got `request_access` but was not started with `--request-access`. Only `icloud-mcp helper authorize` may ask macOS for access. |
| `unavailable` | `not_downloaded` | The file is in iCloud only. Run `download_drive_item`, then read it again. |
| `unavailable` | `not_text` | The file is binary, not UTF-8, or corrupt. |
| `conflict` | `already_exists` | The item exists, and a replace needs the `modified` token from `get_drive_item`. |
| `conflict` | `stale` | The item changed since it was read. Read it again and retry with its new `modified`. A restore of a file version follows the same rule. |
| `not_found` | `version_not_found` | The `version_id` of a file version tool matches no version of the file. List the versions again. An empty list is not a fault: a normal write creates no version. |
| `validation` | `version_not_for_item`, `version_is_current` | The `version_id` belongs to another file, or names the current file. List the versions of this file again. |
| `validation` | `version_is_conflict` | A restore refuses a conflict version before any write. Pick a version with `conflict: false`. |
| `validation` | `unknown_op` | The helper app is older than the server. Update `IcloudMcpHelper.app`. |
| `not_found` | `missing` | The item or its parent folder does not exist. |
| `validation` | `outside_root`, `symlink_refused`, `not_ubiquitous` | The path leaves the root, goes through a symbolic link, or names an item without a download state. |
| `validation` | `directory_not_empty` | The folder holds entries. Pass `recursive: true` to move it and its content to the Trash. |
| `payload_too_large` | `field_too_large` | The file is above 4 MiB, the text is above 256 KiB, or the escaped text of a read does not fit the 1 MiB reply. |
| `outcome_unknown` | `unconfirmed` | A create, write, move, delete, or evict lost its reply after dispatch, or `restore_drive_file_version` did not see the upload confirmed in 120 seconds (a file that macOS does not report as an iCloud item always waits the full time), or was cancelled or failed after it replaced the file, or its replace failed on a changed file, or returned and left the content as it was and not equal to the version. Read the item again before a retry. |
| `internal_error` | `file_error` | A file system call failed. Report it with redacted logs. Read the item before a retry. |

## Apple Music

Music errors use the public codes above and add `details.reason`. See
[Apple Music](music.md) for the tool limits and
[decision 0012](decisions/0012-apple-music-domain.md) for the open items. The
server cannot undo a Music write: after `outcome_unknown`, read the playlist
before any retry.

| Code | Reason | Meaning and next action |
|------|--------|-------------------------|
| `authorization` | `tcc_not_determined` | Run `icloud-mcp helper authorize music` at the Mac. |
| `authorization` | `tcc_denied`, `tcc_restricted` | Change System Settings, Privacy and Security, Media and Apple Music. |
| `authorization` | `subscription_required` | The account has no Apple Music subscription. This differs from a denied grant. |
| `authorization` | `playlist_not_editable` | The playlist does not allow changes. The helper reads `canEdit` before an add. |
| `authorization` | `out_of_scope` | The playlist is outside `ICLOUD_MCP_RESOURCE_SCOPES`, or a create runs under a playlist scope. |
| `validation` | `unknown_catalog_id` | A song identifier is not in the catalog. In the live probe of 2026-12-22, an unknown add returned status 500 and code 50001 and the count did not change. The helper still refuses the call and adds nothing. |
| `not_found` | `playlist_missing` | The playlist does not exist in the library. |
| `unavailable` | `music_rate_limited`, `music_unreachable` | Apple Music asked the helper to slow down, or did not answer in time. A read can repeat later. |
| `outcome_unknown` | `unconfirmed` | A write timed out or its reply was lost. It may have applied. Never repeat it before `get_music_playlist` shows the playlist. |
| `internal_error` | `music_error` | Another Apple Music failure. The message holds no title or search text. |

## Photos

Photos errors use the public codes above and add `details.reason`. See
[Photos](photos.md) for the tool limits and
[decision 0009](decisions/0009-photos-write-deferral.md) for the deferred write
surface.

| Code | Reason | Meaning and next action |
|------|--------|-------------------------|
| `authorization` | `tcc_not_determined` | Run `icloud-mcp helper authorize photos` at the Mac. |
| `authorization` | `tcc_denied`, `tcc_restricted` | Change System Settings, Privacy and Security, Photos. |
| `authorization` | `photos_read_only` | The grant is a limited selection. Choose full access to use the write tools. |
| `validation` | `shared_album_read_only` | The album is an iCloud Shared Album (kind `shared_album`). It is read only, and the helper refuses before any change request. Retry cannot work. Use a personal album. |
| `unavailable` | `helper_filter_unsupported` | `list_photo_albums` got a `kind` filter, and the installed helper is older than the filter. The client sets this reason itself. Not retryable until the helper is updated. Install the current `IcloudMcpHelper.app`, or list without `kind`. |
| `authorization` | `out_of_scope` | The album is outside `ICLOUD_MCP_RESOURCE_SCOPES`, or the tool cannot prove the album of one asset. |
| `unavailable` | `asset_not_local` | The photo is in iCloud only. The helper never downloads a full original. |
| `not_found` | `album_missing`, `asset_missing` | The identifier is gone. List albums or search again. |
| `payload_too_large` | `field_too_large` | The downscaled JPEG is above 128 KiB. Lower `max_pixels`. |
| `outcome_unknown` | `unconfirmed` | A flag change, album creation, or album add lost its reply after dispatch, or the library did not confirm the change in time. Read the album or photo again before a retry. |
| `internal_error` | `photokit_error` | A PhotoKit call failed, or a non-shared album refused a change. A smart album, and a legacy album that PhotoKit marks read only, give this reason, not `shared_album_read_only`. Report it with redacted logs. Read the album or photo before a retry. |

## Maps

Maps errors use the public codes above and add `details.reason`. See
[Maps](maps.md) for the tool limits, the 12-call budget, and the deadlines.
A message names a field, never its value: no address, coordinate, or search
text appears in an error.

| Code | Reason | Meaning and next action |
|------|--------|-------------------------|
| `unavailable` | `not_darwin`, `helper_not_found` | Maps runs on macOS only, through the signed helper. |
| `unavailable` | `launch_failed` | A helper from an older release does not serve Maps and exits at start. Install `IcloudMcpHelper.app` from the same release as the binary. |
| `validation` | `invalid_mode`, `invalid_coordinate`, `invalid_place`, `invalid_radius`, `invalid_limit`, `empty_text`, `invalid_departure`, `departure_too_far`, `unknown_field`, `missing_field`, `invalid_field` | Fix the argument. The departure is at most 7 days ahead. |
| `not_found` | `no_result` | The search or the address found nothing. Change the text. |
| `unavailable` | `no_direction` | MapKit has no route for this pair and mode (error 5 on a directions call), or error 4 on a directions call inside the budget. Error 5 on a geocode, a reverse geocode, or a search is `upstream`, not `no_direction`. Try another mode. |
| `rate_limited` | `apple_rate_limit` | The helper budget of 12 calls in 60 s is spent, or MapKit refused a burst. Wait `retry_after_seconds` (1 to 60), then retry once. Neither the helper nor the server waits for it. |
| `unavailable` | `upstream` | Another MapKit error. `details` holds the MapKit error domain and code only. |
| `timeout` | `deadline` | The 25 s tool deadline ended the call. `retryable` is false. The helper may finish in the background and keep its budget spent, so a new call is safe but can meet `rate_limited`. |

## Mail doctor diagnostics

Mail doctor adds optional `stage` and `reason` fields without changing public
error codes. These fields are not added to MCP tool errors or health output.
For example, `errorCode: unavailable`, `stage: tls`, and `reason: eof` identify
a TLS failure before IMAP authentication, not a rejected password.

Stages are `connect`, `tls`, or `authentication`. Reasons are fixed and validated
per stage. No raw network or protocol details are exposed. Unclassified causes
at observed connection or TLS boundaries use `unknown`; unobserved stages are omitted.
The fields describe the final failed attempt. They do not change retry policy.
See [the diagnostic pair table](mail-network-troubleshooting.md#mail-failure-fields)
for supported values and safe next actions. Mail doctor remains authenticated,
read-only IMAP. It does not probe SMTP or provide a credential-free mode.

## Update idempotency and recovery

Only `update_event` and `update_contact` use the process-local result cache
through `idempotency_key`. In the same tool namespace, the same key and parameters
return the saved result, including its error flag. The domain applies redaction
and result limits again. A cached error remains an error.

Success and definitive domain errors stay for 15 minutes after the request
completes. Unknown outcomes, unclassified errors, and internal errors stay for
24 hours. Response serialization or size errors after a successful write also
stay for 24 hours. Pending claims never expire while their handler runs. See the
[cache contract](architecture.md#update-idempotency) for entry and payload limits.
The `/status` health endpoint reports the entry counts under
`rateLimits.idempotency`.

### Recover an ambiguous update

Use this procedure after `outcome_unknown`, a mutation timeout, or an error
after a possible write:

1. Keep the original key and update parameters.
2. Read the resource with `get_event` or `get_contact`.
3. Compare the current fields and ETag with the intended change.
4. If the desired state exists, stop.
5. If another update is necessary, use a new key with the fresh strong `etag`.

A new key starts a new operation. It does not prove that the previous write
failed. Process restart and cache expiry also give no such proof. A read does
not change a cached error into success.

While an entry exists, the same keyed call retrieves its result or waits for
the owner. It does not send another mutation. After expiry or restart, the same
call can send a new mutation. If a duplicate caller times out or cancels, the
original claim stays active.

### Resolve a key conflict

- **Different parameters:** read the resource before deciding on a new operation.
  A changed `etag` also counts as different parameters. Both update tools return
  `conflict`; a Contacts key conflict is not `validation_error`.
- **Full cache:** the cache holds 1,024 entries. The new claim returns
  `conflict` with the message `idempotency_key cache is full` and sends no
  mutation. An immediate retry fails again. Uncertain entries free capacity
  24 hours after their request completes, and a restart clears the cache.
  Pending claims are never removed to make space. Reconcile the resource with
  `get_event` or `get_contact` first. Existing keys can still return their
  saved results.
- **Cached definitive error:** the same key returns that error during its
  15 minute lifetime. Retry metadata does not invalidate the cached result.
  Before a new operation, read the resource. Obey any `retry_after_seconds`
  interval.

Before restarting a process with pending or uncertain entries, reconcile the
affected resources. Restart removes these entries without resolving their
outcomes.

## Examples

### Rate limit

```json
{
  "code": "rate_limited",
  "message": "listing calendars: read rate limit exceeded: retry later",
  "retryable": true,
  "retry_after_seconds": 5
}
```

Agent: wait for `retry_after_seconds`. Then, repeat the same read.

### Authentication

```json
{
  "code": "authentication",
  "message": "getting event: authentication: iCloud authentication refused..."
}
```

Agent: stop. Ask the operator to replace the app-specific password.

### Concurrent modification

```json
{
  "code": "concurrent_modification",
  "message": "updating event: concurrent_modification: the event was modified..."
}
```

Agent: call `get_event`. Apply the intended changes to that result. Then, repeat
the update with the new `etag`. For a keyed update, select a new key after this
read because the parameters changed.

### Outcome unknown

```json
{
  "code": "outcome_unknown",
  "message": "creating event: outcome_unknown: the Calendar mutation outcome is unknown",
  "reconciliation": "Re-read the target event before retrying; do not repeat the mutation blindly."
}
```

Agent: call `get_event` with the create UID before another create attempt.
For `create_event`, `idempotency_key` identifies the resource. For
`create_contact`, `client_uid` and its `idempotency_key` alias identify it.
If that UID exists, another create returns `conflict`.

For an update, use the recovery procedure above. The same key can return a
cached `outcome_unknown`, even when a read shows that the write succeeded.

## Send archival and recovery

Synthetic tool timeouts for `send_message` and `reply_message` include SMTP-specific
reconciliation guidance. They are not evidence that submission failed. Never resend
automatically. Check Sent and confirm with recipients before deciding on another send.
An absent Sent copy does not prove failure, especially when archival was not requested.

For keyed calls, keep the same `idempotency_key` and unchanged parameters in the same
process during reconciliation. The send cache can share pending work or return a retained
outcome without another SMTP submission. Pending and `outcome_unknown` claims never
expire; they stay until process exit. Accepted and definitive rejected outcomes are
retained for 15 minutes after completion. A full cache returns `conflict` before SMTP
and gives reconciliation guidance without advising a restart or a different key as proof
of failure. However, `reply_message` first re-reads and validates its source, then derives
the send request before reaching that cache. Source deletion, changed UIDVALIDITY, or
changed derived fields can prevent retrieval of the earlier outcome or cause a conflict.
Such an error does not prove that the original SMTP submission failed. Repeated replies
are not a guaranteed status-query API. Keep the key and parameters, and reconcile before
deciding on another send.

After the 15-minute window or a process restart, an old key is a new operation. It can
submit again with identical or different content, and no conflict is guaranteed. Neither
expiry nor restart proves that the earlier operation failed. A send outside the window
needs reconciliation and a fresh sending decision, not automatic retry. Unkeyed calls
have no deduplication guarantee.

The tool deadline stays at 25 seconds with a two-second cancellation grace period.
A definitive handler result within that grace period takes precedence over a synthetic
timeout. Otherwise, the handler can still finish and retains its slot until it exits.
An effect that the confirmation gate accepted keeps the deadline it would have had,
moved by the time the answer took, and the server waits for it until that deadline plus
the grace, up to 45 seconds from the start of the call. A send that outlasts that bound
ends in the synthetic timeout and keeps its slot until it exits.
Do not treat a synthetic timeout as a definitive SMTP rejection or acceptance.

`send_message` and `reply_message` validate `archive_sent` as a strict boolean, default false.
Disabled archival returns `validation`. A forbidden Sent scope returns `authorization`.
Missing, ambiguous, or invalid Sent discovery returns `protocol_error`.
Discovery accepts a SPECIAL-USE `\Sent` mailbox, else the well-known iCloud name
`Sent Messages` when it exists and is selectable, so an iCloud account can store
a Sent copy. A missing Sent mailbox gives a `protocol_error` that says no Sent
mailbox was found.
These archival preflight failures occur before SMTP access and report `status: rejected`.

After SMTP acceptance, archival failure is not a rejected send or a tool error.
The response keeps `status: accepted` and reports `archivalStatus: failed` or `unknown`.
It also includes a bounded `archivalError`, not raw server text.
Inspect Sent before recovery. Never resend or blindly repeat APPEND to repair archival.

Accepted and definitive rejected submission and archival results share the same
15-minute completion-based retention. Pending, ambiguous, and unclassified state
stays pinned until process exit. A refusal raised before the first SMTP command,
including an archival preflight failure, keeps no claim and uses no slot, so the
same key can submit once the cause is corrected. Changing `archive_sent` with the same key returns
`conflict` while the key is retained, without another submission. Omission and false
have the same preference. After expiry or restart the key is a new operation; it has
no conflict guarantee and does not prove the earlier outcome failed. Restarting does
not resolve an uncertain outcome.

## Mail threads, quota, and mailboxes

`get_thread` reads metadata only. A changed UIDVALIDITY returns
`concurrent_modification`. A mailbox outside the `mail.read` scope returns
`validation` before any IMAP command. `truncated` and `searchLimited` are result
fields, not errors, so a partial thread stays a success. A thread whose metadata
alone exceeds 256 KiB returns `payload_too_large`.

`get_mail_quota` returns `protocol_error` when the server does not advertise
`QUOTA`, or when a `STORAGE` value is missing, negative, or overflowing, or when
the limit is below the usage.

The mailbox lifecycle tools report:

- `validation` for a protected system mailbox name, a `confirm_name` that does
  not repeat the exact name, an identical rename, or a scope refusal before
  dispatch.
- `conflict` for an existing create destination, an existing rename destination,
  a delete of a mailbox that reports one or more messages, or a delete of a
  mailbox that has child mailboxes.
- `not_found` when LIST does not return the source mailbox as selectable.
- `authorization` when the matching permission token is absent.
- `outcome_unknown` when the command may have reached the server and no
  definitive reply exists. Follow `reconciliation` and list mailboxes.

None of these paths retries.

## Internal retries

The server already retries **safe Calendar and Contacts reads** after HTTP 429,
502, 503, or 504. It uses bounded backoff and `Retry-After`. The server never
repeats mutations or Mail send automatically. After its retry limit, obey
`retryable` and `retry_after_seconds` in the final MCP error.
