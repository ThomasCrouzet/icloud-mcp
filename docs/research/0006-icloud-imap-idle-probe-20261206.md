# 0006 iCloud IMAP IDLE probe, 2026-12-06

Sanitized record of the live `IDLE` probe that closes the long-session evidence
gap of issue #279. The decision it supports is in
[decision 0010](../decisions/0010-change-notifications.md). It completes
[section 9 of probe 0005](0005-icloud-imap-probe-20261205.md), which measured a
five-second open only.

- Probe date: 2026-12-06.
- Target: the real iCloud IMAP service, `imap.mail.me.com` on port 993, one
  app-specific password, two sessions.
- Test data: one scratch mailbox named `icloud-mcp-test-idle-<random>`. The probe
  appended synthetic messages only and read no personal message.
- Cleanup: the run deleted the scratch mailbox, and a later `LIST` returned none.
- Sanitization: no account identifier, no password, no mailbox name outside the
  test prefix, no message content.
- Duration: one `IDLE` command held for 1409 s, and no server-initiated close in
  the whole run.

A case status is the tagged result the client saw. `OK` means the server
accepted the command.

## 1. Change from another session during IDLE

A second session appended a synthetic message to the watched mailbox while the
first session was in `IDLE`. The `IDLE` session received one untagged `EXISTS`
and no other untagged response. The server kept the command open.

This is the fact that [decision 0010](../decisions/0010-change-notifications.md)
needs: one `IDLE` session observes a delivery that another client made.

## 2. Long IDLE session

| Fact | Value |
|------|-------|
| Requested hold | 1409 s (23.5 min) |
| Held | 1409 s |
| Server close before the hold ended | no |
| End of the hold | tagged `OK` after the client sent `DONE`, 60 ms |

The server did not close the session during 23.5 minutes of `IDLE`.

## 3. Re-issue after DONE

The next `IDLE` after `DONE` returned a continuation, and the client sent its
`DONE`. The tagged result was `OK` 1 ms later. A `NOOP` after that answered
`OK`, so the connection stayed usable.

## 4. What this probe does not measure

- Behaviour past 29 minutes. The client re-issues `IDLE` at 25 minutes, so this
  case stays untested by design, not by accident.
- A server-initiated close during `IDLE`, and the tagged status that carries it.
- A change that arrives while the session sits between two `IDLE` windows.
