# Security implementation

This document describes how the server implements the public threat model in
[SECURITY.md](../SECURITY.md).

## One process and domain boundaries

Calendar, Contacts, and Mail can hold credentials in one address space. A memory
disclosure or arbitrary-code defect can cross these in-process boundaries. The
server limits accidental crossover between credentials and transports. It
cannot limit a complete process compromise.

Each domain owns an immutable credential copy and destination policy. It also
owns a transport or dialer, limiter, retry policy, protocol service, and package
boundary. It owns a semaphore when applicable.

Calendar and Contacts never share an authenticated HTTP client. IMAP and SMTP
accept only fixed-destination dial functions. Feature flags prevent the server
from building disabled optional clients.

## Network allowlists

| Client | Allowed destination | Port | Transport |
|--------|---------------------|------|-----------|
| Calendar | `caldav.icloud.com`, `p[0-9]{1,3}-caldav.icloud.com` | implicit or explicit 443 | HTTPS |
| Contacts | `contacts.icloud.com`, `p[0-9]{1,3}-contacts.icloud.com` | implicit or explicit 443 | HTTPS |
| IMAP | `imap.mail.me.com` | 993 only | Implicit TLS |
| SMTP | `smtp.mail.me.com` | 587 only | TCP upgraded by mandatory STARTTLS |

Host matching uses case-sensitive equality with fixed lowercase production
literals. Examples are `caldav.icloud.com` and `p12-caldav.icloud.com`. The
client does not change host case before comparison. Thus, it rejects mixed-case
variants. Production destinations cannot change.

The client rejects disallowed hosts, schemes, ports, or socket addresses before
the production dialer resolves DNS.

DAV uses `AllowlistTransport` with `Proxy: nil` and verified system roots. It
uses TLS 1.2 or later. `InsecureSkipVerify` is never set. The Calendar HTTP
client validates HTTPS, host, and port for each redirected request. Calendar
discovery validates principal and home-set authorities before it keeps a shard.

Contacts disables automatic redirects. For reads, it follows only 301, 302,
307, and 308 for at most three hops. It resolves relative `Location` values
against the response URL. It keeps the original method and replayable body. It
validates each read hop again.

Contacts rejects read-side 303 and all other redirect statuses. It never follows
a redirect after PUT or DELETE. Such a redirect returns `outcome_unknown`.

The client independently validates each principal, home set, address book,
REPORT href, GET target, and mutation target. It applies the Contacts policy and
collection boundary.

The IMAP dialer requires exactly `tcp` and `imap.mail.me.com:993`. It completes a
verified TLS handshake before the protocol adapter receives the connection. The
fixed value is `ServerName=imap.mail.me.com`.

SMTP requires exactly `tcp` and `smtp.mail.me.com:587`. Authentication remains
unavailable until the SMTP adapter completes mandatory verified STARTTLS. The
fixed value is `ServerName=smtp.mail.me.com`.

Tests inject fake HTTP clients or dialers. This injection does not make
production hosts configurable.

### Network AST guard

`scripts/security_guards.py` runs the network guard
(`scripts/guards/network_guard.go.txt`) in CI and in `make check`. The guard
reads the syntax tree of each non-test Go file. It applies these rules:

- It refuses each reference to an egress primitive outside an explicit file
  list. A call, a method value, a type, and a variable are all references.
  The primitives are the `net` dial, listen, lookup, and resolve functions,
  `net.Dialer`, `net.Resolver`, `net.DefaultResolver`, the `crypto/tls` dial
  functions and `tls.Dialer`, `http.DefaultClient`, `http.DefaultTransport`,
  the `net/http` request and server helpers, and an `http.Client` or
  `http.Transport` value made by a literal or by `new`.
- The file list names each file and the primitives that it can use: the DAV
  transport constructor (`internal/security/allowlist.go`), the IMAP and SMTP
  dialers (`internal/security/mail_dial.go`), the helper socket
  (`internal/machelper/socket.go`), the health server
  (`internal/health/health.go`), and the fake helper of the Reminders tests
  (`internal/reminders/reminderstest/helper.go`).
- It refuses a dot import of `net`, `crypto/tls`, or `net/http`.
- It refuses each URL or host literal that is not an allowed destination.
- It refuses a `Dial` or `DialContext` call with a dynamic or unauthorized
  target, except the helper dial on a local Unix socket.
- It refuses `InsecureSkipVerify`.
- It refuses an `os/exec` import outside the listed credential and helper
  files. This rule also reads test files.

A negative fixture holds one line for each egress shape. The runner fails when
the guard does not report each line.

The guard does not prove that the egress is safe. It reads names, not types.
It does not see a primitive that a third-party package calls, a value passed
through an interface, or a call made by reflection. It does not see a variable
of type `http.Client` that has no literal. The runtime controls in
`internal/security` are the real boundary: `AllowlistTransport` and the fixed
IMAP and SMTP dialers check each destination before the connection.

## Credentials and redaction

Calendar and Contacts use separate credential objects. `ICLOUD_EMAIL` and
`ICLOUD_PASSWORD` supply their values. Mail uses `ICLOUD_MAIL_ADDRESS` and
`ICLOUD_MAIL_PASSWORD`. If the dedicated Mail password is unset, Mail uses a
separate copy of `ICLOUD_PASSWORD`.

For every enabled credential pair, `RedactionVariants` registers:

- Raw username and password.
- Query-escaped and path-escaped forms.
- Username-only and password-only Base64 in Std, RawStd, URL, and RawURL forms.
- `username:password` and its four Base64 forms.
- SASL PLAIN NUL-separated values, with and without username as authorization
  identity, and their four Base64 forms.

Insertion points are:

1. `RedactingWriter` for all stderr, structured logs, stdlib logs, and audit.
2. Calendar `errResult`, Contacts error/result writers, and Mail error/result
   writers.
3. Success payload serialization for every domain.
4. `RecoverRedactMiddleware` before panic text can reach JSON-RPC stdout.

Configuration and credential-load errors occur before the production redactor
exists. Their messages never include an identity, secret, invalid Mail address,
recipient value, or file path. The server maps raw protocol errors to bounded
local messages. This includes DAV XML, IMAP tagged text, SMTP replies, and MIME
parser errors.

## `file://` operator boundary

`ICLOUD_EMAIL`, `ICLOUD_PASSWORD`, `ICLOUD_MAIL_ADDRESS`, `ICLOUD_MAIL_FROM`,
and `ICLOUD_MAIL_PASSWORD` support `file://`. The server reads Mail values
only when Mail is enabled. It accepts only a regular file of 4 KiB or less.
The file mode must prevent group and world access, which is 0600 or stricter.

The server reads the file once at boot. It removes surrounding whitespace and
keeps only the value. It rejects FIFOs, devices, directories, oversized files,
files that groups or other users can read, and files that belong to another
user.

The server trusts the operator who controls the environment to select the file.
There is no chroot and no base-directory allowlist. The server resolves the path
once, so a symbolic link to the secret file works, as used by Kubernetes and
systemd secret mounts. The open of the resolved path refuses a final symbolic
link, so a link that appears after the resolution cannot select another file.
The server rejects an empty path and a path component equal to `..`.

Read errors report only `not_found`, `permission_denied`, `not_regular`,
`too_large`, `insecure_permissions`, `wrong_owner`, `not_followed`, or
`unreadable`. They never report the path. Outside the optional macOS helper
domains, the server does not access the disk after boot.

`ICLOUD_MCP_CREDENTIAL_SOURCE` is the second boot-time secret path. With
`file:PATH`, the server reads the password from an absolute path with the same
file checks. With `keychain`, the server runs `/usr/bin/security
find-generic-password` once at boot. With `secret-service`, it runs
`secret-tool lookup` once at boot; `secret-tool` is found on `PATH`, because
distributions install it in different places. Each
command has fixed arguments apart from the Apple ID, a 10-second limit, and
the password arrives on stdout, never in the arguments. See
[credential storage](setup.md#credential-storage).

## Photos import boundary

`stage_photo` takes content only as base64. It accepts no path and no URL, so a
call cannot make the server read a local file. The file name is a label: a path
separator, a control character, or an invisible format character refuses it, and
no process uses it as a path. Staged content stays in server memory, with at most
4 files of 1 MiB each. A timer drops each file 30 minutes after its last chunk.

The helper checks the content before any change, and it compares the real type
with the declared one. It decodes an image completely. For a video it reads the
structure, the duration, and the tracks, and it decodes no frame. It follows no
reference of a video to another file or host.

Before the decode, the helper refuses an image whose bitmap would have more than
200,000,000 bytes, as [Photos](photos.md#import) describes. This bounds the
bitmap, not the complete memory of the process: the check of a 48 megapixel photo
used about 400 MB on macOS 27.3.1. One helper runs one change at a time, so its
checks do not add up.

PhotoKit needs a file for a video, so the helper writes one with mode 0600 and an
exclusive lock in `<user temp dir>/icloud-mcp-photos-<uid>/`, mode 0700. It
refuses a directory that is a symbolic link, or that other users can read. It
removes the file when PhotoKit ends the change, and after each refusal.

A change can stay pending after the reply, for example while a confirmation of
macOS is open. The helper then does not exit on idle and keeps the lock, for at
most 30 minutes after it wrote the file. A helper start removes only files
without a lock, so it keeps the file of a pending import of another helper. The
file can outlive its helper in these cases: the change is still pending after
the 30 minutes, the helper crashes or is stopped, or it stops itself for a
request that does not end. The file then stays, with mode 0600, until the next
helper start. That start removes it, also when PhotoKit has not ended the
change.

A failed PhotoKit call returns the domain and the code of the error. It never
returns the error description, which can name a file.

## macOS helper boundary

The macOS helper domains are off by default and work only in a darwin build.
The Go process never links EventKit, PhotoKit, or a file provider. A separate
signed helper app holds the macOS privacy grants and talks to the server over
one Unix socket. These darwin-only exceptions apply, in `internal/machelper`:

- `/usr/bin/open` starts the helper through LaunchServices, so macOS charges
  the grant to the helper bundle. `/usr/bin/codesign` checks the peer process
  signature against the designated requirement: the bundle identifier and a
  Developer ID certificate of team `7LJSG2GM3X`. `/usr/bin/getconf
  DARWIN_USER_TEMP_DIR` returns `confstr(_CS_DARWIN_USER_TEMP_DIR)`, the private
  per-user temporary directory. It runs with a fixed environment that holds
  only `PATH=/usr/bin:/bin`. The base must be a real directory that the user or
  root owns.
- The socket directory is `<user temp dir>/icloud-mcp-helper-<uid>/`, mode
  0700, owned by the user, not a symlink. The base never comes from `TMPDIR` or
  `/tmp`: a failed lookup returns `insecure_socket_dir`. Each launch uses new
  random names, `helper-<random>.sock` and `token-<random>`, so each server
  process has its own helper. The client writes a new 32-byte token file with
  mode 0600 and `O_EXCL|O_NOFOLLOW`. The helper reads it once and deletes it.
  Apart from the token file, which the helper deletes after it reads it,
  neither side removes a socket or token file that it did not create. The
  server removes its own files when it replaces a helper and on shutdown.
- Before it sends the token, the client checks the socket type, owner, and
  mode, the peer uid, and the peer signature. A failed check returns
  `helper_identity_mismatch` and sends nothing. The client caches one verified
  helper. The cache key is the pid and the process start time
  (`kern.proc.pid` `p_starttime`), read again after the signature check, so a
  reused pid does not inherit the result.
- The helper checks each client before it reads the request: the peer uid
  (`LOCAL_PEERCRED`), then the code signature. It reads the peer audit token
  (`LOCAL_PEERTOKEN`), gets the client code with
  `SecCodeCopyGuestWithAttributes` and `kSecGuestAttributeAudit`, and calls
  `SecCodeCheckValidity` with the requirement `identifier
  "io.github.thomascrouzet.icloud-mcp" and anchor apple generic and certificate
  leaf[subject.OU] = "7LJSG2GM3X" and certificate
  1[field.1.2.840.113635.100.6.2.6] exists and certificate
  leaf[field.1.2.840.113635.100.6.1.13] exists`: the identifier and a
  Developer ID Application certificate of team `7LJSG2GM3X`. The audit token names one process
  instance, so the helper keeps no cache. A client that fails either check gets
  no reply, for every operation, `request_access` included. Then the helper
  refuses a wrong token. One request per connection, at most 2 MiB in and
  1 MiB out. The request frame holds the largest write after JSON escaping.
  No network request leaves the Mac.
- A tokens-only permission list for a helper domain needs no Apple ID
  credential, so no iCloud secret is in that process.

Residual risk: the grant belongs to the helper, and the helper trusts the
signed `icloud-mcp` binary, not one MCP caller. After the grant, any process
of the same user that can run the signed `icloud-mcp` gets access to those
domains through it. Permissions, resource scopes, and the read-only switch
bind only the MCP caller of one server process; they do not stop a local
process of the user that starts its own server with other settings.

The release pipeline builds the helper, signs it with the project Developer ID
and the hardened runtime, notarizes it, and staples the ticket. The server
accepts only that signature. Development builds pin each side to one local binary by cdhash: a server built with the
`icloudmcp_dev_adhoc_helper` tag accepts only the helper cdhash in
`ICLOUD_MCP_DEV_HELPER_CDHASH` and starts no helper without it, and a helper
built with `--dev-client-cdhash` accepts only that client cdhash. Never ship
either. See
[macOS helper](macos-helper.md#development-builds).

### iCloud Drive path checks

The Drive helper resolves every component of a path before it uses the path,
and it refuses a path that goes through a symbolic link. It resolves the parent
of the target again and refuses a parent outside the root. A read then checks
the path of the opened descriptor (`F_GETPATH`) against the root, so a link that
another process puts in place between the check and the open cannot read a file
outside the root.

The limits of the check:

- It binds the root, not the identity of one file. A process of the same user
  can replace one file inside the root with another file of the root between
  the check and the open, and the helper reads that file. The grant already
  covers every file of the root for that user, so the change adds no access.
- A write replaces the target through a temporary file and a rename, so it never
  follows a link.
- A delete moves the link to the Trash and never touches its target.

## Read-only and capability gates
The global switch removes handlers rather than returning a runtime disabled
error:

- Calendar: `create_event`, `update_event`, `delete_event` are absent.
- Contacts: `create_contact`, `update_contact`, `delete_contact` are absent.
- Mail: `set_message_flags`, `move_message`, `trash_message`,
  `send_message`, and `reply_message` are absent.

Contacts read requires its enable flag. Mail read requires its enable flag.
Contacts writes require `contacts.write` or `contacts.delete`. Mail mutation
requires `mail.mutate` or `mail.trash`. Mail send requires `mail.send` and a
valid SMTP recipient policy. The legacy Mail write and send flags never grant a
tool. Mail read does not enable mutation or send. Mail mutation does not enable
send.

Global read-only removes every granted write and send tool. An unset
`ICLOUD_MCP_PERMISSIONS` grants reads only.
Requested Mail send still requires a recipient allowlist at boot.

`list_mailboxes` returns a mailbox only when at least one granted and enabled
Mail capability reaches it. Each entry carries `accessModes` with the applicable
subset of `read`, `mutate`, and `archive`. The listing intersects two inputs: the
effective capability plan, which decides whether an action is granted at all,
and the per-destination resource scope for that action. A scope entry for an
action that the plan does not grant can therefore never disclose a mailbox or
advertise a right. This covers `ICLOUD_MCP_READ_ONLY=true`, an explicit
`ICLOUD_MCP_PERMISSIONS` subset, and a Mail-send profile without
`mail.archive`: `archive` is reported only when the Sent-copy capability is
really enabled.

Scope inheritance means a mailbox allowed by `mail.read` is also mutable and
archivable unless a narrower `mail.mutate` or `mail.archive` scope is set. A
mailbox that is only a mutation or archive target is listed with those modes and
never advertised as readable. `search_messages`, `get_message`, and
`reply_message` still enforce `mail.read` independently, so a listed destination
is never a read grant. `create_draft` treats APPEND to Drafts as a write and
applies the `mail.mutate` scope, with the same fallback to `mail.read`. It also
requires the `mail.read` scope, so a draft never goes to an unreadable mailbox.

### Calendar read resource scopes

`search_events` and `find_free_slots` share scope-aware Calendar selection.
Without explicit paths, both filter discovery through `calendar.read` before any
event query. Denied calendars cannot affect availability. A configured read scope
with no permitted discovered calendar returns `authorization`, never free slots.

Explicit selections reject the whole request if any path is outside the read
scope. Rejection occurs before event queries, without echoing forbidden paths.
The default unscoped configuration and an explicit `calendar.read=*` permit all
discovered calendars. These read operations emit no mutation audit records.
Local capability and health output does not contain Calendar paths.

## Effect confirmation

A permission token limits which tools exist. A granted tool still runs when the
host calls it. A compromised or confused host model can therefore run every
granted effect without a human decision. `ICLOUD_MCP_CONFIRM_EFFECTS` adds an
opt-in user decision in front of an effect. It is off by default.

The gate is one wrapper around the registered handlers, and it derives coverage
from the tool annotations, so a tool added later cannot skip it:

- `destructive` covers every tool that declares `destructiveHint=true`, and
  `send_message` and `reply_message` even if that annotation changes.
- `all` covers every tool that is not declared read-only.
- A mutation without a `destructiveHint` stays covered under `destructive`.

The server checks the elicitation capability on every request and never infers
it from an earlier request. Three outcomes are possible:

- The user accepts. The wrapped handler runs, and the tool returns its normal
  result.
- The user declines or cancels. The server returns `declined_by_user` or
  `canceled_by_user` and runs no effect. An accept whose form content reports an
  unticked, missing, or non-boolean `confirm` field counts as a decline, so a
  host that lets the user clear the box cannot run the effect. An accept that
  carries no form content at all counts as a decline too, so a host that renders
  no box to tick cannot run the effect either. Only accept plus `confirm` true
  runs it.
- The host declares no elicitation capability, or it never answers. The server
  returns `confirmation_unsupported`, `confirmation_timeout`, or
  `confirmation_failed` and runs no effect. It never skips the question.

The prompt is a security boundary, so its text is built only from the tool name
and the call arguments. For `import_photo`, it also shows the file name and the
content type that `stage_photo` received for the handle. These two values reach
no log and no audit record. The server never copies Calendar, Contacts, or Mail text
that it read from iCloud into a confirmation prompt, so remote data cannot
address the person who answers. Each argument value is quoted, kept on one line,
and capped. Control characters and every character that reorders text without
breaking the line are replaced, so a target name cannot read as a different one.
The complete message is capped at 512 bytes.

The prompt also names what the effect acts on, so a person never approves a
blind delete: the item path or identity for a delete, both ends of a move, the
mailbox, list, album, or calendar that receives a change, and the subject of a
message. One prompt quotes at most six values. Recipient and attachment counts
come first, then the quoted identifiers, then the size of a long body, so a long
value cannot hide how many people a send reaches or what it targets.

On protocol `2026-07-28` and later the server returns one `input_required`
result that carries an `elicitation/create` request and an opaque
`requestState`. The server generates that state at random and binds it to those
exact arguments. One state authorizes one attempt: the server retires it when
the answer arrives, so a replayed retry returns `confirmation_invalid` and runs
nothing. An unknown, expired, or differently bound state fails the same way. The
state expires with the confirmation bound. The host owns the wait for its user.
On an earlier protocol the server sends one server-initiated request and waits
at most 20 seconds, below the 25 second tool deadline. The wait is not charged
to the effect: after an accept the effect gets the tool deadline it would have
had, moved by exactly the time the answer took. The server publishes that moved
deadline to its timeout middleware, so the host receives the real result of the
accepted effect. The effect of a slow decision does not end in `timeout` or
`outcome_unknown` for a budget it never spent. The middleware waits for that
effect until the moved deadline plus the two second grace, and never past 45
seconds from the start of the call. One confirmed call therefore stays bounded
by 45 seconds end to end. An effect that outlasts that bound ends in the
synthetic timeout. A caller cancellation before the tool deadline stops the
effect and ends the call after the grace. Without an accept the call ends at the tool deadline plus
the grace.

An accepted decision is remembered for the tool and `idempotency_key` pair for
15 minutes, and for 24 hours when the outcome is uncertain. A retry with
the same key and unchanged arguments is not asked again; when the effect
completed, the tool answers it from its replay cache. A changed argument, a different key, an expired decision,
a replayed multi round-trip answer, and a call without `idempotency_key` ask
again or fail with `confirmation_invalid`. A decline or a cancel is never
remembered.

Confirmation is not an authorization boundary. Permissions, resource scopes,
ETags, and the SMTP recipient policy still apply to an accepted call.

## Group-scheduled Calendar mutations

An event with `ORGANIZER` or `ATTENDEE` can cause a scheduling-capable server to
notify third parties. Updating or deleting it requires all of:

- `calendar.write` or `calendar.delete` for the calendar resource,
- the separate `calendar.schedule` operator grant,
- `acknowledge_scheduling=true` on that call,
- the current strong ETag, checked before the mutation.

`calendar.write` does not imply `calendar.schedule`. A model cannot mint the
operator grant or bypass the per-call acknowledgement. A changed resource
invalidates the ETag check before any backend mutation. Ordinary
non-scheduled writes and reads are unchanged. This gate does not claim that
iCloud sends notifications; that remains provider evidence under #123.

## SMTP recipient authorization

`ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` is the literal `*` or a comma-separated set
of unique, exact, plain addr-specs. Matching removes surrounding configuration
spaces. It preserves the local-part bytes and folds only the ASCII domain, as
RFC 5321 section 2.4 requires. Thus `Team@example.com` authorizes
`Team@EXAMPLE.COM` but not `team@example.com`. Duplicate entries are rejected
only when they are equal under that rule.

Display names, groups, empty entries, partial wildcards, domain-only rules, and
suffix rules are invalid. Use an exact address list in production. The literal
`*` explicitly permits all recipients after SMTP AUTH. It writes a boot warning
to stderr.

`send_message` parses and removes duplicates from the complete To, Cc, and Bcc
set. It applies the allowlist and validates subject and body limits. It builds
the bounded message before it opens a socket. `reply_message` resolves its
recipients from the source message headers, applies the same allowlist before
any SMTP access, and requires both Mail read and Mail send.

`to`, `cc`, and `bcc` are each optional. Together, they must contain at least
one recipient. From is always the configured Mail address. Headers exclude Bcc.
This policy limits authorized recipients. The literal `*` removes that limit.

SMTP sends each RCPT command. It starts DATA only after definitive acceptance of
all recipients. Any RCPT rejection prevents partial submission. The client never
retries SMTP automatically.

An ambiguous failure after DATA can mean that the server received the message.
This failure returns `outcome_unknown`. Callers must inspect Sent and recipients
before another send.

## Untrusted remote content and output caps

Calendar text, contact fields, mailbox metadata, headers, message bodies,
attachment names, iCloud Drive file names, and Photos album titles are
untrusted data. Prompt-injection labels in tool
descriptions and results are informational. They are not a security boundary.

The implementation therefore restricts data shape and size:

- The stdio transport accepts at most 1 MiB in each JSON-RPC frame.
- A generated protocol or schema error can reflect caller input. The server
  writes such an error only through 64 KiB.
- The server replaces a larger error with a bounded local error. Each serialized
  MCP result, including Calendar results, has a 256 KiB limit.
- Calendar search limits ranges, results, recurrence work, fields, PROPFIND, and
  REPORT.
- REPORT XML has these limits: depth 32, 262,144 tokens, 4,096 responses, 16,384
  propstats, and 32,768 properties.
- Parsed iCalendar has 1,024 components and 10,000 total properties at most.
- Each component has at most 1,024 properties. Other limits are 512 overrides,
  64 parameters per property, 64 alarms, and 2,000 EXDATE values.
- A single-calendar search materializes at most 2,500 events.
- Multi-calendar search still queries each selected calendar. It fails closed
  above 10,000 filtered events, before the public sorted limit of 400 events.
- Recurrence expansion returns at most 2,000 occurrences. Its iterator advances
  at most 100,000 times for each series and 250,000 times for each search.
- A preflight check rejects work above these limits. `find_free_slots` exposes no
  busy-event content.
- Contact search summaries exclude notes, raw vCards, PHOTO bytes, and raw
  extension properties. Full get returns modeled fields and bounded notes.
- One vCard has a 1 MiB limit. A search scans at most 2,000 cards and 32 MiB.
- Contacts results have a 256 KiB limit. DAV XML has depth 32 and 100,000-token
  limits.
- DAV XML also has limits of 8,192 propstats and 16,384 properties. One vCard
  has at most 10,000 properties.
- Mail search returns envelope metadata without snippets or bodies.
- Message get returns selected headers and at most one bounded, decoded
  plain-text part. It also returns attachment metadata.
- Message get excludes raw headers, raw MIME, HTML, and attachment payloads.
- `get_attachment` needs the explicit `mail.attachments.read` token. It returns
  one part of at most 3 MiB encoded, as image, text, or resource content below
  960 KiB. Binary content is not redacted, because redaction would corrupt it.
  Metadata, extracted text, and the filename in the resource URI are redacted.
  Attachment content is untrusted remote data. The server never executes or
  unpacks it.
- Attachments by reference need `mail.attachments.send` and `mail.send`. The
  recipient allowlist still applies. Staged files from `mail.drafts` stay in
  process memory only. Audit records name no filename or content.
- `create_draft` sends nothing, but a draft with in-scope attachments is one
  tap from a send in Mail. When `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` is set,
  draft recipients must pass it. Without it, a prompt-injected model can
  prepare a draft to any address. Set the allowlist with `mail.drafts`, and
  review each draft before you send it.
- IMAP input has a 4 MiB limit for each session and 1 MiB for each protocol line.
- Before recursive decoding, IMAP limits protocol depth to 24 and protocol lists
  to 512.
- Modeled MIME has limits of 200 parts and depth 20. Selected-part headers have
  a 64 KiB limit.
- Body wire bytes have a 512 KiB limit. Decoded text has a 200 KiB limit.
  Serialized Mail results have a 256 KiB limit.
- SMTP accepts at most 50 recipients. Subject has a 998-byte limit, plain-text
  body 100 KiB, and encoded message 256 KiB.
- Inbound SMTP responses have a total 1 MiB limit for each session.

Truncation occurs only at complete result-object or valid UTF-8 boundaries. When
a message body exceeds its limit, the result keeps useful metadata. It sets
`bodyOmitted` and adds a warning. Unsafe decoding has the same result. If the
bounded metadata cannot fit, the tool returns `payload_too_large`.

## Consistency and mutation safety

### Calendar and Contacts ETags

- Calendar and Contacts create operations send `If-None-Match: *`. HTTP 412 maps to
  `conflict`.
- Update and delete operations first get the complete resource and validate a
  strong ETag.
- A supplied caller ETag has priority. Otherwise, the operation uses the GET
  ETag.
- Missing, wildcard, weak, malformed, or unusable ETags fail closed.
- Each real PUT or DELETE sends a specific `If-Match`. HTTP 412 maps to
  `concurrent_modification`.
- Contacts sends another GET after successful create or update. This GET obtains
  normalized metadata.
- If this GET fails, the known success contains `resultIncomplete`. It does not
  contain `outcome_unknown`.

### Update idempotency

Keyed `update_event` and `update_contact` calls keep bounded result text and its
error flag in memory. The domain writer applies redaction and size limits
before caching and again on each cache hit. Pending claims cannot expire or
lose ownership when a duplicate caller cancels. Uncertain results stay for 24
hours. The [cache contract](architecture.md#update-idempotency) defines
lifetimes, capacity, and conflict handling.

### Mail UIDVALIDITY and MODSEQ

A Mail message uses the identity `(mailbox, UIDVALIDITY, UID)`. Search cursors
must pair `before_uid` with UIDVALIDITY. Get and each mutation select the named
mailbox. They reject a UIDVALIDITY mismatch before an action.

Reads request MODSEQ when the IMAP server advertises CONDSTORE. A safe
conditional STORE needs the tagged `MODIFIED` response. `go-imap` v2 discards
that response code, so the adapter observes the tagged status line of the
guarded STORE it sent through its inbound protocol guard. The observer binds
the tag of that command line, so no other command response is evidence. It
reads no MIME data and changes no wire guard.

`set_message_flags` reports a conditional success only when the tagged status
carried no `MODIFIED` and the server returned the FETCH of that UID with the
requested delta. A tagged `MODIFIED` for this UID returns
`concurrent_modification`. A dispatched STORE whose status or FETCH is not
verifiable returns `outcome_unknown`. Neither case is retried, and a CONDSTORE
server never receives an unconditional STORE.

Without CONDSTORE, the adapter uses only delta `+FLAGS.SILENT` or
`-FLAGS.SILENT`. These commands apply to Seen, Flagged, and Answered. The
result contains `conditionalUpdate: false`.

Move uses native UID MOVE when available. Otherwise, it requires UIDPLUS. It
sends UID COPY, adds Deleted, and sends UID EXPUNGE for the one UID. The server
does not expose plain or mailbox-wide EXPUNGE.

`move_message` rejects a destination with a case-insensitive SPECIAL-USE Trash
or Junk attribute. Callers use `trash_message` to delete a message.

A failure after a completed step returns `partial_failure` or
`outcome_unknown`. The result includes reconciliation guidance. Trash requires
exactly one selectable SPECIAL-USE Trash mailbox. It does not expose permanent
delete.

## Retries, rates, and deadlines

All tool handlers have a 25 second deadline. An effect that the confirmation
gate accepted gets the deadline it would have had, moved by the time the answer
took, and the server waits for it up to 45 seconds from the start of the call.
The DAV HTTP timeout is 30 seconds.
Calendar boot discovery has a 20 second deadline. Contacts lazy discovery uses
at most 10 seconds of the tool deadline.

Calendar:

- Calendar reads retry HTTP 429, 502, 503, and 504 for at most six total
  attempts. The read request has a rewindable body.
- The retry uses bounded `Retry-After` or backoff.
- `GuardedService` also retries only non-classified transient reads, at most two
  times.
- Calendar never repeats PUT, DELETE, or full-series delete.
- A transport error after mutation dispatch returns `outcome_unknown`. Gateway
  502, 503, and 504 have the same result.
- A mutation-side 429 is a definitive `rate_limited` result.
- Read/write rates are 60/20 per minute with bursts 10/3 and concurrency 4/2.
  Local waits over two seconds fail fast.

Contacts:

- Safe reads retry 429, 502, 503, and 504 for at most three total attempts. The
  maximum delay is two seconds.
- PUT/DELETE and transport-ambiguous writes are never replayed.
- Read/write rates are 60/20 per minute with bursts 10/3 and at most 4 concurrent
  DAV requests.

Mail:

- A transient read can create one replacement IMAP session before it returns a
  result. Each attempt uses the Mail read rate budget.
- IMAP mutation and SMTP send have no automatic retry.
- Rates are 60 reads, 20 mutations, and 20 sends per minute, with bursts 10/3/3.
  Concurrency is 2 read sessions, 1 mutation, and 1 send.

## Audit

All mutation handlers write one-line records to redacted stderr. The default
format is JSON NDJSON (`-audit-format=json`). Operators can select plain text
with `-audit-format=text`.

Each production Calendar, Contacts, IMAP, and SMTP mutation uses the same fields.
They are tool, `domain`, `resourceType`, process-local opaque HMAC
`resourceToken`, and status. Tokens are stable only within one process. A restart
prevents correlation.

Calendar hashes its `path/UID` tuple before it writes the record. Logs contain
no raw Calendar path or UID. They also exclude raw contact UIDs, mailbox names,
`mailbox/UIDVALIDITY/UID` tuples, Message-IDs, and recipients.

Logs never include Calendar title, location, notes, or `deletedTitle`. Allowed
statuses are `success`, `error`, `denied`, `dry_run`, and `outcome_unknown`.

A covered call that the server refuses writes one record with
`domain=confirmation`, `resourceType=effect`, `status=denied`, and a token for
the tool and arguments. It names no argument value. A confirmation that the
user accepts writes no extra record: the handler writes its own mutation record.

## Structured errors

Unified Contacts and Mail error codes are:

`validation`, `authentication`, `authorization`, `not_found`, `conflict`,
`concurrent_modification`, `rate_limited`, `timeout`, `unavailable`,
`partial_failure`, `protocol_error`, `payload_too_large`, `outcome_unknown`, and
`internal_error`.

Calendar maps its established internal classifications to the same public
categories when applicable. Errors contain bounded local text. They can contain
retry metadata: `retryable` and `retry_after_seconds`. Ambiguous outcomes
include operation-specific reconciliation.

A tool validation error names the field or argument group and the rule that
failed. It does not repeat the rejected value or a time derived from it. It can name a valid IANA
timezone. An MCP input schema refusal also repeats no value. It names only
declared arguments and says `unknown argument` for an undeclared key. It does
not state the schema rule. Above 64 KiB of arguments, it names only missing
and unknown arguments.

Errors exclude raw HTTP, XML, IMAP, SMTP, and MIME data. They also exclude
identity, password, secret file path, and recipient policy values.

Agent-facing examples and retry policy: [error codes and retry semantics](error-codes.md).
