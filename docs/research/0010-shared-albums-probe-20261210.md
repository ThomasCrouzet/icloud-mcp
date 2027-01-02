# 0010 iCloud Shared Album probe, 2026-12-10

Sanitized record of the live probe that decides issue #342. The decision it
supports is the shared album section of
[decision 0009](../decisions/0009-photos-write-deferral.md). The raw report
stays in the private campaign evidence, outside this repository.

- Probe date: 2026-12-10, 07:08 to 07:09 UTC.
- Target: PhotoKit on one maintainer Mac, macOS 27.2.1 (build 26B131), arm64,
  Mac16,10, in the user account of the maintainer. iCloud Photos was off on
  that Mac, so the library held shared albums only.
- Test binary: the signed probe app `IcloudMcpProbe` 1.0.0, bundle id
  `com.thomascrouzet.icloud-mcp.probe`, launched as an app with the Photos
  prompt allowed once. It is not the release helper binary. The report records
  `launched_as_app: true` and `gui_session: false`.
- Test data: one shared album named `icloud-mcp-test-` plus 13 characters,
  created by the maintainer, with one synthetic 640 by 480 image. No other
  album was opened.
- Cleanup: the test album was temporary, and the maintainer deleted it after
  the run. The report has no cleanup case, so this record does not prove the
  deletion with a measurement.
  Correction, 2027-01-02: a shared album with the name of this test album was
  still on that Mac, with an expiry date of 2027-01-09.
- Sanitization: no album name suffix, no album identifier, no asset identifier,
  and no account value. An identifier appears as a shape and a byte count only.
- Label: Apple-verified (live, 2026-12-10). The add case is skipped.

## 1. Purpose

Test the five questions of issue #342:

1. whether the album fetch returns shared albums, and with which kind;
2. whether the asset, metadata, and export reads work on a shared album asset;
3. what `canPerform(.addContent)` reports, and what an add does today;
4. whether the owner or the subscriber role is visible;
5. how a `photos.read` album scope applies to a shared album identifier.

## 2. Method

1. Read `PHPhotoLibrary.authorizationStatus`, request read and write access
   once, and record the status before and after.
2. Fetch `.album` with subtype `.albumCloudShared`, then `.album` with subtype
   `.any`, which is the query that `list_photo_albums` uses today. Count the
   rows of each kind.
3. Read the type, subtype, title prefix, estimated count, identifier shape, and
   identifier length of the test album.
4. Fetch the assets of the album, read the metadata of one asset, and request a
   512 px image with network access off. Record the fields and the byte count,
   and write no file.
5. Ask `canPerform` for every `PHCollectionEditOperation` value.
6. Read every public property of `PHAssetCollection` and `PHCollection` and
   look for an owner, subscriber, participant, or role member.
7. Put the album identifier through the server scope parser and the album
   check, and record the match rule and the limit.

## 3. Results

| Question | Result | Decisive measurement |
|----------|--------|----------------------|
| Q1 | Go, with the kind of today: `album` | The `.album` and `.any` fetch returned 5 albums, and all 5 were shared. The test album came back with subtype `albumCloudShared` and kind `album` (sections 4 and 6). |
| Q2 | Go | One asset in the album, with dates, media type, and pixel size. A 512 px request returned a 10,342-byte JPEG with network access off (section 5). |
| Q3 | Go for a refusal, no-go for a write | `canPerform` was false for all 7 edit operations. The helper code refuses an add with `album_does_not_allow_changes`, and it does not check the count after a reported success. The add case was skipped, so the refusal was not executed. Section 6 holds a correction of 2026-12-22. |
| Q4 | No-go | No public property names an owner, a subscriber, a participant, or a role (section 7). |
| Q5 | Go | The identifier passes the scope validator and matches by exact string equality, and an album scope restricts the listing as it does for a personal album (section 8). |

## 4. Q1: the listing

| Fact | Value |
|------|-------|
| Albums in the library | 5 |
| Shared albums | 5 |
| Personal albums | 0 |
| Test-named shared albums | 1 |
| Rows of the `.album` and `.any` fetch | 5 |
| Shared rows of that fetch | 5 |
| Subtype of the test album | `albumCloudShared` |
| Kind that the helper assigns | `album` |
| Estimated asset count | 1 |
| Identifier length | 43 bytes |
| Identifier shape | a UUID, then a path segment, then a number |
| Identifier passes the scope validator | yes |

The library held no personal album, because iCloud Photos was off on that Mac.
The test album was therefore the only place where an asset could live.

A shared album reaches `list_photo_albums` with `kind: album`, so a caller
cannot tell it from a personal album today. That is the gap that #346 closes
with `kind: shared_album`.

## 5. Q2: assets and reads

| Fact | Value |
|------|-------|
| Assets in the album | 1 |
| Fetch by collection | worked |
| Creation date | present |
| Modification date | present |
| Media type | image |
| Pixel size | 640 by 480 |
| Favorite | false |
| Hidden | false |
| Location | absent |
| 512 px image request | returned |
| Bytes | 10,342 |
| Uniform type | `public.jpeg` |
| Degraded | false |
| Asset in iCloud only | false |
| Network access allowed | false |
| File written | false |

The image request is the same call that `export_photo_jpeg` makes, with the
default 512 px longest side, and the result stayed below the 128 KiB export
cap. The request took the local copy, because the asset was local. The case
does not prove that a shared album asset that iCloud holds only can be
downloaded without network access.

## 6. Q3: writes

Correction, 2026-12-22: the refusal that this section describes carried the
message `the album does not allow changes` under reason `photokit_error`. No
reason named `album_does_not_allow_changes` existed in the helper. The missing
read-back after an add was closed in release 1.12.2 (#354). Issue #346
replaced the refusal of a shared album with reason `shared_album_read_only`.
The measurements below stay as recorded on 2026-12-10.

`canPerform` returned false for every value of `PHCollectionEditOperation`:

| Operation | Value |
|-----------|-------|
| add content | false |
| create content | false |
| delete | false |
| delete content | false |
| rearrange content | false |
| remove content | false |
| rename | false |

The helper checks `canPerform(.addContent)` before an add, and it refuses with
the reason `album_does_not_allow_changes` when the check is false. The add case
is skipped, so this run did not execute that refusal. The check runs before the
change request, so the refusal is clean by construction, and this record does
not claim a measured partial-change test.

The add-existing case is skipped. It needs write access, and the asset was
already in the album, so a count change would prove nothing.

The gap that matters: the helper does not read the album count after a reported
success. An add that reports success and adds nothing is therefore a silent
no-op for the caller. The probe counted the album before any change, and it
skipped the add, so this record states the gap from the code path; it does not
show a measured no-op. This is a defect in the shared code path, not in the
shared album handling, because the shared path refuses before the change.

## 7. Q4: role

The probe read every public property of `PHAssetCollection` and `PHCollection`:

`localIdentifier`, `localizedTitle`, `canContainAssets`,
`canContainCollections`, `modificationDate`, `assetCollectionType`,
`assetCollectionSubtype`, `estimatedAssetCount`, `startDate`, `endDate`,
`approximateLocation`, and `localizedLocationNames`.

No property names an owner, a subscriber, a participant, or a role. The shared
album reported an end date that a personal album also carries, and no location
name. The public headers offer no way to tell who owns a shared album or what
the caller may do in it beyond `canPerform`.

## 8. Q5: resource scope

| Fact | Value |
|------|-------|
| Scope action | `photos.read` |
| Scope value | the album identifier |
| Identifier source | `PHAssetCollection.localIdentifier`, the value in `album.id` |
| Identifier length | 43 bytes |
| Match rule | exact string comparison against the allowed list |
| Passes the scope validator | yes |
| Scope restricts the listing | yes |
| Scope value limit | 256 bytes |
| Single-asset tools under an album scope | refused |

A shared album identifier matches a `photos.read` scope exactly as a personal
album identifier does. The parser accepts it because the value uses letters,
digits, and the punctuation that the pattern allows.

A single-asset tool stays refused while an album scope is set, because the
server cannot prove the album of one asset without a full scan. The rule does
not change for a shared album.

## 9. Limits

- One album, one asset, one run. iCloud Photos was off, so no personal album
  and no personal asset was in scope.
- The probe app is not the release helper binary.
- The report records `gui_session: false`, so this record does not prove the
  calls from an app launched inside the GUI login session.
- The album had one asset. A subscriber view, an invite, and a role from
  another account stay unmeasured.
- The probe did not watch the album on a second device, so sync latency and the
  behaviour of a removed asset stay unmeasured.
- The add case was skipped, so an add that PhotoKit accepts on a personal album
  was not measured. The missing count check rests on the code path, and on the
  count that the probe read before the change.
- The image request used the local copy. A cloud-only shared asset was not
  requested.
- The report has no cleanup case. The deletion of the album is not measured.

## 10. Conclusion

A shared album is a first-class read target. It comes back from the album
fetch, its identifier passes the scope parser, its assets and metadata read,
and a 512 px image returns without network access. PhotoKit reports no edit
capability, and the helper code refuses a write with a named reason before the
change request.

The public API exposes no owner, subscriber, or role, so a tool cannot describe
who shared the album or what the caller may do beyond `canPerform`. The write
path needs a count check, so a reported success cannot hide a no-op.
