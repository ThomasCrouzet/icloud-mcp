# 0013 Photos write probe, 2027-01-02

Sanitized record of the probe for issue #441 and of the live check for issue
#346. The decision it supports is the 2027-01-02 section of
[decision 0009](../decisions/0009-photos-write-deferral.md). The raw reports
stay in the private campaign evidence, outside this repository.

**Result for #441: both effects work on macOS, with the limits of section 2.**
The first attempt stopped at the Photos prompt. Later on the same day a person
accepted the prompt, and the full matrix ran. A run in an iOS Simulator gives
supporting evidence only. **Result for #346: every case of the live check
passed.**

## 1. The first attempt and the check of #346

- Target: one maintainer Mac, macOS 27.3.1 (build 26C91), arm64. iCloud Photos
  was off and Shared Albums was on, before and after the run.
- Fixture: one temporary shared album `icloud-mcp-test-shared-` plus 6
  characters, with one synthetic 640 by 480 JPEG, one participant (the owner),
  and access requests off. It was created in the Photos app.
- Probe: an ad hoc signed app with its own bundle identifier. It asks for the
  Photos grant, then runs the cases of section 2.

| Step | Result |
|------|--------|
| Create the shared album | Done |
| Photos prompt of the probe | Shown. It named the probe |
| Choices in the prompt | `Allow All Photos` and `Don't Allow`. No limited selection |
| Accept the prompt | Not done. The automation driver of the Mac refuses to answer a system consent prompt, and no person was at the Mac |
| Cases of section 2 on macOS | Not run in this attempt. See section 2 |
| #346 with the development helper | Not run. The installed release did it, see below |
| Development helper without a grant | `list_photo_albums` through the Go server returned `authorization` with reason `tcc_not_determined`. It showed no prompt |
| Cleanup | The shared album is deleted. The photo is in Recently Deleted, which macOS empties after 30 days |

The probe did not go around the refusal. A grant is the decision of a person, and
a person accepted the same prompt later.

### Live check of #346

The check ran later on the same day through the installed release 1.16.0 and its
signed helper, which the maintainer had granted full Photos access before. It
used the shared album `icloud-mcp-test-shared-` of 2026-12-10, which was still
on that Mac with one synthetic asset. After the first listing, scopes limited
the server to this album.

| Case | Result |
|------|--------|
| `list_photo_albums` with `kind: "shared_album"` | The test album is in the result, and each row has the kind `shared_album` |
| The same tool with the scope and no filter | One row, kind `shared_album` |
| The same tool with the kinds `album` and `smart_album` | No row |
| `search_photos` in the album | One asset |
| `export_photo_jpeg` of the asset | JPEG, 512 pixels wide, 10,342 bytes |
| `add_photos_to_album` with the asset | Refused with `validation` and reason `shared_album_read_only` |
| The album after the refusal | The same one asset |

## 2. The macOS run

- Target: the Mac of section 1, with the same probe app. The authorization went
  from `not_determined` to full access.
- Test data: synthetic test patterns, 16 to 70 KB each, in a new personal album.
- Each import used one change block. Where an album was given, the same block
  added the placeholder to the album.

### Removal from an album on macOS

| Case | Result |
|------|--------|
| Remove a member with `removeAssets` | Success in 6 ms. The asset left the album and stayed in the library |
| Remove the same asset two more times | Success each time, with no change |
| `canPerform` on a personal album | True for add and for remove |
| `canPerform` on a smart album, and on the shared album | False for add and for remove |
| Change request for the smart album, and for the shared album | Not nil, although `canPerform` was false. The probe requested no change with it |

### Import of one file on macOS

| Case | Result |
|------|--------|
| JPEG, HEIC, PNG as `Data` | Success in 22 to 129 ms, media type image, in the album |
| MP4 and MOV as `Data` | `PHPhotosErrorDomain` 3300, no asset |
| MP4 from a file URL | Success in 59 ms, media type video, 2 s. The source file stayed |
| JPEG from a file URL | Success in 21 ms |
| Placeholder identifier | Equal to the identifier of the read-back in every success |
| Same JPEG again | Success, a second asset with another identifier |
| Text or MP4 bytes as a photo | `PHPhotosErrorDomain` 3302, no asset |
| JPEG bytes as a video, and an MP4 cut to 64 bytes | `PHPhotosErrorDomain` 3300, no asset |
| JPEG cut at one third of its bytes | Success. The damaged photo is in the library |
| First 16 bytes of a JPEG | `PHPhotosErrorDomain` 3302, no asset |
| File name `../../icloud-mcp-test-d.jpg` | Stored unchanged as the original file name |
| No file name | PhotoKit made a name from a UUID |
| Wait of 1 ms | No answer at the return. The asset was in the library 5 s later |
| Album missing in the change block | Success. The asset was imported outside an album |

Every result agrees with the Simulator run of section 3, except the name that
PhotoKit makes when the import gives none.

### What the macOS decoders accept

A separate program without Photos access cut and damaged synthetic files on the
same Mac.

| Case | Result |
|------|--------|
| JPEG cut at 34 to 95 percent | ImageIO returns an image. The source status is an error after a full decode only |
| JPEG without its last one or two bytes | An image, and a complete status |
| PNG or HEIC, cut or damaged at any place | An image, and a complete status |
| MP4 with its index first, cut | AVFoundation reads the duration and the video track |
| MOV with its index last, cut | AVFoundation error -11829 |
| Playlist text or JPEG bytes as an MP4 | AVFoundation error -11829 |

So a decode is necessary and not sufficient. The structure of the file must also
be complete.

## 3. The iOS Simulator run

- Target: a new iOS 27.2 Simulator device with an empty library, deleted after
  the run. `simctl privacy grant photos` gave full access.
- Test data: synthetic test patterns, 16 to 70 KB each.
- Label: supporting evidence. PhotoKit on iOS is not PhotoKit on macOS. The
  Simulator has no iCloud account and no shared album.

### Removal from an album

| Case | Result |
|------|--------|
| Remove a member with `removeAssets` | Success in 13 ms. The asset left the album and stayed in the library |
| Remove the same asset two more times | Success each time, with no change |
| `canPerform` on a personal album | True for add and for remove |
| `canPerform` on a smart album | False for add and for remove |
| Change request for the smart album | Not nil, although `canPerform` was false |

### Import of one file

Each import used one change block. Where an album was given, the same block
added the placeholder to the album.

| Case | Result |
|------|--------|
| JPEG, HEIC, PNG as `Data` | Success in 38 to 134 ms, media type image, in the album |
| MP4 and MOV as `Data` | `PHPhotosErrorDomain` 3300, no asset |
| MP4 from a file URL | Success in 119 ms, media type video, 2 s. The source file stayed |
| Placeholder identifier | Equal to the identifier of the read-back in every success |
| Same JPEG again | Success, a second asset with another identifier |
| Text or MP4 bytes as a photo | `PHPhotosErrorDomain` 3302, no asset |
| JPEG bytes as a video | `PHPhotosErrorDomain` 3300, no asset |
| JPEG cut at one third of its bytes | Success. The damaged photo is in the library |
| First 16 bytes of a JPEG | `PHPhotosErrorDomain` 3302, no asset |
| File name `../../name.jpg` | Stored unchanged as the original file name |
| No file name | PhotoKit made a name of the form `IMG_0012.JPG` |
| Wait of 1 ms | No answer at the return. The asset was in the library 5 s later |
| No album request in the block | Success. The asset was imported outside an album |

## 4. What the results ask of a design

The macOS run confirms each point.

- A removal checks `canPerform(.removeContent)`, and an import into an album
  checks `canPerform(.addContent)`. A nil change request is not a sufficient
  guard.
- A video needs a file URL, so staging in memory alone is not enough. The
  helper must write a private temporary file and remove it.
- PhotoKit does not find a duplicate, so a retry without an
  `idempotency_key` makes a second asset.
- PhotoKit accepts a damaged JPEG. Content validation must decode the image and
  check that the file is complete, not read its first bytes only.
- The server must refuse a file name with a path separator.
- The album check belongs in the change block too. Without it, an album that
  disappears gives an import outside the album.
- A change that passes its wait bound can still land, so the result is
  `outcome_unknown`.

## 5. The live run of the tools

The run used the Go server and an ad hoc signed helper of the commits of #441,
over stdio, on the Mac of section 1. A person accepted the Photos prompt. Each
run made one new personal album `icloud-mcp-test-` plus 8 characters. The same
helper build served both runs.

### Run 1

35 of 37 checks passed. Two returned `outcome_unknown` at the bound of 8 seconds:
the removal of an item that the run had hidden before, and an import of exactly
1 MiB. The first guess was a delete confirmation that another app had open. That
guess was wrong: the other app had finished before the first slow call.

### Run 2

The run repeated the matrix with no dialog open, moved the hide step to the end,
and counted the confirmation windows of macOS.

| Case | Result |
|------|--------|
| Import of JPEG, HEIC, PNG, MP4, and MOV into the album | Success in 31 to 192 ms, with the expected media type |
| Import without an album | Success in 26 ms |
| Import of exactly 1 MiB, three times | Success in 45 ms each time. It also passed alone after run 1, in 179 ms |
| Same key again, and same key with another album | The same result with one new asset, and `conflict` |
| Used handle without a key | `not_found`, `staged_file_missing` |
| Cut JPEG, HEIC, PNG, MP4, and MOV; PNG as JPEG; text as MP4 | `validation`, `invalid_media`, and no new asset |
| Removal, and the same removal again | Success in 16 ms and 4 ms. The asset stayed in the library |
| Import into and removal from the shared album | `validation`, `shared_album_read_only`. The album kept its one asset |
| Import into and removal from a smart album | `validation`, `album_not_editable` |
| Import into an unknown album | `not_found`, `album_missing` |
| With a scope: no album, and the shared album | `authorization`, `out_of_scope` |
| Read-only switch | The three tools are absent |
| Private directory of the videos | Mode 0700, and empty after each import. A file without a lock was gone after the next start |
| Audit | No raw identifier, handle, or title |

### Confirmations and hidden items

| Case | Result |
|------|--------|
| `update_photo` with `hidden: true` | One confirmation window of macOS opened. The call returned `outcome_unknown` after 8 seconds |
| Import in the same helper while that window was open | `outcome_unknown` after 8 seconds. The asset landed after the window closed |
| The 1 MiB import of run 1, behind the same kind of window | It landed too, about two minutes after the call |
| Import while another app had a delete confirmation open | Success in 27 ms |
| The item after the hide | No fetch of an app with full access returned it, by identifier or in its album, with and without `includeHiddenAssets` |
| `remove_photos_from_album` for the hidden item | `not_found`, `asset_missing` |

Apple documents the last two rows: while the Hidden album needs authentication,
which is the default, PhotoKit returns no hidden asset, also with
[`includeHiddenAssets`](https://developer.apple.com/documentation/photos/phfetchoptions/includehiddenassets).

All items that the apps could see are deleted: 22 assets and 2 albums. One
synthetic photo is in the Hidden album, where only a person can delete it.

## 6. Not measured

- Removal of a hidden item while the lock of the Hidden album is off.
- A change of a shared album. `canPerform` was false, and a tool refuses before
  the change request.
- A limited selection. The macOS prompt did not offer one, and
  `simctl privacy` has no such service for Photos.
- Cancellation. The public API has no call that cancels a change.
- A library with iCloud Photos on.
- The confirmation sheet of a delete. Delete is not part of #441.
