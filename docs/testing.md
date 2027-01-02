# Testing

This page lists the local checks, the CI jobs, the protocol evidence, and the
release verification steps. For the contribution rules, see
[CONTRIBUTING.md](../CONTRIBUTING.md).

## Commands

`make lint` uses golangci-lint v2.15.0 and supports Go 1.27.3.
The linter requires Go 1.26 or newer to build. With an older host toolchain,
Go can download a compatible version when automatic toolchain selection is enabled.
The CI lint step uses Go 1.27.3. Other CI checks and release builds use Go 1.27.5.

Run the complete local gates:

```bash
GOMAXPROCS=2 GOFLAGS=-p=1 make test # go test ./... -race -cover
GOMAXPROCS=2 GOFLAGS=-p=1 make lint # go vet plus pinned golangci-lint
GOMAXPROCS=2 GOFLAGS=-p=1 make build # host-toolchain development binary
make release VERSION=v1.2.3 # packaged linux/arm64 in pinned Go 1.27.5 container
```

Useful focused commands for the unified domains:

```bash
go test ./internal/config ./cmd/icloud-mcp -race -count=1
go test ./internal/contacts -race -count=1
go test ./internal/mail/... -race -count=1
go test ./internal/mcptools ./internal/security -race -count=1
go test ./... -race -shuffle=on -count=10
```

Run one test or package while iterating:

```bash
go test ./internal/contacts -run TestClient -race -v
go test ./internal/mail/... -run TestService -race -v
go test ./internal/mcptools -run TestRegister -race -v
go test ./internal/icloud -run TestExpandOccurrences -race -v
```

Each parser and security package must have native fuzz targets:

| Package | Targets |
|---------|---------|
| `./internal/icloud` | `FuzzValidateCalendarPath`, `FuzzValidateUID`, `FuzzParseDateTime`, `FuzzValidateRRULE`, `FuzzRedactLikeEventRoundTrip`, `FuzzExpandOccurrences`, `FuzzResolveDAVHref`, `FuzzParseCalendarObject`, `FuzzDecodeReportMultiStatus` |
| `./internal/security` | `FuzzRedactor`, `FuzzRedactingWriter`, `FuzzIsICloudHost` |
| `./internal/contacts` | `FuzzContactsDAVXML`, `FuzzStrictVCardDecode` |
| `./internal/mail` | `FuzzParseRecipientPolicy`, `FuzzDecodePlainBody`, `FuzzParsePartID`, `FuzzDecodeTransferEncoding`, `FuzzDocxText`, `FuzzOutboundFilename`, `FuzzHTMLToText` |
| `./internal/mail/imapadapter` | `FuzzIMAPInboundGuard`, `FuzzCompactUIDSetExpansion`, `FuzzStoreObservation` |
| `./internal/watch` | `FuzzWatchParseURI` |
| `./internal/reminders` | `FuzzReminderAlarmsJSON`, `FuzzReminderRecurrenceJSON` |

Use the CI discovery loop to run every target of these packages:

```bash
for package in ./internal/icloud ./internal/security ./internal/contacts ./internal/mail ./internal/mail/imapadapter \
  ./internal/watch ./internal/reminders; do
  for target in $(go test "$package" -list '^Fuzz' | awk '/^Fuzz[[:alnum:]_]+$/ { print }'); do
    go test "$package" -run=^$ -fuzz="^${target}$" -fuzztime=10s
  done
done
```

## Test layers

| Layer | Location | Coverage |
|-------|----------|----------|
| Configuration | `internal/config`, `cmd/icloud-mcp` | strict booleans, all capability combinations, child-gate errors, file secrets, Mail fallback, recipient policy, optional client construction |
| Calendar unit/fake DAV | `internal/icloud` | discovery, REPORT, iCalendar, recurrence work budgets, free slots, conditional PUT/DELETE, read-only retries, ambiguous mutation outcomes, limits |
| Contacts fake CardDAV | `internal/contacts` | Lazy discovery, redirects/hrefs, and XML/vCard bounds.<br>Server prefilter, combined local search, phone all-card path, vCard 3.0/4.0, ETag CRUD, and outcome classification. |
| IMAP adapter | `internal/mail/imapadapter` | fresh login sessions, username fallback, protocol guard, BODYSTRUCTURE, PEEK, MOVE/UIDPLUS commands |
| Mail service/fake sessions | `internal/mail` | UIDVALIDITY, UID-window search, MIME output, flag/move/trash safety, SMTP recipient and failure matrices |
| MCP contract | `internal/mcptools` | schemas, handlers, exact registration counts, capability manifest, audit/error/redaction paths |
| Security | `internal/security` | all four destination policies, ports/TLS, dial-before-DNS rejection, encoded secret variants, audit tokens |
| MCP in-process | `internal/mcptools` | Protocol dispatch, stateful idempotency fixtures, real Calendar client with synthetic TLS DAV, capabilities, panic redaction |
| Executable protocol | `scripts/protocol_evidence.py`, `cmd/icloud-mcp/protocol_fixture_test.go` | Shared startup, discovery, bounded stdio, registration, cancellation, domain failure isolation, shutdown |
| Integration | root `integration_test.go`, build tag `integration` | real iCloud Calendar reads, opt-in Contacts reads/CRUD, explicitly gated Mail reads/mutation/self-send with exact fixture cleanup, local validation/free slots |

Handlers run concurrently. Thus, test all domain and MCP packages with `-race`.
Test values at each exact limit and one unit above it. This rule applies to DAV
bodies, vCards, IMAP session data, MIME sections, SMTP messages, and serialized
results.

These tests also cover the 1 MiB stdio frame and 64 KiB reflected-error limit.
They cover the 256 KiB Calendar and MCP result limit. They also cover the 1 MiB
SMTP inbound limit. Parser tests cover XML, IMAP, and MIME depth and item limits.
Recurrence tests cover per-series and total work limits.

## Repeatable protocol evidence

Use Python 3.9 or newer and the project Go toolchain.
Select a new output directory outside the repository:

```bash
make protocol-evidence EVIDENCE_DIR=/absolute/external/path/icloud-protocol-run
```

The runner limits Go to two processors and one build job. It executes each
scenario in sequence. It does not inherit product credentials or proxy settings.
All identities, passwords, and remote content are synthetic.

The runner compiles the `cmd/icloud-mcp` test executable with race detection and
coverage. Its test-only entry point supplies synthetic domain transports.
The executable uses the product configuration loader, discovery, lifecycle,
registration, middleware, and bounded stdio code. It is not the release binary.
Production endpoint policies remain fixed; fixture switches exist only in tests.

Executable scenarios check:

- Initialization from a split input frame and the exact capability manifest.
- Default, read-only, full, and Mail-read-only tool inventories.
- Direct calls to absent mutation tools, which must return protocol errors.
- Contacts authentication and malformed XML failures through the real client.
- IMAP authentication and malformed greeting failures through the real adapter.
- Calendar reads and unchanged capabilities after repeated optional-domain failures.
- Request cancellation, followed by a successful Calendar read.
- Frames at 1 MiB and one byte above it. Oversized input must not reach dispatch.
- Clean EOF and SIGTERM shutdown, including a Calendar request in progress.

Calendar and Contacts fixture transports return in-memory DAV responses.
The IMAP fixture uses an in-memory connection. These scenarios do not test live
iCloud access or production TLS connections.

The same run executes `TestProtocol` scenarios in `internal/mcptools`:

- Stateful update fixtures verify success, conflict, canceled waiters, ambiguous
  dispatch, concurrent callers, cache expiry, and capacity.
- Calendar scenarios use the real client with a local TLS DAV server.
  Synthetic iCalendar files combine overrides, EXDATE, DST, and all-day events.
- Exact occurrences and free slots cover 23-hour and 25-hour days.
  Limit fixtures cover truncation, iterator work, aggregate work, and materialization.
  Incomplete busy data must never produce free slots.

Each output directory contains:

| Artifact | Contents |
|----------|----------|
| `manifest.json` | Commands, revision, environment, working diff hash, source and fixture hashes, results, artifact hashes |
| `working.patch` | Tracked changes relative to the recorded revision |
| `fixtures/` | Protocol test sources, runner source, and synthetic data used by the run |
| `*.jsonl` | Executable input/output, stderr, exit status, and in-process request/result records |
| `*.coverage.out` | Per-process executable coverage |
| `executable-coverage.out` | Combined executable coverage |
| `protocol-fixture` | The compiled fixture executable |

Large input frames are recorded as a base message, padding length, and SHA-256.
This representation reconstructs the exact bytes without repeated padding in logs.
The runner saves failure metadata before it exits with a nonzero status.
It refuses an existing output directory to preserve previous evidence.

CI generates this directory on the runner and discards it after the job.
CI does not upload or archive reports on GitHub. It combines executable and Go
test coverage before it checks existing floors. The executable coverage adds
lifecycle evidence; no coverage threshold is reduced.

## Offline performance baseline

### Test timing

Record per-test durations on the pinned toolchain:

```bash
go test ./internal/mcptools -count=1 -json > /tmp/mcptools.json
go test ./internal/mcptools -race -count=1 -json > /tmp/mcptools-race.json
```

On 2026-11-08 with Go 1.26.10 on linux/amd64, the non-race package took
20.4-24.6 seconds over three runs before the change and 16.6-17.2 seconds after
it. The removed delay was `TestProtocolCalendarSelectionDiscoveryBounds`: its
11-calendar discovery case exceeded the production read burst of 10 and waited
about one second for each tool. That test asserts selection routing, not rate
limiting, so it now calls the raw fixture. `internal/icloud/middleware_test.go`
keeps the burst and refill assertions.

The contract suites (`TestContractPublishedArguments`,
`TestContractExactPublishedBoundaries`, dispatch profiles, and value-sensitive
defaults) remain the largest cost. They start fresh MCP runtimes to prove schema
refusal and optional-field behavior without state leaking between cases. The
race-only run remains about 160 seconds. Splitting or caching those runtimes
would weaken the isolation the tests provide, so they stay in the same package.

### Wall-clock bounds

CI runs the whole module under `-race` on shared runners. This slows a test
path by 2 to 10 times, so a short upper bound on elapsed time fails at random.
Do not assert that a step took less than a short time. Use one of these instead,
in this order:

1. An ordering check. Hold the slow part on a channel until the test releases
   it, or count work units or probes. A result that arrives while the slow part
   is still held proves that the code did not wait for it.
2. An injected clock that the code already accepts.
3. An upper bound of at least 10 times the nominal duration. Make the behavior
   that the test guards against slower still, for example a 30 second deadline
   against a 10 second bound, so that a regression fails by a wide margin.

A lower bound ("took at least X") is safe under load. Keep it. Never retry a
test to hide a timing failure.

`make check-docs` runs `scripts/check_test_timing.py`. It fails on an upper
bound below 2 seconds on `time.Since(...)`, `time.Now().Sub(...)`, or a
variable assigned from one of them, in a `_test.go` file. The check reads only
literal `time` durations. It does not see a bound built from a constant, such
as `grace + 300*time.Millisecond`, so review those by hand.

### MCP protocol versions

`cmd/icloud-mcp/raw_protocol_test.go` drives the production stdio loop with raw
JSON-RPC frames, without an MCP SDK client. `scripts/protocol_evidence.py` runs
the same modern probe against the extracted test binary.

| Version | Era | Status | Evidence |
|---|---|---|---|
| `2026-07-28` | Modern, stateless `_meta` per request | Verified | `server/discover`, `tools/list`, and `tools/call` without `initialize`; newest advertised version |
| `2025-11-25` | Legacy `initialize` handshake | Verified | Raw initialize, `notifications/initialized`, then `tools/list` |
| `2025-06-18`, `2025-03-26`, `2024-11-05` | Legacy | Known to the SDK, not separately exercised | No compatibility claim beyond the SDK version list |
| Unknown future version | Modern comparison | Rejected | JSON-RPC `-32022` with `data.requested` and the supported list |

`server/discover` reports the SDK's complete `ValidProtocolVersions` list,
newest first. No public HTTP endpoint exists; modern support is limited to the
stdio transport.

The benchmark suite records deterministic, offline protocol measurements. It
uses synthetic data and local fixtures only. It does not use Apple credentials,
live endpoints, or a service dependency.

Run one finite pass for correctness:

```bash
BENCH_EVIDENCE_DIR=/absolute/external/path/icloud-bench-smoke make bench-smoke
```

Record a bounded full baseline on demand:

```bash
BENCH_EVIDENCE_DIR=/absolute/external/path/icloud-bench-full make bench-full
```

Both targets call `scripts/benchmark_baseline.py` after they run the recorder
regression tests in `scripts/test_benchmark_baseline.py`. The runner needs
Python 3.9 or newer and the project Go toolchain. It refuses an evidence
directory inside the repository. Use a new directory for each run. The full
mode defaults to `-benchtime=500ms -count=3`; override it with the script
options when a stated method requires it. Neither mode defines a timing
threshold or a speedup claim.

The runner removes every inherited `ICLOUD_*` variable before it starts a child
process. It records the removed variable names, never their values. It fixes
`GOMAXPROCS=4` and Go `-p=4`. It records the revision, tree, branch, working
diff hash, untracked files, toolchain, platform, CPU, host load, and available
memory before and after the run.

Each run writes these files outside the repository:

| Artifact | Contents |
|----------|----------|
| `manifest.json` | Source, environment, commands, exits, settings, parsed samples, summary, and limitations |
| `benchmark.log` and `benchmark.err` | Raw Go benchmark output and standard error |
| `benchmarks.json` | Parsed benchmark records, including raw lines |
| `scenario-smoke.json` and `scenario-smoke.err` | `go test -json` events for the one-pass correctness scenarios |
| `scenario-events.json` | Minimal run, pass, fail, and skip events used for validation |
| `environment-before.json` and `environment-after.json` | Host and toolchain snapshots |

The complete predicate is exact. Every selected or required benchmark must
report the requested positive integer sample count. Every sample must contain
`ns/op`, `B/op`, `allocs/op`, and every required custom metric. An empty result,
a truncated count, an extra count, or a missing field on any sample is rejected.
The runner also requires all five expected scenario tests to emit `run` and
`pass` events from `go test -json`, with zero `skip` or `fail` events. A
legitimate partial benchmark selection is valid when each selected name is
complete, but it stays incomplete.

Revalidate a retained manifest without running Go:

```bash
python3 scripts/benchmark_baseline.py --check-manifest /absolute/path/manifest.json --count 3
```

### Scenario coverage

| Area | Benchmark | Fixed input | Asserted result |
|------|-----------|-------------|-----------------|
| Calendar recurrence | `BenchmarkRecurrenceExpansion` | `calendar-index-v1`, Europe/Paris, 40 daily occurrences across each 2026 DST change, and 2000 hourly occurrences | Local 09:00 is stable, offsets change, the 2000 per-series cap truncates, and a 2000-count series is complete |
| Calendar imported UID | `BenchmarkCalendarImportedUID` | One imported UID, direct `<uid>.ics` miss, plus or minus 50-year REPORT fallback | Cold uses 5 RPCs, warm discovery with a cold location cache uses 3, and a warm location cache uses 1; the internal path stays hidden |
| Calendar fan-out and free slots | `BenchmarkAvailabilityBudget` | 4 calendars with 10,000 events, 1,024 calendars, and overflow cases | Existing accepted scenario retains the 10,000-event availability budget and four-read bound |
| Calendar search and result | `BenchmarkSearchEventsSerialization` | 4 calendars with 10,000 events | 400 public results, 10,000 total, truncation, and 4 RPCs |
| Contacts | `BenchmarkContactsParseSearch2000` | `contacts-index-v1`, 2,000 sorted vCard 3.0 contacts with fixed REPORT bytes | One match of a two-word query, no scan cap, 5 cold RPCs, and 2 warm RPCs |
| Mail sparse UID | `BenchmarkMailSearchSparseUID` | `mail-pattern-v1`, 30 candidates near UID 4,000,000,000 | 20 results, truncation, one bounded 5,000-UID window, and 3 service-session calls |
| Mail service body | `BenchmarkMailGetNearLimitBody` | Service session with 204,800 bytes and 204,801 bytes | The exact limit is returned; one byte above it is omitted with `body_too_large` |
| Mail wire metadata | `BenchmarkIMAPWireMetadata` | `imap-wire-metadata-v1`, one synthetic FETCH over `net.Pipe` | One parsed message, one wire FETCH per operation, sparse UID, and curated threading headers. The reply projection gets no BODYSTRUCTURE |
| Mail wire metadata page | `BenchmarkIMAPWireMetadataPage` | `imap-wire-page-v1`, 20 messages with 40-part multipart envelopes over `net.Pipe` | One bounded summary FETCH per page, no BODYSTRUCTURE, and the recorded wire bytes and allocations of the page |

`BenchmarkSearchEventsCursorPagination` drives ten 400-row pages over a
4,000-event synthetic calendar. It reports `rpc/page`: the process-local scan
snapshot makes the first page scan once and later pages add no REPORT, so the
measured value is 0.1. The previous implementation queried every calendar on
every page, which is 1.0.

The availability collector converts each completed read batch to merged busy
intervals and then drops the event payloads. It still counts every returned
record toward the 10,000-event budget before filtering. On the fixed
`BenchmarkAvailabilityBudget/HighCardinality` fixture, `-benchmem -benchtime=1x`
reported a median of about 4.6 MB/op with full events retained and about 1.5
MB/op with intervals only. The accepted result, RPC count, and four-read bound
are unchanged.
| Mail wire body | `BenchmarkIMAPWireBodyNearLimit` | `imap-wire-metadata-v1`, one synthetic FETCH body over `net.Pipe` | 524,287 body bytes parsed through go-imap with the real adapter, and one wire FETCH per operation |
| MCP refusals | `BenchmarkSearchEventsRefusals` | 10,001 materialized events, invalid limit, synthetic 429, and 2 ms cancellation | Safe error payloads, zero RPCs for input validation, and active cancellation |
| MCP fan-out latency | `BenchmarkSearchEventsFanoutLatency` | 4 calendars with 1 ms synthetic peer latency | 4 RPCs, bounded 4-worker concurrency, and parallel elapsed time |
| MCP schema | `BenchmarkMCPToolSchema` | `search_events` input and output schema | A non-empty serialized schema with declared properties |

The ordinary test scenarios `TestCalendarBenchmarkScenarios`,
`TestContactsBenchmarkScenarios`, `TestMailBenchmarkScenarios`,
`TestIMAPWireBenchmarkScenario`, and `TestMCPBenchmarkScenarios` run under
normal test discovery. They execute each fixture once and keep every business
and refusal assertion. The Mail search scenario runs two operations. The
recorder requires the five `go test -json` pass events. The scenarios prove
execution, not statistical stability.

### Metrics and limits

`ns/op` is the measured end-to-end elapsed time per operation after the stated
setup exclusion. `B/op` and `allocs/op` are Go allocation totals per operation.
They are not retained live heap. Custom metrics name RPCs, fixture sizes,
concurrency bounds, injected latency, truncation, and refusals.

`child_peak_rss_kib` is the maximum resident set size of the waited child
process tree. It is a process-level indicator. It cannot establish sampled Go
heap, retained record budgets, or allocation totals. Retained budgets are code
limits and appear as fixture metrics: 2,000 occurrences per series, 10,000
materialized events, 400 public search results, 2,000 scanned contacts, 100,000
per-series recurrence steps, 250,000 aggregate recurrence steps, 204,800 body
bytes, and 524,288 wire body bytes.

RPCs count protocol commands sent by the scenario. Calendar and Contacts metrics
count synthetic DAV HTTP requests. MCP metrics count backend search calls, not
transport frames. Mail `service-call/op` counts calls on the service test
session. Mail `wire-rpc/op` counts actual IMAP FETCH commands parsed through the
synthetic go-imap server and client. Mail session close commands are excluded.

The Mail wire fixture sends synthetic FETCH responses through `net.Pipe` and
parses them with the real go-imap client and adapter conversion. It has two
levels: metadata and curated headers, and a 524,287-byte body fetch with MIME
header parsing. The body benchmark starts each measured fetch with a fresh
4 MiB inbound session budget. It keeps the production limit and payload and
does not change the sampling method. The service body benchmarks remain
separate. The wire fixture does not cover every live IMAP server behavior, a
live mailbox, or Apple interoperability.

The Mail throughput benchmarks set the local read limiter to infinite for the
measurement fixture. They measure per-operation work, not the 60-per-minute
product gate. Existing Mail tests assert that the 11th burst read is rate
limited, and the MCP refusal benchmark covers a synthetic rate-limit response.

The suite covers cold and warm discovery for Calendar imported UID and Contacts.
Calendar fan-out is parallel with at most four workers. Mail search windows and
Contacts book scans are sequential. Synthetic latency, errors, rate-limit
responses, cancellation, and resource refusals are explicit benchmark cases.

Host load, CPU frequency scaling, and background work can move wall-clock
numbers. Compare only runs from the same host with the same method. The suite
does not publish a percentage claim without a separate before-and-after
experiment.

## Manifest-driven MCP contracts

Run the offline contract layer with the existing Go test runner:

```bash
go test ./internal/mcptools ./internal/mail/imapadapter -race -run 'TestContract|TestCuratedHeadersCanonical' -count=1 -v
```

Ordinary test discovery includes these cases in `make check`. No workflow,
dependency, coverage threshold, or product switch is required.

The initialized in-process client obtains actual `tools/list` schemas.
Raw schema bytes preserve large integer bounds before typed SDK maps can round them.
Production and fixture startup share a supported SDK prevalidation hook for
`set_message_flags.expected_modseq`. It clones the decoded map and preserves the
exact unsigned integer value as at most 20 canonical decimal digits. It does not
change raw arguments, other fields, schemas, dependencies, or validation settings.
The Mail raw-number parser also accepts exact integral JSON spellings such as
`1.0`, `1e0`, and `10e-1`. Fractional values, wrong types, and unsigned overflow
still fail before effects. Exponent work is bounded by token length, not magnitude.
Both initialized in-process and bounded-stdio tests retain the full uint64 maximum,
nearby values, overflow and refusal controls, with exact observed backend values.
Production registration, strict SDK input validation, and real domain services handle
the requests. Explicit business fixtures supply values, not replacement schemas.
New tools, top-level properties, and nested properties require explicit fixture values.

The cases exercise required and optional values, omission, declared defaults, wrong
primitive types, unknown keys, enum values, array items, and published boundaries.
Separate counterfactual fixtures contain enough data to observe default and maximum
page caps. Successful writes are read back, or checked at the synthetic protocol peer.
Idempotent repeats must not produce another mutation or SMTP DATA.

Each case logs its request, public result, and backend counters.
Contacts identifier discovery is recorded before measured dispatch.
Schema-invalid and undeclared arguments must not add any backend request or mutation.
Disabled tools must not dispatch. Permission profiles include default, read-only,
single-domain, mixed scoped permissions, and all-enabled configurations.

Every declared success output schema is compiled with the existing JSON Schema
validator. Actual `structuredContent` must validate. Error results have a separate
public error contract, not the success schema. Negative controls alter actual output
field types, remove required fields, and introduce uncovered fixture properties.

Distinguish schema refusal, business validation, and resource policy.
A schema-valid timezone string can fail timezone lookup. A valid collection path
can still produce an overlong complete resource path after a UID suffix is added.
These cases must record the actual refusal and zero mutations, not claim success.
Raw UTF-8 byte limits and the encoded message budget are independent.
Valid raw content can exceed the encoded budget and fail before SMTP.

DAV backends return in-memory data. IMAP uses in-memory connections.
Only the `mcptools` Go test child trusts an ephemeral SMTP fixture root.
The real SMTP adapter still verifies `smtp.mail.me.com`, its certificate chain,
STARTTLS, and TLS 1.2 or newer. No system trust store changes.
SMTP content comparisons account explicitly for DATA framing: `DotReader` converts
CRLF to LF, and the SMTP writer supplies a final line ending.
They do not trim arbitrary content or replace reply handling with send handling.

The pinned header parser returns identifiers without angle brackets.
The adapter restores canonical brackets on successfully parsed Message-ID,
In-Reply-To, and References values before applying existing metadata limits.
Absent identifiers stay absent. Malformed and oversized headers still fail closed.
The real reply fixture checks accepted SMTP output and exact threading headers.

These fixtures do not prove live Apple interoperability, production account access,
or delivery outside the synthetic peer. Keep live integration tests separate.
Store run commands, revisions, source hashes, logs, and coverage matrices outside
the repository. Do not upload these reports.

## Capability matrix tests

The three Boolean gates are `ICLOUD_MCP_READ_ONLY`,
`ICLOUD_MCP_ENABLE_CONTACTS`, and `ICLOUD_MCP_ENABLE_MAIL`.
`ICLOUD_MCP_PERMISSIONS` names each capability. The server ignores the
deprecated `ICLOUD_MCP_ENABLE_MAIL_WRITE` and `ICLOUD_MCP_ENABLE_MAIL_SEND`.

Configuration and registration tests cover these combinations. They include Mail
permissions without the Mail gate and a missing SMTP recipient policy. They also include global
read-only suppression and exact tool inventories.

This page states no tool count, so that no count here can go stale.
`TestCapabilityPlanAllCombinationsAndRegistrationFormula` in
`internal/mcptools/register_test.go` holds the expected count of each of the
32 combinations of read-only, Contacts, Mail, Mail mutations, and Mail send,
and compares it with the tools that the server registers. [`setup.md`](setup.md) states the
count of each setup preset, and `TestSetupPageStatesThePresetToolCounts` fails
when a count there differs from the registered tools.

`icloud_capabilities.tools` and `toolCount` must match the server inventory.
Disabled tools must be absent. Do not install handlers that return
`feature_disabled` for them.

## Mutation safety properties

Calendar and Contacts:

- Create sends `If-None-Match: *`.
- Real update/delete sends a specific strong `If-Match` after a full GET.
- Missing/weak/wildcard ETags fail closed.
- `dry_run` records no PUT/DELETE.
- Contacts vCard 3.0 update preserves opaque fields; vCard 4.0 and groups remain
  read-only.
- A known successful PUT can have a failed normalization GET. This result stays
  successful with `resultIncomplete` and is not ambiguous.
- Calendar retries only reads. It never repeats PUT, DELETE, or full-series
  delete. An ambiguous dispatched mutation returns `outcome_unknown`.
- Keyed updates keep ambiguous outcomes for 24 hours. Duplicate callers
  cannot release pending claims. See the [cache contract](architecture.md#update-idempotency).

Mail:

- Search/get reads use read-only SELECT (EXAMINE) and PEEK.
- Each message reference includes UIDVALIDITY. A mismatch occurs before mutation.
- A CONDSTORE server cannot receive unconditional STORE: the adapter sends one
  guarded STORE with `UNCHANGEDSINCE` and no fallback.
- A fake without conditional-update support refuses before STORE.
- Conditional response validation needs the tagged OK without MODIFIED and the
  returned FETCH for that UID. A tagged MODIFIED is `concurrent_modification`.
  A malformed or missing FETCH, a missing tagged status, an unparsable tagged
  status, or two STORE commands return `outcome_unknown` after one STORE.
  Do not describe that result as proof that STORE was never dispatched.
- Synthetic wire fixtures prove the capability: success, RFC 7162 3.1.3
  Example 10, stale MODSEQ, no-op, competing client, malformed FETCH, no FETCH,
  unobservable tagged status, and MODIFIED sets that do not name this UID.
- An SDK schema refusal with zero service calls proves neither conditional
  STORE behavior nor unsupported adapter capability.
- Non-CONDSTORE flag writes are delta-only and cannot set Deleted or keywords.
- Move uses native UID MOVE or a UIDPLUS-only one-message fallback; plain
  EXPUNGE is impossible.
- `move_message` rejects SPECIAL-USE Trash and Junk destinations before
  mutation dispatch. Attribute matching ignores case.
- Trash requires exactly one selectable SPECIAL-USE Trash target.
- All SMTP recipients pass the local policy before connection. All RCPT commands
  pass before DATA. Message headers exclude Bcc.
- Each of `to`, `cc`, and `bcc` is optional. Together, they contain at least one
  recipient.
- SMTP does not retry. An ambiguous failure after DATA maps to
  `outcome_unknown`.

## CI gates

`.github/workflows/ci.yml` runs formatting, vet, module verification, and tidy
checks in the required `ci` job. It runs race tests with a 78% total coverage
threshold. A second required `checks` job runs pinned golangci-lint,
`govulncheck`, the multi-architecture builds, and the binary size budget.

Release-tag CI runs a fuzz smoke test for each target of the parser packages. A
manual workflow dispatch can run the same tests. The required `ci` job has a
30-minute limit, and its race test step has a 12-minute limit. The `fuzz-smoke`
job has a 10-minute limit and an 8-minute step limit, so a hang fails fast. Its
job has no condition: only the step carries the tag or dispatch condition, so a
skipped step cannot skip the release. On the tags v1.10.0 to v1.13.0, the race
test step took 306 s to 499 s and the fuzz smoke step took 183 s to 192 s. The
other steps took 316 s or less in total.
`scripts/check_release_workflow.py` requires the `ci` job limit to hold the
race step limit plus 6 minutes, and the `fuzz-smoke` job limit to hold its step
limit. CI builds for multiple
architectures and applies a 20 MiB binary limit. It also runs gitleaks and
versioned security AST guards.

`make check` runs the same checks as CI for the Go code and for the scripts:
the guards, the protocol evidence run, the coverage floors, and every script
gate target (`check-docs`, `check-platforms`, `check-workflows`,
`check-release-candidates`, and `check-release-metadata`). A local pass
therefore runs every script suite that the CI jobs run. The guard sources live
in `scripts/guards/`. The runner keeps a negative network fixture: unresolved
direct dial and HTTP destinations must fail with both diagnostics. A second
fixture holds one egress primitive on each marked line, and each line must
fail. CI-only checks remain golangci-lint, govulncheck, multi-architecture
builds, fuzz smoke, gitleaks, and release publication.

A pull request that changes documentation only skips the heavy steps of the
required jobs: golangci-lint, the race tests, the protocol evidence, the
coverage gates, govulncheck, the builds, and the binary size budget. The jobs
still report success.
The first step of each job runs `scripts/ci_paths.py` to classify the changed paths. A path
is documentation only under `docs/` or `site/`, or as a Markdown file at the
repository root. A Go, Python, or shell file is never documentation. A page
that a Go string literal names, such as `docs/setup.md`, runs every step,
because a Go test reads it. A push, a tag, and a manual dispatch run every
step. If the command cannot list the changed paths, every step runs. The
formatting, public-text, module (`go mod verify` and `go mod tidy -diff`),
security guard, documentation, platform, and workflow checks always run. `make check-workflows` runs `scripts/test_ci_paths.py`, and
`scripts/check_release_workflow.py` refuses a step condition other than the
heavy condition.

The `reminders-helper` job runs `swift test` for `helper/macos` and builds
an ad hoc signed helper bundle with `scripts/build-macos-helper.sh` on
`macos-15`. On a pull request, it runs only when a path under `helper/`,
`internal/reminders/`, `internal/machelper/`, `internal/helperclient/`, or
`.github/`, or a helper script under `scripts/`, changed. On a tag, `build-helper` builds the release helper, `sign-macos`
signs, notarizes, and staples it, and `native-release-smoke` runs
`scripts/native_helper_smoke.py` on the extracted archive and bundle. That
script never starts the helper. Go tests of `internal/reminders` use a fake helper on a real Unix
socket (`internal/reminders/reminderstest`). A live Reminders test needs a
person at the Mac to grant access and is never run in CI.

Package coverage floors are:

| Package | Floor |
|---------|-------|
| `internal/watch` | 91% |
| `internal/health` | 90% |
| `internal/synctoken` | 87% |
| `internal/config` | 85% |
| `internal/reminders` | 85% |
| `internal/livesmoke` | 85% |
| `internal/machelper` | 82% |
| `internal/security` | 80% |
| `internal/helperclient` | 79% |
| `internal/photos` | 79% |
| `internal/icloud` | 78% |
| `internal/mcptools` | 75% |
| `internal/onboard` | 72% |
| `internal/drive` | 66% |
| `internal/contacts` | 65% |
| `internal/mail` | 65% |
| `internal/mail/imapadapter` | 60% |
| `cmd/icloud-mcp` | 55% |

`internal/reminders/reminderstest` has no floor: it holds the fake helper, and
its code runs only inside the tests of other packages.
`internal/livesmoke` has its own fakes in `run_test.go` and a subprocess test
for signals, so its floor is high (the package measures about 90%).
`scripts/check_coverage.sh` fails when a package under `cmd/` or `internal/`
has no floor and no reason. A floor counts the statements of the package
itself, not of its subpackages.

Tag releases build the candidate bytes once, then sign, package, and publish
them in separate jobs. `release-build` compiles the three binaries with Go
1.27.5 pinned (`check-latest: false`) and uploads them without a secret.
`sbom` runs next to it: it installs `cyclonedx-gomod` v1.12.0 from the Go
module proxy, checks the module checksum that `go version -m` reports, and
writes `icloud-mcp-<tag>-sbom.cdx.json` with `python3 scripts/sbom.py build`.
That job holds no environment and no secret, so the process that reads the
dependency graph never sees the Apple material. `scripts/sbom.py` refuses a
tool that reports another version or module checksum, stamps the release
version on the module component, and fails a document that names another
module or omits a direct requirement from `go.mod`.
`sign-macos` runs on `macos-15` in the `release` environment, signs the
`darwin-arm64` binary with Developer ID, notarizes it, checks the signature,
the hardened runtime, the team identifier, the architecture, and the install
assessment, and uploads the signed bytes. It never runs the binary: the native
smoke job runs the packed bytes later, when the keychain and the App Store
Connect key are gone. `release-candidates` packages the
archives from those signed bytes with `make release-package`, builds one MCPB
bundle per target, appends the bundle hashes to the checksums file, validates
the `server.json` package hashes for Linux, appends the SBOM digest after the
bundle hashes, checks it with `scripts/check_release.py sbom`, and writes
`candidate-digests.txt`.
It also requires the executable inside the darwin archive and bundle to equal
the digest that the signing job reports, and it fails a tag run that has no
signed darwin binary. It uploads the directory as one immutable
artifact. Only tag pushes and explicit manual `native` runs reach these jobs,
so files produced by an untrusted pull request cannot be promoted.

The signed `darwin-arm64` bundle hash cannot exist before the signature, so
`scripts/check_release.py packages` reads it from the release checksums file and
compares the packed executable with the digest that the signing job reports.
The publication workflow records the verified hash in its copy of `server.json`
before `publisher publish`. `scripts/check_release.py registry` applies the same
rule against the published checksums file, which it verifies with cosign, so
`main` needs no follow-up commit. The Linux bundle hashes stay reproducible and
are checked against the committed `server.json`.

The `release` environment accepts the `main` branch and `v*` tags only and
requires no reviewer, so `sign-macos` starts as soon as both build jobs finish.
`release-build` first checks that the tagged commit is an ancestor of
`origin/main`, and stops a tag on any other commit before a signing step runs.
A manual `native` dispatch signs only on `main`; on
another branch it packages unsigned darwin bytes and skips the published-hash
comparison, so branch validation does not need the Apple material. The smoke
job keeps an explicit `needs.release-candidates.result` check, so the skipped
signing job does not skip it, and a branch keeps native validation. A dispatch
never publishes.

`make check-registry` verifies the cosign signature of the published checksums
file. CI requires cosign (`REQUIRE_COSIGN=1`) and fails when it is missing, so
the `published-registry` job and the publication workflow install cosign with
the pinned `sigstore/cosign-installer` step first. A local run without cosign
prints a warning and trusts the HTTPS transport.

The three native jobs download that artifact and run no compiler for the
product. Each verifies `candidate-digests.txt`, extracts the exact archive and
bundle, runs `scripts/native_smoke.py`, validates the manifest, re-collects the
digests, and requires byte equality before and after execution. It uploads its
tested digest file. The publication job downloads the same candidate artifact
and all three native digest files, verifies them again, signs those exact bytes
with cosign keyless, and creates the GitHub Release. It never rebuilds.

`scripts/verify_release_candidates.py` rejects a missing, extra, stale, altered,
or checksum-mismatched file. `make check-release-candidates` runs its
tamper-and-delete self-test in CI. Logs record the tag, source SHA, and
candidate manifest digest.

Local `make release` remains the digest-pinned container path for linux/arm64.
CI also smoke-builds `windows/amd64`. GitHub Release archives do not contain
that build.

Tag and manual `native` CI runs test the exact candidate archive on native
GitHub-hosted runners. They verify checksums, version output, an offline
configuration failure, a path with spaces, a synthetic MCP `initialize` and
read-only `tools/list`, and a clean SIGTERM exit. The matrix covers Linux amd64 on
`ubuntu-latest`, Linux arm64 on `ubuntu-24.04-arm`, and macOS arm64 on
`macos-15`. The command is `python3 scripts/native_smoke.py`. Publication is
tag-only.

Windows remains compile-only and has no published archive or runtime support
claim. See [platform support](platform-support.md) for the compiled, published,
archive-verified, and native-executed matrix and the Windows decision record.
`make check-platforms` fails when that page, the README release archive line, the
Makefile targets, and the CI matrix disagree.

Live iCloud credentials and the `integration` build tag are never used in CI.

### Recover a partial release

The `release` job can fail after it uploads some assets. A second run of the
same job must not create a second release or replace an asset. Before the
create, the job reads the release of the tag with
`python3 scripts/verify_release_candidates.py release-state`. The command only
reads. It prints one of two states, or it stops with a message and exit code 1.

| State of the tag | Result |
| --- | --- |
| No release exists | `create`: the job creates the release. |
| A published release holds exactly the candidate assets | `skip`: the job skips the create and goes on to the Registry dispatch. |
| A draft, a missing, extra, changed, or not fully uploaded asset, or two releases of the tag | Stop before any upload. |
| The GitHub API fails, or answers with something that is not a list of releases | Stop before any upload. An error never means "absent". |

What the command compares. A second run of the job downloads the candidate
artifact of the same workflow run, so the archives, the MCPB bundles, the
checksums file, and the SBOM keep their bytes. The notarized macOS archive is
among them, because `sign-macos` ran once in the first run. The command compares
the names and the SHA-256 digests of these 8 files with the digests that the
release reports. A keyless cosign signature and its certificate change on every
run, so for the 16 `.sig` and `.pem` files the command compares the names
only. The attestations are not release assets, and the second run adds no new
asset for them. The Registry workflow checks every signature again before it
publishes.

Why names only is enough. The command does not read the bytes of a `.sig` or a
`.pem` file, so a release that holds a wrong signature file under the right
name passes the command. The `Verify release signatures` step of
`publish-registry.yml` runs `cosign verify-blob` on every archive, bundle,
checksums file, and SBOM with the signature and the certificate of the release.
It requires the identity of `ci.yml` at the tag and the GitHub OIDC issuer, so
it refuses a wrong or missing signature file. The job dispatches that workflow
and does not wait for it. A green `release` job therefore does not prove the
signatures. Read the run of `Publish MCP Registry` for the tag, and treat a
failure there as a failed release.

A new workflow run for the same tag builds and notarizes again, and its archives
have other bytes. The command then stops. That is the intended result: the
release of the first run stays as it is.

Manual recovery. The owner runs these steps. No step belongs to the job.

1. Read the state. Replace `vX.Y.Z`:

   ```bash
   gh api --paginate "repos/ThomasCrouzet/icloud-mcp/releases?per_page=100" \
     --jq '.[] | select(.tag_name=="vX.Y.Z") | {draft, assets: [.assets[] | {name, state, digest}]}'
   ```

   This is the call that the job makes, so it lists a draft too. Do not use
   `gh release view --json assets`: the `gh` 2.46 version of that object has no
   `digest` field. The command prints one JSON object for the tag: `draft`
   (true or false) and `assets`, a list of objects with the keys `digest`
   (`sha256:` and 64 hex digits), `name`, and `state` (`uploaded` when the upload
   is complete). It prints nothing when no release has the tag.

2. Compare the names and the digests with the candidate bytes of the failed
   run. `dist/` exists only inside the job, so download the candidate artifact
   of that run. Replace `RUN_ID` (list the runs with
   `gh run list --repo ThomasCrouzet/icloud-mcp --workflow ci.yml --branch vX.Y.Z --event push`)
   and `vX.Y.Z`:

   ```bash
   gh run download RUN_ID --repo ThomasCrouzet/icloud-mcp -n release-candidates-vX.Y.Z -D candidates
   ```

   The artifact expires 7 days after the run (`retention-days: 7` in `ci.yml`).
   An expired artifact cannot be downloaded, and a re-run of the job then stops
   at `Download the tested candidate bytes`, before any upload. The checksums
   file in `candidates/` lists the digests of the archives and bundles.
3. A draft that a failed upload left behind holds no published bytes. Check that
   step 1 printed `"draft":true`: the same command on a published release
   deletes it. Delete the draft without `--cleanup-tag`, then use "Re-run failed
   jobs" on the same workflow run. Within 7 days of that run, the re-run uses
   the same candidate bytes (step 2). After 7 days the artifact is gone, and the
   re-run stops before any upload. Do not build the same tag again, because a
   new build has other bytes. Fix the problem in a new patch release (step 5):

   ```bash
   gh release delete vX.Y.Z --repo ThomasCrouzet/icloud-mcp --yes
   ```

4. A published release with a missing or wrong `.sig` or `.pem` file: the job
   stops, and the release stays as it is. Do not sign the file by hand and do
   not upload it. The `Verify release signatures` step of `publish-registry.yml`
   accepts only a certificate with the identity
   `https://github.com/ThomasCrouzet/icloud-mcp/.github/workflows/ci.yml@refs/tags/vX.Y.Z`
   and the issuer `https://token.actions.githubusercontent.com`. Only a run of
   `ci.yml` on that tag gets such a certificate. A signature made at the owner's
   desk has another identity, and the Registry job fails on it. The job signs
   all assets before it creates the release, and it creates the release with all
   24 assets, so this state means that the release changed after the job. Treat
   it as in step 5: fix the problem in a new patch release, whose own `ci.yml`
   run signs its own assets. Never pass `--clobber`.
5. A published release with one changed asset, or an extra asset: do not
   overwrite and do not delete the tag. Treat the release as published. Fix the
   problem in a new patch release.
6. After the release is complete, run the Registry publication by hand if the
   job did not dispatch it: `gh workflow run publish-registry.yml --ref main -f tag=vX.Y.Z`.

Release jobs set `cache: false` on `actions/setup-go`. A cache that an earlier
run wrote cannot feed modules or build output into a release.

## Release metadata and registry

The release tag, `server.json`, `CHANGELOG.md`, and the public MCP Registry
must agree. The checks are separate.

```bash
make check-release-metadata   # server.json and the dated changelog section
make check-registry           # published registry state, network required
```

`make check-release-metadata` does not use the network or require a tag. It runs
on pull requests, `main`, tags, and manual `native` runs in the `release metadata`
job. It fails on an invalid `server.json`, a missing or empty changelog section,
or a tag that does not match the declared version on a tag push.
Registry-only manual runs do not enable release metadata or native smoke.

`make check-registry` fails when the latest registry version differs from
`server.json`, when the record is missing, or when the response is unreadable.
It runs only through the manual `published registry verification` workflow or
locally after publication. A pending next version does not fail `main`.

The tag job in `ci.yml` downloads the native-tested candidate bytes, signs them
with cosign keyless, and creates the GitHub Release. It does not publish
registry metadata. Publish only after the archives exist. The published
`darwin-arm64` bundle hash is recorded during publication, because the Apple
signature makes those bytes unique to that run; commit the printed value to
`server.json` on `main` before the next release.

```bash
mcp-publisher login github
mcp-publisher validate
mcp-publisher publish
make check-registry
curl -fsSL 'https://registry.modelcontextprotocol.io/v0/servers?search=io.github.ThomasCrouzet/icloud-mcp'
```

Verify one archive before publication:

```bash
gh release download vX.Y.Z --repo ThomasCrouzet/icloud-mcp \
  --pattern 'icloud-mcp-vX.Y.Z-linux-amd64.tar.gz*' \
  --pattern 'icloud-mcp-vX.Y.Z-checksums.txt'
grep '  icloud-mcp-vX.Y.Z-linux-amd64.tar.gz$' icloud-mcp-vX.Y.Z-checksums.txt \
  | sha256sum -c -
cosign verify-blob \
  --certificate icloud-mcp-vX.Y.Z-linux-amd64.tar.gz.pem \
  --signature icloud-mcp-vX.Y.Z-linux-amd64.tar.gz.sig \
  --certificate-identity "https://github.com/ThomasCrouzet/icloud-mcp/.github/workflows/ci.yml@refs/tags/vX.Y.Z" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  icloud-mcp-vX.Y.Z-linux-amd64.tar.gz
```

Starting with 1.10.0, the tag workflow also attests the build
provenance of each archive, each MCPB bundle, and the checksums file. The 1.9.0
assets have no attestation. Check a later asset with the GitHub CLI:

```bash
gh attestation verify icloud-mcp-vX.Y.Z-linux-amd64.tar.gz -R ThomasCrouzet/icloud-mcp
```

Starting with 1.12.1, the release also carries
`icloud-mcp-vX.Y.Z-sbom.cdx.json`. The checksums file lists it, so the check
above covers its digest, and it has its own cosign signature, provenance
attestation, and release asset. To check the SBOM against the tree before a
release:

```bash
python3 scripts/check_release.py sbom --dir dist --tag vX.Y.Z
```

That command fails when the file is missing, when the checksums file does not
list it, when the digest disagrees, when the module component names another
version, or when a direct requirement of `go.mod` is absent. `make
check-workflows` fails when the `sbom` job loses its pinned tool, its release
condition, its place before the candidate digests, or its presence in the
signature, attestation, and asset lists.

Do not publish when the checksum or signature check fails. `make check-registry`
must print that all four sources agree before you report a release as complete.

## Real iCloud integration

With valid credentials, the checked-in build-tagged suite always tests Calendar
reads and local Calendar calculations. Contacts and Mail tests have additional
product-domain gates. Contacts CRUD also has a test-only write gate.

The Mail mutation and send test has additional product write and send gates.
Global read-only must be explicitly false. A test-only self-recipient gate must
match an exact recipient policy. This policy cannot contain a wildcard.

These live tests are optional, use credentials, and never run in CI. Passing unit
tests do not prove that a live iCloud run occurred.

### Live smoke suite

A small opt-in suite checks Calendar, Contacts, and Mail on resources named
`icloud-mcp-test-*` and removes them. It runs only on a local machine, behind
the `livesmoke` build tag and `ICLOUD_MCP_LIVE_SMOKE=1`. It refuses to run when
`CI` or `GITHUB_ACTIONS` is set. No workflow runs it, and no iCloud credential
belongs in the repository or its secrets. See [Live smoke suite](live-smoke.md).

### Compatibility evidence matrix

The [compatibility matrix](compatibility-matrix.md) separates synthetic, static,
and live-account evidence for Calendar, Contacts, and Mail. No live run is
recorded for the current revision. Every live row is `UNVERIFIED`.

Validate local gates and credential presence without network access:

```bash
python3 scripts/live_evidence.py --check
```

Record a read-only run outside the repository:

```bash
python3 scripts/live_evidence.py --confirm-live \
  --output /absolute/private/evidence/icloud-live-read-1
```

A destructive run also requires `ICLOUD_MCP_INTEGRATION_WRITES=true`, an explicit
disposable Calendar selector, and `--destructive`. The harness refuses output
inside the repository and refuses a literal `*` recipient policy. It sanitizes
addresses, passwords, Authorization or SASL values, tokens, and message
identifiers before it writes `live-evidence.json`, `live-evidence.md`, and
`live-test.log`.

The gate check reads the same credential settings as the server. The
app-specific password comes from `ICLOUD_PASSWORD` or from
`ICLOUD_MCP_CREDENTIAL_SOURCE` set to `keychain`, `secret-service`, or
`file:<absolute path>`. The file form needs an absolute path and a regular file
with mode `0600` or stricter. A run refuses a credential source and
`ICLOUD_PASSWORD` together, as boot does.

Run the harness regression tests with:

```bash
python3 -m unittest scripts/test_live_evidence.py -v
```

The harness suite also runs in `make check-workflows`, so continuous
integration runs it.

Complete [the live run template](evidence/live-run-template.md) after a run.
Keep private values and raw transcripts outside the repository.

### Calendar integration command

Use a dedicated account or disposable Calendar where possible. Set `ICLOUD_PASSWORD`
to a dedicated test password that you supply. Do not commit it:

```bash
export ICLOUD_EMAIL='you@icloud.com'
export ICLOUD_PASSWORD='<ICLOUD_PASSWORD>'
export ICLOUD_MCP_READ_ONLY='true'
export ICLOUD_MCP_DEFAULT_TZ='Europe/Paris'
go test -tags=integration -count=1 -v -timeout=120s .
```

You can also use `file://` values. Use a regular file of 4 KiB or less, with mode
0600 or stricter. `ICLOUD_PASSWORD` holds the `file://` URL, not the password.

```bash
export ICLOUD_EMAIL='file:///run/secrets/icloud-email'
export ICLOUD_PASSWORD='<ICLOUD_PASSWORD_FILE_URL>'
# chmod 600 the secret files before boot
go test -tags=integration -count=1 -v -timeout=120s .
```

Without valid credentials, the integration test skips or fails during Calendar
discovery. Never weaken TLS or an allowlist to pass a live test.

### Calendar CRUD integration

The Calendar lifecycle test requires explicit write enablement and a disposable
calendar selected by the test harness. It creates timed, all-day, and recurring
fixtures, checks a strong ETag, rejects a stale ETag, changes one occurrence
across a DST transition, deletes one occurrence without deleting the series,
checks that a dry-run delete leaves the resource unchanged, deletes the fixtures,
and verifies absence. It skips without all gates.

```bash
export ICLOUD_EMAIL='file:///run/secrets/icloud-email'
export ICLOUD_PASSWORD='<ICLOUD_PASSWORD_FILE_URL>'
export ICLOUD_MCP_READ_ONLY='false'
export ICLOUD_MCP_INTEGRATION_WRITES='true'
export ICLOUD_MCP_INTEGRATION_CALENDAR='/123456789/calendars/disposable/'
go test -tags=integration -count=1 -v -timeout=8m -run TestIntegration_CalendarCreateUpdateDeleteAndOccurrence .
```

`ICLOUD_MCP_INTEGRATION_CALENDAR` is a test-only selector. It is not a product
variable and does not change production endpoints. Cleanup targets only the
generated fixture UIDs in that calendar. An ambiguous delete outcome is reported
and never replayed. Logs omit raw live UIDs.

### Optional-domain read integration

Keep global read-only enabled and opt in only to the domain under test.

Contacts read:

```bash
export ICLOUD_MCP_READ_ONLY='true'
export ICLOUD_MCP_ENABLE_CONTACTS='true'
go test -tags=integration -count=1 -v -timeout=120s .
```

Mail read:
Set `ICLOUD_MAIL_PASSWORD` to a dedicated app password for that mailbox.
Do not commit it.

```bash
export ICLOUD_MCP_READ_ONLY='true'
export ICLOUD_MCP_ENABLE_MAIL='true'
export ICLOUD_MAIL_ADDRESS='mailbox@icloud.com'
export ICLOUD_MAIL_PASSWORD='<ICLOUD_MAIL_PASSWORD>'
go test -tags=integration -count=1 -v -timeout=120s .
```

Contacts integration discovers and lists books. It runs a bounded search and
gets one existing contact when available. Mail integration lists selectable
mailboxes and searches at most four candidates. It gets one message twice and
verifies that Seen does not change.

The Contacts enable flag is the live integration gate. Without it, the Contacts
tests skip.

### Explicit write opt-ins

`ICLOUD_MCP_INTEGRATION_WRITES` and
`ICLOUD_MCP_INTEGRATION_SELF_RECIPIENT` are test harness variables. They are not
part of the binary's 12-variable product contract. The harness removes
surrounding spaces from the write gate. It accepts the gate only when its value
equals `true`, without case sensitivity.

Contacts CRUD requires all of:

```bash
export ICLOUD_MCP_ENABLE_CONTACTS='true'
export ICLOUD_MCP_READ_ONLY='false'
export ICLOUD_MCP_INTEGRATION_WRITES='true'
go test -tags=integration -run=TestIntegration_ContactsCreateUpdateDelete \
  -count=1 -v -timeout=5m .
```

The test selects a discovered writable book that supports vCard 3.0. It creates
one contact with a unique identity. The contact has independent opaque random
`FN`, structured `N`, `EMAIL`, `TEL`, and `ORG` values.

The test checks `query` matching for `FN`, `N`, `EMAIL`, and `ORG`. It checks the
exact email filter and a digits-only phone filter. It also reads the UID before
update. Deferred cleanup deletes only the generated UID.

Logs contain fixed labels, Boolean values, and counts. They never contain
fixture values or live contact data.

The Mail mutation/send gate test requires all of:

```bash
export ICLOUD_MCP_ENABLE_MAIL='true'
export ICLOUD_MCP_PERMISSIONS='mail.read,mail.mutate,mail.trash,mail.send'
export ICLOUD_MCP_READ_ONLY='false'
export ICLOUD_MAIL_ADDRESS='mailbox@icloud.com'
export ICLOUD_MAIL_PASSWORD='<ICLOUD_MAIL_PASSWORD>'
export ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS='mailbox@icloud.com'
export ICLOUD_MCP_INTEGRATION_WRITES='true'
export ICLOUD_MCP_INTEGRATION_SELF_RECIPIENT='mailbox@icloud.com'
go test -tags=integration -run=TestIntegration_MailMutationAndSend \
  -count=1 -v -timeout=10m .
```

Set the three Boolean values and the permission list above explicitly to the
shown values. The
self-recipient must equal the normalized configured Mail address. An exact
product SMTP policy must permit this address. The test rejects the literal `*`.
The address and password must be the dedicated test mailbox from the Mail read
section.

Before SMTP, the test also requires a complete mailbox list. It requires exactly
one selectable SPECIAL-USE Trash mailbox. This mailbox gives cleanup a safe
target.

The test builds the full Mail service with the fixed security IMAP and SMTP
dialers. It parses the recipient policy separately. Then, it submits one opaque
plain-text self-message. It verifies the SMTP accepted and recipient outcome
model.

The test polls each selectable mailbox with independent opaque subject and body
queries. It verifies UIDVALIDITY and makes sure that Seen does not change. It
tests flag addition and removal when safe.

On a CONDSTORE server, the guarded STORE returns either the proven outcome or a
classified failure. The test permits the `outcome_unknown` path when the server
status is not observable. It first reads the flags to prove that none changed.

Move first selects a distinct selectable SPECIAL-USE Archive mailbox. If none is
available, it selects another destination that is not Trash. It finds the
fixture again with an opaque query and moves it to Trash.

A missing optional destination or safe move capability skips only that subtest
after submission. Deferred cleanup searches each selectable mailbox for fixture
copies. It moves each copy to Trash. It never uses permanent delete or plain
EXPUNGE.

Logs contain fixed labels, Boolean values, and counts. They do not contain
addresses, subjects, message IDs, bodies, or mailbox names.

SMTP `accepted` confirms server acceptance. It does not confirm final delivery.
Polling and cleanup have limits. Thus, a copy that appears after the cleanup
window can remain.

Successful cleanup intentionally leaves the disposable fixture in Trash. The
product has no permanent-delete operation.

Revoke the app-specific password after testing if you created it only for this
run. Never commit credentials, raw DAV, vCard, or MIME captures. Never commit
mailbox content, recipient lists, or live resource identifiers.
