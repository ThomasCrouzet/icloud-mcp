# 0020 Metadata-only Drive search

- Status: go for a FileManager search with the bounds below, conditional on
  two live checks. No-go for NSMetadataQuery as the search engine. Full-text
  search deferred. Accepted 2026-12-30.
- Issue: #440. Implementation: not started, a separate issue.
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

## References

- Issue #440, the feature request.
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
