# 0015 go-imap v2 stable migration

- Status: no-go for a migration now, go for a tracked plan, accepted 2026-12-20.
- Issue: #401.
- Scope: the `github.com/emersion/go-imap/v2` dependency and
  `internal/mail/imapadapter`. No tool, no variable, and no new dependency.
- Decision owner: maintainers.

## Question

The Mail domain depends on a pre-release IMAP library. When must the project
move to a stable go-imap v2 tag, and what must it check again at that time?

## Decision

No-go for a migration now: upstream has no stable v2 tag. Go for a tracked
plan. Keep `internal/mail/imapadapter` as the only production package that
imports go-imap. Move to a new beta only through a reviewed pull request that
runs the re-check list below. Move to the first stable v2 tag when the
migration triggers below are true.

## Evidence

### Upstream, read 2026-12-20

| Fact | Source |
|------|--------|
| The latest release is `v2.0.0-beta.10`, published 2026-12-11 and marked as a pre-release. Its release note is empty. | `gh api repos/emersion/go-imap/releases` |
| `v2.0.0-beta.9` was published 2026-11-14, and `v2.0.0-beta.8` on 2026-02-07. Ten v2 betas exist since `v2.0.0-beta.1` on 2024-02-07. | Same query |
| No `v2.0.0` tag exists. The tag list shows only `v2.0.0-beta.*` and `v2.0.0-alpha.*` for v2. | `gh api repos/emersion/go-imap/tags` |
| The six commits from beta.9 to beta.10 harden the `imapwire` decoder and the `imapserver` command line. One is "imapwire: refuse to decode after an error". | `gh api repos/emersion/go-imap/compare/v2.0.0-beta.9...v2.0.0-beta.10` |
| The `v2` milestone has 4 open and 13 closed issues. Open items include #491 "v2: client status" and #498 "v2: server status". | `gh api repos/emersion/go-imap/milestones` |
| #491 keeps open client API items, for example "Drop `Command` because it's not extensible" and "Ignore responses that don't make sense given the connection state". | https://github.com/emersion/go-imap/issues/491 |
| #82 "Support CONDSTORE" is open. | https://github.com/emersion/go-imap/issues/82 |
| #808 "imapclient: a capability list that starts with "(" makes readCapabilities loop forever" is open, created 2026-12-19. | https://github.com/emersion/go-imap/issues/808 |
| The default branch `v2` has a commit after beta.10: "imapclient: stop at CRLF in resp-text-code read fallback" (2026-12-11). | `gh api repos/emersion/go-imap/commits` |

The project does not know a date for a stable release. Upstream publishes none.

### This repository, at c9cf4c8

| Fact | Source |
|------|--------|
| The module requires `github.com/emersion/go-imap/v2 v2.0.0-beta.9`. | `go.mod` |
| Only three production files import go-imap: `session.go`, `idle.go`, and `condstore.go`, all in `internal/mail/imapadapter`. | `grep -rln emersion/go-imap --include='*.go' . \| grep -v _test.go` |
| One test outside the adapter imports `imapserver` and `imapmemserver` as an offline fixture. | `internal/mail/attachments_protocol_test.go` |
| No guard rejects a go-imap import outside the adapter. The production policy guard names the package only for EXPUNGE and option rules. | `scripts/guards/production_policy_guard.go.txt` |
| beta.9 discards a tagged OK response code. The adapter reads the tagged status of its own STORE through the inbound guard. | `internal/mail/imapadapter/condstore.go`, `storeObservation` |
| The CONDSTORE wire tests use a scripted server, because the go-imap server cannot write a tagged `MODIFIED` code. | `internal/mail/imapadapter/condstore_wire_test.go`, `scriptedIMAP` |
| The adapter restores the greeting status that go-imap can drop after a BYE, NO, or BAD greeting. | `internal/mail/imapadapter/session.go`, `greetingError` |
| Dependabot checks Go modules weekly. The auto-merge job never merges a pre-release update, beta to beta included. | `.github/dependabot.yml`, `.github/workflows/dependabot-auto-merge.yml` step "Classify the update" |
| The beta.8 to beta.9 update came through Dependabot pull request #231, merged by hand. | `gh pr list -R ThomasCrouzet/icloud-mcp --search go-imap` |
| CI and the fuzz workflow run the adapter fuzz targets. | `.github/workflows/ci.yml`, `.github/workflows/fuzz.yml` |

## Options

| Option | Result | Decision |
|--------|--------|----------|
| A. Stay on beta.9 and do nothing | Misses decoder fixes, such as the beta.10 `imapwire` hardening. | No-go |
| B. Track betas through reviewed pull requests, and move to stable when it exists | Keeps fixes current. Each update runs the re-check list. | Go |
| C. Fork or vendor go-imap | Adds a maintenance burden and hides upstream fixes. | No-go |
| D. Replace go-imap with another IMAP library | Rewrites the adapter and all wire tests. No evidence shows a better library. | No-go |
| E. Pin a commit of the `v2` branch | A pseudo-version is less reviewed than a tag. | No-go |

## Migration triggers

Open the migration pull request when one of these is true:

1. Upstream publishes a `v2.0.0` tag or a later stable v2 tag.
2. A go-imap advisory or a Go vulnerability database entry affects the
   version in `go.mod`. `govulncheck` in CI reports it.
3. A beta fixes a behavior that the adapter works around, for example a
   readable tagged response code or a CONDSTORE API (#82 upstream).
4. Dependabot opens a pull request for a new go-imap version.

## Re-check list

Run each item on the update branch. Record the result in the pull request.

1. Tagged status: check whether the client now exposes the tagged OK response
   code. Keep the guard observation until a test proves the API value. Run the
   `TestConditionalStore` and `TestStoreObservation` tests.
2. CONDSTORE: `set_message_flags` must still fail closed as `protocol_error`
   when the proof is incomplete. It must never claim `concurrent_modification`
   without the tagged `MODIFIED` code.
3. Protocol guards: run `TestProtocolGuardLimitsDepthListsAndLiteralSize`, the
   `FuzzIMAPInboundGuard` target, and the BODYSTRUCTURE flatten tests. The
   guard limits in [Mail compatibility](../mail-compatibility.md#imap-decode-limits)
   must not change.
4. Greeting: run the `TestNewSessionClassifiesRefusedGreeting` and
   `TestGreetingRefusal` tests. Remove `greetingError` only when go-imap keeps
   the status on every branch.
5. Unsafe commands: the production policy guard must still reject plain
   EXPUNGE and a non-scalar UID EXPUNGE. Check renamed API symbols.
6. IDLE and polling: run the `TestIdleWatch` tests.
7. Capabilities: confirm that a malformed capability list cannot stall the
   session (upstream #808). The 25 s tool deadline must still stop it.
8. Benchmarks: run `TestIMAPWireBenchmarkScenario` through
   `scripts/benchmark_baseline.py`.
9. Evidence: record the new go-imap version and the check date in
   [Mail compatibility](../mail-compatibility.md#imap-decode-limits). Update
   the dependency table in
   [Architecture](../architecture.md#direct-dependencies).

## Reopening conditions

Reopen this record when upstream publishes a stable v2 tag, when upstream
stops maintenance of v2, or when a security advisory affects go-imap v2.

## Consequences

- The adapter stays the only production package that knows go-imap.
- No pre-release update merges without a human review.
- The stable migration updates the compatibility evidence in the same pull
  request.
