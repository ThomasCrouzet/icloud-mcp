# 0021 Reminders subtasks and tags: no public EventKit API

- Status: no-go for read, no-go for write. Probed 2026-12-31.
- Issue: #442.
- Scope: the Reminders domain of the signed macOS helper. No tool, no helper
  change, and no new variable.
- Decision owner: maintainers.

## Question

Issue #442 asks whether reminder subtasks and tags can be read or written
through public EventKit API. The Reminders domain supports macOS 14 or later.
This record answers from public evidence only: the SDK headers, the Swift
interfaces, and the Apple documentation. The probe requested no Reminders
access and read no real list.

## Evidence

The probe ran on 2026-12-31. The host runs macOS 27.3.1 (build 26C91) with
Xcode 27.3 (build 27C47). Two SDKs were read, both version 27.3:

| SDK | Directory | Version |
|-----|-----------|---------|
| macOS | MacOSX27.3.sdk | 27.3 |
| iOS | iPhoneOS27.3.sdk | 27.3 |

Both sit under /Applications/Xcode.app/Contents/Developer/Platforms. In each
SDK the probe read the headers of
System/Library/Frameworks/EventKit.framework/Headers. The headers are
EKReminder.h, EKCalendarItem.h, EKObject.h, EKEventStore.h, EKCalendar.h,
EventKit.h, EventKitDefines.h, and EventKit.apinotes. The macOS and iOS copies
of EKReminder.h, EKCalendarItem.h, EKObject.h, EKEventStore.h, and EKCalendar.h
are byte-identical. `diff` exits 0 on each pair.

### Public interface of the reminder classes

| Class | Header | Class availability mark | Public members |
|-------|--------|------------------------|----------------|
| EKReminder | EKReminder.h | NS_CLASS_AVAILABLE(10_8, 6_0), macOS 10.8 and iOS 6.0 | +reminderWithEventStore:, startDateComponents, dueDateComponents, completed, completionDate, priority |
| EKCalendarItem | EKCalendarItem.h | NS_CLASS_AVAILABLE(10_8, 5_0), macOS 10.8 and iOS 5.0 | calendar, calendarItemIdentifier, calendarItemExternalIdentifier, title, location, notes, URL, lastModifiedDate, creationDate, timeZone, hasAlarms, hasRecurrenceRules, hasAttendees, hasNotes, attendees, alarms, addAlarm:, removeAlarm:, recurrenceRules, addRecurrenceRule:, removeRecurrenceRule:, and the deprecated UUID |
| EKObject, parent of EKCalendarItem | EKObject.h | NS_CLASS_AVAILABLE(10_8, 13_0), macOS 10.8 and iOS 13.0 | hasChanges, new, reset, rollback, refresh |

No member names a subtask, a parent, a child, or a tag. EKEventStore.h fetches
reminders with calendarItemWithIdentifier:, predicateForRemindersInCalendars:,
and fetchRemindersMatchingPredicate:completion:. It saves with
saveReminder:commit:error: and removes with removeReminder:commit:error:.
None of these takes a subtask or tag argument. A grep of every EventKit header
in both SDKs searched for subtask, sub-task, parent, child, and tag. It matches
only the YAML key Tags: in EventKit.apinotes and two unrelated comments.

### Availability marks

The newest marks in the EventKit headers of both SDKs are macOS 14.0 on the
three access-request methods of EKEventStore, among them
requestFullAccessToRemindersWithCompletion:, and macOS 12.0 on the virtual
conference types. Every member of EKReminder, EKCalendarItem, and EKObject
carries macOS 10.8. No member of these classes is new in macOS 14 or later.
The public surface is therefore the same on every version that the Reminders
domain supports.

### Swift interfaces

The EventKit.swiftmodule of each SDK holds only Swift-native additions, such
as EKEventStore.EventStoreChanged (macOS 26 and iOS 26). The Objective-C
classes reach Swift through the umbrella header EventKit.h. The command
`xcrun swift symbolgraph-extract -module-name EventKit` dumped the full public
Swift surface. It found 561 symbols for target arm64-apple-macos27.3 and 556
for arm64-apple-ios27.3. EKReminder exposes 6 members, EKCalendarItem 21, and
EKObject 5. These are the same members that the headers list. No symbol of the
module matches subtask, tag, parent, or child.

### Compiled probe

Two small programs ran inside the rules of the issue. They only compile or
list selectors. They create no EKEventStore and request no access.

- probe_selectors.m lists the runtime methods and properties of EKObject,
  EKCalendarItem, and EKReminder through the Objective-C runtime. It compiled
  and ran against the macOS 27.3 SDK (exit 0). It compiled against the
  iPhoneOS 27.3 SDK (exit 0). It did not run on iOS, because the probe used no
  simulator.
- probe.swift references every public member listed above. It typechecks
  against the macOS 27.3 SDK and the iPhoneOS 27.3 SDK (exit 0 each).

The runtime listing adds one fact. EKReminder answers the runtime-only
selectors parentID, setParentID:, and clearParentID. EKCalendarItem answers
externalModificationTag and setExternalModificationTag:. None of these appears
in the public headers, in EventKit.apinotes, or in the Swift symbol graphs.
They are private API. externalModificationTag is a sync token, not a Reminders
tag. CONTRIBUTING.md forbids private or reverse-engineered Apple APIs, so the
project cannot call any of them.

### Apple documentation

The page for EKReminder on developer.apple.com lists the same members as
EKReminder.h and no subtask or tag API (read 2026-12-31). Apple Developer
Forums threads about fetching reminder subtasks say the same. This secondary
evidence agrees with the SDK evidence. The SDK evidence is decisive.

## Decision

Read and write are decided apart. Both are no-go today. A future public read
API would reopen only the read rows.

| Surface | Decision | Decisive evidence |
|---------|----------|-------------------|
| Read subtask links in get_reminder and search_reminders | No-go | No public member of EKReminder, EKCalendarItem, or EKObject exposes a parent or child link in either SDK 27.3. The runtime-only parentID selectors are private API. |
| Read tags in get_reminder and search_reminders | No-go | No public member exposes a tag. Neither symbol graph holds a tag symbol. |
| Write subtask links | No-go | No public setter exists. saveReminder:commit:error: saves the public members only. |
| Write tags | No-go | No public setter exists. |

## Consequences

- get_reminder and search_reminders keep their current schemas. Subtasks and
  tags stay out of the tool schemas and the output schemas.
- The permission tokens do not change. reminders.read and reminders.write keep
  their current meaning. No new token is added.
- The known limits of docs/reminders.md name this record.
- The implementation criteria of #442 stay open: fake EventKit tests, live
  checks on icloud-mcp-test-* lists, schema updates, and guard tests. This
  record answers the probe and the go/no-go only.

## Re-entry conditions

Reopen this decision when one of these holds:

1. Apple ships a public EventKit API for reminder subtasks or tags. A shipping
   macOS SDK declares the member in its EventKit headers. The member is
   available on macOS 14 or later. Apple documents it on developer.apple.com.
   Then re-probe read and write apart, with the bounds of the existing
   reminder tools.
2. Apple documents another supported interface for these fields. It keeps the
   project rules: a public framework, no private API, no AppleScript, no new
   credential, and no new network destination.

Until one holds, runtime-only selectors such as parentID stay forbidden
private API. Encoding subtasks or tags in the notes field also stays rejected,
as issue #442 states.

## References

- Issue #442, "Reminders: probe subtasks and tags".
- Headers of MacOSX27.3.sdk and iPhoneOS27.3.sdk (SDK version 27.3, Xcode
  27.3): EKReminder.h, EKCalendarItem.h, EKObject.h, EKEventStore.h,
  EKCalendar.h, EventKit.apinotes, in
  System/Library/Frameworks/EventKit.framework/Headers.
- Swift symbol graphs of the EventKit module, targets arm64-apple-macos27.3
  (561 symbols) and arm64-apple-ios27.3 (556 symbols), extracted 2026-12-31.
- [Apple Developer Documentation, EKReminder](https://developer.apple.com/documentation/eventkit/ekreminder),
  read 2026-12-31.
- [Contributing](../../CONTRIBUTING.md), the ban on private Apple APIs.
- [Reminders](../reminders.md), the known limits that name this record.
