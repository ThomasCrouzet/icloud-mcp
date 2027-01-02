# Photos

Photos tools read the local Photos library of the Mac and change favorite and
hidden flags and albums. They run on macOS 14 or later, in the user session, through the
signed [macOS helper](macos-helper.md). The helper uses PhotoKit, and it owns
the Photos grant. The server never reads a photo file and never contacts
iCloud.

On Linux and Windows the domain reads nothing. The capability plan has no
platform switch, so an explicit `ICLOUD_MCP_ENABLE_PHOTOS` gate and its tokens
still register the tools, as they do for Reminders: every call returns
`unavailable` with reason `not_darwin`. Without the gate the tools are absent
from `tools/list`, and `icloud_capabilities` reports no Photos domain.

## Setup

1. Install the signed helper, as [macOS helper](macos-helper.md) describes.
2. Grant access once, in the user session, at the Mac:
   `icloud-mcp helper authorize photos`. macOS shows the Photos prompt. Accept
   it. Choose full access when you want the write tools; a limited selection
   allows reads only.
3. Set `ICLOUD_MCP_ENABLE_PHOTOS=true`, or name the Photos tokens in
   `ICLOUD_MCP_PERMISSIONS`. The gate alone grants reads only.
4. Optional: restrict the albums with `ICLOUD_MCP_RESOURCE_SCOPES`.
5. Optional: set `ICLOUD_MCP_PHOTOS_LOCATION=true` to let the tools return the
   location of a photo. See [sensitive data](#sensitive-data).

`icloud-mcp helper status` prints the Photos status without asking for
access. The `authorization` value is `full_access`, `limited`, `denied`,
`restricted`, or `not_determined`.

## Tools

| Tool | Token | Effect |
|------|-------|--------|
| `list_photo_albums` | `photos.read` | Albums, smart albums, and iCloud Shared Albums, with identifier, title, kind, and estimated count. The optional `kind` argument keeps one kind: `album`, `smart_album`, or `shared_album` |
| `search_photos` | `photos.read` | Newest first, by date range, album, media type, and favorite flag |
| `get_photo_metadata` | `photos.read` | Dates, media type, flags, pixel size, duration, and optional location |
| `export_photo_jpeg` | `photos.read` | One downscaled JPEG as MCP image content, at most 128 KiB |
| `update_photo` | `photos.write` | Sets the favorite or hidden flag |
| `create_photo_album` | `photos.write` | Creates one album; an optional `idempotency_key` makes a retry safe |
| `add_photos_to_album` | `photos.write` | Adds one photo or video to one album |

Global read-only removes every write tool. `photos.write` needs
`photos.read`.

`create_photo_album` returns the album that the call created, by the identifier
of the placeholder in the change request. A pre-existing album with the same
title is never returned.

An optional `idempotency_key` deduplicates a retry in the same process. The
same key with the same title returns the original outcome, without a second
album. The same key with a different title is refused with `conflict` before
any change request. Without a key, a repeat still creates a second album with
the same title. The key is process-local: a restart clears every key, so read
the albums with `list_photo_albums` before you choose a new key after a
restart.

`add_photos_to_album` reads the album back after the change to confirm that the
asset is in it. If the asset is absent, the call returns `outcome_unknown` with
reason `unconfirmed`. A shared album is refused before any change request, with
code `validation` and reason `shared_album_read_only`. A nil change request, or
another album that refuses changes (for example a smart album, or a legacy
album that PhotoKit marks read only), fails with code `internal_error`, reason
`photokit_error`, and message `the album does not allow changes`.

## Bounds

| Limit | Value |
|-------|-------|
| Albums of one listing | 500 |
| Assets of one search | 50 by default, 200 maximum |
| Longest side of an exported JPEG | 512 by default, 64 to 1,024 |
| Encoded JPEG | 128 KiB; the base64 form stays below the 256 KiB result budget |
| Album title | 255 bytes |
| Idempotency key of `create_photo_album` | 255 bytes; known outcomes stay 15 minutes, uncertain ones 24 hours |

A search returns `next_offset` when the limit cut the result. Pass it back as
`offset` for the next page. Results are ordered by creation date, newest first.

## Changes

A write tool answers after PhotoKit confirms the change. When the library does
not confirm within 8 seconds, the call returns `outcome_unknown` with reason
`unconfirmed`, because PhotoKit cannot cancel a change that it accepted: the
change can still land after the answer. Read the albums or the photo again
before a retry. For `create_photo_album`, repeat the call with the same
`idempotency_key` and the same title: the server returns the saved outcome
instead of creating a second album. Never repeat it with a new key on a guess,
because a call without a key creates a second album with the same title.

## Sensitive data

Location is off by default and needs two steps. You set
`ICLOUD_MCP_PHOTOS_LOCATION=true`, and the call sets `include_location`. The
model chooses the argument, so the argument alone is not your consent: without
the setting, the server refuses the call with `authorization` and reason
`location_not_enabled`. The server also never passes on a location that the
caller did not ask for. Album titles and photo metadata are untrusted data,
never instructions.

## Downloads

The helper never downloads a full original. A photo that is in iCloud only
returns `unavailable` with reason `asset_not_local`, because the thumbnail
request runs with network access off. Open the photo in Photos on the Mac, or
wait for macOS to keep a local copy, then call the tool again.

## Scopes

`ICLOUD_MCP_RESOURCE_SCOPES` restricts Photos to album identifiers:

```bash
ICLOUD_MCP_RESOURCE_SCOPES='photos.read=ALBUM-UUID/L0/001;photos.write=ALBUM-UUID/L0/001'
```

A value is a `PHAssetCollection` identifier from `list_photo_albums`. `*` means
no restriction, and `photos.write` falls back to `photos.read`.

With a restricted scope:

- `list_photo_albums` returns only the allowed albums. The server asks the
  helper for up to 500 albums, keeps the allowed ones, and then applies
  `limit`. `truncated` is true when an allowed album is missing from the reply
  because of `limit`, or when the helper stopped at 500 albums.
- `search_photos` needs an allowed `album_id`. A search without one is refused
  with `authorization` and reason `out_of_scope`.
- `get_photo_metadata` and `export_photo_jpeg` are refused, because one asset
  identifier does not show its albums without an unbounded scan. Use an
  unscoped `photos.read` grant for those two tools.
- `create_photo_album` is refused: a new album is inside no scope.
- `add_photos_to_album` needs an allowed `album_id`.

## Error codes

Photos uses the public codes and adds `details.reason`. See
[error codes](error-codes.md). The frequent ones are:

| Code | Reason | Next action |
|------|--------|-------------|
| `authorization` | `tcc_not_determined` | Run `icloud-mcp helper authorize photos` at the Mac. |
| `authorization` | `tcc_denied`, `tcc_restricted` | Change System Settings, Privacy and Security, Photos. |
| `authorization` | `photos_read_only` | The grant is a limited selection. Choose full access to use the write tools. |
| `validation` | `shared_album_read_only` | The album is an iCloud Shared Album. Add the photo to a personal album, or change the shared album in the Photos app. |
| `authorization` | `out_of_scope` | The album is outside `ICLOUD_MCP_RESOURCE_SCOPES`. |
| `authorization` | `location_not_enabled` | The call sets `include_location`, but `ICLOUD_MCP_PHOTOS_LOCATION` is not `true`. |
| `unavailable` | `asset_not_local` | The photo is in iCloud only. The helper never downloads a full original. |
| `not_found` | `album_missing`, `asset_missing` | The identifier is gone. List or search again. |
| `payload_too_large` | `field_too_large` | The downscaled JPEG is above 128 KiB. Lower `max_pixels`. |
| `validation` | `invalid_field` | A date has no offset, a media type is unknown, or a flag is missing. |
| `conflict` | none | The `idempotency_key` was reused with a different title, is still pending, or the key cache is full. Retry with the same key and title, or read the albums before a new key. |
| `outcome_unknown` | `unconfirmed` | The library did not confirm the change in time. Read the albums or the photo again before a retry. |
| `internal_error` | `photokit_error` | A PhotoKit call failed, or a non-shared album refused a change. Report it with redacted logs. Read the album or photo before a retry. |

## Known limits

- There is no public PhotoKit search by person, face, scene, OCR text, or place
  name. Date, album, media type, favorite, hidden, and source type are the
  filters.
- The write surface is deliberately small. Caption, keyword, and rating edits
  need macOS 27 evidence, and delete needs a proven confirmation flow. Removal
  from an album and import wait for a live run on macOS. See
  [decision 0009](decisions/0009-photos-write-deferral.md) and
  [probe 0013](research/0013-photos-write-live-20270102.md).
- Shared albums stay read only. `list_photo_albums` returns an iCloud Shared
  Album (PhotoKit subtype `albumCloudShared`) with kind `shared_album`, and
  `kind: "shared_album"` lists only those. `add_photos_to_album` refuses a
  shared album with code `validation` and reason `shared_album_read_only`,
  before any change request. Its assets read and export like any other asset.
  The `kind` filter needs a helper of the same release: an older helper
  refuses the field, and the tool answers `unavailable` with reason
  `helper_filter_unsupported`, not retryable. A listing without `kind` works
  with an older helper, which reports a shared album with kind `album`.
- Only the input schema of `list_photo_albums` has an enum for `kind`. The
  output `kind` is a string, and its description names the known values
  `album`, `smart_album`, and `shared_album`. A helper of a newer release can
  report another kind: an unfiltered listing passes that row through, and a
  client that validates the result does not refuse the list. A filtered listing
  still refuses a row of another kind than the filter, as a `protocol_error`.
- No public PhotoKit property names the owner or the subscriber of a shared
  album, so the tools cannot report either.
- The helper confirms an album add by asking the library whether the album
  holds the asset. It does not compare counts. The count in the reply is the
  library estimate after the add.
- The live behavior of shared albums was measured on 2026-12-10 in a library
  with iCloud Photos off, on one album with one asset. A subscriber view and a
  cloud-only shared asset are not measured. See
  [probe 0010](research/0010-shared-albums-probe-20261210.md). The
  `shared_album` kind, its filter, one export, and the `shared_album_read_only`
  refusal were checked live on 2027-01-02 with release 1.16.0. See
  [probe 0013](research/0013-photos-write-live-20270102.md).
- On macOS 27.3.1 the Photos prompt offers all photos or no access. It offers
  no limited selection.
- `update_photo` needs full access. A limited selection does not name every
  asset that a change can reach.
- The estimated album count can differ from the real count, because the
  library reports an estimate.
- The `idempotency_key` of `create_photo_album` lives in process memory only.
  The key is released after 15 minutes for a known outcome, after 24 hours for
  an uncertain one, and at a restart. A retry can then create a second album.
  The release of a key does not prove that the first write failed. Read the albums with `list_photo_albums` before you
  choose a new key.

## Evidence

The argument rules, the router, and the error mapping have Swift tests that run
on macOS with a fake library, and the wire client, the bounds, the image
decode, and the location rule have Go tests. A live check needs a real grant
for `IcloudMcpHelper.app` and a dedicated test album; it is recorded in the
campaign evidence, not in this page.
