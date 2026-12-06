# 0007 iCloud invitation reply probe, 2026-12-06

Sanitized record of the live probe that decides part B of
[decision 0005](../decisions/0005-invitation-replies.md). It closes the
evidence gap of issue #281, which needed an invitation from a second controlled
account and a measured reply path.

- Probe date: 2026-12-06, 07:07 to 07:33 UTC.
- Target: the real iCloud CalDAV service and the real iCloud Mail service, with
  one controlled Gmail organizer and one controlled iCloud attendee. No third
  party.
- Test data: two real iMIP messages (RFC 6047), one single event and one weekly
  series with `COUNT=3`. Every probe object and message carried the prefix
  `icloud-mcp-test-invite-`.
- Cleanup: every probe object and message was deleted on both sides. Section 5
  records the proof.
- Sanitization: no address, href, ETag value, GUID, or message identifier. ETag
  values appear as `<etag-1>` and `<etag-2>`.
- Label: Apple-verified (live, 2026-12-06), negative result for scheduling.

## 1. Purpose

Test whether iCloud turns a real iMIP invitation into a CalDAV item, and
whether a local `PARTSTAT` change sends a reply to the organizer. The probe
covers rows U1 to U4 of [decision 0005](../decisions/0005-invitation-replies.md)
and its re-entry conditions.

## 2. Method

1. Send two iMIP `REQUEST` messages from the Gmail organizer to the iCloud
   attendee. Both used `METHOD:REQUEST`, `PARTSTAT=NEEDS-ACTION`, `RSVP=TRUE`,
   and `SEQUENCE:0`. The organizer was the Gmail account. The attendee was the
   iCloud account.
2. Poll the schedule inbox and all eight VEVENT calendars for both UIDs. The
   run made 20 poll passes over about 10 minutes.
3. Deliver the same `REQUEST` into the schedule inbox with a `PUT`.
4. Store the attendee copy in a disposable calendar. Change only the own
   `PARTSTAT` to `ACCEPTED` with a strong `If-Match`.
5. Poll the Gmail inbox for an iMIP `REPLY`.
6. Add an overridden `VEVENT` with `RECURRENCE-ID` and `PARTSTAT=DECLINED` to
   the series copy.
7. Run two failure cases and clean up every object and message.

## 3. Results

Every row is Apple-verified (live, 2026-12-06).

| Row | Check | Result |
|-----|-------|--------|
| P1 | iMIP delivery to iCloud Mail | Both messages arrived. The first went to Junk and the second to INBOX. Moving the first to INBOX changed nothing. iCloud Mail stored two copies of the first message after the move. Both were deleted. |
| P2 | CalDAV ingestion | The schedule inbox held 0 items and all eight calendars returned 0 matches in 20 passes over about 10 minutes. iCloud never recorded the invitation. The organizer wrote the iCloud attendee `mailto:` address, and that entry is one of the six addresses the principal advertises. |
| P3 | Conditional `PUT` of the attendee copy | `PUT` with a strong `If-Match` returned 204. The ETag changed from `<etag-1>` to `<etag-2>`. A re-`GET` returned `PARTSTAT=ACCEPTED` and the new ETag. No `Schedule-Tag`, no `SCHEDULE-STATUS` on `ATTENDEE` or `ORGANIZER`, and no scheduling response header. The probe wrote this copy; the server did not create it. |
| P4 | Stale `If-Match` | 412. |
| P5 | Attendee rewrite of `DTSTART` and `DTEND` with a valid `If-Match` | 204, and the change was stored. The server enforces no group-scheduling invariant. |
| P6 | Occurrence override | `PUT` of a second `VEVENT` with `RECURRENCE-ID` and `PARTSTAT=DECLINED` returned 204. A re-`GET` showed 2 `VEVENT` components, one `RECURRENCE-ID`, and one declined attendee. No reply and no `SCHEDULE-STATUS`. |
| P7 | `PUT` of the `REQUEST` into the schedule inbox | 201. A `GET` returned the object unchanged with no `SCHEDULE-STATUS`. The inbox is a plain collection, not a scheduling gateway. |
| P8 | Calendar object with a foreign `ORGANIZER` | 201. The server added no `Schedule-Tag` and did not schedule. |
| U1 | Does the organizer receive a reply after the attendee accepts? | No. The Gmail inbox held 0 messages from the iCloud attendee in 10 polls over 3 minutes. All Mail held 0 messages for the whole run. |
| U2 | Which signal reports a failed delivery? | None. No write returned a `SCHEDULE-STATUS`, a `Schedule-Tag`, or a scheduling response header. |
| U3 | Reply to one occurrence of a recurring invitation | The server stores the overridden `VEVENT` and sends nothing. |
| U4 | External organizer compared with an iCloud organizer | The external organizer path sends nothing. The organizer-side probe of 2026-12-05 (row S3) had no attendee, so the comparison stays one-sided. |

## 4. Result against the re-entry conditions

| Condition | Status | Rows |
|-----------|--------|------|
| A recorded invitation from a second controlled account, with the account as attendee, and the exact cal-address the organizer wrote | Not met at the server | P1, P2 |
| A recorded conditional `PUT` of the attendee copy that shows the result, the new ETag, and the scheduling status or header the server returns | Met for the `PUT` mechanics, no scheduling signal | P3 |
| A recorded failure case, so a refused delivery maps to one stable code | Met | P4, P5 |
| A recorded occurrence reply, or a decision to accept series-only replies and refuse an occurrence reply | Met as a negative result | P6, U3 |

## 5. Cleanup

| Surface | Before | Action | After |
|---------|--------|--------|-------|
| Schedule inbox | 1 item, the probe `PUT` | `DELETE` 204 | 0 items |
| Disposable calendar | 2 objects | `DELETE` 204 for both objects, then the calendar | Both objects `GET` 404, calendar `PROPFIND` 404, home listing has no prefix match |
| iCloud Mail INBOX | 3 messages | `\Deleted` and `EXPUNGE` | 0 in every mailbox |
| Gmail Sent Mail and All Mail | 2 messages | Move to Trash, then delete from Trash | 0 in INBOX, Sent Mail, All Mail, Trash, and Spam |

No object or message outside the `icloud-mcp-test-invite-` prefix was read for
modification, moved, or deleted.

## 6. Limits

- The iCloud account option that chooses how invitations arrive, email or an
  in-app notification in iCloud.com Calendar settings, was not checked. The
  setting stayed at its current value.
- No invitation from another iCloud account was sent.
- No invitation created in Google Calendar and delivered through its own
  scheduling path was tested. Both messages were raw iMIP email.
- The run is one sample. It did not repeat on a second day or with a second
  attendee.
- The iCloud.com Calendar display after mail delivery was not observed. Only
  CalDAV was polled.
- The iCloud organizer path stays one-sided, because the 2026-12-05
  organizer-side case had no attendee.

## 7. Conclusion

The re-entry conditions are not met. No invitation reached CalDAV, no reply
left the account, and no status reports delivery or failure. A
`respond_to_invitation` tool would change only the local `PARTSTAT` and leave
the organizer unaware, with no `outcome_unknown` signal to trigger
reconciliation. Part B of
[decision 0005](../decisions/0005-invitation-replies.md) becomes a no-go for an
external organizer over CalDAV. Reopen it only with evidence that iCloud
ingests an invitation into CalDAV and reports the reply.
