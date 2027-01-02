# 0009 Photos write surface and its deferrals

Status: accepted for v1.9. Shared album result added 2026-12-10. Idempotency
key on `create_photo_album` added 2026-12-30 (#437). Remove-from-album and
import accepted 2027-01-02 (#441). Delete and metadata edits stay deferred.
Date: 2026-12-05.
Issues: #297 (write surface), #284 (read surface).

## Context

Issue #297 proposes Photos album management, flag changes, metadata edits, an
import from a staged file, and delete. The helper is one signed app,
`IcloudMcpHelper.app`, and this release adds the Photos read domain to it.
PhotoKit offers the following public API on macOS 14 or later:

| Effect | Public API | Works without a live grant |
|--------|-----------|----------------------------|
| Create, rename, delete an album | `PHAssetCollectionChangeRequest` | No |
| Add or remove assets | `PHAssetCollectionChangeRequest` | No |
| Favorite and hidden flags | `PHAssetChangeRequest` | No |
| Creation date, location, time zone | `PHAssetChangeRequest` | No |
| Caption, keyword, rating | macOS 27 only | No, and not on the 14.0 deployment target |
| Import one file | `PHAssetCreationRequest` | No |
| Delete assets | `deleteAssets`, confirmed by a system sheet | No |

The release ships no live Photos grant: the helper bundle is new, and a grant
needs a person at the Mac. Two behaviours cannot be proven from the public
documentation:

- The delete confirmation sheet. A helper that runs without a visible window
  must never wait for that sheet without a bound, and the sheet can block a
  serialized write.
- The exact failure mode of a change on a library that a limited selection
  covers, and the reaction of a shared album.

## Decision

This release ships the read surface from #284 and three write tools whose
result the public API reports directly:

- `update_photo` sets the favorite or hidden flag.
- `create_photo_album` creates one album.
- `add_photos_to_album` adds one asset to one album.

It defers the rest of #297:

- Caption, keyword, and rating edits. They need the macOS 27 SDK and a live
  check that the change request accepts them.
- Creation date, location, and time zone edits. They change sensitive metadata,
  and the release has no live evidence for the `photos.write` grant.
- Import from a staged file. It needs the staging model of Mail attachments and
  a live check of `PHAssetCreationRequest` on a real library.
- Delete. It needs a bounded answer for the confirmation sheet, which a person
  at the Mac must answer.

The deferral is a no-go for those tools in v1.9, not a silent omission: the
tools are absent from `tools/list`, and this page names them.

## Shared albums: probe result, 2026-12-10

[Probe 0010](../research/0010-shared-albums-probe-20261210.md) answers the
shared album question that this record left open ("the reaction of a shared
album"). The run used one temporary shared album in a library where iCloud
Photos was off, so the album was the only content in scope.

| Question | Decision | Decisive evidence |
|----------|----------|-------------------|
| Q1. Does `list_photo_albums` return shared albums today, and with which kind? | Go. The tool returns `kind: "shared_album"` for subtype `albumCloudShared`, and it accepts an optional kind filter. | The `.album` and `.any` fetch returned 5 albums, all 5 shared. The helper mapped each one to `album`, so the caller cannot tell them apart today (probe 0010 section 4). |
| Q2. Do `search_photos`, `get_photo_metadata`, and `export_photo_jpeg` work on a shared album asset? | Go | One asset fetched by collection, with dates, media type, and pixel size. A 512 px image request returned a 10,342-byte JPEG with network access off (probe 0010 section 5). |
| Q3. What does `canPerform(.addContent)` report, and what does an add do? | Go for a refusal. `add_photos_to_album` and the other album writes refuse a shared album with `validation` and reason `shared_album_read_only`, before any change request. | `canPerform` was false for all 7 edit operations, and the helper already refuses with `album_does_not_allow_changes` (probe 0010 section 6). |
| Q4. Is the owner or the subscriber role visible? | No-go. No tool returns an owner, a subscriber, or a role. | Every public property of `PHAssetCollection` and `PHCollection` was read, and none names one (probe 0010 section 7). |
| Q5. How does `photos.read=ALBUM-ID` apply to a shared album? | Go, with no new rule | The identifier passes the scope validator and matches by exact string equality. An album scope restricts the listing as it does for a personal album (probe 0010 section 8). |

The write refusal runs before the change request, so it cannot leave a partial
change. It replaces the unnamed `album_does_not_allow_changes` reason with a
reason that names the case, and it keeps the v1.9 rule that a shared album is
read only.

One defect stays open, and it is not specific to shared albums: the helper does
not read the album count after a reported success, so an add that reports
success and adds nothing is a silent no-op for the caller. Issue #346 must add
that check, so a write either changes the count or returns an error. The probe
counted the album before any change, and the add case was skipped, so this
requirement rests on the code path and not on a measured no-op.

Two facts do not change with this probe. The release still has no live
`photos.write` grant, and the add case was skipped because the probe ran
without write access and its asset was already in the album. A shared album
therefore stays a read target, and a write to a shared album returns a
validation error.

Correction, 2026-12-22. Three statements of this section were stale or wrong
when issue #346 shipped. The text above stays as written, and these lines
replace it:

- The helper never had a reason named `album_does_not_allow_changes`. Before
  #346 it refused an add with the message `the album does not allow changes`
  under reason `photokit_error`. Issue #346 replaces that refusal, for a
  shared album, with reason `shared_album_read_only`.
- The missing check after a reported success was closed in release 1.12.2
  (#354). After an add, the helper asks the library whether the album holds the
  asset, and a missing asset gives `outcome_unknown` with reason `unconfirmed`.
  Issue #346 adds no count check.
- Q3 above says that the helper "already refuses" with the unnamed reason. Read
  it as the message of the first bullet.

## Idempotency key on create_photo_album, 2026-12-30 (#437)

Issue #437 adds an optional `idempotency_key` to `create_photo_album`, served
by the existing bounded process-local `IdempotencyStore` that `update_event`
and `update_contact` use. The same key with the same title returns the original
outcome without a second album. The same key with a different title is refused
with `conflict` before any change request. An uncertain outcome stays
`outcome_unknown` for 24 hours and never replays as a confirmed success.

The key never reaches the signed helper: the deduplication runs in the Go
server, so the helper and its build are unchanged. The gate stays
`photos.write` with the existing album scopes, and no new permission token was
added.

The other Photos write tools keep no key: `add_photos_to_album` is idempotent
today (a second add leaves the asset in the album), and `update_photo` sets
absolute flag values, so a repeat has the same effect. Deduplicating by album
title stays rejected: two albums with the same title can be legitimate.

The restart limit is documented in [Photos](../photos.md) and in the
[idempotency contract](../architecture.md#update-idempotency): the key lives in
process memory only, so a restart or the 24 hour bound of an uncertain outcome
releases it, and a retry can then create a second album. Neither event proves
that the first write failed; the caller reads the albums with
`list_photo_albums` before choosing a new key.

Outside Photos, `create_calendar`, `create_reminder`, `create_draft`, and
`create_contact_group` without `client_uid` are not idempotent today. This
record changes no tool outside Photos.

## Remove from album and import: go, 2027-01-02 (#441)

[Probe 0013](../research/0013-photos-write-live-20270102.md) measured both
effects on macOS 27.3.1 with a full-access grant that a person accepted. An
earlier attempt of the same day stopped at the Photos prompt, and both effects
stayed deferred until this run. It meets re-entry conditions 1, 2, and 4.

| Effect | Decision | Decisive macOS evidence |
|--------|----------|-------------------------|
| `remove_photos_from_album` | Go, for a personal album only | The asset left the album in 6 ms and stayed in the library. Two repeats changed nothing. |
| `import_photo` of one staged image or video | Go, with an optional `idempotency_key` | JPEG, HEIC, and PNG from memory, and MP4 from a file, each became one asset of the expected media type. The placeholder identifier read back each time. |
| Delete, captions, and other metadata edits | Deferred, not evaluated | They are outside #441. |

The evidence sets these rules:

- **Ask `canPerform` first.** PhotoKit returned a change request for a smart
  album and for a shared album although `canPerform` was false. A nil request is
  not a guard. The helper checks the subtype and the capability before the
  change request, and again in the change block.
- **No album, no import.** An import whose album was missing in the change block
  still landed in the library. The block now imports nothing in that case.
- **Decode the content.** PhotoKit accepted a JPEG cut at one third. ImageIO also
  decodes a cut PNG or HEIC without an error, so the helper reads the structure
  of each file to its end in addition to the decode. For a video it reads the
  structure, the duration, and the tracks, and decodes no frame.
- **A video needs a file.** PhotoKit refused MP4 and MOV data with error 3300.
  The helper writes one private file, mode 0600, in a directory of mode 0700. It
  removes the file when PhotoKit ends the change, and waits at most 30 minutes
  for that end. A file that outlives its helper goes at the next start.
- **Refuse a path as a file name.** PhotoKit stored `../../name.jpg` unchanged.
- **No replay.** PhotoKit makes a second asset from the same file, and a change
  can land after the wait ends. An uncertain import returns `outcome_unknown`,
  uses up its staged file, and keeps its key for 24 hours.

The live run of the tools, in section 5 of probe 0013, confirms these rules. It
also found one limit of PhotoKit that no guard can remove: while macOS showed a
confirmation for one change, a later import of the same helper waited. The bound
of 8 seconds and `outcome_unknown` cover this case. That import landed late, as
the no-replay rule expects.

Re-entry condition 4 asks for the staging model of Mail. The model is the same:
base64 chunks, a random handle, server memory, a count bound, and an expiry. The
store is not shared, because domains stay isolated. The size bound is 1 MiB, not
2 MiB: a request line of the helper holds 2 MiB, and the base64 form of a 2 MiB
file is 2.7 MiB. No existing limit changes.

`stage_photo` is a third new tool. An import in one call would hold the whole
file in one MCP frame of 1 MiB, and would mix a retry of the transfer with a
retry of the change. All three tools use `photos.write` and the existing album
scopes. No permission token is new.

The live check of #346 on a real shared album is done. It used the installed
release 1.16.0, which already had its Photos grant. See section 1 of probe 0013.

## Consequences

- The write token `photos.write` covers six tools. An operator who grants it
  accepts album and flag changes and imports, not deletions. An operator who
  granted it before #441 also gets removal from an album and import.
- A user cannot delete a photo through this server. The Photos app stays the
  only deletion path.
- `add_photos_to_album` is idempotent: a second call leaves the asset in the
  album. `create_photo_album` is not: a second call creates a second album,
  unless the caller supplies the `idempotency_key` that #437 added (see the
  dated section above).
- The read tools never download a full original, so a cloud-only photo returns
  `asset_not_local`.

## Re-entry conditions

Reopen one deferred effect when all of these hold:

1. A signed helper build has a live Photos full-access grant on a test Mac.
2. A dedicated test album exists, and a run records the exact PhotoKit reply
   for the effect, including the confirmation sheet behaviour for delete and
   the bounded wait that a tool uses.
3. For caption, keyword, and rating: the deployment target moves to the macOS
   release that provides them, and a run records that
   `PHAssetChangeRequest.caption`, `.keyword`, and `.rating` accept a value and
   report the stored value.
4. For import: the staging model is shared with Mail, and a run proves that a
   staged file becomes one asset with the expected media type.
5. The tests of the new effect fail when the guard, the bound, or the audit
   record is removed.

## Alternatives considered

- Ship every write tool behind `photos.write` without live evidence. Rejected:
  the project rule is no new behaviour without proof, and a delete tool that can
  hang on a sheet is worse than an absent tool.
- Request the read-write grant during the campaign. Rejected: the campaign
  rules forbid a macOS privacy grant, and a prompt needs a person at the Mac.
- Implement delete with `PHAssetChangeRequest.deleteAssets` and no
  confirmation sheet. Rejected: macOS shows the sheet regardless, and a
  bound on the wait would leave the library in an unknown state.
