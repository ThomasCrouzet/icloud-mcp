# Photos

Photos tools read the local Photos library of the Mac, change favorite and
hidden flags and albums, and import one small image or video. They run on macOS
14 or later, in the user session, through the signed [macOS
helper](macos-helper.md). The helper uses PhotoKit, and it owns the Photos
grant. The server never reads a photo file from the disk and never contacts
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
| `remove_photos_from_album` | `photos.write` | Takes one photo or video out of one personal album; the item stays in the library |
| `stage_photo` | `photos.write` | Puts one image or video in server memory, in base64 chunks |
| `import_photo` | `photos.write` | Imports one staged file, and optionally adds it to one personal album; an optional `idempotency_key` makes a retry safe |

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

`remove_photos_from_album` never deletes an item from the library. An item that
is not in the album is a success, without a change request. After a change, the
helper reads the album and the library back: the item must be out of the album
and still in the library, or the call returns `outcome_unknown`. A shared album
is refused with `shared_album_read_only`, and a smart album with
`album_not_editable`. The helper checks the album before the change request, and
again inside it.

## Import

An import has two steps:

1. `stage_photo` takes the file as standard padded base64. The first call sets
   `filename` and `content_type`, and returns a `handle`. Each later call sends
   the next chunk with that handle. Compare the returned `size` and `sha256`
   with the source file.
2. `import_photo` takes the `handle`, and optionally an `album_id`.

The content types are `image/jpeg`, `image/heic`, `image/png`, `video/mp4`, and
`video/quicktime`. The bytes of the file pass through the model, so a file is at
most 1 MiB. A Mail attachment can have 2 MiB, but the import sends the whole
file to the helper in one request line of at most 2 MiB, and base64 adds one
third. Use the Photos app for a larger file.

The helper checks the content before any change, because PhotoKit accepts a
damaged image:

- The real type must equal `content_type`. The file name extension proves
  nothing.
- The file must be complete. The helper reads the structure of the file to its
  end. An MP4, QuickTime, or HEIC file with a top-level box of size 0 is refused.
  Such a box reaches to the end of the file at any length, so it cannot show that
  the file was cut. Few programs write one.
- An image must decode completely, and its decoded bitmap must have at most
  200,000,000 bytes. The helper counts 4 bytes for each pixel of an image with at
  most 8 bits per component, and 8 bytes with at most 16 bits. It counts 16 bytes
  for a larger depth, and when the image states no depth. So the largest 8-bit
  photo has 50 million pixels, and the largest 10-bit or 16-bit photo 25 million.
- A video must have a readable duration and a video track, and refer to no other
  file. The helper decodes no frame, so it does not find damaged frames.

A refusal returns `validation` with reason `invalid_media`. `filename` must be a
plain name of at most 255 bytes. It has no path separator (`/`, `\`, or `:`), no
control character, no invisible format character, and no white space at its start
or end. The format characters include the direction controls and the zero width
joiner, which some emoji contain. Photos stores the name as the original file
name.

When the call names an album, the same change imports the item and adds it to the
album. If the album disappeared, nothing is imported. The result is a success
only when the helper reads back the new item, its media type, and its place in
the album.

Photos finds no duplicates: two imports of the same file make two items. So an
import that succeeded, or that can have landed (`outcome_unknown` or
`internal_error`), uses up its handle, and a repeat with the same handle returns
`not_found` with reason `staged_file_missing`. A refused file stays staged, so
you can correct the album and repeat. With an `idempotency_key`, the same key,
handle, and album return the original outcome, also after the handle is used up.
Another handle or album with the same key is refused with `conflict`.

Staged files stay in server memory. The server drops each file 30 minutes after
its last chunk, and all files at a restart. An import that runs at that moment
ends first. The time can stand still while the computer sleeps.

PhotoKit reads a video only from a file, so the helper writes a video to one
private temporary file. It removes the file when PhotoKit ends the import, and
after a refusal. While the import is pending, for example behind an open
confirmation, the helper stays alive for at most 30 minutes. If the helper stops
before PhotoKit ends the import, the file stays until the next start of a helper.
That start removes it, also when the import is still pending. See
[security](security.md#photos-import-boundary).

## Bounds

| Limit | Value |
|-------|-------|
| Albums of one listing | 500 |
| Assets of one search | 50 by default, 200 maximum |
| Longest side of an exported JPEG | 512 by default, 64 to 1,024 |
| Encoded JPEG | 128 KiB; the base64 form stays below the 256 KiB result budget |
| Album title | 255 bytes |
| Staged file | 1 MiB, in chunks of at most 524,288 base64 characters |
| Staged files at one time | 4; each expires 30 minutes after its last chunk |
| File name of an import | 255 bytes |
| Decoded bitmap of an imported image | 200,000,000 bytes: 50 million pixels at 8 bits per component, 25 million at 16 bits |
| Wait of the helper for a pending video import | 30 minutes after the start of the import |
| Idempotency key of `create_photo_album` and `import_photo` | 255 bytes; known outcomes stay 15 minutes, uncertain ones 24 hours |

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
because a call without a key creates a second album with the same title. After
an uncertain `import_photo`, search the newest photos before you stage the file
again: a new import can make a second copy.

macOS asks a person at the Mac to confirm some changes. `update_photo` with
`hidden: true` opens such a confirmation, and the call returns `outcome_unknown`
when nobody answers within 8 seconds. Until the answer, a later change of the
same helper can wait behind it and return `outcome_unknown` too. In the live run,
an import did so, and it landed after the confirmation closed. So answer the open
confirmation at the Mac first, then read the library again.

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
- `add_photos_to_album` and `remove_photos_from_album` need an allowed
  `album_id`.
- `import_photo` needs an allowed `album_id`. An import without an album is
  refused.

## Error codes

Photos uses the public codes and adds `details.reason`. See
[error codes](error-codes.md). The frequent ones are:

| Code | Reason | Next action |
|------|--------|-------------|
| `authorization` | `tcc_not_determined` | Run `icloud-mcp helper authorize photos` at the Mac. |
| `authorization` | `tcc_denied`, `tcc_restricted` | Change System Settings, Privacy and Security, Photos. |
| `authorization` | `photos_read_only` | The grant is a limited selection. Choose full access to use the write tools. |
| `validation` | `shared_album_read_only` | The album is an iCloud Shared Album. Add the photo to a personal album, or change the shared album in the Photos app. |
| `validation` | `album_not_editable` | A removal or an import named a smart album, or an album that Photos does not let the helper change. Use a personal album. |
| `validation` | `invalid_media` | The staged content is damaged, incomplete, or not of its `content_type`. Stage a correct file. |
| `not_found` | `staged_file_missing` | The handle is unknown, expired, or used up. Search the photos for the earlier import first. |
| `rate_limited` | none | Four files are staged. Import one, or wait for an expiry. |
| `authorization` | `out_of_scope` | The album is outside `ICLOUD_MCP_RESOURCE_SCOPES`, or an import under a scope names no album. |
| `authorization` | `location_not_enabled` | The call sets `include_location`, but `ICLOUD_MCP_PHOTOS_LOCATION` is not `true`. |
| `unavailable` | `asset_not_local` | The photo is in iCloud only. The helper never downloads a full original. |
| `not_found` | `album_missing`, `asset_missing` | The identifier is gone. List or search again. |
| `payload_too_large` | `field_too_large` | The downscaled JPEG is above 128 KiB. Lower `max_pixels`. |
| `payload_too_large` | none | The staged file is above 1 MiB. |
| `validation` | `invalid_field` | A date has no offset, a media type is unknown, or a flag is missing. |
| `conflict` | none | The `idempotency_key` was reused with other parameters, is still pending, or the key cache is full; or another import uses the staged file. Retry with the same key and parameters, or read the albums or the photos before a new key. |
| `outcome_unknown` | `unconfirmed` | The library did not confirm the change in time. Read the albums or the photo again before a retry. |
| `internal_error` | `photokit_error` | A PhotoKit call failed, or a non-shared album refused a change. Report it with redacted logs. Read the album or photo before a retry. |

## Known limits

- There is no public PhotoKit search by person, face, scene, OCR text, or place
  name. Date, album, media type, favorite, hidden, and source type are the
  filters.
- The write surface is deliberately small. Caption, keyword, and rating edits
  need macOS 27 evidence, and delete needs a proven confirmation flow. See
  [decision 0009](decisions/0009-photos-write-deferral.md) and
  [probe 0013](research/0013-photos-write-live-20270102.md).
- Shared albums stay read only. `list_photo_albums` returns an iCloud Shared
  Album (PhotoKit subtype `albumCloudShared`) with kind `shared_album`, and
  `kind: "shared_album"` lists only those. Each album write and import refuses a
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
- macOS locks the Hidden album by default, and then it returns no hidden item to
  an app. After `update_photo` hides an item, every tool answers `not_found` with
  reason `asset_missing` for it, `remove_photos_from_album` and `update_photo`
  with `hidden: false` included. Unhide the item in the Photos app.
- `update_photo` needs full access. A limited selection does not name every
  asset that a change can reach.
- The estimated album count can differ from the real count, because the
  library reports an estimate.
- The completeness check of a PNG, HEIC, MP4, or QuickTime file reads the
  structure of the file. Damage inside a file of the right length is not always
  found: macOS decodes such an image without an error, and the helper decodes no
  frame of a video.
- `remove_photos_from_album` and `import_photo` need the helper of the same
  release. An older helper answers `validation` with reason `unknown_op`.
- The `idempotency_key` of `create_photo_album` and `import_photo` lives in
  process memory only.
  The key is released after 15 minutes for a known outcome, after 24 hours for
  an uncertain one, and at a restart. A retry can then create a second album or
  a second copy. The release of a key does not prove that the first write failed.
  Read the albums or the photos before you choose a new key.

## Evidence

The argument rules, the router, and the error mapping have Swift tests that run
on macOS with a fake library, the content checks have Swift tests with files that
the system encoders make, and the wire client, the bounds, the image
decode, and the location rule have Go tests. A live check needs a real grant
for `IcloudMcpHelper.app` and a dedicated test album. The live run of the removal
and the import is in section 5 of
[probe 0013](research/0013-photos-write-live-20270102.md).
