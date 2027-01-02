# 0020 Metadata-only Drive search

- Status: go for a FileManager search. No-go for NSMetadataQuery as the search
  engine. Full-text search deferred. Accepted 2026-12-30. The two live checks
  hold, and the tool ships as the [amendment of 2027-01-02](#amendment-after-the-live-checks-2027-01-02)
  states it. The amendment replaces the text above it where the two differ.
- Issue: #440. Implementation: `search_drive_items`, with the amendment.
- Scope: probe and decision record only. No tool, no variable, no new token,
  no new credential, no network call.
- Decision owner: maintainers.

## Question

The Drive tools list one folder at a time. An agent that does not know the
exact path must walk the tree with repeated calls. Issue #440 asks for a
metadata-only search over the iCloud Drive folder. Which API should the
helper use, with what bounds, cursor, and order?

## Decision

Build the search on `FileManager` enumeration inside the signed helper, the
same public Foundation API that `list_drive_items` already uses. Do not use
`NSMetadataQuery`. Apply the resource scopes before the limit, at directory
level with `skipDescendants`. Return metadata rows only, in path order, with
an opaque name cursor. Cap one call by time, by items scanned, and by
candidates. Full-text content search stays deferred.

Two parts of this decision stay conditional until live evidence exists. The
checks are named in [Conditional decisions](#conditional-decisions).

## Measured evidence

### Method and command

The probe ran on 2026-12-30 on a Mac (arm64, macOS 27.3.0, APFS, Swift
6.4.4). Every tree was synthetic and local, under a scratch directory. The
probe never opened the real iCloud Drive folder. Trees: wide (all items in
one folder), deep (20 nested levels), and scoped (20 top folders of 5,000
items), at 1,000, 20,000, and 100,000 items. The enumeration used the same
prefetched resource keys as `FileDriveStore`, plus the name and the
modification date.

The command, from the scratch directory:

```bash
swiftc -O probe.swift -o probe
./probe build  "$PWD/trees"     # build the synthetic trees
./probe measure "$PWD/trees"    # time, memory, order, cancellation
./probe measure2 "$PWD/trees"   # scope filter, streaming memory
./probe cursor "$PWD/trees"     # cursor stability under mutations
swiftc -O offset.swift -o offset && ./offset "$PWD/trees2"   # offset cursor
swiftc -O mem.swift -o mem   && ./mem   "$PWD/trees"         # memory isolation
swiftc -O mem2.swift -o mem2 && ./mem2  "$PWD/trees"         # names-only phase
```

The synthetic trees were deleted after the probe.

### Enumeration time

| Tree | Items | Work | Seconds |
|------|-------|------|---------|
| wide-1,000 | 1,001 | one folder, keep smallest 100 | 0.090 |
| wide-20,000 | 20,001 | one folder, keep smallest 100 | 1.362 |
| wide-100,000 | 100,001 | one folder, keep smallest 100 | 6.880 to 8.630 |
| deep-100,000 | 100,019 | recursive, whole tree | 8.690 |
| deep-100,000 | 5,001 | one level only | 0.315 |

Throughput with prefetched keys was 11,500 to 15,000 items per second.
Prefetching the keys measured 1.072 s against 1.384 s without prefetch on
20,000 items, about 23 percent faster.

### Memory

| Work on 100,001 items | RSS growth |
|------|------------|
| Enumerator, prefetched keys, URLs only | 494 MB |
| Enumerator, prefetched keys, values per item | 840 MB |
| Same, with the URL cache cleared per item | 809 MB |
| No prefetched keys, full values per item | 464 MB |
| Names only, no prefetched keys, name filter | 20 MB |
| Full values for 100 name matches only | 10 MB |

The enumerator buffer grows about 5 to 8 KB per item with prefetched keys.
Clearing the URL cache did not help, so the growth is inside the enumerator.
A names-only pass costs about 200 bytes per item and ran 40 times faster
than a full-value pass (0.162 s against 6.566 s on 100,001 items). The
streaming row array of `list_drive_items` stays bounded, but the enumerator
itself does not.

### Cancellation delay

The probe set a cancel flag 50 ms into the scan. With a cancellation check
between items, the loop exited within 1 microsecond of the flag. With a
check every 64 items, it exited within 0.2 to 1.0 ms. One item costs about
65 microseconds, so a per-item check bounds the cancellation delay to one
item.

### Order

Enumeration order was not name-sorted on any tree. The first names came in
hash order, for example `item-068762`, `item-036178`, `item-047781`. Two
consecutive runs returned the same order, but no Apple documentation
guarantees it. The helper must sort, and must never expose enumeration
order as a deterministic order.

### Cost of the scope filter before the limit

| Tree and scope | Filter | Items scanned | Seconds |
|------|--------|---------------|---------|
| wide-100,000, scope holds 1,000 of 101,001 | per item | 61,772 | 1.832 |
| wide-100,000, scope holds 1,000 of 101,001 | `skipDescendants` | 61,772 | 1.687 |
| wide-100,000, scope matches nothing | per item | 101,001 | 2.940 |
| scoped-100,000, scope holds 5,000 of 100,000 | per item | 75,116 | 2.203 |
| scoped-100,000, scope holds 5,000 of 100,000 | `skipDescendants` | 116 | 0.004 |

A scope that matches nothing costs a full scan. `skipDescendants` on
out-of-scope directories cut one scan from 75,116 items to 116, about 650
times less work. It did not help when the scope folder sat at the root
level between files, because there was no subtree to skip.

### Cursor stability

The probe paged a 20,000-item folder, 100 rows per page, with the last name
of the page as the cursor. Between page 1 and page 2 it added one item
before the cursor, removed one item from page 1, renamed one item from
beyond page 1 to before the cursor, and renamed one item from page 1 to
after the cursor.

| Mutation | Result with a name cursor |
|----------|---------------------------|
| Add before the cursor | No duplicate. The item is in no page of the session. A fresh page 1 shows it. |
| Remove from page 1 | No duplicate. The caller keeps one stale row. Page 2 is exact. |
| Rename to before the cursor | No duplicate. The item is in no page of the session. |
| Rename from page 1 to after the cursor | No duplicate. The caller keeps one stale row. The item appears on a later page. |

A name cursor never duplicated a row across pages. It can miss items that
appear before the cursor after page 1 was returned. An offset cursor (skip
N rows) is worse: 5 adds before the cursor put 5 rows on both pages
(`item-000095` to `item-000099` appeared twice), and removes would skip
rows.

## NSMetadataQuery comparison

Apple documentation, read 2026-12-30:

| Fact | Source |
|------|--------|
| `NSMetadataQueryUbiquitousDocumentsScope` and `NSMetadataQueryUbiquitousDataScope` search the ubiquity container of the app itself. Access needs the `com.apple.developer.ubiquity-container-identifiers` entitlement, which names the containers of the app. | [Enabling iCloud Storage](https://developer.apple.com/library/archive/documentation/Miscellaneous/Reference/EntitlementKeyReference/Chapters/EnablingiCloud.html), [NSMetadataQuery](https://developer.apple.com/documentation/foundation/nsmetadataquery) |
| The iCloud Drive root of the user (`com~apple~CloudDocs`) is not a container that Apple grants to a third-party app. The ubiquitous scopes cannot search it for this helper. | [Entitlement key reference](https://developer.apple.com/library/archive/documentation/Miscellaneous/Reference/EntitlementKeyReference/Chapters/EnablingiCloud.html) |
| `searchScopes` also accepts directory URLs. The query then runs against the local Spotlight metadata store instead of the file system. | [NSMetadataQuery.searchScopes](https://developer.apple.com/documentation/foundation/nsmetadataquery/searchscopes), [Metadata query search scopes](https://developer.apple.com/documentation/foundation/metadata-query-search-scopes) |
| Query results arrive asynchronously, in batches, with live-update notifications. The API promises no deterministic order and no bound on the result count. | [NSMetadataQuery](https://developer.apple.com/documentation/foundation/nsmetadataquery) |
| The helper entitlements file holds only the calendars and photos-library keys. The helper is not sandboxed. | `helper/macos/IcloudMcpHelper.entitlements`, [macOS helper](../macos-helper.md) |
| Apple names `NSMetadataQuery` as the way to observe a ubiquity item status change, not as a file listing API. | [NSURLUbiquitousItemIsUploadedKey](https://developer.apple.com/documentation/foundation/urlresourcekey/ubiquitousitemisuploadedkey), cited in [decision 0013](0013-drive-file-versions.md) |

No-go for `NSMetadataQuery` as the search engine, for four reasons. The
ubiquitous scopes need a container entitlement that the helper does not have
and must not get. A path-scoped query delegates the read to the system
Spotlight store, whose indexing state the helper does not control and whose
content the project does not audit. The result order and count are unbounded,
so the helper would rebuild the bounds anyway. And the measured FileManager
path already meets the cost targets below.

## The proposed tool surface

One tool, `search_drive_items`, under the existing `drive.read` token. No
new permission token. The existing `ICLOUD_MCP_RESOURCE_SCOPES` path rules
apply, before the limit, as issue #440 requires.

| Argument | Required | Meaning |
|----------|----------|---------|
| `root` | yes | Absolute path inside the Drive root. The same path rules as `list_drive_items`. |
| `name_contains` | no | Case-insensitive substring of the item name, at most 255 bytes. |
| `kind` | no | `file` or `folder`. |
| `modified_from`, `modified_to` | no | ISO 8601 range on the modification date. |
| `limit` | no | Rows per reply. Default 100, maximum 200. |
| `after` | no | Opaque cursor from a previous reply. |

Each row carries the same fields as `list_drive_items`: `path`, `name`,
`kind`, `size`, `modified`, and `download_state`. The reply adds
`truncated` and `next_after`. `truncated` is true when a bound stopped the
scan before the tree was exhausted, so more matches can exist.

The helper scans in two phases. Phase 1 enumerates names only, with no
prefetched keys, and applies the scope filter and the name filter. Phase 2
fetches the full resource values only for the candidates that phase 1 kept.
The measured cost of phase 1 on 100,001 items was 0.162 s and 20 MB, against
6.566 s and 464 MB for a full-value pass.

## Bounds

| Bound | Value | Reason |
|-------|-------|--------|
| Rows per reply | 100 default, 200 maximum | The same bound as `list_drive_items`. |
| Scan time per call | 10 s wall clock | A full-value pass over 100,000 items measured 6.6 to 8.7 s. The bound caps the worst case with margin. |
| Items scanned per call | 200,000 | Phase 1 measured 0.162 s per 100,000 items, so this bound stays inside the time bound. |
| Candidates with full values | 10,000 per call | At the measured 5 to 8 KB per item, this caps the values phase near 80 MB. |
| Name query | 255 bytes | The bound of one path component. |
| Cursor | base64 of the last row path, at most 2,048 characters | A path is at most 1,024 bytes, so its base64 fits. |
| Cancellation check | between items | Measured exit within 1 microsecond of the flag. |
| Platform | macOS only, through the helper | `FileManager` is Foundation. A non-darwin call returns `unavailable` with `not_darwin`. |

When a bound stops the scan first, the reply returns the matches found so
far with `truncated: true`. The caller narrows `root` or `name_contains`
and tries again.

## Cursor form and order

The cursor is the standard base64 encoding of the `path` of the last row.
It is opaque: no tool parses it, and its bytes carry no account value. The
helper decodes it, refuses a path outside the Drive root, and keeps only
rows whose path sorts after it. This is the same idea as the `next_after`
name cursor of `list_drive_items`, extended from one folder to whole paths.

The order is path ascending, name first and then path, the same comparator
as `list_drive_items`. The helper sorts, because enumeration order is not
sorted and not guaranteed.

The probe measured the stability of this cursor. It never duplicated a row
across pages. It can miss an item that was added or renamed to a path before
the cursor after the previous page was returned, and it leaves a stale row
when an item of a returned page is removed or renamed away. The tool
description must state both limits. An offset cursor was measured and
rejected: it duplicated rows under adds.

## Time limit

One call holds the helper for at most 10 seconds of scanning. The
cancellation check runs between items, so an abandoned call stops within one
item, about 65 microseconds in the probe. A call that hits the time bound
returns the matches found so far with `truncated: true`, not an error, so
the caller keeps the work already done. A call that cannot start, for
example on a denied folder, returns the same errors as `list_drive_items`.

## Privacy

The search reads metadata only: path, name, kind, size, modification date,
and download state. It never reads file content and never builds a content
index. It runs inside the helper, inside the iCloud Drive folder that the
user already granted, behind the same path guards as the existing Drive
tools. It adds no credential, no network destination, and no permission
token. A search is a read, so it writes no mutation audit record, like the
existing read tools.

`NSMetadataQuery` was rejected partly on privacy grounds: a path-scoped
query hands the read to the system Spotlight metadata store, which indexes
on its own schedule and holds metadata that the project does not audit. The
FileManager path keeps every read inside the granted folder boundary.

## Full-text search deferred

No content search and no content indexing ship with this decision. A
full-text index would add privacy, freshness, and resource-cost problems,
as issue #440 states. It needs its own decision record with its own
evidence.

## Conditional decisions

Two parts of this decision need live evidence that synthetic local trees
cannot produce. The decision holds unless a check contradicts it.

1. **iCloud-only items.** Every probe item was local and not ubiquitous.
   Whether enumeration with prefetched ubiquity keys waits, triggers a
   download, or slows down on evicted items is unmeasured. Live check: on a
   maintainer Mac with iCloud Drive on, create a folder
   `icloud-mcp-test-` plus 8 hexadecimal characters at the Drive root,
   write 100 small files, wait for the upload confirmation, evict all 100
   with `evict_drive_item`, then run the probe enumeration with the same
   resource keys. Record the time per item, any download that starts, and
   the `ubiquitousItemDownloadingStatus` values. If an evicted item costs
   more than 10 ms per item, the time bound drops or the values phase
   skips evicted items.
2. **A large real folder.** The 100,000-item measurement ran on a local
   APFS folder. A real Drive folder can add per-item metadata latency.
   Live check: inside the same `icloud-mcp-test-*` folder, write 2,000
   files, wait for the upload, then run the phase 1 and phase 2 passes and
   record items per second. Compare with the local 11,500 to 15,000 items
   per second. The 2,000-file bound keeps the sync cost of the check
   small. A larger real folder stays unmeasured until a maintainer names
   one inside the test prefix.

A third check would reopen the `NSMetadataQuery` option only if someone
proposes it again: a signed probe app, run as the user, queries with
`searchScopes` set to the Drive root URL and records whether evicted items
appear and how late the results are.

## Consequences

- Issue #440 can move to implementation with an exact API and measured
  bounds. The implementation is a separate issue and a separate pull
  request.
- The Drive domain gains no token, no variable, and no network call.
- A caller gets a bounded metadata search where today it walks the tree
  with repeated `list_drive_items` calls.
- The tool description must state the cursor limits: no duplicates, possible
  misses before the cursor, possible stale rows after removals.
- `docs/drive.md`, the error codes, the tool counts, and the compatibility
  matrix change only when the tool ships, not with this record.

## Amendment after the live checks (2027-01-02)

The text above stays as accepted. This section gives the results of the live
checks, and it states the tool that ships.

### The conditional decisions hold

[Research note 0012](../research/0012-drive-search-live-20270102.md) holds the
method and all values.

1. **iCloud-only items: holds.** 100 evicted files cost 0.69 to 1.35 ms each, and
   2,000 evicted files 0.77 to 0.87 ms. The limit was 10 ms. No download
   started. So the values phase does not skip an evicted item.
2. **A large real folder: holds, with a slower values phase.** The names pass
   read 367,000 to 761,000 items per second. The values pass read 920 to 1,298
   items per second, against 11,500 to 15,000 in a local folder.

### Order: a path is compared component by component

The record says "path ascending, name first and then path, the same comparator
as `list_drive_items`". These are two different orders. A list holds one
folder, where both give the same result. A tree does not.

The order is the path, compared component by component, with the names of a
folder in the order of `list_drive_items`. A folder comes before its content,
and its content comes before the next name: `/a`, `/a/b.txt`, `/a b.txt`. A
compare of the whole text would put `/a b.txt` before `/a/b.txt`.

This is also the order of a walk that sorts each folder, goes depth first, and
reports a folder before its content. So the helper finds the rows in their
final order. It never collects and sorts all matches.

### The cursor names the last examined item

The record takes the last row as the cursor, and it stops an unsorted scan at a
bound. Together, these two rules lose matches: an unsorted scan that stops has
not seen every path before its last row, and the next page starts after that
row. A bound that stops before the first match has no row for a cursor at all.

The rule that ships:

- The walk runs in the order above. At each moment, every path before its
  position is done.
- The cursor is the last path that the walk examined, match or not. It is the
  base64 of that path, at most 2,048 characters, as before.
- The next page skips each name before the cursor without a look at it, and
  continues exactly there.
- `truncated` is true exactly when `next_after` is present, for each reason: the
  row limit, the time, or the number of items. A page can therefore be empty
  with `truncated: true`. A caller that follows `next_after` until `truncated` is
  false has seen every match of a tree that did not change.
- After a full page, the walk looks for one more match before it reports a next
  page.
- A bound that stops the walk before it passed one item is an error, never a
  page with the same cursor: `payload_too_large` with reason `too_many_results`
  for the number of items, and `timeout` with reason `work_timeout` for the time.
  The first error always means one folder above the bound. Nested folders that
  are above it only together are read to the end, page by page.
- The cursor can hold the name of an item in the scope that is not a match. It
  never holds a name outside the scope.

The measured stability of a name cursor stays true. An item that is added,
moved, or renamed during the paging can be missed or stale. No path comes
twice, but an item that moves to a later path can come again under that path.

### Bounds

| Bound | Record | Ships | Reason |
|---|---|---|---|
| Scan time | 10 s | 8 s | The whole work budget of a helper call is 10 s. A scan of 10 s would end as a `timeout` error, and the rows would be lost. |
| Items scanned | 200,000 | 200,000 | The same. Each new name that one call reads counts, hidden names too. The names of the folders that the cursor passes through do not count, because an earlier page read them. The time bound covers that work, and each of these folders alone still has the bound. |
| Candidates with full values | 10,000 | The row limit, at most 200 | The name, the kind, and the date come from the directory and from `lstat`. Only a row that the page returns needs the iCloud values. At the live speed, 10,000 values would take 8 to 11 s. |
| Rows, name text, cursor | as recorded | as recorded | |
| Cancel | between items | between items, in the read of the names and in the walk | |

### Scopes, links, and packages

- `root` is inside a scope or above one. Any other root is `authorization` with
  reason `out_of_scope`, before the helper runs. A search above a scope returns
  only what the scope holds.
- The helper takes the folders between `root` and a scope from the scope list. It
  never reads the names in them. This is stronger than `skipDescendants`, which
  reads the name of each folder that it skips, and a scope deep in a large folder
  costs nothing. The server then checks each row again.
- `root` cannot be a symbolic link, a package, or a folder inside a package. In
  the walk, a link is a row of
  kind `symlink` and a package is a row of kind `file`. The walk enters neither.
- After it read the names of a folder, the helper checks the real path of that
  folder again. A link that took the place of a folder during the walk gives no
  name.
- The helper checks the real path of `root` against the iCloud Drive folder, and
  it refuses a link in the path of `root` again after it read that real path.
- The size and date of a row are read after the names, so the helper checks the
  real path of the folder once more before the rows leave the walk: before it
  enters a child folder, at the end of the folder, and at the end of the page.
  A check for each row took 12 to 26 percent more time in a local folder of
  2,000 files. This check for each group of rows took less than 1 percent
  there, and about 7 percent in a folder of 2,000 child folders. One window
  stays: a link that comes and goes between two checks is not seen.

### Other details

- The reply has one more field than the record: `skipped`, the items of this page
  that the walk could not look at. These are a folder that macOS refuses, and a
  path above 64 components or 1,024 bytes, which no Drive tool accepts. Without
  the count, such an item would be missing in silence. The next page looks again
  at all items behind the cursor, so a page counts only the items before its
  cursor, and each item counts once.
- `modified_from` and `modified_to` are RFC 3339 moments with an offset, and both
  ends are part of the range.
- `name_contains` has 1 to 255 bytes. It looks at the name of the item only, not
  at the folders of its path. The compare ignores case and the Unicode form, and
  it keeps accents.
- A hidden item (a name that starts with a point) is not a row, and the walk does
  not enter it, as in `list_drive_items`.
- A helper that is older than the server answers `validation` with reason
  `unknown_op`.

### What stays open

A folder whose names were never on this Mac was not measured. macOS can contact
iCloud to read it, and the work budget then ends the call with `timeout`. Lower
the cost for that case only with a measurement.

## References

- Issue #440, the feature request.
- [Research note 0012](../research/0012-drive-search-live-20270102.md), the live
  checks and the live run of the tool.
- [iCloud Drive](../drive.md), the existing tool surface and path rules.
- [Decision 0013](0013-drive-file-versions.md), the Drive version tools and
  the ubiquity key documentation.
- [macOS helper](../macos-helper.md), the helper trust boundary.
- [NSMetadataQuery](https://developer.apple.com/documentation/foundation/nsmetadataquery)
  and [Metadata query search scopes](https://developer.apple.com/documentation/foundation/metadata-query-search-scopes),
  read 2026-12-30.
- Probe command and figures: section [Measured evidence](#measured-evidence).
  The probe source and the raw output stay in the campaign scratch, outside
  this repository.
