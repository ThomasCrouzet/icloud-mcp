# 0006 CalDAV VTODO access for non-upgraded Reminders lists

- Status: no-go, accepted 2026-12-05.
- Issue: #294.
- Related: #254 (the darwin-only Reminders helper), which stays the supported
  task path.
- Scope: Calendar and Reminders. Contacts and Mail are out of scope.
- Decision owner: maintainers.

## Decision

Do not add CalDAV task tools. The Reminders helper stays the only supported
path for tasks, and `ListCalendars` keeps filtering VTODO-only collections out
of the Calendar tool surface.

| Question | Answer | Decisive evidence |
|----------|--------|-------------------|
| Q1. Does an account still hold VTODO collections, and can a client create one? | Yes to both | The calendar home lists 11 collections and 2 of them are VTODO-only (row V1). A `MKCALENDAR` with a `VTODO` component set was accepted, and the created collection kept `VTODO` as its only component (rows V2, V3). |
| Q2. Do VTODO objects read and write in a VTODO-only collection? | Yes over CalDAV | A `VTODO` with `DUE`, `PRIORITY`, `STATUS`, `PERCENT-COMPLETE`, `RRULE`, and one `VALARM` round-tripped with a 200 GET and a 207 REPORT, and the server did not convert it to a `VEVENT` (row V4). |
| Q3. What happens when the user upgrades the list on an Apple device? | Not measured | No device was used. Current Reminders apps do not read these collections, so the lists that remain here are legacy (row U1). |

The protocol support is real, and it is not the obstacle. The obstacle is that
no current Apple Reminders client renders these collections, so a task written
through CalDAV would be invisible in the application the user actually opens.

## Evidence basis

| Evidence | Source | Label |
|----------|--------|-------|
| Calendar home listing, `MKCALENDAR` with a `VTODO` component set, VTODO round trip, VTODO inside a VEVENT collection | Live probe on 2026-12-05 against the real iCloud CalDAV service, one disposable collection per case, probe prefix `icloud-mcp-test-caldav-*` | Apple-verified (live, 2026-12-05) |
| Component sets and object rules for tasks | RFC 5545 section 3.6.2, RFC 4791 section 5.3.2 | RFC-defined |
| Which Reminders application reads a CalDAV VTODO collection | No device or EventKit evidence was collected | UNVERIFIED |
| Whether upgrading a list on a device deletes or converts the CalDAV collection | Not measured | UNVERIFIED |

The probe deleted every collection it created and confirmed 404 with a Depth-0
PROPFIND. The record carries no account identifier, no DSID, no shard name, and
no task text.

## Evidence matrix

| Row | Case | Provider response | Label |
|-----|------|-------------------|-------|
| V1 | Depth-1 PROPFIND on the calendar home | 207. 11 collections, 2 of them with a `VTODO`-only component set. The `DAV` header advertises `calendar-access`, `calendar-schedule`, `calendar-auto-schedule`, `calendar-audit`, `calendar-default-alarms`, `calendar-managed-attachments`, `access-control`, `calendarserver-sharing`, `calendarserver-subscribed`, `calendarserver-home-sync`, `calendars`, and `caldavserver-supports-telephone`. | Apple-verified (live, 2026-12-05) |
| V2 | `MKCALENDAR` with a `VTODO` component set | Accepted, and the read-back component set is exactly `VTODO`. | Apple-verified (live, 2026-12-05) |
| V3 | Depth-0 PROPFIND on the created VTODO collection | 207. `resourcetype` is `collection` plus `calendar`, and `default-alarm-vtodo-date` and `default-alarm-vtodo-datetime` are served, unlike on a VEVENT calendar of the same run. | Apple-verified (live, 2026-12-05) |
| V4 | PUT, GET, and REPORT of one `VTODO` with `DUE;TZID=Europe/Paris`, `PRIORITY`, `STATUS:COMPLETED`, `PERCENT-COMPLETE`, `RRULE`, and a `VALARM` | PUT 201, GET 200 with the object preserved, a time-range REPORT returned 207, and a plain REPORT returned 207. `upgraded_to_vevent` was false: the server kept the `VTODO`. | Apple-verified (live, 2026-12-05) |
| V5 | PUT of a `VTODO` into a VEVENT-only collection | 403. A task therefore needs a collection of its own, as the python-caldav iCloud profile records. | Apple-verified (live, 2026-12-05) |
| U1 | Does a current Apple Reminders client display a CalDAV VTODO collection? | No device was used. The account holds 2 legacy VTODO-only collections, and current Reminders apps work through another service, so these lists look legacy. | UNVERIFIED |

## Why no-go

1. The user cannot see the result. A tool would write a task that no current
   Reminders application displays, because those applications do not read these
   collections. A successful write that the user cannot find is worse than a
   refusal, and no error would signal it.
2. A second task path doubles the contract. Tasks would then exist in two
   places with different fields, different recurrence rules, and different
   identifiers: the EventKit helper on macOS and CalDAV everywhere. Two paths
   also split the audit trail and the permission model.
3. The supported path already exists. The darwin-only helper works through
   EventKit, which is the same data the user sees, and it is gated by the
   `reminders.*` tokens (#254).
4. The read side would not be safe either. A time-range REPORT is not the
   documented selector for tasks (row V4 returned 207 on this service, but the
   python-caldav profile records a task collection per task and no time-range
   support), so a search that looks complete could miss tasks. That is the same
   incompleteness argument as [decision 0004](0004-rdate-thisandfuture-live-evidence.md).

## Client behavior this decision keeps

- `ListCalendars` skips a collection whose component set has no `VEVENT`
  (`internal/icloud/calendars.go:75`). The 2 legacy collections therefore never
  appear in `list_calendars`, and no Calendar tool can address them.
- `MKCALENDAR` requests a `VEVENT` component set only, so `create_calendar`
  cannot create a task collection.
- The Reminders domain stays darwin-only, through the signed helper, and its
  tools are gated by `reminders.read`, `reminders.write`, and
  `reminders.delete`.

## Re-entry conditions

Reopen only with evidence of all of these:

- A current Apple Reminders client that reads and writes a CalDAV `VTODO`
  collection, recorded on a device, or an explicit operator request for task
  access on Linux that accepts a collection the Reminders app does not show.
- A recorded upgrade path: what happens to the CalDAV collection when the user
  upgrades the list on an Apple device.
- A typed task model: fields, completion state, due and start semantics,
  recurrence, alarms, and identity. None of that exists today.
- A decision on the boundary with the helper: which path owns a task, and how
  the two stay consistent.

## Residual unverified claims

1. Whether the 2 legacy collections hold any task the user still cares about
   was not measured. The probe saw the collections, not their contents.
2. Whether an upgraded list leaves an empty collection behind, or removes it,
   was not measured.
3. The probe wrote one `VTODO` with an `RRULE` and one `VALARM`. Server
   expansion of a recurring task was not examined.
4. Whether iCloud accepts `VTODO` in a mixed collection was not tested: only
   the VEVENT-only refusal (row V5) and the VTODO-only success (row V4) were
   measured.

## References

- RFC 5545 section 3.6.2 (VTODO), section 3.8.2.3 (DUE).
- RFC 4791 section 5.3.2 (`supported-calendar-component-set`).
- Issue #254, the darwin-only Reminders helper.
- [CalDAV compatibility](../caldav-compatibility.md), task section.
- [Decision 0004](0004-rdate-thisandfuture-live-evidence.md), the same
  incompleteness argument for an unmeasured read path.
