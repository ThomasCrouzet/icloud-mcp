# 0008 No Apple Notes support until Apple publishes a framework

- Status: no-go, accepted 2026-12-05.
- Issue: #286.
- Scope: the whole product. No tool, no helper domain, and no new variable.
- Decision owner: maintainers.

## Decision

Do not add an Apple Notes domain. Notes stays out of scope in the README, the
architecture page, and the threat model.

| Path | Decision | Decisive reason |
|------|----------|-----------------|
| Public framework for macOS or iOS | None exists | Apple publishes EventKit, Contacts, and Mail protocols, but no Notes API. No entitlement or framework reads or writes Notes. |
| Notes.app AppleScript dictionary | No-go | It needs the Automation privacy grant for a second app, returns HTML bodies, cannot read a locked note, slows down on a large account, and has changed between macOS versions. It also runs outside the one signed helper, which breaks the single-grant design of the macOS helper. |
| Direct read of the Notes database | No-go | The store is a private format. Reading or writing it is out of scope for a public project and would break on a macOS update. |
| Legacy IMAP notes | No-go | Only notes that were never upgraded stay in the IMAP `Notes` mailbox as `com.apple.mail-note`. A note that a user edited on an Apple device has left that mailbox. A tool would silently miss most notes. |
| `notes.*` App Intents schemas | No-go | They let a third-party app expose its own notes. They give no access to Apple Notes. |
| Shortcuts actions | No-go | A Shortcuts action can create or append to a note, but append needs an interactively chosen note, and `shortcuts run` is arbitrary execution. Neither fits a bounded, non-interactive tool. |

The common thread is that every path either needs a second privacy grant for
arbitrary automation, reads a private store, or covers only a part of the data.
Each one breaks a rule this project keeps: one signed helper with one grant,
public interfaces only, and no silent partial answer.

## What a re-entry needs

Reopen the decision only when Apple ships a supported interface, for example:

1. A public Notes framework for macOS or iOS with read and write access to the
   account, published in the SDK and documented by Apple.
2. A stable App Intents or Shortcuts action surface that reads and writes notes
   without an interactive choice per note and without arbitrary command
   execution.
3. Apple documentation of a supported export protocol, such as an account-wide
   Notes protocol with an allowlisted host, in the shape of CalDAV for Calendar.

Any of these also needs the usual work: a bounded tool surface, a permission
token per effect, a resource scope, redaction, mutation audit records, and live
evidence on a disposable account. The one signed helper would carry the new
domain, so the macOS privacy grant stays with `IcloudMcpHelper.app`.

## Consequences

- An operator who asks for notes support gets `unavailable`, not a partial
  domain. The support matrix keeps Notes out of the tool list.
- The Reminders helper stays the only event-store consumer, which keeps one
  privacy grant and one socket protocol.
- Mail keeps no `Notes` mailbox special case: that mailbox is an ordinary
  mailbox if an account still has one, and its messages are read as mail.

## References

- Issue #286 and its research comment, 2026-12-05.
- [Platform support](../platform-support.md).
- [Architecture](../architecture.md) for the scope of the tool surface.
