# 0013 Photos write probe, 2027-01-02

Sanitized record of the probe for issue #441 and of the live check for issue
#346. The decision it supports is the 2027-01-02 section of
[decision 0009](../decisions/0009-photos-write-deferral.md). The raw reports
stay in the private campaign evidence, outside this repository.

**Result for #441: the macOS run is blocked at the Photos grant. This record
holds no macOS measurement of a Photos write.** A run in an iOS Simulator gives
supporting evidence only. **Result for #346: every case of the live check
passed.**

## 1. The macOS run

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
| Cases of section 2 on macOS | Not run |
| #346 with the development helper | Not run. The installed release did it, see below |
| Development helper without a grant | `list_photo_albums` through the Go server returned `authorization` with reason `tcc_not_determined`. It showed no prompt |
| Cleanup | The shared album is deleted. The photo is in Recently Deleted, which macOS empties after 30 days |

The probe did not go around the refusal. A grant is the decision of a person.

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

## 2. The iOS Simulator run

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

## 3. What the results ask of a design

These points hold only if a macOS run confirms them.

- A removal checks `canPerform(.removeContent)`. A nil change request is not a
  sufficient guard.
- A video needs a file URL, so staging in memory alone is not enough. The
  helper must write a private temporary file and remove it.
- PhotoKit does not find a duplicate, so a retry without an
  `idempotency_key` makes a second asset.
- PhotoKit accepts a damaged JPEG. Content validation must decode the image,
  not read its first bytes only.
- The server must refuse a file name with a path separator.
- The album check belongs in the change block too. Without it, an album that
  disappears gives an import outside the album.
- A change that passes its wait bound can still land, so the result is
  `outcome_unknown`.

## 4. Not measured

- Every case of section 2 on macOS, and removal from or import into a shared
  album.
- A limited selection. The macOS prompt did not offer one, and
  `simctl privacy` has no such service for Photos.
- Cancellation. The public API has no call that cancels a change.
- A library with iCloud Photos on, and a file larger than 70 KB.
- The confirmation sheet of a delete. Delete is not part of #441.
