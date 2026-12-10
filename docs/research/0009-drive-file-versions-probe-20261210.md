# 0009 NSFileVersion probe, 2026-12-10

Sanitized record of the live probe that decides issue #341. The decision it
supports is in [decision 0013](../decisions/0013-drive-file-versions.md). The
raw report stays in the private campaign evidence, outside this repository.

- Probe date: 2026-12-10, 07:07 to 07:08 UTC.
- Target: `NSFileVersion` on the iCloud Drive folder of one maintainer Mac.
  macOS 27.2.1 (build 26B131), arm64, Mac16,10, in the user account of the
  maintainer, with iCloud Drive on.
- Test binary: the signed probe app `IcloudMcpProbe` 1.0.0, bundle id
  `com.thomascrouzet.icloud-mcp.probe`, launched as an app. It is not the
  release helper binary. The report records `launched_as_app: true` and
  `gui_session: false`.
- Test data: one folder `icloud-mcp-test-` plus 8 hexadecimal characters at the
  iCloud Drive root. Three synthetic texts of 17 bytes each. One version
  created with `addOfItem`, holding the second text. No personal file was read.
- Cleanup: the probe removed the folder, and a second listing of the root held
  4 entries and none with the test prefix.
- Sanitization: no account value, no path under the user home, no version
  identifier, and no saving computer name. A version identifier appears as a
  byte count only, and a content digest appears as an 8-character prefix.
- Label: Apple-verified (live, 2026-12-10). Q5 is not producible.

## 1. Purpose

Test the six questions of issue #341:

1. what the version APIs return for a file in the iCloud Drive folder;
2. which metadata each version carries;
3. whether a non-current version is readable without a change to the file;
4. whether `replaceItem` restores a version and syncs it;
5. whether a conflict version is visible and can be resolved;
6. what an item that iCloud evicted reports.

## 2. Method

1. Create the test folder at the iCloud Drive root and confirm that the root is
   a ubiquitous item.
2. Write three distinct texts with coordinated writes. After each write, poll
   `NSURLUbiquitousItemIsUploadedKey` on fresh resource values for up to 120 s.
3. Call `NSFileVersion.currentVersionOfItem` and `otherVersionsOfItem`, and
   `unresolvedConflictVersionsOfItem`. The step also calls
   `NSFileVersion.getNonlocalVersionsOfItem`.
4. Add one version with `NSFileVersion.addOfItem` from a temporary copy of the
   second text. Compare the added version by its URL path and by its archived
   persistent identifier. This is the control: a count of zero proves nothing
   without a version that the code can see.
5. Read the metadata of every version, archive each persistent identifier, and
   resolve it again with `NSFileVersion.version(itemAt:forPersistentIdentifier:)`.
6. Read the content of the non-current version through `NSFileCoordinator`,
   then read the current file and compare.
7. Call `replaceItem` with the control version, wait for the upload, and read
   the file and its `modified` token.
8. Evict the file after a confirmed upload, then list the versions and download
   the file again.
9. Remove the test folder and list the root a second time.

## 3. Results

| Question | Result | Decisive measurement |
|----------|--------|----------------------|
| Q1 | Go for the API, with a limit: a normal write creates no version | Three writes left 0 non-current versions and 0 conflict versions. The control `addOfItem` created 1 version, and the list held it. `getNonlocalVersionsOfItem` returned 1 after the add. |
| Q2 | Go, with no saving computer for a local version | Two versions: the current file and the added one. Both carry a modification date and local content. The saving computer is nil on both. The archived identifier is 237 and 446 bytes, and it resolves back to its version. |
| Q3 | Go | A coordinated read of the version URL returned 17 bytes that match the second text, the current file did not change, and its content stayed present. |
| Q4 | Go, and the restore is a replacement | The file held the expected 17 bytes after `replaceItem`, the `modified` token changed, and the version count stayed 1. The replaced current text did not become a version. |
| Q5 | No-go | No conflict exists on one Mac, and the probe did not force one. The conflict count was 0 in every case, and `isResolved` was never called. |
| Q6 | Go | Eviction worked on a confirmed upload. The file stayed in the folder, the version list still held 1 row, and a download returned the 17 bytes. |

## 4. Q1 and Q2: which versions exist, and what they carry

| Fact | Value |
|------|-------|
| Current version present | yes |
| Non-current versions after three edits | 0 |
| Non-current versions after the control add | 1 |
| Conflict versions | 0 |
| Non-local versions after the control add | 1 |
| Versions listed for metadata | 2, the current file and the added version |
| Modification date present | 2 of 2 |
| Local contents present | 2 of 2 |
| Thumbnail present | 0 |
| Conflict flag | false on both |
| Discardable flag | false on both |
| Saving computer present | 0 of 2 |
| Archived persistent identifier | 237 bytes and 446 bytes |
| Identifier round trip | yes, `version(itemAt:forPersistentIdentifier:)` returned the version |

The file was ubiquitous in every case. The version that the probe added is the
only non-current version that the APIs ever returned. The store therefore lists
versions that exist as version objects, and it does not list a history of the
edits that a normal write replaces.

The saving computer is nil for both versions. This run does not show which
condition makes the field nil. A version from another device was not
available, so the field stays unmeasured for that case.

## 5. Q3: reading a version

The version URL of a confined file is readable. The path guard applies to
writes, renames, and deletes, so it did not block the read.

| Fact | Value |
|------|-------|
| Coordinated read | worked |
| Bytes read | 17 |
| Equals the known write | yes |
| Equals the current file | no |
| Current file changed | no |
| Digest prefix of the version | `39590b22` |

## 6. Q4: restore

| Fact | Value |
|------|-------|
| `replaceItem` | worked |
| Bytes after the restore | 17 |
| Content matches the expected version | yes |
| `modified` token changed | yes |
| Versions after the restore | 1, the version that was restored |
| Upload confirmed | yes, after 8.3 s and 17 polls |
| First upload error | `NSCocoaErrorDomain` 4355, then uploaded |
| Replaced current text kept as a version | no |

The first upload error is transient. The same probe saw it on the first
coordinated write of the run, which confirmed after 5.2 s and 11 polls. The
error text says that the iCloud account could not be reached. A later poll
reported the item as uploaded, and the file content was correct.

The restore replaces the current text and does not keep it. A caller that
restores a version therefore loses the text that the file held before the
call, unless the caller saved it first.

## 7. Q5: conflict

The case is `not_producible`: no conflict existed, and the probe did not create
one. A conflict needs two writers of the same file on two devices, or a forced
stale version. The probe did not force one on the maintainer account.

Re-entry needs a second Mac, or an offline edit that reaches iCloud after a
newer edit.

## 8. Q6: evicted item

| Fact | Value |
|------|-------|
| Upload confirmed before the eviction | yes |
| Eviction | worked |
| Item present in the folder | yes |
| Versions visible while evicted | 1 |
| Download after the eviction | worked, 17 bytes |

An evicted item keeps its version rows. The version content was local, so the
read path does not need a download for that version. A version that iCloud
holds only is a different case, and this run did not create one.

## 9. Cleanup

| Surface | Action | After |
|---------|--------|-------|
| Test folder in the iCloud Drive root | Delete the folder | The second listing held 4 entries and none with the test prefix |
| Versions | Removed with the folder | No version query ran after the removal |

The probe read, changed, and deleted no item outside the test folder.

## 10. Limits

- One Mac, one account, and one run. Small texts only.
- The probe app is not the release helper binary.
- The report records `gui_session: false`, so this record does not prove the
  calls from an app launched inside the GUI login session.
- No second device, so no conflict and no cross-device restore.
- Whether iCloud keeps a version at all for a normal edit stays open. This run
  shows that the API does not list one; it does not show what iCloud stores on
  its servers.
- The lifetime of a version, and the propagation of a restore to other devices,
  stay unmeasured.
- The probe did not create a version that exists only in iCloud, so the
  non-local read path stays unmeasured.
- The eviction case used a file that iCloud held, so no data could be lost.

## 11. Conclusion

`NSFileVersion` works on iCloud Drive files outside an app container. It lists
the current version and every version object that exists, it reads a version
without a change to the file, and it restores a version with the right content.
The restore is a replacement: the replaced text does not become a version.

A normal write creates no version object. The tool surface is therefore useful
for a version that another party created, a conflict version, or a version that
iCloud keeps for its own reasons. It cannot return the content that
`write_drive_file` replaced, and the documentation must say so.
