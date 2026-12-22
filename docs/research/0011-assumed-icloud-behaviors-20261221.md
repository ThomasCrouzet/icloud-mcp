# 0011 Assumed iCloud behaviors, 2026-12-21

Record for issue #392, with the CardDAV multiget question of issue #386. It
lists each iCloud behavior that the code assumes, and the evidence that the
repository holds for it. The probe ran once against a live account on
2026-12-22. Section 5 holds the results. A row that the run did not measure
stays `not verified`.

- Record date: 2026-12-21.
- Live run: 2026-12-22, one account, 43 requests, no error.
- Status: recorded, with the limits that section 5 states.
- Probe: one program that is kept outside the repository. This page states its
  method and its limits. The program text is not part of the repository.
- Test data: only resources that the probe creates, named `icloud-mcp-test-`
  followed by 8 hexadecimal characters. See section 4.
- Sanitization: this page holds no name, identifier, address, token, or account
  value. A measured value appears only as a status code, a count, or a
  boolean.

## 1. Rows and evidence

The evidence column shows what the repository held before the live run.

| # | Assumption | Code that depends on it | Evidence in this repository | Status |
|---|------------|-------------------------|-----------------------------|--------|
| 1 | iCloud ignores `DAV:limit` in a sync report and never answers 507 | `internal/icloud/sync.go` | [CalDAV compatibility](../caldav-compatibility.md) states it. No dated run backs the statement. | measured, see section 5 |
| 2a | An expired sync token is 403 with `valid-sync-token` for CalDAV | `internal/icloud/sync.go` | [CalDAV compatibility](../caldav-compatibility.md) states it. No dated run backs the statement. See section 3. | measured for an unknown token, not for an expired token |
| 2b | An expired sync token is 412 with `valid-sync-token` for CardDAV | `internal/contacts/sync.go` | [CalDAV compatibility](../caldav-compatibility.md) (incremental sync) states that the CardDAV server returns 412. [CardDAV compatibility](../carddav-compatibility.md) states that the client accepts 403 or 412. No dated run shows the status. See section 3. | measured for an unknown token, not for an expired token |
| 3 | The name of a deleted calendar resource is always the UID plus `.ics` | `internal/icloud/sync.go` | [CalDAV compatibility](../caldav-compatibility.md) states that this server writes `<uid>.ics`. No dated run backs it, and a resource that another client wrote is not covered. | refuted: the name is not always the UID |
| 4 | A CardDAV sync report can leave out the card data | `internal/contacts/sync.go` | [CardDAV compatibility](../carddav-compatibility.md) describes the fallback. No dated run shows that iCloud omits the data. | measured, see section 5 |
| 5 | IMAP accepts the local part of the address as the login name | `internal/mail/imapadapter/session.go` | [Probe 0005](0005-icloud-imap-probe-20261205.md) section 2 records one successful `LOGIN` with the configured address and no rejected attempt. It does not show which name form iCloud accepts. The code comment says iCloud often rejects the local part, which is the opposite assumption. | measured for one account |
| 6 | A MODSEQ value can guard a flag write | `internal/mail/imapadapter/condstore.go` | [Probe 0005](0005-icloud-imap-probe-20261205.md) section 12 (2026-12-05): `UID STORE` with `UNCHANGEDSINCE` returned `OK` with the response code `MODIFIED` when the message MODSEQ was above the guard, and `UID FETCH` returned a MODSEQ in the same session. [Decision 0007](../decisions/0007-imap-threads-and-idle.md) defers cross-session use. | recorded for one session by probe 0005 and by the live run; a guard across sessions is not verified |
| 7 | iCloud answers an `addressbook-multiget` with `address-data` for several cards in one REPORT (#386) | `internal/contacts/sync.go` (after the #386 change) | None. No record states that iCloud answers a multiget. | measured with 3 cards |
| 8 | A search of the live smoke suite by UID or name returns only the matching card, so the suite reads no other card | `internal/livesmoke` (the contacts step) | None. [Live smoke suite](../live-smoke.md) states it. If iCloud ignores the filter, other cards pass through memory and are never printed or stored. | not verified |

Row 8 has no probe measurement. The probe never searches by UID or name. A
request log of the live smoke run, read by a maintainer, can show the filter.

Rows that this page leaves out on purpose: fixed-offset zone names are
covered by [decision 0001](../decisions/0001-recurrence-and-invitations.md),
and IDLE is covered by [decision 0007](../decisions/0007-imap-threads-and-idle.md)
with [probe 0006](0006-icloud-imap-idle-probe-20261206.md).

## 2. Method

The probe measures each row on test resources only. It prints shapes, status
codes, counts, and booleans. It never prints a name, an identifier, an address,
a token, or a body. Its safety rules are:

- It reads the app-specific password at run time from the server credential
  source (`keychain`, `secret-service`, or a `file:` path outside the
  repository). It takes no credential from an argument and prints none. It
  refuses `ICLOUD_PASSWORD`, and it refuses to run when `CI` or
  `GITHUB_ACTIONS` is set to a non-empty value (an unset variable is the
  normal case on a maintainer machine). It refuses `SSL_CERT_FILE`,
  `SSL_CERT_DIR`, and `SSLKEYLOGFILE`, which change the trust store or write
  TLS keys to disk. It opens a credential file without following a symbolic
  link.
- One host check runs before any credential is built. Only the iCloud CalDAV
  and CardDAV hosts and `imap.mail.me.com:993` pass. The probe refuses every
  other host and never follows a redirect.
- Before each create request, the probe writes the exact test resource (its
  kind and its name, and for a mailbox the word that names the login form) to a
  private recovery file with mode 600, outside any repository. The file holds no
  account value, no host, and no URL. A normal run refuses to start while that
  file lists a resource.
- The cleanup runs after success, after a failure, and after SIGHUP, SIGINT, or
  SIGTERM. A second signal during the cleanup does not stop it. It deletes by
  the exact test name. A resource that the cleanup cannot delete appears as a
  `LEFTOVER` line, and the exit code is not 0. SIGKILL and a power loss cannot
  be caught, so no cleanup runs in that case. The recovery file then holds the
  names, and `probe.py --cleanup` deletes only the listed resources whose name
  starts with `icloud-mcp-test-`. The probe prints the run name before its
  first create. `--cleanup` finishes a line when the resource does not exist:
  a 404 for a calendar or a card, and for a mailbox an exact-name LIST on a
  working session that shows no such mailbox. A failed login, a timeout, or an
  unclear answer keeps the line. A cut line, or a line that the probe did not
  write, is reported and never removed, and `--cleanup` does not exit 0 while
  one remains.
- A lock file next to the recovery file makes a second run, and a `--cleanup`
  during a live run, refuse with a reason. The lock of a dead process does not
  block. A recovery line that cannot be written whole stops the create. The
  state directory is created with mode 700, and an existing directory that
  group or others can write is refused.
- A create that the server refuses because the name exists is not ours. The
  cleanup does not delete that resource.
- IMAP: a rejected login is the exposure on the real account, so the probe
  keeps it to the minimum. Row 5 needs one login with the local part. The
  probe tries the full address only when the local part is rejected, and row 6
  reuses the form that worked. A working account sees at most one rejected
  login in a run. A wrong password sees two.
- The probe creates 3 test cards by default, and 25 only when the maintainer
  sets `ICLOUD_MCP_PROBE_CARDS=25`.

| Row | Measurement |
|-----|-------------|
| 1 | One test calendar with 5 test events. A `sync-collection` REPORT with `DAV:limit` of 2. Record the status, the member count, and whether a 507 appears. |
| 2a | The same calendar. A sync report with a forged token (a real token with its last four characters changed), a malformed token, and a token from a second test calendar. Record the status, and whether the `DAV:error` body holds `valid-sync-token`. |
| 2b | The same three kinds of token against the first address book. A baseline token is read first with a Depth 0 PROPFIND. A token request is expected to return an error and no card. If iCloud treats an unknown token as a first sync, it returns every card href and ETag. The probe only counts them, prints none, and reads no card data. |
| 3 | In the test calendar, one event written as `<uid>.ics` and one event written under a different resource name. Both are deleted, and a sync report from the earlier token lists the deleted members. Record whether each deletion appears with a 404 and under which name form. |
| 4 | 3 test cards (up to 25 on request) in the first address book. A sync report from the baseline token with `getetag` and `address-data` requested. Record the status and how many test cards come back with and without card data. Other responses are only counted. |
| 5 | One IMAP login with the local part, then logout. The full address is tried only when the local part is rejected. Record accepted or rejected, and the failure class. |
| 6 | One test mailbox with one synthetic message. A `UID STORE` with a stale `UNCHANGEDSINCE`, then with the current MODSEQ. Record the response codes and whether the flag is set. A second session selects the mailbox and records whether `HIGHESTMODSEQ` and `MODSEQ` appear. |
| 7 | The test cards from row 4. An `addressbook-multiget` REPORT with `address-data` for all of them, at Depth 1 and at Depth 0, and one request that adds a href that does not exist. Record the status, the count of responses, whether every returned href was requested, and the per-card status of the missing href. |

Contact cards have no collection of their own, so the test cards sit in the
first address book. Their UID and file name hold the test name, and the cleanup
deletes each card by its exact resource and checks that a later GET returns 404.

## 3. The expired sync token

A natural expiry may not be producible. The server decides how long it keeps
the change history behind a token, and the probe cannot wait for that
window. A test collection cannot stay alive after the run, because the cleanup
must remove it. A token of a deleted collection would test a different path (a
missing collection) and not an expired token.

The probe therefore sends forged tokens. What each one can and cannot prove:

| Token | It can prove | It cannot prove |
|-------|--------------|-----------------|
| A real token with changed characters | The status and the `DAV:error` body for a token that the server does not know. This is the response that the client maps to `sync_token_invalid`. | That a token which the server once issued and later expired gets the same status and body. |
| A malformed token | Whether the server validates the format before it looks the token up. | Anything about expiry. |
| A token from a second test calendar | That a token is bound to its collection and that a foreign token is refused with the same error. | Anything about expiry. |

The honest label for rows 2a and 2b is therefore "measured
for an unknown token, not measured for an expired token". Two follow-ups can
close the gap. A maintainer can keep one long-lived scratch calendar for a
documented number of days and replay its old token. That breaks the rule that a
probe removes everything it creates, so it needs an owner decision. Or the
client can keep treating 403 and 412 with `valid-sync-token` the same way, which
it does now, and the record can say that the unknown-token response is the only
case that was measured.

## 4. Cleanup

The probe prints one `SUMMARY` line with the number of resources it removed and
the number it left. A passing run reports no leftovers. The resources are:

- up to 2 test calendars and their events;
- 3 test cards, or up to 25 on request;
- 1 test mailbox with its message.

## 5. Results

One run on 2026-12-22. It removed the 6 resources that it created: 2 calendars,
3 cards, and 1 mailbox. It left none.

| Row | Result | Date |
|-----|--------|------|
| 1 | The REPORT asked for a limit of 2 in a calendar with 5 events. The server returned 207 with all 5 members and a sync token. No 507 appeared. | 2026-12-22 |
| 2a | A forged token, a malformed token, and a token of another calendar each returned 403 with `valid-sync-token`. A natural expiry was not produced. | 2026-12-22 |
| 2b | A forged token and a malformed token each returned 412 with `valid-sync-token`. A natural expiry was not produced. | 2026-12-22 |
| 3 | The server accepted an event under a resource name that is not its UID (201). After the two deletions, the sync report listed both with a 404, each under its own resource name. The name is therefore not always the UID. | 2026-12-22 |
| 4 | The REPORT asked for `getetag` and `address-data`. The server returned 207 with the 3 test cards and no card data for any of them. | 2026-12-22 |
| 5 | The server accepted the local part at the first LOGIN. The full address was not tried. One account does not show that every account accepts it. | 2026-12-22 |
| 6 | A STORE with a stale `UNCHANGEDSINCE` returned `OK` with `MODIFIED`. A STORE with the current MODSEQ set the flag, and the MODSEQ increased. In a second session, SELECT gave no `HIGHESTMODSEQ` and no `NOMODSEQ`, and FETCH returned a MODSEQ. A guard value from an earlier session was not tested. | 2026-12-22 |
| 7 | One multiget returned 207 with all 3 cards, each with card data and an ETag, at Depth 1 and at Depth 0. When one href of the request did not exist, the server returned the 2 other cards and a 404 for that href. The limit of 25 cards in one call was not tested live. | 2026-12-22 |
| 8 | not verified | |

### What the results change

- Row 3: `get_calendar_changes` takes the UID of a deleted event from the
  resource name. For an event that a client stored under another name, the value
  in `deletedUids` is that name and not the UID. The sync report holds nothing
  else that identifies the event, so the client cannot detect the case. The tool
  description and [CalDAV compatibility](../caldav-compatibility.md) state the
  limit.
- Row 4 and row 7: the multiget of #386 is the normal path on iCloud, because
  the sync report holds no card data.
- Row 5: the client tries the local part first and then the full address once.
  The result does not change that order.
