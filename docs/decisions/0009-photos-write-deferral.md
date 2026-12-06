# 0009 Photos writes stay deferred

Status: accepted for v1.9.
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

## Consequences

- The write token `photos.write` covers three tools only. An operator who grants
  it accepts album and flag changes, not deletions.
- A user cannot delete a photo through this server. The Photos app stays the
  only deletion path.
- `add_photos_to_album` is idempotent: a second call leaves the asset in the
  album. `create_photo_album` is not: a second call creates a second album.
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
