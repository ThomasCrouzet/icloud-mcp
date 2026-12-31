# 0019 Bounded metadata cache: measured no-go

- Status: decided 2026-12-30. No-go for implementation now.
- Issues: #438.
- Scope: one offline measurement. No production code and no test code ships.
- Decision owner: maintainers.

## Decision

| Question | Answer | Decisive evidence |
|----------|--------|-------------------|
| Ship a bounded, memory-only cache for collection metadata now | No-go | The measured win sits in the median. The p95 that the issue asks for does not move at the measured hit ratio. |
| Cache the address-book list | Not needed | `list_address_books` already makes zero requests after discovery. The Contacts client keeps discovery state for the process lifetime. |
| Revisit later | Yes, under the re-entry conditions below | Only a hit ratio of 0.95 or higher moves p95. Offline figures cannot show that ratio for real agents. |

## What the issue asked

Issue #438 asks for a measured experiment on a bounded, memory-only cache for
stable collection metadata: the calendar list, address books, contact groups,
and the mailbox list. The issue names a TTL of 30 to 60 seconds, a cache key
that includes account, registration, permissions, and scopes, invalidation
after a relevant mutation, strict entry and byte bounds, and a fallback to the
uncached path on any uncertainty. It asks for hit ratio, p95 latency, and
avoided network requests before a ship decision, and it gates any release
claim on live evidence.

## Method

The experiment runs the real domain clients against fake transports. Each fake
injects a fixed delay of 20 ms per round trip and counts requests. A fake
clock drives the TTL decisions, so the scripted sequence is deterministic
while the injected delay stays real. The script is one realistic agent
session: nine listing calls over 127 simulated seconds, at offsets 0, 2, 5,
30, 61, 63, 90, 125, and 127 seconds. The agent resolves collection paths,
re-checks them, and returns after the TTL has expired twice. The candidate
cache was a prototype for the measurement. It has a 60-second TTL, an entry cap, a
byte cap, eviction of the entry that expires first, and a key that binds
account, registration, permissions, scopes, and collection kind.

Allocation figures come from Go benchmarks with a zero-delay transport. The
Contacts and Mail benchmarks set their read limiter to infinite, so the
measurement covers the request path and not the production limiter budget.
The latency figures come from the test runs with the injected delay. All
figures vary with host load; the direction is stable across runs.

## Figures

Each row is one warm listing call. A miss pays the full authoritative path. A
hit pays a map lookup and a slice copy.

| Domain | Cold start | Warm miss | Hit ratio | Avoided requests | p50 cached | p50 uncached | p95 cached | p95 uncached | Allocs uncached | Allocs hit |
|--------|-----------|-----------|-----------|------------------|------------|--------------|------------|--------------|-----------------|------------|
| Calendars | 3 requests | 1 PROPFIND | 0.667 | 6 of 9 | 6.1 us | 26.4 ms | 24.7 ms | 31.2 ms | 631/op, 36.9 KB | 1/op, 384 B |
| Contact groups | 4 requests | 1 REPORT per book | 0.667 | 6 of 9 | 5.6 us | 26.5 ms | 33.6 ms | 53.5 ms | 870/op, 52.4 KB | 1/op, 144 B |
| Mailboxes | 1 session | 1 IMAP session | 0.667 | 6 of 9 sessions | 7.5 us | 42.1 ms | 42.6 ms | 47.0 ms | 17/op, 1.4 KB | 1/op, 240 B |
| Address books | 3 requests | 0 requests | n/a | n/a | n/a | n/a | n/a | n/a | n/a | n/a |

Notes on each row:

- Calendars: the cold start is two discovery PROPFINDs plus the first listing.
  Discovery stays cached in the client, so every later miss costs one PROPFIND
  on the calendar home set.
- Contact groups: the cold start is three discovery PROPFINDs plus one REPORT.
  Each later miss costs one REPORT per address book. The Contacts read limiter
  reserves and waits (60 per minute, burst 10), so back-to-back calls beyond
  the burst queue about one second each. A real agent spaces its calls by
  model thinking time, so the headline figures use a fresh limiter.
- Mailboxes: one miss opens a fresh IMAP session (dial, login, LIST, close).
  The fake counts two round trips per session, one in the dial and one in
  LIST. A real session needs more (connect, TLS handshake, LOGIN, LIST,
  LOGOUT), so the real win per avoided session is larger than the table shows.
  The fake session also bypasses the IMAP wire protocol, so its allocation
  figure understates the real session cost. The round-trip count is the honest
  metric for Mail.
- Address books: after discovery, `ListAddressBooks` copies the discovery state
  from memory. Three warm calls made zero requests in the experiment. This
  listing needs no cache.

### What the figures say about p95

The script has nine calls and a hit ratio of 0.667, so three samples are
misses. The p95 of nine samples is the maximum, and the maximum is a miss in
both the cached and the uncached run. The tail is the miss path either way, so
p95 does not improve beyond run-to-run variance. The median improves by three
to four orders of magnitude on hits. p95 moves only when the hit ratio reaches
0.95 or higher, because then at most one sample in twenty is a miss. A
30-to-60-second TTL cannot promise that ratio for an intermittent agent.

## Threat model

- Cross-account reuse. One process serves one iCloud account today; the
  account is boot configuration on a stdio server. The key still binds the
  account, so a future multi-account process cannot leak across accounts.
- Cross-registration reuse. Registrations scope idempotency today. The key
  binds the registration, so entries never cross registrations.
- Cross-permission and cross-scope reuse. This is the core risk of the issue.
  Cached data must never make an out-of-scope resource visible. The key binds
  the granted permissions and the resource scopes, so an entry written under a
  broad scope is invisible to a narrower one. The experiment asserts isolation
  on all four key dimensions in each domain.
- Stale data after an out-of-band change. A user creates, renames, or deletes a
  collection on another device. The cache serves the stale list for up to the
  TTL. A call that resolves a name from the stale list then fails or
  misroutes. The existing validation (opaque hrefs, per-domain destination
  checks, strong conditional writes) turns most of these cases into classified
  errors, not silent corruption. The failure mode still changes from slow to
  failed.
- Unbounded memory. Strict entry and byte bounds bound the cache. The entry
  that expires first is evicted. An entry over the byte bound is refused, and
  the call falls back to the authoritative path.
- Cache failure. Any cache error or expiry falls back to the authoritative
  service. The cache is never authoritative.
- Content exposure. No event, message, contact-card, file, or photo content
  enters the cache. Collection metadata only: names, paths, identifiers, and
  counts.
- Persistence. Memory only. No disk write, which keeps the no-file-write
  invariant of the server.
- Audit. Reads are not audited today, and a cache hit changes no mutation
  audit. Mutations keep their `resourceToken` audits.

## Cache key

The key is the tuple (account, registration, permissions, scopes, kind). The
experiment joins the parts with a separator; a later implementation can hash
the canonical serialization. Within one process these values are boot-fixed
constants today, so the key is constant per process. The dimensions matter
when the server ever serves more than one account, registration, or scope set,
and they cost nothing now.

## Staleness

The measured TTL is 60 seconds, inside the 30-to-60-second range of the issue.
The maximum staleness window equals the TTL. Expiry is a miss: the entry is
dropped under the lock and the call falls back to the authoritative service.
No entry is served past its TTL.

## Invalidation

The experiment invalidates by collection kind: one call drops every entry of
that kind across all keys. A later implementation needs these hooks:

- Calendar collection create and delete drop the calendar-list entries.
- Contact group create, update, and delete drop the group-list entries.
- Mailbox create, rename, and delete drop the mailbox-list entries.
- Watcher change notifications (ADR 0010) drop the entries of the changed
  collection where the watcher is enabled.

Event, message, and contact-card writes do not change the collection lists.
They must not invalidate them; that would only add misses.

## Why no-go

1. The issue asks for p95 before deciding. At the measured hit ratio of 0.667
   on a realistic script, p95 does not improve: the tail is the miss path in
   both runs. Only a hit ratio of 0.95 or higher moves p95, and a 30-to-60-second
   TTL cannot promise that ratio for intermittent agents.
2. One of the four targeted listings needs no cache. `list_address_books`
   already makes zero requests after discovery.
3. The win that remains is median latency and avoided requests. Avoided
   requests relieve the local read limiters (Contacts 60 per minute, Mail 60
   per minute with burst 10) and iCloud, but agents spend model thinking time
   between calls, so median tool latency is rarely the bottleneck.
4. The cost is a staleness window up to the TTL on name-to-path resolution,
   plus new invalidation hooks in three domains. Each missed hook extends
   staleness silently.
5. The issue gates any release claim on live evidence. No offline figure can
   clear that gate.

## Re-entry conditions

Revisit the decision only when new evidence appears:

- Live traces of real agent sessions show that listing calls are a measurable
  share of tool latency and that the hit ratio reaches 0.95 or higher, for
  example in long polling loops. Without that ratio, p95 does not move.
- If that evidence appears, start with the mailbox list only. It changes least
  often and costs the most per call, one full IMAP session.
- Any implementation keeps these constraints: memory only; TTL of 30 to 60
  seconds; a key that binds account, registration, permissions, scopes, and
  kind; strict entry and byte bounds with eviction; invalidation on every
  collection lifecycle mutation and on watcher notifications where enabled;
  fallback to the authoritative path on any cache error or expiry; no event,
  message, contact-card, file, or photo content; the isolation, bounds,
  expiry, and invalidation tests; and live
  evidence recorded before any release claim.

## Consequences

- No production code changes. The cache does not ship.
- The measurement harness is not kept in the repository: it tests a design that
  was not accepted, and it adds real delays to the test run. The method above
  is enough to build it again.
- The figures in this record are the answer to issue #438. The issue stays
  open for the live-evidence path, or the maintainers close it with this
  record as the decision.
