# Change notifications

An agent cannot learn that a message or an event changed without
polling a read tool and comparing results. `ICLOUD_MCP_ENABLE_WATCHER=true` adds
MCP resource subscriptions: the server reports that one collection changed, and
the agent reads the change with the tool it already has.

The watcher is off by default. It adds no tool and no capability.

Decision record: [ADR 0010](decisions/0010-change-notifications.md).

## What a subscription covers

| Resource URI | Collection | Read the change with |
|--------------|------------|----------------------|
| `icloud://calendar/<path>` | one calendar; `<path>` is a `list_calendars` path without its leading slash | `get_calendar_changes`, then one `search_events` after a new baseline |
| `icloud://mail/<mailbox>` | one mailbox; `<mailbox>` is a `list_mailboxes` name | `search_messages`, or `get_message` for a known message |

Example, for the calendar path `/1234/calendars/home/`:

```text
resources/subscribe   {"uri": "icloud://calendar/1234/calendars/home/"}
resources/unsubscribe {"uri": "icloud://calendar/1234/calendars/home/"}
```

A notification is one message and one field:

```json
{"jsonrpc":"2.0","method":"notifications/resources/updated","params":{"uri":"icloud://calendar/1234/calendars/home/"}}
```

The notification never carries an event, a message, a subject, or a count. Read
the collection with the tools so that scopes, redaction, and result limits apply.

Any spelling of one collection names the same watch: the readable form
`icloud://calendar/1234/calendars/home/`, the encoded form that the template
produces `icloud://calendar/%2F1234%2Fcalendars%2Fhome%2F`, and the form with a
second slash `icloud://calendar//1234/calendars/home/` share one watch, one
subscription slot, and one unsubscribe. The server refuses a third leading slash
and an encoded `://` with `invalid_uri`, because their canonical URI does not
parse back.

`resources/read` of a change feed returns a pointer, not content:

```json
{"uri":"icloud://calendar/1234/calendars/home/","kind":"calendar","watched":true,"read":"Call get_calendar_changes with sync_token to read what changed. Call it once without sync_token for a baseline."}
```

`watched` is `false` when the URI is not subscribed now, and `reason` states why
nothing arrives when the subscription was refused.

## Limits

| Resource | Limit |
|----------|-------|
| Watches per server process | 4 |
| Reports per collection | one per 5 s at most |
| Calendar polling | every 120 s per watched calendar, never below 60 s |
| Mail sessions | one IMAP `IDLE` session per watched mailbox |
| Mail `IDLE` re-issue | every 25 min, below the 29-minute server timeout |
| Mail reconnect | exponential backoff from 1 s to 30 s with jitter |
| Mail polling fallback | `STATUS` every 60 s after two `IDLE` refusals on one session |

A subscription is refused when the domain read capability is off, when the
collection is outside `ICLOUD_MCP_RESOURCE_SCOPES`, or when a calendar path
cannot name a calendar. The refusal is logged, and the URI is removed from the
session again, so the client never believes it is watching something the server
dropped. Existence needs the account, so a calendar watch proves it on its first
poll.

A watched calendar that the account no longer serves, which is a calendar that
was deleted or one the account may no longer read, ends its watch after three
consecutive permanent failures. The server sends one last report, writes one
`change watch ended` line, and frees the slot for another subscription. A
transient failure never ends a watch: it restarts with the bounded backoff.

A change that lands inside the 5 s window sends nothing at once. It arrives when
the window ends, so the last change of a burst is never lost.

A calendar watch continues from the sync token of its last good poll. A poll that
fails keeps that token, so the next poll reports every change the failed one did
not deliver. One poll reads at most four pages of a change set; a longer one
continues on the next poll from the continuation it kept. When the token can no
longer deliver the change set, which is an expired token or a change set above
the sync response limit, the watch takes a new baseline and sends one report
first: a change may have landed where the old token would have found it, so read
the calendar again.

## Mail session model

Every Mail tool call still opens one session and closes it. A watch is the only
long-lived Mail session: it stays outside the read and mutation slots of the
tool path and consumes no read rate token, because a watch is not a tool call.

A watch writes no audit record. An audit record describes a mutation. The
session lifecycle appears as structured stderr lines (`change watch started`,
`change watch restarting`, `change watch stopped`, `change watch ended`) and in
the health check.

## Reporting the state

`icloud-mcp -doctor` adds one line, computed from the configuration with no
network access:

```text
watcher: ready max_subscriptions=4 calendar_poll_s=120 mail_idle_refresh_s=1500
```

The health endpoint `-health` reports the same state when the watcher is on:
`domains.watcher` in the domain map, and a `watcher` object under `rateLimits`
with the watched URIs, the refusal counts, the report count, the restart count,
and the limits in force.

## Host support

Resource subscriptions are optional in MCP, and host support differs. VS Code
with Copilot agent mode, Zed, and the MCP Inspector send `resources/subscribe`.
The Inspector and the current TypeScript SDK client also open a
`subscriptions/listen` stream. Several hosts document nothing either way. When a
host ignores the templates, nothing changes for the other tools.

If a host sends neither request, the model still learns nothing. Read the change
with `get_calendar_changes` and `search_messages` in that case.

## What needs a live account

[Probe 0006](research/0006-icloud-imap-idle-probe-20261206.md) measured the Mail
side on 2026-12-06: one `IDLE` session received an untagged `EXISTS` after
another session delivered a message, one hold lasted 23.5 minutes with no server
close, and the re-issue after `DONE` returned a continuation. Behaviour past 29
minutes stays unmeasured, and the client re-issues at 25 minutes, so it never
waits for that case.

These points are measured on a live account before the release:

- one hour of calendar polling at 120 s with a valid sealed token,
- a subscription that survives a network drop,
- a server-initiated `IDLE` close, and the restart that follows it.
