# Reminders

Reminders are an optional domain. They work only on macOS 14 or later, in the
logged-in user session of the Mac that runs `icloud-mcp`. They do not use the
Apple ID email or app-specific password. The shared macOS helper app,
`IcloudMcpHelper.app`, reads and changes reminders through EventKit, and the
macOS privacy grant (TCC) belongs to that helper.

Setup, the authorize command, troubleshooting, and the upgrade from the previous
helper app are in [macOS helper](macos-helper.md).

On Linux and Windows the domain stays unavailable: `icloud_capabilities`
reports reason `not_darwin`, and the tools return `unavailable`.

## Configuration

```bash
ICLOUD_MCP_ENABLE_REMINDERS=true
ICLOUD_MCP_PERMISSIONS=reminders.read,reminders.write
ICLOUD_MCP_RESOURCE_SCOPES=reminders.read=<list id>;reminders.write=<list id>
```

`reminders.lists` adds `create_reminder_list` and `update_reminder_list`, and
`reminders.lists.delete` adds `delete_reminder_list`. Both need
`reminders.read`. Neither `reminders.write` nor `reminders.delete` implies
them.

The list scopes are the exception to the general fallback rules:
`reminders.lists` does not fall back to `reminders.read`, and
`reminders.lists.delete` falls back to `reminders.lists` only. The example
above therefore scopes the reminder tools alone. Add
`reminders.lists=<list id>` and `reminders.lists.delete=<list id>` to keep a
caller from updating or deleting another list.

`list_reminder_lists` returns the list identifiers. A permission list with only
`reminders.*` tokens needs no Apple ID email or password. Without
`ICLOUD_MCP_PERMISSIONS`, the legacy defaults keep Calendar on, so the Calendar
credentials stay required. Every preset of `icloud-mcp setup` also enables
Calendar, so a preset always needs the app-specific password.

## Requirements and limits

- The helper exits after 60 seconds without a connection. The next tool call
  starts it again. A pending video import of Photos can keep it longer. See
  [macOS helper](macos-helper.md).
- Limits: 500 lists; search returns at most 200 reminders (default 50), takes at
  most 50 list ids, 256 bytes of text, and a due range of at most 366 days.
  Title at most 1,024 bytes, notes at most 32 KiB, url at most 2,048 bytes with
  scheme http, https, or mailto. Longer stored notes come back truncated with
  `notes_truncated: true`.
- Not exposed: subtasks, tags, sections, smart lists, flags, and images.
  [Decision 0021](decisions/0021-reminders-subtasks-tags.md) records the probe
  of 2026-12-31. The macOS 27.3 and iOS 27.3 SDKs expose no public EventKit
  API for subtasks or tags. Read and write therefore stay no-go. A reminder
  has one recurrence rule: a write replaces the stored rule and drops any
  second rule that another app added.
- At most 5 alarms. A relative offset stays within one year, in both
  directions. A geofence radius is 1 to 10,000 m. A recurrence interval is 1
  to 999, an end count is 1 to 999, and a set position is -5 to 5 without 0.
- Resource scopes take list identifiers, at most 50 for each action. With a
  restricted write or delete scope, update and delete read the reminder first;
  a reminder in another list never reaches the write. A `reminders.read` or
  `reminders.write` scope does not restrict `update_reminder_list` or
  `delete_reminder_list`: only the two list scopes do.

## Data shapes

- `notes` and `url` are `null` when absent or empty. A JSON `null` in
  `update_reminder` clears them.
- `due` and `start` are `YYYY-MM-DD` (all-day) or an RFC 3339 date-time.
  Timed values come back in UTC `Z` form, with `due_time_zone` set to an IANA
  name, or empty when the value floats.
- A reminder with an all-day `due` returns `due` and `start` as
  `YYYY-MM-DD`.
- An all-day `start` without a `due`, or with a timed `due`, can come back as a
  timed value. EventKit stores it that way.
- The caller owns `start`. A create without `start` gives `null`. An update
  that does not set `start` keeps the current value, also when `due` changes.
- `last_modified` is an RFC 3339 UTC timestamp with exactly millisecond
  precision. `update_reminder` and `delete_reminder` need it as
  `if_last_modified`.
- `location` is free text of at most 1,024 bytes on one line. JSON `null`
  clears it.
- `completion_date` is an RFC 3339 date-time with an offset. A value marks the
  reminder complete. JSON `null` clears the date and the completion.
  `completed: false` also clears the date, so a call cannot set both.
- `alarms` replaces every stored alarm. JSON `null`, or `[]`, clears them.
- `recurrence` replaces the stored rule. JSON `null` clears it.

## Alarms

Each alarm sets exactly one of three forms:

```json
{"absolute": "2026-12-24T08:00:00+01:00"}
{"relative_seconds": -600}
{"proximity": "enter", "location": {"title": "Shop", "latitude": 45.764043, "longitude": 4.835659, "radius_m": 150}}
```

`absolute` fires at that instant. `relative_seconds` counts from the due value,
so a negative value fires before it. `proximity` fires when the person enters
or leaves the place, and needs `location`: a title of at most 1,024 bytes,
latitude, longitude, and an optional radius. Proximity alarms have no macOS
interface, so macOS shows them only as a stored alarm.

`notify_at_due` adds one absolute alarm at the due instant and keeps the other
alarms. A create with a timed `due` notifies by default, as a reminder created
in Reminders.app does. `notify_at_due: false` on a create adds nothing. A
second write with the same due does not add a second alarm, and a refresh of
the due time adds the new instant. Use `alarms` instead, never with
`notify_at_due: true` in the same call.

A due value alone does not notify: EventKit keeps the due date as display
metadata, so the alarm is the part that fires.

## Recurrence

```json
{
  "frequency": "monthly",
  "interval": 1,
  "days_of_week": ["FR"],
  "set_positions": [-1],
  "end": {"count": 6}
}
```

`frequency` is `daily`, `weekly`, `monthly`, or `yearly`; EventKit has no
hourly or per-minute rule. `interval` repeats every N periods and defaults to
1. The day fields are `days_of_week` with ISO codes `MO` to `SU`,
`days_of_month` 1 to 31, `months_of_year` 1 to 12, `weeks_of_year` 1 to 53,
and `days_of_year` 1 to 366. `set_positions` gives one position for each
`days_of_week` entry, so `["FR"]` with `[-1]` means the last Friday of the
month. `end` stops after `count` occurrences or at `until`, never both, and a
rule without `end` repeats until the reminder is completed.

## Lists

`create_reminder_list` adds a list to the default Reminders account, which is
the iCloud account on a Mac signed in to iCloud, and takes an optional hex
color. A title that another list of that account already uses is refused with
`list_exists`. `update_reminder_list` renames or recolors one list.

A color change can be ignored by iCloud for a calDAV list. The result always
carries the stored `color` and `color_applied`; `false` means the store kept
the old color, so report that instead of assuming the change.

`delete_reminder_list` needs the exact current title in `confirm_name` and
refuses the default list. A list that still holds reminders is refused with
`list_not_empty` until the call also sets `delete_reminders=true`, which
deletes every reminder in it. The result reports `deleted_reminders`.

`list_reminder_lists` reports `color` as `#RRGGBB` or `#RRGGBBAA`, or `null`
when the store reports no RGB color.

## Concurrent writes

The helper compares `if_last_modified` with the stored value right before the
save. A mismatch returns `conflict` with reason `stale` and
`current_last_modified`.

The helper runs one write at a time. A write that arrives while another one
runs gets `unavailable` with reason `busy` and does not run. An update that runs
after another one with the old `if_last_modified` gets `conflict`.

Each `icloud-mcp` process starts its own helper, with a new random socket name
and its own session token. Two server processes of the same user run two
helpers. Each helper serializes only its own writes, so the two helpers can
write to the same reminder at the same time. Another app, such as Reminders,
can also write at the same time. EventKit
accepts such a stale save without an error and can merge the text of both
writes, for example two titles into one string. After each update the helper
compares the saved title, notes, and url with the request. When they differ,
the result is `conflict` with reason `stale`, and the reminder keeps the merged
value that EventKit stored. Both writers can get `conflict`. Re-read the
reminder with `get_reminder` and decide on a new update with its
`last_modified`. The helper does not undo the merge.

A create, update, or delete that loses its reply after dispatch returns
`outcome_unknown`. A helper `timeout` reply to a write also returns
`outcome_unknown`: the helper stops waiting after 10 seconds, but EventKit can
still save the change. The client never repeats it. Read the reminder, or search
for a created one, before a retry. The helper runs one write at a time. While a
write still runs, also after it timed out, the helper refuses a new create,
update, or delete with `unavailable` and reason `busy`; that write did not run,
so retry it later. A write that timed out before it started does not run.

## Boundaries

The helper serves only the domains that the launching client enables. A request
for a domain that the client did not enable returns `authorization` with reason
`domain_not_enabled`. A request for a domain that the build does not serve
returns `validation` with reason `unknown_domain`. The helper accepts
only the signed `icloud-mcp` binary as its client. See
[macOS helper](macos-helper.md#boundaries) for the signature rules.

## Errors

See [Reminders errors](error-codes.md#reminders) for the reasons.
