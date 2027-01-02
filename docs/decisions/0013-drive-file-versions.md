# 0013 Earlier versions of an iCloud Drive file

- Status: go for list and read, go for restore as a `drive.write` effect, no-go
  for conflict resolution. Accepted 2026-12-10.
- Issue: #341. Implementation: #345.
- Scope: three helper tools in the Drive domain, two existing tokens, no new
  token, no new credential, and no network call.
- Decision owner: maintainers.

## Decision

| Question | Decision | Decisive evidence |
|----------|----------|-------------------|
| Q1. Do `currentVersionOfItem` and `otherVersionsOfItem` list the versions that iCloud keeps? | Go for list, with a documented limit | The API returns the current file and every version object that exists. Three normal writes created 0 version objects, and the control `addOfItem` created 1 (probe 0009 section 4). |
| Q2. Which metadata does a version carry? | Go, without the saving computer | Modification date, local presence, conflict flag, and a persistent identifier that round-trips. The saving computer was nil for both versions of the probe (probe 0009 section 4). |
| Q3. Can the helper read a non-current version without a change to the file? | Go | A coordinated read returned the expected 17 bytes, and the current file did not change (probe 0009 section 5). |
| Q4. Does `replaceItem` restore a version, and does the result sync? | Go, as a destructive write | The restored content matched, the `modified` token changed, and the upload confirmed after 8.3 s. The replaced current text did not become a version (probe 0009 section 6). |
| Q5. Are conflict versions visible, and does `isResolved` remove them? | No-go | No conflict exists on one Mac, so the call was never made. The conflict count was 0 in every case (probe 0009 section 7). |
| Q6. What happens for an item that is only in iCloud? | Go for the list, with a read that downloads | The version rows stayed visible while the file was evicted, and a download returned the content (probe 0009 section 8). |

The tools ship with #345: `list_drive_file_versions` and
`read_drive_file_version` under `drive.read`, and `restore_drive_file_version`
under `drive.write`. No conflict tool ships.

## What the tool surface promises

The list returns the versions that exist. It does not promise a history. A file
that one `write_drive_file` call replaced has no earlier version to list,
because the probe measured 0 non-current versions after three normal writes.
That limit is part of the tool description and of `docs/drive.md`, so a caller
does not read an empty list as a fault.

The list returns the current file first, with `current: true`, then the other
versions in modification-date order, newest first. Each row carries:

| Field | Source | Note |
|-------|--------|------|
| `version_id` | base64 of the archived `persistentIdentifier` | Opaque. See the next section. |
| `modified` | `modificationDate` | ISO 8601, the same form as `get_drive_item`. |
| `local` | `hasLocalContents` | When false, a read downloads the version first. |
| `conflict` | `isConflict` | Read only. No tool resolves a conflict. |
| `current` | identity with `currentVersionOfItem` | True on one row. |

The list does not return the saving computer. The probe found it nil for a
local version, and a value from another device is unmeasured. A null field that
looks like an error is worse than an absent field, so the row omits it until a
recorded case exists.

## How a version is named in a tool call

`version_id` is the standard base64 encoding of the archived
`NSFileVersion.persistentIdentifier`. The helper resolves it with
`NSFileVersion.version(itemAt:forPersistentIdentifier:)` and refuses an
identifier that belongs to another file or to no version of that file.

- It is opaque. No tool parses it, and its bytes carry no path, no name, and no
  account value.
- It measured 316 and 596 characters on the two versions of the probe. The
  bound is 1,024 characters, and a longer value is `validation`.
- It is not an index. A list index changes when a version disappears, so a
  restore from an index can reach the wrong content.
- It is not the version URL. The URL is a local file that the system can
  remove, and the probe did not prove that it stays stable across calls.
- It is not the modification date. Two versions can share one date.

A `version_id` that does not resolve is `not_found` with reason
`version_not_found`. A `version_id` that resolves to a version of another item
is `validation` with reason `version_not_for_item`.

## Restore is a `drive.write` effect

`restore_drive_file_version` needs `drive.write` and no new token. It replaces
the current content of one file, which is exactly the effect that
`write_drive_file` already grants. A separate token would split one effect into
two grants with no boundary between them: an operator who accepts a content
replacement through `write_drive_file` accepts the same replacement through a
restore.

The call has three guards:

1. The path rules of the Drive domain apply, with the same resource scopes.
2. The call requires the current `modified` token and refuses a stale value,
   like `write_drive_file`.
3. The call is destructive: the replaced text does not become a version. The
   tool description states this, and the result returns the new `modified`
   token so the caller can act after the change.

The tool writes one mutation audit record with the path, the `version_id`, the
byte count, and the outcome. It does not write the content.

## Bounds

| Bound | Value | Reason |
|-------|-------|--------|
| Versions per list | 50 rows | A list that a model reads stays small. A file past the bound returns `truncated: true`. |
| Version read | UTF-8 text, at most 262,144 bytes | The same bound as `read_drive_file`. |
| Version read of a binary item | `unavailable`, reason `not_text` | The same rule as `read_drive_file`. |
| Restore | one file, one confirmed upload, 120 s bound | The probe confirmed in 8.3 s. The bound matches the upload wait of the probe. |
| Version delete | none | No tool deletes a version. |
| Conflict resolution | none | Q5 is a no-go. |
| Platform | macOS only, through the helper | `NSFileVersion` is Foundation. A non-darwin call returns `unavailable` with `not_darwin`. |

## What a read of an evicted version does

An evicted item keeps its version rows. For a version that has no local
content, the helper requests the download and waits for it with a bound. When
the download does not land inside the bound, the call returns `unavailable`
with reason `not_downloaded`. The probe measured a download of 17 bytes after
an eviction, and the version row stayed visible.

The probe did not create a version that exists only in iCloud. The version that
it restored and read had local content before and after the eviction, so the
download of a version body from iCloud alone stays unmeasured.

## Re-entry conditions

Reopen one part of this decision when one of these holds:

1. **Conflict versions.** A second device or a forced stale version produces a
   conflict, and a run records `unresolvedConflictVersionsOfItem` and the effect
   of `isResolved`. Then a conflict tool can ship with its own evidence.
2. **Automatic versions.** A run records a non-current version that no explicit
   `addOfItem` call created, for example after a save from another device. Then
   the list can promise a history, and the limit in `docs/drive.md` changes.
3. **The saving computer.** A version from a second device carries a name. Then
   the row can include it, and the redaction rule for that field needs a
   decision.
4. **Identifier stability.** A recorded case shows that a `version_id` survives
   a restart, a sync, or a second device. Until then the tool promises no
   lifetime for an identifier, and an identifier that no longer resolves
   returns `not_found` with reason `version_not_found`.

## Consequences

- `docs/drive.md` Known limits replaces "not proven yet" with the measured
  behaviour: no version for a normal write, no conflict evidence, and a restore
  that does not keep the replaced text.
- A caller can now recover a version that exists, and it can read one without a
  change to the file.
- A caller cannot use this surface as an undo for `write_drive_file`. The
  documentation says so in one sentence, and a tool description repeats it.
- The Drive domain gains no token, no variable, and no network call.
- A file with many versions stays readable: the bound caps one reply, not the
  store.

## References

- [Probe 0009](../research/0009-drive-file-versions-probe-20261210.md).
- [Apple Developer Documentation, NSFileVersion](https://developer.apple.com/documentation/foundation/nsfileversion), read 2026-12-10.
- [iCloud Drive](../drive.md).
- Issue #345, the implementation.

## Corrections after the review of #345 (2026-12-22)

The text above stays as accepted. The code differs from it in four places, and
this note states the code. Measurements are not changed.

- **Resolving a `version_id` (replaces the `version(itemAt:forPersistentIdentifier:)`
  wording).** The helper does not call that API and runs no decoder on caller
  input. It archives the `persistentIdentifier` of each version of the target
  file, encodes the archive as base64, and compares the caller's string with
  those strings byte for byte. A value that matches no version of the target
  file starts a sibling check: the helper looks at the visible regular files of
  the same folder, at most 64 of them, with the same comparison. A match there
  is `validation` with reason `version_not_for_item`. No match is `not_found`
  with reason `version_not_found`. A version of a file in another folder, or of
  a file past the 64 checked, also returns `version_not_found`. So
  `version_not_found` can stand for a version of another file.
- **Audit record (replaces the `version_id` and byte count wording).** The
  restore writes one mutation audit record with the path and the outcome
  (`success`, `denied`, `error`, or `outcome_unknown`). It holds no `version_id` and
  no byte count, and no content.
- **Conflict versions.** A restore refuses a conflict version before any
  download or write, with `validation` and reason `version_is_conflict`. List
  and read still show it with `conflict: true`. This keeps Q5 as a no-go: the
  tool never uses a conflict version as content.
- **After the replace.** Once the helper replaced the file, every failure
  reaches the caller as `outcome_unknown`: a timeout, a cancel, an unconfirmed
  upload, and a failure to read the item. A state of the upload that cannot be
  read is never a confirmed upload, and only an explicit answer that the file
  is not an iCloud item skips the wait. The flag `ubiquitousItemIsUploaded` can
  still hold its value from before the restore, and no Apple documentation
  names a signal for the new content. `docs/drive.md` states this limit, and the
  live check covers it. A restore holds the single change slot of the helper for
  up to 135 seconds, and a helper older than the server answers `unknown_op`.

## Second correction after the follow-up review of #345 (2026-12-22)

The text above stays as accepted. This note states the code, and it replaces the
Apple wording of the first correction.

- **State decides after the replace.** The helper reads the state of the file
  again after the replace call, in the same coordination. A throw does not mean
  "unchanged": Apple documents an in-place overwrite and names no state after a
  failure. After a throw, a file is proven unchanged only with the same inode,
  size, modification date, and change date. A throw on a proven unchanged file
  stays a plain `internal_error` with reason `file_error`. A throw on a changed
  file, or on a file that cannot be read, is `outcome_unknown`. After a call
  that returns without an error, the inode, size, and modification date decide
  whether the file changed, and the change date is left out (see the third
  note below). A changed file is a success. When the three are equal, the bytes
  decide: a file that already holds exactly the text of the version is a
  success, because the restore had nothing to change, and any other bytes are
  `outcome_unknown`, never a success. This replaces the sentence "every failure
  reaches the caller as `outcome_unknown`" in the first correction, which left
  out the replace call itself.
- **A file that is not an iCloud item.** A file that macOS does not report as an
  iCloud item waits the full 120 seconds, holds the single change slot of the
  helper for that time, and ends as `outcome_unknown` with reason `unconfirmed`.
  The text of the version is already in the file. The helper takes no shortcut
  on `FileManager.isUbiquitousItem(at:) == false`, because that answer can also
  mean "unknown". The live check for 1.15.0 did not wait on a real Drive file,
  so this rule stays.
- **Apple wording (replaces the quotation in the first correction).** Apple
  documents `NSURLUbiquitousItemIsUploadedKey` as "a Boolean value that
  indicates whether the system uploads the item's data to iCloud storage", and
  says the value is true "if the system uploads this item to iCloud; otherwise,
  false" (read 2026-12-22,
  https://developer.apple.com/documentation/foundation/urlresourcekey/ubiquitousitemisuploadedkey).
  The same page says to wait for an upload with `NSMetadataQuery` or an
  `NSFilePresenter` delegate, and not to poll the key inside a coordination
  block. So the statement "no Apple documentation names a signal" is withdrawn:
  Apple names `NSMetadataQuery` to be notified of a status change. That change
  is a change of the status of the item, and the page names no signal for the
  content of one change. The flag stays item-level, and the limit in
  `docs/drive.md` stays. The helper polls outside any coordination block. The
  implementation does not change: a later version can wait with
  `NSMetadataQuery`.

## Third correction after the third review of #345 (2026-12-22)

- **The change date counts only after a throw.** The second note compared the
  change date on both paths. A call that returned without the text of the
  version, after another process changed only an extended attribute, then
  counted as a success. The change date now counts only after a throw, where
  any sign of a write must give `outcome_unknown`. After a return, the inode,
  size, and modification date decide, and equal values send the decision to the
  bytes. The state rule of the second note stands otherwise.
- **The byte compare is unbounded.** The compare runs inside the coordination,
  cannot be cancelled, and takes a time that grows with the file size. It runs
  only when the call returned and the file shows no change. This is no change
  for the current limits. `docs/drive.md` states it.

## Fourth correction after the live check for 1.15.0 (2026-12-22)

- **A restore needs the same file name extension.** Apple documents that
  `replaceItem(at:options:)` gives the file the name extension of the version
  when the types differ
  (https://developer.apple.com/documentation/foundation/nsfileversion/replaceitem(at:options:),
  read 2026-12-22). A run on macOS 27.3.1 confirmed it: `a.txt` became `a.tmp`,
  and an existing `a.tmp` lost its text without an error. Probe 0009 used one
  extension only, so it did not show this. The helper now refuses such a
  version with `validation` and reason `version_type_differs` before any
  download or write. A difference of case only is accepted, because the system
  then keeps the name. List and read do not change, so a caller can still get
  the text.
- **A success does not prove the upload.** The live check restored a small file
  in iCloud Drive, and the call returned a success in less than 0.1 seconds. The
  upload wait ended at once, so it proved nothing about the upload of the
  restored text. The text in the file on the Mac was correct. The tool
  description and `docs/drive.md` now say so. The wait stays, because it
  still reports a file that iCloud does not report as uploaded.

## Fifth correction after the live measurements for #345 (2027-01-02)

The measurements ran on one Mac with macOS 27.3.1 (26C91, arm64), in folders
named `icloud-mcp-test-<8 hex>` that the run created and deleted. This note
gives the final answer on the upload, and it corrects two statements above.

### The upload state stays unconfirmed

**Final answer.** No public macOS signal ties an upload to one change. A
restore reports what is known: `local_restored: true` after a read-back, and
`upload_state: "unconfirmed"`, always. This replaces the criterion "one file,
one confirmed upload" in the table of bounds. The 120 second bound stays as a
bound of the wait only.

| Candidate signal | Measured after a restore | Result |
|------------------|--------------------------|--------|
| `ubiquitousItemIsUploaded` is true | It kept its old value for 0.03 to 0.27 s in 15 restores with no other change in flight, and for 0.07 to 0.75 s in 29 restores with one. This explains the success in less than 0.1 s of the fourth correction. | Proves nothing |
| The same flag goes false, then true | One rise in each of 32 traced restores, with 64 bytes and 3 MB. Over all 70 restores with a measured rise, it came after 2.3 to 4.3 s in the 15 with no other change in flight, and after 2.3 to 9.6 s in the 55 with one. In 11 of 34 other runs, macOS still refused an eviction at the instant of the rise. It accepted the eviction 0.5 to 0.6 s later. | Correlates. The flag names no content, and Apple documents no such order |
| `uploadLocalVersionOfUbiquitousItem` | Failed at once in 3 of 3 calls with `NSCocoaErrorDomain` 3328, feature unsupported. `ubiquitousItemSupportedSyncControls` is nil. | Not available for iCloud Drive |
| `fetchLatestRemoteVersionOfItem` | Returned the local current version in 5 to 8 ms while the upload was still pending. | Misleading |
| Evict, download again, and compare | Equal bytes in each case where macOS accepted the eviction. | A test method only. It removes the local copy of the user, so the server never does it |

The third correction let a file that changed its inode, size, or modification
date count as a success without a look at the bytes. That is too weak for
`local_restored`, so this note replaces it:

- After a replace call that returns, the helper always compares the file with
  the version, byte for byte, in the same coordination. Other bytes are
  `outcome_unknown`.
- The compare reads a regular file in chunks of 1 MiB and stops on a cancel. A
  package is a folder, and its compare does not stop on a cancel.
- The coordination does not stop a writer that does not use it. So the inode,
  size, and modification date from before the compare must be the same after it.
  If not, the result is `outcome_unknown`. The change date is not compared,
  because an attribute change moves it and does not change the text.
- A file that changes again during the upload wait ends as `outcome_unknown`,
  because it no longer holds the text that the read-back saw.
- The server also returns `outcome_unknown` when a helper reply carries no
  `local_restored`. An older helper sends such a reply. In the other direction, an
  older server refuses the two new fields of a new helper, with the same result.

The upload wait stays. It reports a file that iCloud does not report as
uploaded at all, as `outcome_unknown`. Its end is no proof.

**Re-entry.** Reopen this answer when Apple supports
`uploadLocalVersionOfUbiquitousItem` for iCloud Drive, or documents a signal
that names the content or the version that reached iCloud.

### iCloud keeps the text that a write replaces

Q1, Q4, and the consequences above say that a normal write, or a restore,
leaves no version. This is true only for `otherVersionsOfItem`, which lists the
versions stored on the Mac. Probe 0009 did not call
`getNonlocalVersionsOfItem`. That call listed the replaced texts:

| Step | `otherVersionsOfItem` | `getNonlocalVersionsOfItem` |
|------|-----------------------|-----------------------------|
| First text A, uploaded | 0 | 0 |
| `addOfItem` with text B | 1 (B) | 0 |
| A normal write of text C, uploaded | 1 (B) | 1 (A) |
| A restore of B over C, uploaded | 1 (B) | 2 (A, C) |
| After a coordinated read of each one | 3 (A, B, C) | 0 |

Two runs of the restore case and two runs with two normal writes gave the same
pattern.

- **A version that exists only in iCloud was produced on one Mac.** Each such
  row had `hasLocalContents` false. A coordinated read downloaded the exact
  replaced text in 0.6 to 2.3 s. This closes the open point of "What a read of
  an evicted version does" for the API.
- **The shipped tools do not see such a version.** They use
  `otherVersionsOfItem`. Before the download, the identifier of the version
  does not resolve. After the download, the version is in the local list with
  the same identifier. So the download of a version body through
  `read_drive_file_version` stays not verified: macOS refused to evict a
  downloaded version body (`NSCocoaErrorDomain` 3328, POSIX 45), and no other
  way made a listed version lose its local content.
- **The tool text is corrected.** It no longer says that a normal write creates
  no version, or that a replaced text cannot be recovered. It says that the
  list shows the versions stored on this Mac, and that this server cannot undo
  a restore.
- **Re-entry condition 2 is met.** A list of the versions in iCloud is now
  possible. It is a new capability with its own questions: how long iCloud
  keeps a version, the cost of the call, and the network access of a list. It
  needs its own issue and is not part of #345.
