# 0018 IMAP read pool

- Status: no-go, accepted 2026-12-30.
- Issue: #443.
- Scope: the Mail read path over IMAP, `internal/mail` and
  `internal/mail/imapadapter`. No tool, no variable, and no new dependency.
  No production code and no test code ships.
- Decision owner: maintainers.

## Question

Every Mail tool call opens and closes an IMAP session. The change watcher is
the only long-lived session. Would a bounded read-only connection pool, one or
two reusable read connections per account, cut read latency without weakening
account, mailbox, scope, or cancellation isolation?

## Decision

No-go. Keep the present session-per-call model.

The offline experiment shows a large latency gain when session establishment
is slow. The isolation evidence is not stronger than that gain, and no
controlled live measure exists. The issue gate says to ship only when the
correctness and isolation evidence is stronger than the latency benefit. It is
not. Without a controlled live measure, this record chooses the present model.

## Evidence

### Method

The experiment ran at base `d6ad8d2` with the race detector.

The fixture is the in-process go-imap server of the adapter tests over
`net.Pipe`. One logical read call selects `INBOX` read-only and fetches the
summary metadata of one message. An injected dial delay of 0, 20, or 80 ms
models session establishment (connect, TLS, greeting, LOGIN). The delay is
injected, not measured on `imap.mail.me.com`. Each scenario runs 20 iterations
(6 concurrent pairs, 5 batches of 4 reads). The pool prototype holds at most
one or two idle sessions, probes an idle session with NOOP on checkout under
the caller's context, and discards a session that fails the probe or the read.
Pool sessions live under a pool context, not under one call's context.

### Figures

p50 and p95 are per logical read call, in milliseconds. Allocations are per
read call. One run is tabulated. A second run kept the same ordering. Figures
dominated by the injected delay moved under 5 percent between runs. Figures
near 1 ms moved up to 80 percent on this loaded host, so treat them as
ordering evidence, not as absolute numbers.

Delay 0 ms:

| Scenario | p50 | p95 | Allocations per read |
|-----------|-----|-----|----------------------|
| Per-call session (present) | 3.22 | 6.17 | 677 |
| Pool of one, warm | 1.78 | 2.56 | 504 |
| Pool of two, sequential | 1.57 | 1.95 | 501 |
| Per-call, two concurrent calls | 1.36 | 1.49 | 669 |
| Pool of two, two concurrent calls | 0.87 | 0.97 | 512 |
| Batch of 4 reads in one session | 1.76 | 1.91 | 529 |

Delay 20 ms:

| Scenario | p50 | p95 | Allocations per read |
|-----------|-----|-----|----------------------|
| Per-call session (present) | 23.22 | 25.74 | 667 |
| Pool of one, warm | 2.03 | 2.87 | 500 |
| Pool of two, sequential | 1.96 | 3.55 | 500 |
| Per-call, two concurrent calls | 14.60 | 17.70 | 667 |
| Pool of two, two concurrent calls | 1.43 | 1.88 | 512 |
| Batch of 4 reads in one session | 7.08 | 8.06 | 529 |

Delay 80 ms:

| Scenario | p50 | p95 | Allocations per read |
|-----------|-----|-----|----------------------|
| Per-call session (present) | 83.51 | 97.67 | 665 |
| Pool of one, warm | 1.84 | 5.01 | 504 |
| Pool of two, sequential | 2.31 | 9.98 | 501 |
| Per-call, two concurrent calls | 48.36 | 53.34 | 671 |
| Pool of two, two concurrent calls | 1.94 | 3.53 | 511 |
| Batch of 4 reads in one session | 22.81 | 24.29 | 531 |

Reading of the figures:

- A warm pool removes the establishment delay from every later call. At 80 ms
  the p50 drops from 83.51 ms to 1.84 ms.
- A pool of two gains nothing over a pool of one for sequential calls. Its
  only gain appears under concurrency, where the isolation risk is highest.
- A batch of related reads in one session captures part of the gain with no
  cross-call state. At 80 ms it reaches 22.81 ms per read against 83.51 ms
  per-call, because one establishment serves four reads.
- Allocations drop about 25 percent with a pool (677 to 504 per read). The
  batch path stays near the pool figure.

### Behavior on a server close, a drop, and cancellation

- Idle session closed by the server, as a network drop and as a BYE: the NOOP
  probe fails on checkout, the pool discards the session, establishes a new
  one, and the read succeeds. Established 2, discarded 1.
- Session closed while checked out: the read fails. The caller must discard
  the session; the next checkout recovers on a fresh session. On the
  `net.Pipe` fixture the drop reads `io.ErrClosedPipe` and classifies as `protocol_error`, not
  `unavailable`, because `classify` maps only `io.EOF`, `io.ErrUnexpectedEOF`,
  and `net.ErrClosed` to `unavailable`. A real TCP drop reads `io.EOF` and
  classifies as `unavailable`. This is a fixture limit, not a measured iCloud
  behavior.
- The creating context ends: the session connection closes and the next read
  fails as `unavailable`. A checkout with a canceled context establishes nothing.
- Inbound budget: a session keeps one cumulative 4 MiB inbound budget
  (`maxSessionBytes` in `guard.go`). Driven to 4,194,304 cumulative bytes, the
  next read on the pooled session fails as `too_large`. The per-call
  model starts each call with a fresh budget.

### Isolation model a go would require

A pool must prove each item below with tests stronger than the latency gain.
The present model gets most of them by construction, because one call owns one
session from dial to close.

- Account and credentials: no sharing across accounts. The present service
  holds one Mail address per client, and each session authenticates with it.
  A pool key must include the account and the credential identity.
- Permission and scope: no sharing across permissions or resource scopes. The
  read gate and the scope limits apply per call today. A pooled session would
  carry the authority of every call that used it, so the pool key must include
  the permission and scope state, or every checkout must re-check them.
- Mailbox state: SELECT and EXAMINE state persists on a session. A pooled
  session that served mailbox A can leak that selected state to a call that
  expects mailbox B. Every checkout must re-select, and a read-only pool must
  never serve a call that needs read-write state.
- Flags: a FETCH of body data without PEEK sets `\Seen`. The adapter fetches
  body data with PEEK only. On a per-call session a flag bug stays inside one
  call. On a pooled session it persists across calls and mailboxes.
- Cancellation and deadlines: `newSession` ties the connection lifetime to the
  creating context, and `deadlineConn` clamps every later deadline to the
  creation deadline. A pool that creates sessions under one call's context
  loses them when that call ends. A pool that uses its own context changes
  what canceling a call means, and a session created under an earlier
  deadline cannot serve a later call beyond that deadline. Both directions
  need new code and new tests.
- Inbound budget: the cumulative 4 MiB guard would have to reset on every
  checkout. That changes what the guard bounds and needs its own evidence.
- Retry: a Mail read retries once on `unavailable`, and each attempt dials a
  fresh session today. On a pool the retry re-checks out, so correctness
  depends on every error path discarding the dead session. One missed path
  returns a dead session to the pool and fails the next caller.
- Watcher and mutations: the IDLE watcher and the mutation sessions must stay
  separate from the read pool. The present model separates them by
  construction.

## Options

| Option | Result | Decision |
|--------|--------|----------|
| A. Keep the session-per-call model | Correctness and isolation hold by construction. Read latency pays establishment on every call. | Go (keep) |
| B. Bounded read pool of one or two | Large offline latency gain at 20 and 80 ms. Isolation costs need new code in cancellation, budgets, mailbox state, and error paths. No controlled live measure exists. | No-go now |
| C. Batch related reads inside one logical operation | Captures part of the gain (22.81 ms per read at 80 ms) with the session inside one operation, so per-call cancellation and budget semantics stay. Not measured on a live account. | Defer, possible follow-up issue |
| D. Singleflight on session establishment only | Not measured. It cannot help sequential calls, and concurrent calls already pay establishment in parallel. | No-go |

## Reopening conditions

Reopen this record when all of these are true:

1. A controlled live measure on `imap.mail.me.com`, run with the owner's
   approval, shows that session establishment dominates Mail read latency.
2. A pool design keeps per-call cancellation, a per-checkout inbound budget,
   mailbox state reset, and watcher and mutation separation, and proves each
   with tests.
3. Live evidence covers reconnect and server-initiated close behavior,
   including the error classification a real drop produces.
4. The isolation evidence is stronger than the measured latency gain.

## Consequences

- The Mail read path keeps one session per call. No production code changes.
- The measurement harness is not kept in the repository: it tests a design that
  was not accepted. The method above is enough to build it again.
- Batching related reads inside one logical operation remains a candidate
  follow-up. It needs its own issue and its own live measure.
