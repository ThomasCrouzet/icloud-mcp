# 0005 Invitation replies and server-side scheduling

- Status: no-go for server free-busy and for `VAVAILABILITY`; deferred for
  invitation replies; accepted 2026-12-05.
- Issues: #275 (probe), #281 (reply tool, deferred), #293 questions 5 and 7
  (availability and free-busy).
- Follow-up to: [decision 0001](0001-recurrence-and-invitations.md), which
  excluded invitation replies and scheduled-event approval.
- Scope: Calendar only. Contacts and Mail are out of scope.
- Decision owner: maintainers.

## Decision

| Capability | Decision | Decisive evidence |
|------------|----------|-------------------|
| A. Read the scheduling endpoints of the principal | Go, already modelled as unavailable in code | The principal advertises `schedule-inbox-URL`, `schedule-outbox-URL`, and a six-entry `calendar-user-address-set` (row S1). No tool uses them yet, so no code changes. |
| B. Accept, decline, or tentatively accept an invitation (`respond_to_invitation`, #281) | Deferred, not refused | The reply needs an invitation from a second account. The probe held one account and measured only the organizer side (rows S3, S4). Implicit scheduling is not proven (rows U1 to U3). |
| C. Server-side free-busy through the schedule outbox | No-go | A `METHOD:REQUEST` `VFREEBUSY` POST to the outbox returned 403 with an empty body (row S5). `find_free_slots` stays local. |
| D. `VAVAILABILITY` availability periods | No-go | The schedule inbox answers `calendar-availability` with empty text and does not advertise a `VAVAILABILITY` component set (row S2). |
| E. `Schedule-Tag` concurrency control | No-go | Neither the PUT response nor the GET of an organizer object carried `Schedule-Tag` (row S3). Strong ETags remain the only concurrency control. |

This record changes no production code, no tool schema, no argument, and no
limit. It records the measured facts, the design that #281 will follow if it is
reopened, and the conditions that reopen it. The raw probe record stays outside
the repository; this file carries only the facts each decision rests on.

## Evidence basis

| Evidence | Source | Label |
|----------|--------|-------|
| Principal scheduling properties, schedule inbox properties, organizer PUT, free-busy POST | Live probe on 2026-12-05 against the real iCloud CalDAV service, probe prefix `icloud-mcp-test-caldav-*`, one disposable calendar per case, no third party | Apple-verified (live, 2026-12-05) |
| The server returns an ETag and no `Schedule-Tag` on a group-scheduled object | Same probe, organizer object without `ATTENDEE` | Apple-verified (live, 2026-12-05) |
| Implicit scheduling after an attendee changes `PARTSTAT` | Not measured: it needs a second controlled account and a real invitation | UNVERIFIED |
| Recurring invitation from an external organizer | Not measured | UNVERIFIED |
| RFC 6638 implicit scheduling and `SCHEDULE-STATUS` semantics | RFC 6638 sections 2.4, 3.2.9, 7 | RFC-defined |

The probe used one disposable calendar per case under the account's own
calendar home, seeded with `If-None-Match: *`. It deleted every calendar and
confirmed 404 with a Depth-0 PROPFIND. The record carries no account
identifier, no DSID, no shard name, and no cal-address.

## Evidence matrix

| Row | Request | Provider response | Label |
|-----|---------|-------------------|-------|
| S1 | Depth-0 PROPFIND on the principal for `schedule-inbox-URL`, `schedule-outbox-URL`, `calendar-user-address-set`, `calendar-user-type` | 207. Inbox `<dsid>/calendars/inbox/`, outbox `<dsid>/calendars/outbox/`, six addresses: two principal paths, one `urn:uuid:`, and three `mailto:` entries (the Apple ID plus two addresses). `calendar-user-type` is `INDIVIDUAL`. | Apple-verified (live, 2026-12-05) |
| S2 | Depth-0 PROPFIND on the schedule inbox for the collection property set, including `calendar-availability` and `supported-calendar-component-set` | 207. `resourcetype` is `collection` plus `schedule-inbox`. `calendar-availability` is present and empty. No `supported-calendar-component-set`, no `displayname`, no `sync-token`, no `quota-*`, and no `default-alarm-*` value. | Apple-verified (live, 2026-12-05) |
| S3 | PUT of an organizer object with no `ATTENDEE`, then GET | PUT accepted, GET returned the object unchanged. No `Schedule-Tag` header on either response. The stored object had no `ATTENDEE`. | Apple-verified (live, 2026-12-05) |
| S4 | Depth-0 PROPFIND on a calendar created for the probe | 207. `schedule-calendar-transp` returned 200 on a created calendar and 404 on the calendar home, so it is not a stable property to depend on. | Apple-verified (live, 2026-12-05) |
| S5 | `METHOD:REQUEST` `VFREEBUSY` POST to the schedule outbox, attendee set to the account's own address | 403 with an empty body. The response carried no `VFREEBUSY` and no `SCHEDULE-STATUS`. | Apple-verified (live, 2026-12-05) |
| U1 | Attendee changes `PARTSTAT` in its own copy and sends a conditional PUT; does the organizer receive the reply? | Not measured. Needs an invitation created by a second controlled account. | UNVERIFIED |
| U2 | Which `SCHEDULE-STATUS` or response header reports a failed delivery | Not measured. Row S3 shows no `Schedule-Tag`, but a group-scheduled object may add scheduling headers. | UNVERIFIED |
| U3 | Reply to one occurrence of a recurring invitation | Not measured. | UNVERIFIED |
| U4 | Invitation from an external organizer compared with an iCloud organizer | Not measured. | UNVERIFIED |

## A. Scheduling endpoints: go, no code

Row S1 shows the endpoints exist and that the account has several cal-addresses
at once: two principal paths, a `urn:uuid:`, and three `mailto:` entries, one of
them the Apple ID. A reply tool would have to pick the entry that identifies the
account as an attendee, and it must not assume the first entry. That ambiguity
is one more reason to defer part B until a real invitation shows which address
the organizer wrote.

## B. Invitation replies: deferred

The reply operation is well defined by RFC 6638 section 3.2.6, but the probe
measured only the organizer side. Rows S2 and S3 leave three questions open:

1. Whether iCloud uses implicit scheduling at all, so a conditional PUT of the
   attendee copy is enough (U1).
2. How the server reports a failed delivery (U2). Without that signal the tool
   cannot report a stable outcome.
3. Whether an occurrence reply works (U3).

A reply tool that guesses would change the attendee's participation status
without ever proving that the organizer saw it. That is a silent half-mutation
on a shared resource, so #281 stays deferred.

The design that #281 will follow is recorded here so the gate is explicit:

- One tool, `respond_to_invitation`, with `calendar`, `uid`, `etag`, and
  `response` (`accepted`, `declined`, `tentative`), plus an optional occurrence
  scope and an `idempotency_key`.
- It changes only the `PARTSTAT` of the account's own attendee entry. It never
  rewrites the organizer, the other attendees, the times, or the description,
  and the object with any other shape is refused fail-closed.
- Concurrency is one strong `If-Match` ETag. Row S3 shows there is no
  `Schedule-Tag`, so a lost update is only detectable through ETags.
- Gates: `calendar.write` plus `calendar.schedule`, and
  `acknowledge_scheduling=true`, as for the other group-scheduled mutations.
  Resource scopes apply as for the other Calendar writes.
- No automatic replay. An ambiguous result after dispatch returns
  `outcome_unknown` with the reconciliation rule of the other mutations.
- The mutation audit record carries `domain`, `resourceType`, and the
  `resourceToken` of the other Calendar mutations, never a path, UID, or
  cal-address.

### Re-entry conditions

Reopen only with evidence of all of these:

- A recorded invitation from a second controlled account, with the account as
  attendee, and the exact cal-address the organizer wrote.
- A recorded conditional PUT of the attendee copy that shows the resulting
  object, the new ETag, and the scheduling status or header the server returns.
- A recorded failure case, so the tool can map a refused delivery to one stable
  code.
- A recorded occurrence reply, or an explicit decision to accept series-only
  replies and to refuse an occurrence reply.

## C. Server-side free-busy: no-go

Row S5 is decisive: the outbox refuses the request with 403 and reports
nothing. The RFC 4791 `freebusy-query` REPORT already failed earlier with 400.
There is no measured read path to the account's busy time, so `find_free_slots`
stays a local computation over `search_events` results. A local computation
also keeps the current property: no event detail leaves the process.

An optimistic variant would return the local result and call it free-busy, but
that invites a caller to schedule over time the server knows is busy through
calendars the client did not read. The refusal is the honest answer.

### Re-entry conditions

- A recorded request that returns a `VFREEBUSY` object, with the accepted
  method, endpoint, body, and response code.
- A decision on how to report a partially covered account, such as calendars
  outside `ICLOUD_MCP_RESOURCE_SCOPES`.

## D. Availability periods: no-go

Row S2 shows an empty `calendar-availability` and no `VAVAILABILITY` component
set on the inbox. A server that cannot store an availability object cannot
answer a free-busy request from one. This also blocks the alternative design
that publishes working hours to the server.

### Re-entry conditions

- A recorded `calendar-availability` value or a `VAVAILABILITY` capable
  collection, with the component set that accepts it.

## E. `Schedule-Tag`: no-go

Rows S3 and S4 show no `Schedule-Tag` on the organizer object. Without it the
ETag remains the only concurrency token, exactly as for the other Calendar
writes. No code depends on `Schedule-Tag` today, and none may start to.

## Residual unverified claims

1. Whether iCloud sends an attendee reply at all, and which transport carries
   it, is UNVERIFIED. Only the organizer-side PUT was measured.
2. The cal-address that identifies the account as attendee is UNVERIFIED. The
   account advertises six entries, so a reply tool must not guess.
3. Whether the schedule inbox accepts a PUT of an invitation copy, as an
   alternative to implicit scheduling, was not tested.
4. Row S4 shows `schedule-calendar-transp` answered 200 on a created calendar
   and 404 on the calendar home. The probe did not test whether a write is
   honored, so the property stays unexposed.
5. The probability that a real invitation arrives with the same stored shape as
   the probe objects is unknown: no invitation was part of the run.

## References

- RFC 6638, Scheduling Extensions to CalDAV, sections 2.4, 3.2.6, 3.2.9, 7.
- RFC 4791, CalDAV, section 7.10 (`freebusy-query`).
- [Decision 0001](0001-recurrence-and-invitations.md), group-scheduled
  mutations and the approval gate.
- [CalDAV compatibility](../caldav-compatibility.md), scheduling section.
- `docs/error-codes.md`, `outcome_unknown` and the reconciliation rule.
