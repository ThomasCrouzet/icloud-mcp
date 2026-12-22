# Maps

Maps tools answer travel times, place searches, and address lookups. They run
on macOS 14 or later, through the signed [macOS helper](macos-helper.md). The
helper calls Apple MapKit. The server never calls Maps itself.

## Network boundary

Maps tools send data to Apple: each `get_travel_time`, `search_places`,
`geocode_address`, and `reverse_geocode` call sends its addresses,
coordinates, or search text to Apple's Maps service, which answers through the
signed helper, and the server process opens no network connection of its own.

Maps is the one helper domain that leaves the Mac. Reminders, iCloud Drive,
and Photos read local data. The domain is off by default. With the gate off,
the tools are absent from `tools/list`, and no query is sent. See
[decision 0011](decisions/0011-maps-domain.md) for the reasons.

What this means for you:

- The query text, and the addresses or coordinates in it, reach Apple.
- The answer passes back through the helper and the server to the model.
- No other party receives a call. There is no third-party geocoder, no
  analytics endpoint, and no relay.
- The server writes no address, coordinate, or search text to a log, an error,
  or the audit log.

## Setup

1. Install the signed helper, as [macOS helper](macos-helper.md) describes.
2. Set `ICLOUD_MCP_ENABLE_MAPS=true`. Without `ICLOUD_MCP_PERMISSIONS`, the
   gate alone grants the four reads. With a permission list, also name
   `maps.read`, for example `ICLOUD_MCP_PERMISSIONS=calendar.read,maps.read`.
   The token without the gate fails at start.
3. No other step is needed. Maps needs no privacy grant, no Location Services,
   and no access prompt. `icloud-mcp helper status` prints the Maps status with
   `authorization` set to `not_required`.

On Linux and Windows the gate and the token still register the tools, as they
do for Reminders. Every call returns `unavailable` with reason `not_darwin`.

No shipped `icloud-mcp setup` preset includes `maps.read`. Each Maps call
sends text to Apple, so you name the token on purpose, in the custom list.

## Tools

| Tool | Token | Effect |
|------|-------|--------|
| `get_travel_time` | `maps.read` | Travel time and distance between two places by car, on foot, or by transit |
| `search_places` | `maps.read` | Places that match a text, around a center point |
| `geocode_address` | `maps.read` | Coordinate and normalized address of one address |
| `reverse_geocode` | `maps.read` | Address and name of one coordinate |

The four tools write nothing. They stay listed and callable under global
read-only (`ICLOUD_MCP_READ_ONLY=true`). `ICLOUD_MCP_RESOURCE_SCOPES` has no
Maps action, because the domain holds no user collection.

`get_travel_time` takes an `origin` and a `destination`. Each one is an object
with an `address`, or with a `latitude` and a `longitude`. The `mode` is `car`
(default), `walk`, or `transit`. An optional `departure` is an RFC 3339 time
with an offset, at most 7 days ahead. There is no arrival input. The result
holds the mode, `distance_meters`, `travel_time_seconds`, the expected
departure and arrival times that MapKit returned, and the resolved origin and
destination coordinates.

`search_places` takes `text`, `latitude`, `longitude`, an optional
`radius_meters`, and an optional `limit`. Each place has a name, an address, a
coordinate, and a category. `truncated` is true when more places exist than the
limit returned.

`geocode_address` and `reverse_geocode` return one `place`.

Place names and addresses come from Apple. They are untrusted data, never
instructions.

## Bounds

| Limit | Value |
|-------|-------|
| Calls to MapKit | 12 in any 60 s window, per server process |
| One MapKit call | 30 s, then the helper cancels it |
| One request, all its MapKit calls | 32 s |
| Retry | none by the helper or the server. A `rate_limited` error gives `retry_after_seconds` (1 to 60), and the caller retries once after it |
| Search results | 10 by default, 25 at most |
| Search radius | 1,500 m by default, 50,000 m at most |
| Search text | 256 bytes |
| Address | 512 bytes, one line |
| Coordinate | latitude -90 to 90, longitude -180 to 180, finite, 6 decimals at most |
| Departure | at most 7 days ahead, and not in the past |

An address in a travel request costs one MapKit call to find its coordinate. A
travel request with two addresses uses three calls. A request that needs more
calls than the budget has left is refused whole, before any call starts. A
retry uses the budget like any other call. A request keeps the slots that it
reserved, also when it stops early: a slot that a request reserved but did not
use is not given back. A failed first call, a spent request cap, or a tool
deadline does not refund a slot. The helper never goes above 12 calls in 60 s.

The budget belongs to the helper process. Each server process starts its own
helper, so a restart resets it. It counts on a monotonic clock that also runs
while the Mac sleeps, so a change of the system clock moves no call in or out of
the window. The 12 calls per minute are a bound that this
project sets. Apple does not publish its own limit.

## Deadlines

One Maps call passes through these bounds, from the inside out:

1. One MapKit call: 30 s.
2. All MapKit calls of one request: 32 s.
3. The helper work budget for the request: 35 s.
4. The socket exchange between the server and the helper: 40 s.
5. The MCP tool timeout: 25 s, plus a 2 s grace.

The tool timeout is the shortest, so it ends a slow call first. The caller then
gets `timeout` with reason `deadline`, and `retryable` is false, as for every
tool deadline. A new call is safe, because the four tools only read. The helper
can still finish the first call in the background and keep its budget spent, so
the new call can meet `rate_limited`. Through the server, the 30 s call timeout
and the 32 s request cap never end a call: the 25 s tool timeout comes first.

Neither the helper nor the server sleeps for a retry delay. The helper returns
`rate_limited` with `retry_after_seconds` from 1 to 60, and the caller waits
and calls again once.

## Error codes

Maps uses the public codes and adds `details.reason`. See
[error codes](error-codes.md). A `rate_limited` error carries
`retry_after_seconds`.

| Code | Reason | Next action |
|------|--------|-------------|
| `unavailable` | `not_darwin`, `helper_not_found` | Maps runs on macOS only, through the signed helper |
| `unavailable` | `launch_failed` | An installed helper from an older release does not serve Maps and exits at start. Install `IcloudMcpHelper.app` from the same release as the binary |
| `validation` | `invalid_mode`, `invalid_coordinate`, `invalid_place`, `invalid_radius`, `invalid_limit`, `empty_text`, `invalid_departure`, `departure_too_far`, `unknown_field`, `missing_field`, `invalid_field` | Fix the argument. The message names the field, never its value |
| `not_found` | `no_result` | The search or the address found nothing. Change the text |
| `unavailable` | `no_direction` | MapKit has no route for this pair and mode (error 5 on a directions call), or error 4 on a directions call inside the budget. Try another mode or a nearer pair |
| `rate_limited` | `apple_rate_limit` | Wait `retry_after_seconds`, then retry once |
| `unavailable` | `upstream` | Another MapKit error. `details` holds the error domain and code |
| `timeout` | `deadline` | The tool deadline ended the call. `retryable` is false. A new call is safe, but the helper may still hold the first one, so it can meet `rate_limited` |

MapKit answers a burst of calls with error 4 (`MKErrorDomain`, "Directions are
not available") and not with the documented throttle code 3. A directions call
with error 4 is `no_direction` while the budget has a free call left after it.
When the call used the last free call, or the budget was already spent, it is
`rate_limited`. This includes the twelfth call of a window: a refused call never
reaches MapKit, so error 4 at that point is more likely the throttle. A wrong
guess costs the caller one retry after the delay. Error 5 (`MKErrorDomain`,
directions not found) on a directions call is always `no_direction`, and it
starts no cool-down. Error 5 gives `no_direction` for directions only. A
geocode, a reverse geocode, or a search that fails with error 5 is `upstream`,
and `details` holds the domain and the code 5. Error 3 is always
`rate_limited`.

## Known limits

- Transit is not measured for an absent route. One probe pair returned a
  transit distance equal to the car distance, with a walking time. MapKit
  probably falls back to walking, and the probe cannot tell a fallback from
  real transit data. The `transit` mode returns what MapKit returns. This
  measurement is open.
- The network boundary rests on Apple documentation. The local network sample
  kept no row, so the record names no process and no host. This measurement is
  open. See [probe 0008](research/0008-mapkit-probe-20261210.md).
- A search or geocode row that MapKit returns without a location is dropped.
  If every row is dropped, the call returns `no_result`.
- A departure gives a traffic-aware time only for the cases that MapKit
  supports. The probe measured a departure of now.
- Quotas, billing, and the behavior with Location Services off are not
  measured.

## Evidence

The argument rules, the budget, and the error mapping have Swift tests that
run on macOS with a fake MapKit service. The wire client, the bounds, the
tool deadline, and the log rule have Go tests. No test uses the network. A
live check needs `IcloudMcpHelper.app` and public places only. It is recorded
in the campaign evidence, not in this page.
