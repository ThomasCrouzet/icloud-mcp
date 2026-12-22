# Security Policy

## Threat model

`icloud-mcp` is a host-agnostic stdio child process. Any MCP-compatible client
can start it with an environment and connect stdin and stdout. The client can
then use the tools.

Calendar text, contact fields, mailbox metadata, and message content are
untrusted remote data. This data can contain prompt-injection text. Assume that
an attacker can manipulate the host LLM and invoke any registered tool. This
assumption applies to all hosts and model vendors.

The effective blast radius includes all enabled domains and capabilities for
one configured iCloud account. Global read-only is the safe default. If you
explicitly grant Calendar or Contacts write permissions, the host can change
that data. If you grant Mail mutation or send permissions, it can change flags,
move or trash messages, and send Mail to configured recipients.

### Shared-process residual risk

The unified binary makes deployment simple, but process isolation is lower. A
memory disclosure or arbitrary-code defect in one enabled domain can expose all
credentials in the process. Feature flags remove tools and prevent construction
of optional clients. They do not remove compiled code. Mail can use a dedicated
app-specific password. Use separate process and account configurations for
stronger isolation.

### Security boundaries

- **Per-domain network allowlists:** Calendar can reach only
  `caldav.icloud.com:443` and `p[0-9]{1,3}-caldav.icloud.com:443`. Contacts can
  reach only `contacts.icloud.com:443` and
  `p[0-9]{1,3}-contacts.icloud.com:443`. IMAP can dial only
  `imap.mail.me.com:993`. SMTP can dial only `smtp.mail.me.com:587`.
- **Apple Music network boundary:** Music tools send data to Apple: each call
  sends its search text, playlist name, or song identifiers to Apple Music
  servers, which answer through the signed helper, and the server process opens
  no network connection of its own. The helper holds the MusicKit developer
  token and the Apple Music user token, and neither token crosses the socket.
  The server cannot undo a Music write. See [Apple Music](docs/music.md).
- **Verified encryption:** DAV uses HTTPS, and IMAP uses implicit TLS. SMTP
  requires STARTTLS before authentication. The server always verifies TLS and
  requires TLS 1.2 or later. DAV ignores proxy environment variables.
- **Credential isolation:** Calendar and Contacts use separate authenticated
  HTTP clients. IMAP and SMTP use fixed dialers and fresh sessions. No client
  authenticates to multiple domains. A response cannot control a destination.
- **Global read-only:** `ICLOUD_MCP_READ_ONLY=true` removes every Calendar and
  Contacts write, every Mail mutation, and Mail send from `tools/list`. On
  macOS it also removes every Reminders, iCloud Drive, and Photos write, so
  only the read tools of those three domains stay registered. The four Maps
  tools write nothing, so they stay registered under global read-only.
- **Independent Mail gates:** Mail read does not permit mutation or send. SMTP
  send also requires an exact-address recipient allowlist. The literal `*`
  permits all recipients and causes a boot warning. Use exact addresses in
  production.
- **Secret redaction:** the server removes configured identities, passwords,
  Basic-auth variants, SASL PLAIN variants, and URL-escaped forms. It removes
  them from stderr, tool errors, success payloads, and panic responses.
- **Bounded remote content:** the server limits DAV XML, vCard data, IMAP
  protocol data, and MIME structures. It also limits decoded bodies, list and
  search results, and SMTP messages. It applies byte, item, depth, or result
  limits. Mail list and
  search operations never return bodies. Message retrieval never returns raw
  MIME, raw headers, HTML, or attachment bytes. The server limits stdio frames
  to 1 MiB and one serialized tool result to 960 KiB. It replaces reflected
  error records that exceed 64 KiB.
- **Optimistic concurrency:** Calendar and Contacts update and delete operations
  require specific ETags on the wire. Mail references include UIDVALIDITY.
- Conditional flag updates prove the outcome from the tagged status of the
  guarded STORE it sent, together with the returned FETCH. A tagged `MODIFIED`
  for that UID or an unverifiable return never reports a success.
- **No mutation replay:** the server does not automatically replay Calendar PUT
  or DELETE, Contacts writes, IMAP mutations, or SMTP submission. Calendar
  series delete follows the same rule. The server retries only Calendar and
  Contacts reads.
  Ambiguous mutation failures return `outcome_unknown` with reconciliation
  guidance. SMTP failures after DATA starts use the same result.
- **Mutation audit:** each production mutation emits `domain`, `resourceType`,
  and a process-local opaque HMAC `resourceToken`. It never emits a raw Calendar
  path or UID. Audit records also exclude contact UIDs, mailbox identities,
  recipients, Calendar titles, locations, and notes. They exclude contact
  fields, message subjects, addresses, bodies, Message-IDs, and attachment
  names.
- **Minimal local surface:** there is no telemetry, plugin loading, or
  runtime code download. Outside the optional macOS helper domains and the
  optional credential source, the server has no `os/exec` and no disk write,
  and optional boot-time `file://` secret loading is the only disk access.
  That loading accepts regular files of at most 4 KiB with mode 0600 or
  stricter. The files must not permit group or world access.
  With `ICLOUD_MCP_CREDENTIAL_SOURCE=keychain` or `secret-service`, the server
  runs `/usr/bin/security` or `secret-tool` once at boot to read the password.
  The separate `icloud-mcp setup` command stores the password, and the
  `icloud-mcp setup` and `icloud-mcp config` commands write the host file that
  the operator asks for.
  On macOS, the helper domains run `/usr/bin/open` to start the signed helper,
  `/usr/bin/codesign` to check its signature, and `/usr/bin/getconf` to find
  the private per-user temporary directory, and write a 0600 session token in
  a 0700 directory of the user; see [macOS helper](docs/macos-helper.md). The
  helper serves Reminders, iCloud Drive, Photos, and Maps. It accepts only the
  signed `icloud-mcp` binary as its client. After a helper grant, any process
  of the user that can run that signed binary gets access to that domain:
  permissions and resource scopes bind only the MCP caller of one server. The
  optional health listener uses loopback only and does not accept arbitrary
  hostnames.
- **One data flow to Apple through the helper:** Maps tools send data to Apple: each `get_travel_time`, `search_places`, `geocode_address`, and `reverse_geocode` call sends its addresses, coordinates, or search text to Apple's Maps service, which answers through the signed helper, and the server process opens no network connection of its own. The domain is off by default and needs `ICLOUD_MCP_ENABLE_MAPS` and, with a permission list, `maps.read`. No setup preset enables it. The server writes no address, coordinate, or search text to a log, an error, or the audit log. The helper counts at most 12 MapKit calls in any 60 s window. See [Maps](docs/maps.md).
- **Revocable credentials:** use app-specific passwords, never the main Apple
  Account password. You can revoke them independently at appleid.apple.com.

The network and registration boundaries limit the actions of a manipulated MCP
caller. Remote content remains untrusted. These boundaries do not remove
vulnerabilities from the process or its dependencies.

For target confirmation, a successful `delete_event` response can include
`deletedTitle`. The audit trail never includes it. For a Mail mutation with
`outcome_unknown`, check the source and destination state. For a send with
`outcome_unknown`, check Sent and the recipients.

When an IMAP server advertises CONDSTORE, the adapter sends one guarded STORE
with `UNCHANGEDSINCE` and observes the tagged status line of that command. A
success needs the tagged OK without `MODIFIED` and the returned FETCH of that
UID with the requested delta. A tagged `MODIFIED` for that UID returns
`concurrent_modification`. A dispatched but unverifiable STORE returns
`outcome_unknown`. For SMTP, `to`, `cc`, and `bcc` are optional. Together, they
must contain at least one recipient.

Implementation details: [security implementation](docs/security.md).

## Release artifacts

Release archives, MCPB bundles, and the checksums file carry a cosign keyless
signature from the tag workflow. The `darwin-arm64` executable is also signed
with a Developer ID Application certificate and notarized by Apple before it is
packed into the archive and the bundle. From `v1.3.2`, the first signed release, a first
launch on macOS passes the Gatekeeper check with an online notarization lookup.
Releases through `v1.3.1` are unsigned for Apple platforms.

The Apple certificate, its password, and the App Store Connect key live only in
the `release` environment of the repository. The signing job declares that
environment, runs on a GitHub-hosted macOS runner, and runs no repository code.
An ephemeral keychain holds the certificate for the length of the job and is
removed on every path. See [release verification](docs/testing.md) for the
checks that a downloaded asset must pass.

## Supported versions

Security fixes target the latest minor release line only. An earlier minor line
receives no fix, and no backport is promised. The maintainer targets, including
triage and review times, are in
[CONTRIBUTING.md](CONTRIBUTING.md#support-and-maintenance).

## Reporting a vulnerability

Report security issues privately through GitHub
[private vulnerability reporting](https://github.com/ThomasCrouzet/icloud-mcp/security/advisories/new)
instead of a public issue. Identify the affected domain and the applicable
credential or remote-content boundary. Include a minimal reproduction without
real account data or secrets. You should receive an acknowledgement within a
few days.
