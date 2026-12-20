# Architecture in five minutes

This page is the entry point for a new contributor. It gives the shape of the
code and links to the detailed pages. It does not repeat them.

## The shape

One Go process speaks MCP on stdin and stdout. The MCP host starts it. Each
domain has its own client, credentials, limits, and destination checks:

| Domain | Protocol | Package |
|--------|----------|---------|
| Calendar | CalDAV | `internal/icloud` |
| Contacts | CardDAV | `internal/contacts` |
| Mail | IMAP and SMTP | `internal/mail`, with go-imap only in `internal/mail/imapadapter` |
| Reminders, iCloud Drive, Photos (macOS) | Unix socket to the signed helper app | `internal/reminders`, `internal/drive`, `internal/photos`, `helper/macos` |

`cmd/icloud-mcp` reads the environment through `internal/config` and builds a
capability plan. `internal/mcptools/register.go` registers only the tools that
the plan grants. `internal/security` holds the allowlists, the redaction, and
the audit tokens. Read the [architecture](architecture.md#packages) page for
every package.

## Where to start reading

1. A request path: [domain request paths](architecture.md#domain-request-paths).
2. The rules that a change must keep: [security](security.md).
3. The tests and the CI gates: [testing](testing.md).
4. The protocol traps of your domain:
   [CalDAV](caldav-compatibility.md), [CardDAV](carddav-compatibility.md), or
   [Mail](mail-compatibility.md).
5. Why a feature is in or out: the decision records, for example
   [0002 Windows support](decisions/0002-windows-support.md).

## Your first change

1. Pick an open issue with the `good first issue` label.
2. Read the rules in [CONTRIBUTING.md](../CONTRIBUTING.md).
3. Write the failing test first. Use fixtures. Never use a live account.
4. Run `make check` before you open the pull request.
