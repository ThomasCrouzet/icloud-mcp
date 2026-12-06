# 0007 IMAP threads, IDLE, and incremental sync

- Status: research decision, accepted 2026-12-05.
- Issues: #276, #278, #296. Follow-ups: #279.
- Scope: Mail IMAP only, on the fixed `imap.mail.me.com:993` destination. No new
  credential, host, or product variable.
- Decision owner: maintainers.

## Decision

| Capability | Decision | Decisive evidence |
|------------|----------|-------------------|
| A. Server-side threads (`THREAD=REFERENCES`, `THREAD=ORDEREDSUBJECT`) | No-go | Neither capability is advertised and both commands return `BAD` (probe 0005 section 14). |
| B. Client-side threading (`get_thread`) | Go, bounded | `UID SEARCH HEADER` answers a direct lookup (probe 0005 section 14). Envelope and header fetches already exist. |
| C. IDLE for a change watcher | Go for a future watcher, with limits | `IDLE` returns a continuation (probe 0005 section 9). The open duration, cross-client events, and server close are unmeasured. #279 owns the work and this decision implements none of it. |
| D. CONDSTORE incremental sync across sessions | Deferred | A second session saw no `HIGHESTMODSEQ` and no per-message `MODSEQ` (probe 0005 section 12), so cross-session stability is unproven. |
| E. Unadvertised `UID MOVE` | No-go | The server accepts `UID MOVE`, but RFC 9051 section 6.1.1 forbids an unadvertised extension (probe 0005 section 13). |
| F. SPECIAL-USE mailbox roles | No-go, stay fail-closed | Both `LIST` forms return `BAD` (probe 0005 section 6). |

The evidence is in
[the probe record](../research/0005-icloud-imap-probe-20261205.md). This record
changes no production code by itself. The Mail compatibility page documents each
choice for an operator.

## A. Server-side threads: no-go

The server advertises neither `THREAD=REFERENCES` nor `THREAD=ORDEREDSUBJECT`,
and both commands return `BAD`. Even if the commands had worked,
`THREAD=ORDEREDSUBJECT` groups by subject only, which merges unrelated messages
that share a subject. A client must not send a command that the server did not
advertise. Server-side threading has no path on this service.

### Re-entry conditions

- `CAPABILITY` advertises `THREAD=REFERENCES`, and
- `UID THREAD REFERENCES` returns threads on a test mailbox with a known chain,
  and
- a bounded fallback stays for a server that stops advertising it.

## B. Client-side threading: go

`get_thread` builds the conversation locally from the `Message-ID`,
`References`, and `In-Reply-To` headers with the RFC 5256 references algorithm.
It reads with `EXAMINE` and `BODY.PEEK`, so it keeps the read state. It searches
only the source mailbox and, when a role exists and the scope allows it, the
Sent mailbox.

Limits are part of the decision, not an implementation detail:

| Resource | Limit |
|----------|-------|
| Mailboxes per call | 2 (source, and Sent when resolved and scoped) |
| Messages per thread | 50 |
| Expanded message identifiers per call | 6 |
| Header searches per call | 12 |
| Search windows per header search | 4 windows of 5,000 UIDs |

A thread that hits a limit returns `truncated: true` and that fact is visible to
the caller. A missing, malformed, or cyclic `References` chain never loops and
never fails the whole call: an unparsable identifier is ignored, a cycle stops
at the visited set, and a missing parent keeps the known ancestor as the thread
root.

### Re-entry conditions

- A live measurement of a very long chain shows that the 50-message and
  6-identifier limits cut real conversations, or
- the server starts advertising `THREAD=REFERENCES` (case A).

## C. IDLE: go for a future watcher, not now

The server accepts `IDLE` and returns a continuation. That is the only measured
fact. The probe closed the session after five seconds, saw no untagged update,
and did not test a change made by another client, a multi-minute open, or a
server-initiated close.

The current Mail session model opens one session per tool call and closes it
after the call. A watcher changes that model, so #279 owns it and this lane
implements none of it. Any watcher needs these limits before it ships:

- one IDLE session per subscribed mailbox, with a hard count,
- a fixed re-issue interval below the server timeout,
- reconnect with bounded exponential backoff and a jitter cap,
- a bounded polling fallback when IDLE fails twice,
- shutdown that closes every session before exit, with no leaked goroutine,
- a documented audit record for the session lifecycle.

### Re-entry conditions

- a measured open duration and a measured server close,
- a measured untagged `EXISTS`, `EXPUNGE`, or `FETCH` for a change made by
  another client,
- an MCP host that supports resource subscriptions, with a recorded version.

## D. CONDSTORE incremental sync: deferred

`UNCHANGEDSINCE` is enforced inside one session, which the flag mutation path
already uses: the server answered `MODIFIED` for a stale guard (probe 0005
section 12). Incremental sync needs different facts. In the second session,
`SELECT` returned no `HIGHESTMODSEQ` and `FETCH` returned no per-message
`MODSEQ`, so this client cannot prove that a MODSEQ from one connection
describes the same mailbox state in another connection. `ENABLE CONDSTORE
QRESYNC` also returned an empty `ENABLED` list, so the server did not confirm
that the extensions were switched on.

A sync token that is not comparable across sessions would silently miss a
change. That is worse than a bounded rescan, so Mail keeps page-level reads and
UIDVALIDITY checks.

### Re-entry conditions

- `SELECT` returns the same non-zero `HIGHESTMODSEQ` in two sessions, and
- `FETCH (MODSEQ)` returns the same per-message value in both sessions, and
- a measured `VANISHED` or `FETCH` replay after `ENABLE QRESYNC` matches a change
  made by another client.

## E. Unadvertised `UID MOVE`: no-go

The server accepts `UID MOVE` and returns `COPYUID` although `MOVE` is not
advertised. The client keeps its current rule: it uses native `UID MOVE` only
when the server advertises `MOVE`, and otherwise uses `UID COPY`, `+FLAGS
\Deleted`, and `UID EXPUNGE` for that UID. RFC 9051 section 6.1.1 forbids the
unadvertised command, and the copy plus expunge path is already guarded, tested,
and never retried.

### Re-entry condition

- `CAPABILITY` advertises `MOVE`, which the existing code then uses with no
  further change.

## F. SPECIAL-USE: no-go

The server returns `BAD` for both LIST forms that request roles, and no LIST
response carried a role. Mailbox purpose therefore stays unknown to the client.
Two consequences are permanent until the server changes:

- A destructive tool never infers a role from a name. `trash_message` and
  `archive_sent` require exactly one selectable mailbox with the role attribute
  and fail closed without it.
- Mailbox lifecycle tools protect a closed list of system mailbox names instead,
  because a rename or a delete of a real system mailbox is destructive and
  irreversible. The list is a fail-closed safety net, not a role inference.

### Re-entry condition

- `LIST` returns `\Sent`, `\Drafts`, `\Trash`, `\Junk`, and `\Archive`
  attributes, which restores role-based discovery.
