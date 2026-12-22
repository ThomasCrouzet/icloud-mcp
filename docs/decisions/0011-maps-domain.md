# 0011 Maps domain: travel time, place search, and geocoding

- Status: no-go since 2026-12-22. The first decision was go, on 2026-12-10. The
  domain was built, then removed before any release. See "Removal of 2026-12-22".
- Issue: #339. Implementation: #343.
- Scope: one helper domain, one capability token, four read tools, one new
  network effect. No new credential and no resource scope.
- Decision owner: maintainers.
- Everything after the section "Removal of 2026-12-22" is history. It describes
  code that is no longer in the product.
- Correction note, 2026-12-22: see "Correction of 2026-12-22" below. It changes
  the retry, the retry delay, the timeout row, and the budget clock.

## Removal of 2026-12-22

The tools worked. The project removed them because of the Apple Developer Program
License Agreement, version of 2026-10-29, which applies to the signed helper.

Attachment 6, section 2.4, says:

> You may not surface Map Data within Your Application, website, or web
> application without displaying the corresponding Apple map provided through the
> Apple Maps Service (e.g., if You surface an address result through the Apple
> Maps Service, You must display the corresponding map with the address result).

The agreement defines Map Data as "any content, data or information provided
through the Apple Maps Service". The definition names coordinates, transit data,
and points of interest.

An MCP tool returns text to a model. The server has no screen and cannot make the
host display an Apple map. The four tools therefore cannot meet this condition. A
link to Apple Maps in the result does not display the map either.

Section 2.7 lets Apple revoke the access to the service. Section 5.4 of the
agreement lets Apple revoke certificates in its sole discretion. The same Developer ID signs the helper for Reminders,
iCloud Drive, and Photos, so the four tools put these domains at risk too.

This is the reading of the maintainers, not legal advice. Apple did not comment on
this project. The earlier decision checked the technical behavior and did not
check these terms.

Reopen this decision only when one of these holds:

1. Apple changes the terms so that an app can return Map Data without a map.
2. The product gets a user interface that displays the corresponding Apple map
   with each result.

## First decision, 2026-12-10

| Question | Decision | Decisive evidence |
|----------|----------|-------------------|
| Q1. Does `MKDirections.calculateETA` return a travel time for car, walking, and transit? | Go for all three modes. The absent-transit case stays open. | Car, walking, and transit returned a time, a distance, a departure, and an arrival in one process (probe 0008 section 4). All four small-town pairs answered transit beside a car control, so no failure case exists yet. |
| Q2. Does `MKLocalSearch` return places for free text near a coordinate or an address, with usable fields? | Go | Each search returned 25 items. Every item carried a name, a coordinate, a full address, and a category (probe 0008 section 5). |
| Q3. Does geocoding work from the helper, forward and reverse? | Go | One result per call in both directions, with `CLGeocoder` and with `MKGeocodingRequest` (probe 0008 section 6). |
| Q4. Does a call need a TCC grant, an entitlement, or Location Services? | Go as a read that needs none | The authorization status stayed `notDetermined` before and after every case, and the app asked for nothing (probe 0008 section 7). |
| Q5. What throttle does MapKit return, and after how many calls? | Go with a client-side budget | 39 calls succeeded in 31.33 s. Then `MKErrorDomain` 4 returned "Directions are not available." and the same call succeeded after 30 s. Code 3, the documented throttle, never appeared (probe 0008 section 8). |
| Q6. Which process opens the network connection? | Open, no-go for a measured answer | The root sampler kept 0 rows in 136 samples because its filter could not match numeric addresses. The record claims no process and no host (probe 0008 section 9). |

The four tools are reads. They work under global read-only and they change no
user data. Their one new effect is egress: a query leaves the Mac.

## Network boundary

The README, `docs/architecture.md`, and the threat model must use this
sentence:

> Maps tools send data to Apple: each `get_travel_time`, `search_places`,
> `geocode_address`, and `reverse_geocode` call sends its addresses,
> coordinates, or search text to Apple's Maps service, which answers through
> the signed helper, and the server process opens no network connection of its
> own.

The sentence rests on Apple documentation for `MKDirections` and
`MKLocalSearch`, which describe requests to Apple servers. It does not rest on
a local measurement, because the network sample failed. The helper is the only
process that calls MapKit, and the Go server sends every Maps request over the
existing helper channel. The server binary gains no HTTP client, no socket, and
no destination.

What a user can conclude from this boundary:

- The query text, and the addresses or coordinates in it, reach Apple.
- The answer passes back through the helper to the server, and then to the
  model.
- No other party receives the call. There is no third-party geocoder, no
  analytics endpoint, and no relay.
- The tools are off until an operator enables the domain and grants
  `maps.read`.

## Permission token and bounds for #343

| Item | Decision |
|------|----------|
| Token | `maps.read`. One token for the four tools. |
| Gate | `ICLOUD_MCP_ENABLE_MAPS`, default `false`, in the shape of the other domain gates. |
| Presets | The implementation decides if `assistant` and `full` include the token. Default is off. |
| Resource scope | None. The domain holds no user collection, so `ICLOUD_MCP_RESOURCE_SCOPES` has no maps action. |
| Global read-only | The four tools stay listed and callable. They write nothing. |
| Tools | `get_travel_time`, `search_places`, `geocode_address`, `reverse_geocode`. |

| Bound | Value | Reason |
|-------|-------|--------|
| Calls per helper process | 12 in any 60 s window | The first error came after 39 successes in 31 s. A 12 per minute budget stays well below the measured ceiling. The ceiling belongs to the account and can change, so the server does not promise it. The budget belongs to one helper process, and each server process starts its own helper. |
| Retry | none by the helper or the server. The helper returns `rate_limited` with `retry_after_seconds` (1 to 60), and the caller retries once after it. Corrected 2026-12-22: the first text said "one retry after 30 s" | The same call succeeded after 30 s and failed after 5 s. A helper that slept 30 s would outlast the 25 s tool deadline. |
| Per-call timeout | 30 s, then `cancel()` | The probe bound every call this way and no ETA call needed more than 0.8 s. |
| Search results | default 10, maximum 25 | 25 is the page that MapKit returned. The tool does not page further. |
| Search radius | default 1500 m, maximum 50 km | 1500 m is the measured value. The maximum keeps a query local and bounded. |
| Query text | 256 bytes | The same limit as a calendar search text. |
| Address text | 512 bytes | One address, one line, no list. |
| Coordinate | one pair, latitude -90 to 90, longitude -180 to 180, at most 6 decimals | The probe used one pair per call. |
| Time input | departure only, at most 7 days ahead | The probe measured a departure of now. A future departure is bounded, and an arrival time is not measured at all. |
| Result fields | name, formatted address, coordinate, category, and for an ETA the mode, the distance, the travel time, and the times that MapKit returned | Every one of these fields was present in the probe. |

## Error mapping

| Condition | Code | Reason |
|-----------|------|--------|
| Not macOS, or the helper is absent | `unavailable` | `not_darwin` or `helper_unavailable` |
| Bad input: mode, coordinate, radius, limit, text length | `validation` | One reason per rule |
| Empty search or geocode result | `not_found` | `no_result` |
| `MKErrorDomain` 5 (directions not found) on a directions call, with any budget | `unavailable` | `no_direction`, and no cool-down |
| `MKErrorDomain` 5 on a geocode, a reverse geocode, or a search | `unavailable` | `upstream`, with the domain and the code in `details`. Code 5 gives `no_direction` for directions only |
| `MKErrorDomain` 4 on a directions call, with a free call left after it | `unavailable` | `no_direction` |
| `MKErrorDomain` 3, or code 4 on a directions call that left no free call | `rate_limited` | `apple_rate_limit`, with `retry_after_seconds` from 1 to 60 (30 to 60 after a MapKit throttle) |
| Any other MapKit error | `unavailable` | `upstream`, with the domain and the code in `details` |
| A call that outlasts the 25 s tool deadline | `timeout` | `deadline`, `retryable` false, as for every tool deadline |
| A placemark without a location | `not_found` | `no_result` when it is the only row. In a list of rows, the row is dropped |

A rate limit is a server-side effect that no local check can prove. The code
therefore never reports a permanent failure for code 4. It reports
`rate_limited` only when its own budget is spent, and `unavailable` with
`no_direction` otherwise.

Code 4 on the twelfth call stays `rate_limited`. That call used the last free
call, so it counts as spent, although the call itself was inside the budget.
Probe 0008 saw MapKit throttle a burst as code 4, and a call that the budget
refuses never reaches MapKit, so code 4 at that point is more likely the
throttle than a missing route. A wrong guess costs the caller one retry after
the delay. A test pins this. The eleventh call with code 4 is `no_direction`.

## Correction of 2026-12-22

The first text of this record had four errors. The code and the pages now
follow the corrected text.

1. The helper never sleeps. A retry after 30 s would outlast the 25 s tool
   deadline, so the helper returns `rate_limited` with `retry_after_seconds`
   and the caller decides. The earlier "one retry after 30 s" and "`retry_after`
   30" were wrong.
2. `retry_after_seconds` runs from 1 to 60. It is 30 to 60 after MapKit throttles,
   because 30 s is the cool-down. A refusal by the window alone reports the time
   until the oldest call leaves the window, at least 1 s.
3. A slow call reaches the caller as `timeout` with reason `deadline`, at the 25 s
   tool deadline. The row "the 30 s timeout is `upstream`" was unreachable through
   the server, because the 30 s call timeout and the 32 s request cap sit behind
   the tool deadline. They protect the helper only.
4. The budget belongs to one helper process, and a server restart starts a new
   one. The window counts on a monotonic clock that also runs while the Mac
   sleeps, so a change of the system clock moves no call in or out of it.

Also added: `MKErrorDomain` 5 on a directions call is `no_direction` with any
budget, and on a place call it stays `upstream`. A placemark without a
location is never reported as the coordinate 0,0.

## Open items

1. **The transit negative.** No pair failed for a missing transit route, and
   one pair returned a transit distance equal to the car distance with a
   walking time. MapKit probably falls back to walking, and this run cannot
   separate a fallback from real transit data. Close it with a recorded pair in
   a region where MapKit reports no transit route, beside a car control, or
   with an Apple statement that describes the fallback. Until then the
   `transit` mode stays in the tool, and its answer is what MapKit returns.
2. **The local network measurement.** The root sample kept no row, so the
   record names no process and no host. Close it with a sample that records the
   owning process, the numeric remote address, and the port during one call.
   Until then the boundary sentence rests on Apple documentation alone.

Neither item blocks the four reads: both change the wording of a sentence or
the meaning of one mode, not the ability of a tool to answer.

## Re-entry conditions

Reopen this decision when one of these holds:

1. A live record shows a transit request that fails while the car control
   succeeds. Then the tool needs a documented fallback rule or a refusal.
2. The network sample names another process as the socket owner. Then the
   README sentence changes from "the signed helper" to the measured process.
3. Apple adds a billing rule or a Maps ID requirement for a distributed app.
   Then the setup page needs a step, and the domain may need an operator
   account.
4. Apple removes `CLGeocoder` or raises its deprecation to an error. Then the
   helper drops the macOS 14 and 15 adapter and requires macOS 26 or later.

## Consequences

- At that time, the project no longer claimed that every helper call stays on the Mac. The
  README sentence changes, and `docs/architecture.md` gains the Maps row.
- The helper gains one outbound client. The server gains no destination.
- A user who enables Maps accepts that addresses and search text reach Apple.
  A user who does not enable the domain sends nothing.
- The four tools need no TCC prompt, so setup stays one grant for Files and one
  for Photos.
- The rate budget lives in the helper process. Each server process starts its
  own helper, so the budget is per server process and a restart resets it.
- A prompt can use the tools to plan a day, but the tools never guess a
  location: every call carries its own origin and destination.

## References

- [Probe 0008](../research/0008-mapkit-probe-20261210.md).
- [Apple Developer Documentation, MKDirections](https://developer.apple.com/documentation/mapkit/mkdirections), read 2026-12-10.
- [Apple Developer Documentation, MKLocalSearch](https://developer.apple.com/documentation/mapkit/mklocalsearch), read 2026-12-10.
- [Apple Developer Documentation, CLGeocoder](https://developer.apple.com/documentation/corelocation/clgeocoder), read 2026-12-10.
- Issue #343, the implementation.
