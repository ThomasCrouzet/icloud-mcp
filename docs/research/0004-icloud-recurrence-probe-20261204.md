# 0004 iCloud recurrence probe, 2026-12-04

Sanitized record of the live probe that closes the evidence gap of
[decision 0001](../decisions/0001-recurrence-and-invitations.md). The
decisions it supports are in
[decision 0004](../decisions/0004-rdate-thisandfuture-live-evidence.md).

- Probe date: 2026-12-04.
- Target: the real iCloud CalDAV service, one disposable calendar per case
  (`icloud-mcp-test-134-*`), no attendees, no alarms.
- Cleanup: every calendar was deleted and a PROPFIND confirmed 404. The
  post-delete PROPFIND checks were run by the cleanup helper and are not in the
  captured run log.
- Sanitization: no account identifier, no DSID, no host shard name, no
  cal-address. The record keeps every line that supports a claim.
- Method per case: MKCALENDAR, PUT with `If-None-Match: *`, GET, calendar-query
  time-range REPORT over a narrow window that contains only an RDATE or an
  RFC-shifted instance (no expand), calendar-query REPORT with `<C:expand>`
  over 2027-03-01 to 2027-05-01, GET again (ETag stability), DELETE.

## R1 weekday series with a TZID RDATE after the RRULE span

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204 after one 503
  retry; PROPFIND 404. The captured run log ends at the 503; the retry and the
  404 check come from the cleanup helper output, not from the run log.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270330T120000Z', '20270330T160000Z']` returned the
  object: True (status 207).
- Server expand status 207, six instances:

```text
DTSTART;TZID=Europe/Paris:20270315T100000 | RECURRENCE-ID:20270315T090000Z
DTSTART;TZID=Europe/Paris:20270322T100000 | RECURRENCE-ID:20270322T090000Z
DTSTART;TZID=Europe/Paris:20270329T100000 | RECURRENCE-ID:20270329T080000Z
DTSTART;TZID=Europe/Paris:20270330T150000 | RECURRENCE-ID:20270330T130000Z
DTSTART;TZID=Europe/Paris:20270401T090000 | RECURRENCE-ID:20270401T070000Z
DTSTART;TZID=Europe/Paris:20270405T100000 | RECURRENCE-ID:20270405T080000Z
```

Sent VEVENT:

```text
<VTIMEZONE elided>
BEGIN:VEVENT
UID:R1
DTSTART;TZID=Europe/Paris:20270315T100000
DTEND;TZID=Europe/Paris:20270315T110000
SUMMARY:icloud-mcp-test R1
RRULE:FREQ=WEEKLY;COUNT=4
RDATE;TZID=Europe/Paris:20270330T150000,20270401T090000
END:VEVENT
```

## R2 all-day series with a DATE RDATE

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270318T000000Z', '20270319T000000Z']` returned the
  object: True (status 207).
- Server expand status 207, five instances:

```text
DTSTART;VALUE=DATE:20270310 | RECURRENCE-ID:20270310T000000Z
DTSTART;VALUE=DATE:20270312 | RECURRENCE-ID:20270312T000000Z
DTSTART;VALUE=DATE:20270317 | RECURRENCE-ID:20270317T000000Z
DTSTART;VALUE=DATE:20270318 | RECURRENCE-ID:20270318T000000Z
DTSTART;VALUE=DATE:20270324 | RECURRENCE-ID:20270324T000000Z
```

Sent VEVENT:

```text
BEGIN:VEVENT
UID:R2
DTSTART;VALUE=DATE:20270310
DTEND;VALUE=DATE:20270311
SUMMARY:icloud-mcp-test R2
RRULE:FREQ=WEEKLY;COUNT=3
RDATE;VALUE=DATE:20270312,20270318
END:VEVENT
```

## R3 PERIOD RDATE

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True. The provider folded the PERIOD line.
- Narrow time-range `['20270314T000000Z', '20270315T000000Z']` returned the
  object: False (status 207).
- Server expand status 500, zero instances.

Sent VEVENT:

```text
BEGIN:VEVENT
UID:R3
DTSTART:20270310T090000Z
DTEND:20270310T100000Z
SUMMARY:icloud-mcp-test R3
RDATE;VALUE=PERIOD:20270312T090000Z/20270312T120000Z,20270314T090000Z/PT30M
END:VEVENT
```

## R4 duplicate RDATE with an EXDATE

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270321T000000Z', '20270322T000000Z']` returned the
  object: False (status 207).
- Server expand status 207, six instances:

```text
DTSTART:20270310T090000Z | RECURRENCE-ID:20270310T090000Z
DTSTART:20270311T090000Z | RECURRENCE-ID:20270311T090000Z
DTSTART:20270312T090000Z | RECURRENCE-ID:20270312T090000Z
DTSTART:20270313T090000Z | RECURRENCE-ID:20270313T090000Z
DTSTART:20270314T090000Z | RECURRENCE-ID:20270314T090000Z
DTSTART:20270321T090000Z | RECURRENCE-ID:20270321T090000Z
```

Sent VEVENT:

```text
BEGIN:VEVENT
UID:R4
DTSTART:20270310T090000Z
DTEND:20270310T100000Z
SUMMARY:icloud-mcp-test R4
RRULE:FREQ=DAILY;COUNT=5
RDATE:20270311T090000Z,20270320T090000Z,20270321T090000Z
EXDATE:20270320T090000Z
END:VEVENT
```

## R5 RDATE-only object

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270314T000000Z', '20270316T000000Z']` returned the
  object: True (status 207).
- Server expand status 500, zero instances.

Sent VEVENT:

```text
BEGIN:VEVENT
UID:R5
DTSTART:20270310T090000Z
DTEND:20270310T100000Z
SUMMARY:icloud-mcp-test R5
RDATE:20270312T090000Z
RDATE:20270315T090000Z
END:VEVENT
```

## R6 RDATE instance moved by an override

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270312T130000Z', '20270312T160000Z']` returned the
  object: False (status 207).
- Server expand status 500, zero instances.

Sent VEVENTs:

```text
BEGIN:VEVENT
UID:R6
DTSTART:20270310T090000Z
DTEND:20270310T100000Z
SUMMARY:icloud-mcp-test R6
RDATE:20270312T090000Z
END:VEVENT
BEGIN:VEVENT
UID:R6
RECURRENCE-ID:20270312T090000Z
DTSTART:20270312T140000Z
DTEND:20270312T150000Z
SUMMARY:icloud-mcp-test R6 moved
END:VEVENT
```

## T1 ranged override that moves the instance four hours later

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270326T120000Z', '20270326T140000Z']` returned the
  object: False (status 207).
- Server expand status 207, twelve instances:

```text
DTSTART;TZID=Europe/Paris:20270320T100000 | RECURRENCE-ID:20270320T090000Z
DTSTART;TZID=Europe/Paris:20270321T100000 | RECURRENCE-ID:20270321T090000Z
DTSTART;TZID=Europe/Paris:20270322T100000 | RECURRENCE-ID:20270322T090000Z
DTSTART;TZID=Europe/Paris:20270323T100000 | RECURRENCE-ID:20270323T090000Z
DTSTART;TZID=Europe/Paris:20270324T100000 | RECURRENCE-ID:20270324T090000Z
DTSTART;TZID=Europe/Paris:20270325T140000 | RECURRENCE-ID;TZID=Europe/Paris;RANGE=THISANDFUTURE:20270325T100000
DTSTART;TZID=Europe/Paris:20270326T100000 | RECURRENCE-ID:20270326T090000Z
DTSTART;TZID=Europe/Paris:20270327T100000 | RECURRENCE-ID:20270327T090000Z
DTSTART;TZID=Europe/Paris:20270328T100000 | RECURRENCE-ID:20270328T080000Z
DTSTART;TZID=Europe/Paris:20270329T100000 | RECURRENCE-ID:20270329T080000Z
DTSTART;TZID=Europe/Paris:20270330T100000 | RECURRENCE-ID:20270330T080000Z
DTSTART;TZID=Europe/Paris:20270331T100000 | RECURRENCE-ID:20270331T080000Z
```

Sent VEVENTs:

```text
<VTIMEZONE elided>
BEGIN:VEVENT
UID:T1
DTSTART;TZID=Europe/Paris:20270320T100000
DTEND;TZID=Europe/Paris:20270320T110000
SUMMARY:icloud-mcp-test T1
RRULE:FREQ=DAILY;COUNT=12
END:VEVENT
BEGIN:VEVENT
UID:T1
RECURRENCE-ID;TZID=Europe/Paris;RANGE=THISANDFUTURE:20270325T100000
DTSTART;TZID=Europe/Paris:20270325T140000
DTEND;TZID=Europe/Paris:20270325T150000
SUMMARY:icloud-mcp-test T1 future
END:VEVENT
```

## T2 all-day ranged override

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270324T000000Z', '20270325T000000Z']` returned the
  object: True (status 207).
- Server expand status 207, six instances:

```text
DTSTART;VALUE=DATE:20270320 | RECURRENCE-ID:20270320T000000Z
DTSTART;VALUE=DATE:20270321 | RECURRENCE-ID:20270321T000000Z
DTSTART;VALUE=DATE:20270322 | RECURRENCE-ID:20270322T000000Z
DTSTART;VALUE=DATE:20270323 | RECURRENCE-ID;VALUE=DATE;RANGE=THISANDFUTURE:20270323
DTSTART;VALUE=DATE:20270324 | RECURRENCE-ID:20270324T000000Z
DTSTART;VALUE=DATE:20270325 | RECURRENCE-ID:20270325T000000Z
```

Sent VEVENTs:

```text
BEGIN:VEVENT
UID:T2
DTSTART;VALUE=DATE:20270320
DTEND;VALUE=DATE:20270321
SUMMARY:icloud-mcp-test T2
RRULE:FREQ=DAILY;COUNT=6
END:VEVENT
BEGIN:VEVENT
UID:T2
RECURRENCE-ID;VALUE=DATE;RANGE=THISANDFUTURE:20270323
DTSTART;VALUE=DATE:20270323
DTEND;VALUE=DATE:20270324
SUMMARY:icloud-mcp-test T2 future
END:VEVENT
```

## T3 ranged override with a later single override

- PUT 201, GET 200, ETag stable across reports: True. DELETE 204.
- VEVENT components stored byte-identical to the request after unfolding: True.
- Narrow time-range `['20270327T100000Z', '20270327T120000Z']` returned the
  object: True (status 207).
- Server expand status 207, ten instances:

```text
DTSTART:20270320T090000Z | RECURRENCE-ID:20270320T090000Z
DTSTART:20270321T090000Z | RECURRENCE-ID:20270321T090000Z
DTSTART:20270322T090000Z | RECURRENCE-ID:20270322T090000Z
DTSTART:20270323T110000Z | RECURRENCE-ID;RANGE=THISANDFUTURE:20270323T090000Z
DTSTART:20270324T090000Z | RECURRENCE-ID:20270324T090000Z
DTSTART:20270325T090000Z | RECURRENCE-ID:20270325T090000Z
DTSTART:20270326T150000Z | RECURRENCE-ID:20270326T090000Z
DTSTART:20270327T090000Z | RECURRENCE-ID:20270327T090000Z
DTSTART:20270328T090000Z | RECURRENCE-ID:20270328T090000Z
DTSTART:20270329T090000Z | RECURRENCE-ID:20270329T090000Z
```

Sent VEVENTs:

```text
BEGIN:VEVENT
UID:T3
DTSTART:20270320T090000Z
DTEND:20270320T100000Z
SUMMARY:icloud-mcp-test T3
RRULE:FREQ=DAILY;COUNT=10
END:VEVENT
BEGIN:VEVENT
UID:T3
RECURRENCE-ID;RANGE=THISANDFUTURE:20270323T090000Z
DTSTART:20270323T110000Z
DTEND:20270323T120000Z
SUMMARY:icloud-mcp-test T3 future
END:VEVENT
BEGIN:VEVENT
UID:T3
RECURRENCE-ID:20270326T090000Z
DTSTART:20270326T150000Z
DTEND:20270326T160000Z
SUMMARY:icloud-mcp-test T3 single
END:VEVENT
```

## VTIMEZONE replacement

The probe sent a minimal Europe/Paris VTIMEZONE with two RRULE-based
sub-components. iCloud stored a different VTIMEZONE: it added
`X-LIC-LOCATION:Europe/Paris` and its full historical definition, with
sub-components from 1891 and dozens of `RDATE` lines. The VEVENT data was
unchanged.

## Whole-calendar expand

With all nine objects in one calendar, `calendar-query` with `<C:expand>`
returned HTTP 500 after it emitted R2, the last complete object, and the start
of the R3 response. One failing object breaks the whole
REPORT.

## What the record does not cover

- How Apple Calendar or iPhone authors a "this and future" edit. This needs a
  Calendar privacy grant on the test Mac.
- Any object with an attendee, so no notification behavior was observed.
- The single 503 on the first DELETE of R1 beyond one successful retry.
