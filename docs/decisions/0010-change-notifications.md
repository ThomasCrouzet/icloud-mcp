# 0010 Change notifications for Mail, Calendar, and Contacts

- Status: accepted 2026-12-05.
- Issues: #279. Depends on #276 (ADR 0007) and #277 (sealed sync tokens).
- Scope: one opt-in variable, two MCP resource templates, no new tool, no new
  egress destination, no new product credential.
- Decision owner: maintainers.

## Decision

| Capability | Decision | Decisive evidence |
|------------|----------|-------------------|
| A. Transport signal | MCP resource subscription: `resources/subscribe` (and the `subscriptions/listen` filter) with `notifications/resources/updated`. Go. | The MCP revisions that this library supports make resource subscriptions the only server-to-client signal that carries "this collection changed" without a call. |
| B. `list_changes` tool | No-go | A tool is read by the model, so the model still polls it. It adds a tool to the surface and solves nothing. |
| C. Opt-in switch | `ICLOUD_MCP_ENABLE_WATCHER`, default `false` | The issue requires an off-by-default variable with a subscription limit. An always-on watcher would open a Mail session or poll a calendar for every host that starts the server. |
| D. Mail | One IMAP IDLE session per subscribed mailbox, refresh 25 min, bounded reconnect, polling fallback | `IDLE` returned a continuation (probe 0005 section 9). Probe 0006 measured an untagged `EXISTS` from another session, a 23.5-minute hold, and the re-issue after `DONE`. ADR 0007 section C requires these limits before a watcher ships. |
| E. Calendar | Poll the collection sync token, 120 s default, 60 s floor | iCloud has no public push channel for a DAV client, and the sealed token of #277 already answers "what changed" in one request. |
| F. Contacts | Same interface, later | The Contacts change tool lands in a parallel change. This decision defines the interface and registers no Contacts source, so no subscription can reach Contacts until that source exists. |
| G. Report content | Resource URI only | The caller reads the change with the tools it already has, so scopes, redaction, and result limits apply unchanged. A notification is not an audit record and carries no collection identifier in redacted form. |

The variable is the only new product variable. It adds no capability: a
subscription is refused unless the domain read capability and the resource
scope already allow the collection.

## A. Transport signal: resource subscriptions

The server advertises the `resources` capability with `subscribe: true` only
when the watcher is enabled, so every other configuration answers `initialize`
exactly as before. Two resource templates name what can be watched:

| Template | Identifier | Read tool |
|----------|------------|-----------|
| `icloud://calendar/{+calendar}` | a calendar path from `list_calendars` without its leading slash | `get_calendar_changes` |
| `icloud://mail/{+mailbox}` | a mailbox name from `list_mailboxes` | `search_messages` |

`resources/read` of a change feed returns a small JSON pointer: the canonical
URI, the kind, whether the resource is watched now, and the read tool to call.
It returns no collection content and makes no account request.

The server tracks subscriptions through three library hooks, because the stdio
session of the MCP library records no subscription state:

- `resources/subscribe` adds one watch,
- `resources/unsubscribe` removes it,
- a `subscriptions/listen` stream adds its `resourceSubscriptions` list and
  removes it when the stream ends.

A refused subscription is removed from the session again, so the protocol state
and the engine never disagree. The refusal is logged with its reason. The
`resources/read` answer of that URI reports `watched: false` with a reason, so
the caller learns why nothing arrives.

### Limits

| Resource | Limit |
|----------|-------|
| Watches per process | 4 |
| Reports per resource | one per 5 s at most (coalescing); the last change of a window arrives at its end |
| Report content | the resource URI |
| Calendar polls | one per 120 s per watch, 60 s minimum |
| Mail sessions | one per watched mailbox |

## B. Mail: IDLE with bounded recovery

`IDLE` is the only Mail change channel. [Probe 0006](../research/0006-icloud-imap-idle-probe-20261206.md)
measured the cases that section 9 of probe 0005 left open: one `IDLE` session
received an untagged `EXISTS` after another session appended a message, one
session held `IDLE` for 23.5 minutes without a server close, and a new `IDLE`
after `DONE` returned a continuation. Behaviour past 29 minutes stays
unmeasured, and the client re-issues at 25 minutes, so it never waits for that
case. Every limit is a constant, not a tuning knob:

| Resource | Limit |
|----------|-------|
| IDLE sessions | one per watched mailbox, at most 4 by the subscription bound |
| IDLE re-issue | before 25 min, below the 29-minute server timeout that ADR 0007 records |
| Reconnect | exponential backoff from 1 s to 30 s with jitter, reset after a minute of uptime |
| Polling fallback | after two IDLE refusals on one session, `STATUS` every 60 s on that mailbox |
| Session close | the watch cancels the context, which closes the connection and the command |

The client sends `IDLE` only when the server advertised it after login; an
unadvertised command would violate RFC 9051. A tagged refusal leaves the
connection usable, so the session continues on the fallback instead of
reconnecting. The fallback takes its first `STATUS` snapshot before the first
`IDLE`, so a change that arrives during the refusals is still reported.

The fallback compares `MESSAGES` and `UIDNEXT`, so a deletion and an addition
that keep the count still move the marker. A `STATUS` reply without `UIDNEXT`
keeps the watch: it compares the count alone and treats the marker as unknown,
because RFC 9051 lets a server report only the items it maintains.

### Lifecycle and audit

The Mail tool path keeps its fresh-session model: one call, one session, one
close. A watch is the one place with a long-lived Mail session, and it stays
outside the read and mutation semaphores of the tool path. It also consumes no
read rate token: a watch is not a tool call.

A watch writes no audit record. An audit record describes a mutation, and a
change report is not one. The session lifecycle is visible as structured stderr
log lines (`change watch started`, `change watch restarting`, `change watch
stopped`) and in `/status`.

## C. Calendar: polling the sealed token

A watch takes a baseline, then reads the change set of one tick with the sealed
token of `get_calendar_changes`. It reports one change per tick at most, and it
never reads the changes for the caller: a page that holds a change is enough
evidence. A truncated change set continues within a page budget of four reads
per tick; past the budget the watch reports the change and takes a new baseline
on the next tick.

An invalid or expired token returns a classified error, so the watch restarts
with a fresh baseline. A restart loses nothing: the notification only says that
the calendar changed, and the caller reads the changes with its own call.

The interval floor of 60 s keeps one watch below the Calendar read rate limit.
Four watches poll every 120 s, which is 2 requests per minute against a limit of
60.

## D. Host support

Support is uneven, and a record of it decides nothing by itself: the templates
are harmless for a host that ignores them. The legacy `resources/subscribe`
request is what the tested hosts use.

| Host | `resources/subscribe` | `subscriptions/listen` | Source |
|------|----------------------|------------------------|--------|
| VS Code (Copilot agent mode) | yes | no | `mcpServerRequestHandler.ts`, github.com/microsoft/vscode, read 2026-12-05 |
| Zed | yes | no | `crates/context_server/src/types.rs`, github.com/zed-industries/zed, read 2026-12-05 |
| MCP Inspector | yes | yes | `core/mcp/subscriptionAck.ts`, github.com/modelcontextprotocol/inspector, read 2026-12-05 |
| TypeScript SDK client | yes | yes, from `@modelcontextprotocol/client` 2.0.0-alpha.4 | `packages/client/CHANGELOG.md`, read 2026-12-05 |
| Claude Desktop, Cursor, Windsurf, JetBrains AI Assistant | unverified | unverified | vendor documentation silent on 2026-12-05 |
| Continue, Cline | not found in a code search | not found | negative search result, not a vendor statement |

Protocol revision 2026-07-28 replaces `resources/subscribe` with
`subscriptions/listen` and requires the client to list the notification types it
wants. This server tracks both. A host that uses only the legacy request gets
its notifications, and a host that opens a listen stream gets the resource
subscriptions it listed.

### Re-entry conditions

- A host states that it supports neither request: nothing to change, the
  templates stay listed.
- A host records a per-URI filter that this server cannot serve: add the filter
  path to the subscription tracking.
- The library adds a subscription store to the stdio session: replace the three
  hooks with that store.

## E. Contacts: one interface, no code

`watch.Source` is the only extension point: `Watch(ctx, id, changed)` runs until
the context ends. Calendar and Mail implement it. Contacts will implement it as
a third source when the Contacts change tool lands, with no change to the engine,
the resource templates, or the bounds. Until then `KindContacts` has no source,
so a Contacts subscription is refused as unsupported and no Contacts code is
touched by this decision.

## Open questions and live evidence

[Probe 0006](../research/0006-icloud-imap-idle-probe-20261206.md) measured the
Mail facts that this decision needs: an untagged `EXISTS` after another session
delivered a message, an `IDLE` held for 23.5 minutes without a server close, and
a re-issue after `DONE` that returned a continuation. The client still re-issues
at 25 minutes, below the 29-minute timeout that ADR 0007 records, so a session
never waits for a server close.

These points need a live account before the release, and they change no code if
they hold:

1. A calendar poll every 120 s for an hour does not hit a server-side throttle,
   and the sealed token stays valid across that hour.
2. A subscription survives a network drop and a resume within the backoff
   window.
3. A server-initiated `IDLE` close, a `BYE` or a tagged `NO`, restarts the watch
   instead of ending it as an authentication failure.

## Consequences

- One watcher costs one goroutine per watch and, for Mail, one IMAP session per
  watched mailbox.
- The Calendar request count of a watch is fixed and small.
- A host that ignores resources sees no change to `tools/list`, to `initialize`
  beyond the resources capability, or to the instruction text.
- The watcher removes the need for a model to poll a read tool in a loop.
