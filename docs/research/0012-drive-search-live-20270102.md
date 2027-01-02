# 0012 Live checks of the Drive search, 2027-01-02

Record for issue #440. It holds the two live checks that
[decision 0020](../decisions/0020-drive-search.md) asks for, and the live run of
the tool that came from it.

- Date: 2027-01-02.
- Host: one Mac (arm64, macOS 27.3.1, build 26C91), one iCloud account.
- Test data: one folder `icloud-mcp-test-<8 hex>` at the iCloud Drive root. The
  run created it and deleted it. It held synthetic names and text only.
- Probe: one Swift program that is kept outside the repository. It used the
  resource keys of `FileDriveStore`.
- Sanitization: this page holds counts, times, and status words only.

## 1. Setup

The probe wrote 100 files of 64 bytes in `small` and 2,000 files of 64 bytes in
`large`. It then read `ubiquitousItemIsUploaded` of each file every 10 seconds,
for at most 480 seconds. All 2,100 files reported uploaded after 165 seconds.
Decision 0013 records that this flag is no proof for one change. Here it only
starts the next step: macOS refuses to evict a file that is not uploaded, and
it accepted each of the 2,100 evictions.

## 2. Check 1: items that are only in iCloud

The limit of decision 0020 is 10 ms for one evicted item, and no download.

| State of the files | Full pass, ms per item | Values only, ms per item | Slowest value read |
|---|---|---|---|
| `small`, on this Mac | 0.91 to 1.31 | 1.06 to 1.40 | 2.1 ms |
| `small`, evicted | 0.69 to 1.35 | 0.79 to 0.94 | 3.2 ms |
| `large`, on this Mac | 0.90 to 1.09 | 0.82 to 1.09 | 3.4 ms |
| `large`, evicted | 0.77 to 0.87 | 0.80 to 0.87 | 2.6 ms |

The rows hold every pass: 3 and 4 passes on this Mac, one of them before the
upload of `large`, and 6 passes for each evicted folder, 3 of them after the
eviction of the folder itself.

- **The check holds.** An evicted item costs the same as a local one.
- **No download started.** After the passes, three samples in 30 seconds (two in
  20 seconds for `large`) still gave `NotDownloaded` for each file, and each file
  kept its dataless flag.
- An evicted file keeps its name. No name had the suffix `.icloud`.
- An eviction of the folder itself was accepted and evicted nothing more: the
  folder kept its names on this Mac. The first read of the 2,000 names then took
  21 ms in place of 4 ms.

## 3. Check 2: a folder of 2,000 files in iCloud Drive

| Pass | iCloud Drive, 2,000 items | Local folder of decision 0020 |
|---|---|---|
| Names only | 367,000 to 761,000 items per second | 617,000 items per second |
| Full values | 920 to 1,298 items per second | 11,500 to 15,000 items per second |

- The names pass has the speed of a local folder. The highest value comes from the
  pass before the upload. After the upload, the highest value is 555,000.
- The values pass is 9 to 16 times slower than in a local folder, because
  macOS asks the file provider for the state of each item. A pass with full
  values over 10,000 candidates would take 8 to 11 seconds.
- The design of two phases is therefore required, not only useful. The tool
  reads full values only for the rows that it returns, at most 200.

## 4. The tool, end to end

A development pair (client and helper, pinned to each other) ran on the same
folder. `ICLOUD_MCP_RESOURCE_SCOPES` held that folder only. All 2,100 files were
evicted before the run.

| Case | Result |
|---|---|
| All items, `limit` 200 | 11 pages, 2,111 rows, equal to a walk of the disk in path order, no duplicate. Slowest page 255 ms |
| `name_contains` in another case | The 2 expected rows, 25 ms |
| 10 matches, `limit` 3 | 4 pages, the 10 expected rows in order, slowest page 25 ms |
| A name that no item has | No row, one page, 22 ms |
| `kind` folder, and a date range with both ends equal | The expected rows |
| A package and a symbolic link | One row each (`file` and `symlink`). Nothing behind them |
| `root` is `/`, above the scope | Rows of the test folder only |
| A scope below `root`, `limit` 150 | The 101 rows of the scope, on one page |
| `root` outside the scope, and `root` that is a link | `out_of_scope` and `symlink_refused` |
| A cursor of another root | `validation` |
| Evicted files after the run | 2,100 of 2,100 still evicted, in three samples during 15 seconds |

## 5. Not verified

- A folder whose names were never on this Mac. One Mac did not produce it: an
  evicted folder kept its names. macOS can contact iCloud to read such a folder,
  and the read can then take longer than the time bound. The work budget of the
  helper (10 seconds) ends such a call with `timeout`.
- A real folder above 2,000 items in iCloud Drive.
- A macOS version before 27.3.1.
- A shared folder of another person.
