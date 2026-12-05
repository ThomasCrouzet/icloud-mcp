# 0005 iCloud IMAP probe, 2026-12-05

Sanitized record of the live probe that closes the evidence gap of issues
#276, #278, and #296. The decisions it supports are in
[decision 0007](../decisions/0007-imap-threads-and-idle.md).

- Probe date: 2026-12-05.
- Target: the real iCloud IMAP service, `imap.mail.me.com` on port 993, one
  app-specific password, one session for most cases and one second session for
  the MODSEQ comparison.
- Test data: two scratch mailboxes whose names start with
  `icloud-mcp-test-imap-`. Three synthetic messages formed one reply chain. No
  personal message, attachment, or body was read.
- Cleanup: both scratch mailboxes were deleted and a later LIST returned none.
  The record reports the number of deleted mailboxes and no failure.
- Sanitization: no account identifier, no password, no mailbox name outside the
  test prefix, no message content. Each case keeps the facts that support a
  claim. The probe replaced the login user with a placeholder.
- Commands: 53 protocol commands, 33 guard checks, 18.1 s total.

A case status is the tagged result the client saw. `OK` means the server
accepted the command, not that the feature is useful. The `unsupported` verdict
on `store_clear` is a labeling error of the probe report and the section below
explains the measured result.

## 1. Capability before login

`CAPABILITY` returned eight values:

```text
AUTH=ATOKEN AUTH=ATOKEN2 AUTH=PLAIN AUTH=XOAUTH2 IMAP4 IMAP4REV1 SASL-IR XAPPLEPUSHSERVICE
```

No extension beyond authentication is advertised before login.

## 2. LOGIN

`LOGIN` returned `OK`. The probe replaced the account address with a
placeholder, so this record does not show the identity. The record contains one
successful `LOGIN` and no rejected attempt. The client therefore keeps the rule
that the IMAP user is the iCloud Mail address, tries the local part first, and
retries with the full address once after an explicit rejection.

## 3. Capability after login

`CAPABILITY` returned 21 values:

```text
CONDSTORE CONTEXT=SORT ENABLE ESEARCH ESORT ID IDLE IMAP4 IMAP4REV1 LIST-STATUS
NAMESPACE QRESYNC QUOTA SASL-IR SORT UIDPLUS UNSELECT WITHIN
X-APPLE-REMOTE-LINKS XAPPLELITERAL XAPPLEPUSHSERVICE
```

Presence of each probed extension:

| Extension | Present | Evidence |
|-----------|---------|----------|
| `THREAD=REFERENCES` | no | absent from the list, `THREAD` command `BAD` |
| `THREAD=ORDEREDSUBJECT` | no | absent from the list, `THREAD` command `BAD` |
| `SORT` | yes | `UID SORT` returned `OK` |
| `ESORT` | yes | advertised |
| `ESEARCH` | yes | `UID SEARCH RETURN (COUNT)` returned an `ESEARCH` response |
| `IDLE` | yes | `IDLE` returned a continuation |
| `CONDSTORE` | yes | advertised, `UNCHANGEDSINCE` honoured |
| `QRESYNC` | yes | advertised, `ENABLE` result unverified |
| `OBJECTID` | no | absent |
| `MOVE` | no | absent, `UID MOVE` still returned `OK` |
| `QUOTA` | yes | `GETQUOTAROOT` returned one quota |
| `NAMESPACE` | yes | one personal namespace |
| `LIST-EXTENDED` | no | absent |
| `SPECIAL-USE` | no | absent, both LIST forms returned `BAD` |
| `UIDPLUS` | yes | `APPENDUID` and `COPYUID` returned |
| `UTF8=ACCEPT` | no | absent |
| `METADATA` | no | absent |
| `LIST-STATUS` | yes | advertised |
| `WITHIN` | yes | advertised |
| `BINARY` | no | absent |
| `LITERAL+` | no | absent |
| `ENABLE` | yes | `ENABLE` returned `OK` |
| `UNSELECT` | yes | advertised |
| `ID` | yes | advertised |

`LOGIN` added 17 values and removed the four `AUTH=` values.

## 4. ENABLE

`ENABLE CONDSTORE QRESYNC` returned `OK` with an empty `ENABLED` list. The
server did not report which extensions it switched on. The probe verdict is
`unknown`, so no later fact depends on QRESYNC being active.

## 5. Namespace and hierarchy

- `NAMESPACE` returned one personal namespace. The delimiters were `""` and
  `"/"`.
- `LIST "" ""` returned the delimiter `"/"`.

## 6. SPECIAL-USE

- `LIST (SPECIAL-USE) "" "*"` returned `BAD`.
- `LIST "" "*" RETURN (SPECIAL-USE)` returned `BAD`.
- No LIST response in the run carried a `\Sent`, `\Drafts`, `\Trash`, `\Junk`,
  or `\Archive` attribute.

The server gives no mailbox role. A client that needs a role must either ask the
operator or fail closed.

## 7. Quota

`GETQUOTAROOT "INBOX"` returned `OK` with one quota root and one resource:

```text
root: iCloud.com.mme.mailserver (recorded as a role, not stored)
STORAGE usage 1321, limit 2147483648
```

RFC 2087 section 4 measures `STORAGE` in 1024-octet units, and RFC 9208 keeps
that unit. The two values are therefore 1,352,704 bytes used against a limit of
2,199,023,255,552 bytes. A tool reports the converted byte values and never the
raw units or the quota root name.

## 8. INBOX state

`STATUS "INBOX" (MESSAGES UNSEEN UIDNEXT UIDVALIDITY HIGHESTMODSEQ)` returned
`MESSAGES 14`, `UNSEEN 0`, `UIDNEXT 16`, `UIDVALIDITY 1`, `HIGHESTMODSEQ 36`.

`EXAMINE "INBOX"` returned `EXISTS 14`, `UIDVALIDITY 1`, `UIDNEXT 16`,
`HIGHESTMODSEQ 36`, `readonly false`, `nomodseq false`, with these flags:

```text
FLAGS: \Answered \Flagged \Draft \Deleted \Seen \Recent
       $MailFlagBit0 $MailFlagBit1 $MailFlagBit2 $Forwarded Redirected $NotJunk NotJunk
PERMANENTFLAGS: the same list plus $iCloudCleanup and \*
```

`PERMANENTFLAGS` ends with `\*`, so the server accepts keywords that it did not
list. `$Junk` is not listed and `\*` covers it. Section 12 measures one
unlisted keyword.

The probe recorded `readonly false` for an `EXAMINE`. The sanitized record does
not keep the raw response code, so read-only SELECT semantics are unverified.
Every read in the client uses `BODY.PEEK`, which never sets `\Seen`, and this
rule does not depend on the SELECT mode.

## 9. IDLE

`IDLE` returned a continuation and then ended after five seconds. No untagged
`EXISTS`, `EXPUNGE`, or `FETCH` response arrived in that window. A multi-minute
session, a change made by another client, and a server-initiated close were not
measured. The client ends IDLE itself and never holds one between calls.

## 10. Mailbox lifecycle

| Command | Result |
|---------|--------|
| `CREATE` of the first scratch mailbox | `OK` |
| `LIST` of that name | one mailbox |
| `RENAME` of that mailbox | `OK` |
| `LIST` of the old name | no mailbox |
| `CREATE` of the second scratch mailbox | `OK` |
| `DELETE` of both scratch mailboxes | `OK` for both |

The server created, renamed, and deleted an empty mailbox. The run did not try
to delete a non-empty mailbox, to delete a mailbox with children, or to rename a
mailbox onto an existing name.

## 11. Flags and keywords

One synthetic message was appended to the first scratch mailbox with `\Seen`
and UID 1. `APPEND` returned `OK [APPENDUID <uidvalidity> 1]`.

| Store | Requested | Kept in `FLAGS` after the command |
|-------|-----------|-----------------------------------|
| `+FLAGS.SILENT` | `$MailFlagBit0` | `$MailFlagBit0` |
| `+FLAGS.SILENT` | `$MailFlagBit0 $MailFlagBit1` | both |
| `+FLAGS.SILENT` | `$MailFlagBit1 $MailFlagBit2` | both |
| `+FLAGS.SILENT` | `$Forwarded $NotJunk <probe keyword>` | all three |
| `-FLAGS.SILENT` | `$MailFlagBit0 $MailFlagBit1 $Forwarded $NotJunk` | none of the four |

The last row is the `store_clear` case. The probe reported the verdict
`unsupported` because it compared the requested list with an empty `kept` list.
An empty `kept` list is the expected result of a removal, and the flags after
the command kept only `\Seen`, `$MailFlagBit2`, and the probe keyword. Removal
worked. The verdict is a labeling error and this record supersedes it.

## 12. Conditional store and MODSEQ

- `UID STORE 1 (UNCHANGEDSINCE 1) +FLAGS.SILENT (\Flagged)` returned `OK` with
  the response code `MODIFIED 1`. The message MODSEQ was above the guard, so
  the server enforced the precondition and named the UID that failed it.
- `UID FETCH 1 (FLAGS MODSEQ)` returned `MODSEQ 47`.
- A second session logged in and selected the same mailbox. `UIDVALIDITY` was
  stable. `SELECT` returned no `HIGHESTMODSEQ` value.
- `UID FETCH 1 (MODSEQ)` in that second session returned no `MODSEQ` value.

Conditional writes are usable inside one session. Cross-session MODSEQ
stability is unproven, because the second session saw no MODSEQ at all.

## 13. Move

`UID MOVE 1 <second scratch mailbox>` returned `OK [COPYUID <uidvalidity> 1 1]`
although the server does not advertise `MOVE`. `STATUS` returned
`MESSAGES 0` for the source and `MESSAGES 1` for the destination.

The server accepts an unadvertised extension. RFC 9051 section 6.1.1 forbids a
client from using an extension that the server did not advertise, so this
result alone does not justify a new code path.

## 14. Threading

Three synthetic messages formed one chain by `References` and `In-Reply-To`:

- `UID THREAD REFERENCES US-ASCII ALL` returned `BAD`.
- `UID THREAD ORDEREDSUBJECT US-ASCII ALL` returned `BAD`.
- `UID SEARCH HEADER Message-ID <probe id>` returned one match.

Server-side threading is unavailable, and header search answers a direct
lookup.

## 15. Server-side SORT and ESEARCH

- `UID SORT (SUBJECT) US-ASCII ALL` returned `OK` with no match in an empty
  mailbox.
- `UID SEARCH RETURN (COUNT) ALL` returned an `ESEARCH` response.

The server sorts and returns an extended search result. The current client
reads descending UID windows and sorts locally, which needs no change.

## 16. Result per issue

| Issue | Result |
|-------|--------|
| #276 | Capability matrix, quota, mailbox lifecycle, SORT, ESEARCH, IDLE, and MODSEQ facts above. |
| #278 | No server-side thread. Header search works. Client-side threading is the only path. |
| #296 | Keyword store and removal work, `UNCHANGEDSINCE` works, mailbox lifecycle works, quota works, SPECIAL-USE is absent, `UID MOVE` works without being advertised. |

Live evidence that this probe does **not** provide: a submit from a custom-domain
alias, the behavior of a non-empty mailbox delete, the display of a flag color in
Apple Mail, and a long-lived IDLE session. The deferred items in
[decision 0007](../decisions/0007-imap-threads-and-idle.md) name each one.
