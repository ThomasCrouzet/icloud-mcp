# Prompts

`icloud-mcp` ships three MCP prompts. A prompt is a short text recipe for a
common task, and a host that shows prompts shows each one as a command. The
server runs no tool when it renders a prompt: the model reads the recipe and
calls the tools itself.

## When a prompt appears

A prompt appears in `prompts/list` only when the tools that its recipe can name
are enabled in this process. The server derives both lists from one capability
plan, so a recipe never names a tool that `tools/list` omits. The same rule
hides every prompt from a configuration without a read domain.

| Prompt | Needs at least one of | Tools it can name |
|---|---|---|
| `daily_brief` | Calendar read, Reminders read, Mail read | `search_events`, `search_reminders`, `search_messages`, `list_mailboxes` |
| `plan_week` | Calendar read | `search_events`, `find_free_slots` |
| `triage_inbox` | Mail read | `search_messages`, `list_mailboxes`, `get_message` |

`daily_brief` follows the domains that are on. With Calendar read and Mail read
only, it carries two steps instead of three.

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

### `triage_inbox`

Sorts recent unread mail into suggested actions. It changes nothing.

The recipe calls `search_messages` with `unseen_only` true, then `get_message`
for a message that the subject alone does not explain. The model groups the
messages into reply now, act, read later, and ignore, and it names the sender
and the subject of each message.

The prompt tells the model to state each action and to wait for your
confirmation. It asks for no effect and it calls no effect tool.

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

A request carries at most four arguments, and an unknown argument name is
refused. An empty value counts as an omitted argument, because several hosts
send every declared argument.

The recipe carries each value as text. A date argument therefore sets the day of
the recipe, and the server reads no calendar. The model computes today from its
own clock.

## Safety rules

- A prompt names read tools only. It changes no data, and it sends no mail.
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
