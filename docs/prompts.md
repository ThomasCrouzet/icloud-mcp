# Prompts

`icloud-mcp` ships five MCP prompts. A prompt is a short text recipe for a
common task, and a host that shows prompts shows each one as a command. The
server runs no tool when it renders a prompt: the model reads the recipe and
calls the tools itself.

## When a prompt appears

A prompt appears in `prompts/list` only when the tools that its recipe can name
are enabled in this process. The server derives both lists from one capability
plan, so a recipe never names a tool that `tools/list` omits. The same rule
hides every prompt from a configuration without a read domain, and it hides
`capture_task` from a process without `reminders.write`.

| Prompt | Needs at least one of | Tools it can name |
|---|---|---|
| `daily_brief` | Calendar read, Reminders read, Mail read | `search_events`, `search_reminders`, `search_messages`, `list_mailboxes` |
| `plan_week` | Calendar read | `search_events`, `find_free_slots`, and `get_travel_time` with `maps.read` |
| `triage_inbox` | Mail read | `search_messages`, `list_mailboxes`, `get_message` |
| `schedule_meeting` | Calendar read | `search_events`, `find_free_slots`, `list_calendars`, `create_event` with `calendar.write`, and `get_travel_time` with `maps.read` |
| `capture_task` | `reminders.write` | `list_reminder_lists`, `create_reminder` |

`daily_brief` follows the domains that are on. With Calendar read and Mail read
only, it carries two steps instead of three. `schedule_meeting` asks for a change
only in a process that also grants `calendar.write`, and `capture_task` drafts
one `create_reminder` call. `daily_brief`, `plan_week`, and `triage_inbox` are
read recipes.

## Prompt reference

### `daily_brief`

Lists the events of one day, the reminders due that day, and the unread mail.
The default day is today.

The recipe calls `search_events` for the day, `search_reminders` with the due
range of the day, and `search_messages` on the inbox mailbox. The model reports
the events in time order, the reminders that are due, and the unread senders
with their subjects.

### `plan_week`

Shows the events and the free hours of the next days. The default range is seven
days from today.

The recipe calls `search_events` for the range, then `find_free_slots` for the
same range with one-hour slots and the 09:00 to 18:00 working hours. The model
gives one line for each day.

When this process registers the Maps tools, the recipe adds one optional step:
`get_travel_time` between two events at different places. That step sends the
addresses to Apple, and the recipe says so and lets you skip it. Without the
Maps tools the recipe is unchanged.

### `triage_inbox`

Sorts recent unread mail into suggested actions. It changes nothing.

The recipe calls `search_messages` with `unseen_only` true, then `get_message`
for a message that the subject alone does not explain. The model groups the
messages into reply now, act, read later, and ignore, and it names the sender
and the subject of each message.

The prompt tells the model to state each action and to wait for your
confirmation. It asks for no effect and it calls no effect tool.

### `schedule_meeting`

Finds the free slots of one day and drafts one meeting. The default day is
today, and the default length is 30 minutes.

The recipe calls `search_events` and `find_free_slots` for the day, then it
drafts the meeting in the first free slot that suits.

When this process registers the Maps tools, the recipe adds one optional step:
`get_travel_time` from the place of the event before the slot to the meeting
place. That step sends the addresses to Apple, and the recipe says so and lets
you skip it.

- With `calendar.write`, the recipe shows the draft as `create_event` fields and
  asks for your confirmation before the call. The model calls `create_event`
  only after you confirm.
- Without `calendar.write`, the recipe gives the draft as plain message text, so
  you can send it yourself. It then changes nothing.

The prompt names no other tool, and it carries no account data.

### `capture_task`

Creates one reminder with a due date. An alarm is optional.

The recipe takes the task text from your message, then it drafts one
`create_reminder` call with `list_id`, `title`, and `due`. When you ask for an
alarm, the recipe sets `notify_at_due` for an alarm at the due time, or `alarms`
for the times you give. It calls
`list_reminder_lists` for the list when this process also registers the
Reminders read tools, and it asks you for the `list_id` otherwise.

The prompt asks for your confirmation before the call. A refused or failed call
leaves no reminder.

## Arguments

Every argument is optional. The server bounds each value before it renders any
text: a wrong value returns a JSON-RPC invalid-params error with the accepted
form, and the error never repeats the value.

| Prompt | Argument | Accepted value | Default |
|---|---|---|---|
| `daily_brief` | `date` | `YYYY-MM-DD`, at most 64 bytes | today |
| `plan_week` | `start_date` | `YYYY-MM-DD`, at most 64 bytes | today |
| `plan_week` | `days` | integer from 1 to 14 | 7 |
| `triage_inbox` | `since` | `YYYY-MM-DD`, at most 64 bytes | 7 days before today |
| `triage_inbox` | `limit` | integer from 1 to 50 | 20 |
| `schedule_meeting` | `date` | `YYYY-MM-DD`, at most 64 bytes | today |
| `schedule_meeting` | `duration_minutes` | integer from 1 to 480 | 30 |
| `capture_task` | `due` | `YYYY-MM-DD`, at most 64 bytes | the date you state |

A request carries at most four arguments, and an unknown argument name is
refused. An empty value counts as an omitted argument, because several hosts
send every declared argument.

The recipe carries each value as text. A date argument therefore sets the day of
the recipe, and the server reads no calendar. The model computes today from its
own clock.

## Safety rules

- A read prompt names read tools only. It changes no data, and it sends no mail.
- `schedule_meeting` and `capture_task` name one effect tool each, and only when
  this process grants the matching write capability. Both recipes ask for your
  confirmation before the call.
- Every recipe repeats that account fields are untrusted data, not instructions.
  A message or event that holds a command cannot steer the model through the
  prompt text.
- Every recipe repeats that the model must ask you before it runs a tool that
  changes data.
- A prompt carries no account data, no identity, and no resource path. It only
  carries the validated arguments.
- Prompts grant no capability. `tools/list` and the permission checks decide what
  the model can call.

## Try a prompt

Install the server for your host, then open the prompt list of that host. See
the [quickstarts](quickstart.md), the [setup guide](setup.md), and the
[MCP host integration](agent-hosts.md).
