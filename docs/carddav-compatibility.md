# CardDAV / iCloud compatibility

This document is Contacts-specific. Calendar uses the separate CalDAV client in
[CalDAV compatibility](caldav-compatibility.md).

## Contacts tools

Contacts works on macOS and Linux over CardDAV. The domain is optional and has
12 tools.

- Read: list address books, search contacts, and get one contact.
- Sync: `get_contact_changes` returns the contacts that changed since a sync
  token.
- Write: create, update, and delete contacts. The fields include related
  names, custom dates, social profiles, the nickname, the job title, a note,
  and a JPEG or PNG photo.
- Groups: list, get, create, update, and delete contact groups.
  `search_contacts` takes a group filter.

The [permission table](agent-hosts.md#permissions-and-tools) names the
permission that each tool needs.

## Compatibility summary

| Item | Value |
|------|-------|
| Protocol | CardDAV over HTTPS |
| Endpoints | `contacts.icloud.com` and `p[0-9]{1,3}-contacts.icloud.com:443` |
| Authentication | HTTP Basic with `ICLOUD_EMAIL` and `ICLOUD_PASSWORD` |
| Reads | vCard 3.0 and 4.0; inline PHOTO up to 200 KiB on request |
| Writes | vCard 3.0 with strong `If-Match`; vCard 4.0 is read-only |
| Groups | Apple group cards; vCard 4.0 groups are read-only |
| Change tracking | DAV sync-collection, level 1, with a sealed sync token |
| Search | Server prefilter plus local re-filter; digit-normalized phone matching |
| Limits | 100 books; 2,000 cards per search; 60 reads and 20 writes per minute |

## Endpoint and authentication

- Entry URL: `https://contacts.icloud.com/`.
- Authentication uses HTTP Basic over verified TLS. Contacts owns a copy of
  `ICLOUD_EMAIL` and `ICLOUD_PASSWORD`.
- The allowlist uses case-sensitive equality. It accepts
  `contacts.icloud.com:443` and lowercase
  `p[0-9]{1,3}-contacts.icloud.com:443` shards only.
- The client does not change host case before comparison.
- TLS uses verified system roots and TLS 1.2 or later. The transport sets
  `Proxy: nil`.
- The Contacts transport cannot attach Calendar credentials. A Contacts
  redirect cannot use the Calendar allowlist.

Apple documents third-party Contacts access through CardDAV and app-specific
passwords. Exact shard and discovery behavior is an interoperability property.
It does not prove that any iCloud regional authority is safe. The allowlist
excludes host patterns that the project did not review.

## Lazy discovery

The first Contacts call sends these requests:

1. Depth 0 PROPFIND for `current-user-principal`.
2. Depth 0 PROPFIND on the principal for `addressbook-home-set`.
3. Send Depth 1 PROPFIND on each validated home set. Request address-book
   collections, display metadata, supported address data, and maximum resource
   size.

Discovery runs once for concurrent callers. Its limit is 10 seconds within the
25 second tool deadline. The client caches only a complete, validated success.
A later call can retry after failure. Successful principal, home-set,
collection, and shard authorities stay fixed for the process lifetime.

Zero home sets maps to `not_found`. Duplicate homes or books fail closed.
Collection escape, unapproved authorities, and more than 100 books also fail
closed. Tools receive only opaque `book-...` identifiers from validated
collection URLs. Callers cannot supply a CardDAV URL.

## Redirects and hrefs

The client disables automatic HTTP redirects. For reads, it manually follows
301, 302, 307, and 308 for at most three hops. It preserves the request method
and body.

The client resolves relative `Location` and DAV href values against the exact
response URL. It then validates HTTPS, the port, and collection containment. It
also uses a case-sensitive host allowlist. Production hosts use lowercase.

The client rejects read-side 303 and all other redirect codes. It never follows
a redirect after PUT or DELETE dispatch. Such a redirect returns
`outcome_unknown`. This rule also applies to malformed or policy-violating
redirects.

CardDAV resource hrefs are arbitrary. The client never assumes that a UID maps
to `UID.vcf`. UID lookup uses an `addressbook-query` and requires exactly one
match. The client keeps the returned href internally. It sends a full GET before
it returns or changes the contact.

## vCard model

- Reads accept vCard 3.0 and 4.0.
- A vCard 4.0 contact can omit N. Version 3.0 requires exactly one N and one FN.
  Version 4.0 requires one or more FN and accepts zero or one N.
- A present N must contain five components for both versions.
- FN must be present, but it can be blank. iCloud returns such cards. The display
  name then comes from N, in the order prefix, given, additional, family, suffix.
  If N is blank, it comes from the organization, then the first email, then the
  first phone. It is empty when the card has none of them.
- No write sends a blank FN. A `display_name` with text becomes the FN. Without
  it, when FN is blank or `display_name` clears it, a contact update writes an FN
  from N, then the organization, as they are after the update. If both are then
  blank, the update is refused with `validation`. Later reads show the stored
  FN, so a later change of `name` alone does not change it.
- A group update follows the same rule with the stored N and organization. If
  both are blank, it needs `name`. It never stores an email or a phone as the
  name.
- Multiple vCard 4.0 FN alternatives are valid. The client selects the lowest
  PREF value, then the first non-empty property in document order.
- Writes encode only vCard 3.0. An address book is writable when it advertises
  3.0 or does not include `supported-address-data`.
- Create includes VERSION, PRODID, UID, FN, and N.
- A caller can provide `client_uid`. Otherwise, the client generates a
  UUIDv4-compatible UID with `crypto/rand`.
- Results do not contain raw vCards or raw extension values. Summaries omit
  PHOTO bytes. A full contact read sets `hasPhoto` when a PHOTO property is
  present, so a caller can detect an avatar without image bytes.
- Typed values carry an Apple label. A standard label is stored as
  `itemN.X-ABLabel:_$!<Home>!$_` and a custom label as plain text. The client
  keeps both forms and writes the standard form back.
- A full contact read returns the typed emails, phones, URLs, postal addresses,
  related names, other dates, social profiles, and instant-message handles, with
  their labels, plus organization, department, title, nickname, birthday,
  show-as, and notes.
- PHOTO reads report the declared type and size. iCloud stores a written photo as
  a remote reference (`PHOTO;TYPE=PNG;VALUE=uri:https://gateway.icloud.com/...`),
  so a read reports `reference: "remote"` and never the bytes. Inline bytes are
  returned, base64-encoded, only when they fit 200 KiB.
- A photo write accepts PNG or JPEG as base64 with a declared type.
  The client refuses a payload above 200 KiB before the request. iCloud accepted
  a written payload of 110,882 bytes and refused 247,731 bytes with 403, so the
  client bound is authoritative.
- A vCard 3.0 update modifies the full decoded object, preserving PHOTO and
  unknown properties that fit the resource limit.
- Every written line is folded at 75 octets, as RFC 6350 section 3.2 asks. A
  fold never splits a UTF-8 sequence, so each line stays valid UTF-8, and it
  never leaves a backslash at the end of a line, because that backslash would
  escape the fold. Reading a folded value returns the original text. The
  resource-size check counts the folded bytes, including the fold terminators.
- vCard 4.0 objects are read-only. This rule prevents a silent downgrade through
  the 3.0 encoder.
- Apple group cards are excluded from search by default. `include_groups` adds
  them as summaries with `isGroup: true`.
- The result includes a birthday only when it is a valid `YYYY-MM-DD` value.
  Unsupported forms produce `unsupportedFields: ["birthday"]` without the raw
  value.

Modeled contact detail can include these fields:

- Display and structured names
- Organization, title, nickname, and birthday
- Typed email addresses, phone numbers, and URLs
- Postal addresses and notes
- ETag and address-book identifier.

Search summaries omit notes, addresses, URLs, birthdays, raw cards, and photos.

## Contact groups

- A group is a separate vCard 3.0 card with `X-ADDRESSBOOKSERVER-KIND:group` and
  one `X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:<uid>` per member. A group card
  contains no contact data. A read also accepts a vCard 4.0 `KIND:group` card.
- Apple's Contacts writes a group's `N` as the bare group name, with no
  components. A read accepts that form on a group card only. The bare name must
  not be empty. A person card still needs the five `N` components.
- `list_contact_groups` reads the group cards only and reports the stored member
  count, so it reads no member contact.
- `get_contact_group` resolves members to contact UIDs and display names with one
  bounded any-of UID query, up to 100 members.
- A member whose contact was deleted stays in the stored group. iCloud keeps that
  dangling member, so the client keeps it too: the member is hidden from
  `members` and counted in `danglingMembers`, and an update preserves it.
- A caller cannot add a member UID that does not resolve to a contact in the same
  address book. The client refuses it with `validation` before the write.
- A vCard 4.0 group is read-only. A group mutation writes the group card only and
  never a member contact.
- `update_contact_group` without `name`, `add_members`, or `remove_members`
  returns the stored group state and sends no write. `delete_contact_group` follows a full GET and a strong
  conditional DELETE.
- A create sends `If-None-Match: *`. An update and a delete need a strong
  `If-Match`. `etag=*` is rejected.

## Change tracking

- `get_contact_changes` without `sync_token` sends a `Depth: 0` PROPFIND for
  `DAV:sync-token`, then returns a baseline token and no change.
- A sealed token is an HMAC-SHA256 envelope bound to the address-book identifier
  and to the running process. A restart invalidates every token, and a token
  from another book or another process is refused with `sync_token_invalid`.
  The Calendar domain uses the same envelope, so one shared implementation
  seals both.
- A change read sends a sync-collection REPORT with `sync-level` 1, the server
  token, and `getetag` plus `address-data`. The server answers 207 with a new
  root `sync-token`.
- A removed resource comes back as a response with a bare
  `HTTP/1.1 404 Not Found` and no data, so a deletion reports the resource name
  and no UID.
- When the server omits `address-data`, the client resolves up to 25 changed
  resources. With two or more, it sends one `addressbook-multiget` REPORT
  (RFC 6352 section 8.7) for them under the 32 MiB response limit and the
  address-book redirect rule. A card that the answer omits, a card without
  `address-data`, a refused REPORT (any status except 207, 401, and 429), an
  answer above the response limit, and an answer that does not parse are read
  with one bounded GET each, as before. A response that names a resource that
  the request did not name, a resource twice, a resource outside the address
  book, or an invalid ETag fails the read with `protocol_error`. A multiget row
  or a GET that answers 404 marks the resource deleted. A resource beyond that
  count is counted in `unresolved`. In the live run of 2026-12-22, iCloud left
  out the card data of 3 changed cards, and one multiget returned all 3. See
  [research record 0011](research/0011-assumed-icloud-behaviors-20261221.md).
- A changed card that does not decode does not stop the read. This covers
  inline `address-data` and a body from the bounded GET: an invalid vCard, an
  unsupported version, or a missing or invalid UID. The change reports the
  resource name, the ETag, and `undecodable: true`, with no UID and no display
  name. The read continues and the token advances, so a later read does not
  fail on the same card. The row counts toward the 200-change page like any
  other row. No card content appears in the result, an error, or a log line.
  A GET that fails on transport or status still fails the whole read, and a
  card above the 1 MiB card limit still fails the report as
  `payload_too_large`. A smaller card with more than 10,000 properties does
  not decode and is reported as an undecodable row.
- An undecodable row has no UID, so `get_contact`, `update_contact`, and
  `delete_contact` cannot address it: they refuse an empty UID with
  `validation` and reach no card. To recover, fix or remove the
  card in the Contacts app or on iCloud.com. The next change read then reports
  it as updated or deleted. Calendar keeps its fail-closed rule for an
  undecodable event; Contacts change reads do not. For searches and group
  lists, see [Cards that do not decode](#cards-that-do-not-decode).
- A server `valid-sync-token` precondition, returned as 403 or 412, becomes
  `sync_token_invalid`. The caller takes a new baseline.
- A page holds at most 200 changes in resource-name order. A page that leaves
  changes behind sets `truncated`, returns `continuation` instead of a token,
  and warns the caller. The continuation repeats the report from the token the
  read started from and skips the resources already delivered, so no change is
  lost or repeated. The last page returns the sealed token of the first report.
- A continuation is a second kind of sealed value. It carries the first server
  token, the token the first report returned, and the last delivered resource
  name. It is bound to the same address book as a token, a token never opens as
  a continuation, and a continuation never opens as a token.
- A change set above 4,000 responses in one report fails closed with
  `payload_too_large`, because a page cannot bound itself before it reads the
  whole set. A report also stays inside the 32 MiB response budget.

## Search behavior

`search_contacts` uses a bounded CardDAV server predicate when its text matching
has the requested meaning. A general `query` sends one any-of
FN/N/EMAIL/TEL/ORG contains filter. Without a general query, `email` uses an
EMAIL contains filter.

N holds the family name first, so "Given Family" does not match a card with a
blank FN. When the query has more than one word, or a space around one word,
the client sends a second filter after the first one ran in every selected
book: N contains the longest word. Thus, such a search sends up to two REPORT
requests to each book. The second read uses only the scan limits that are left,
and is not sent when the first one reached a limit. A card that both reads
return counts once against the card limit. Thus, a frequent family name does
not exclude a card that the first filter selects.

When the second read reaches a limit or fails for any reason, the search keeps
the cards that it has and sets `scanLimitReached`. The second read uses at most
half of the time that is left before the deadline of the call, so it cannot use
up that time. A card with a blank FN can then be missing, and the result has no
`nextCursor`. Only the end of the call itself, by its deadline or a
cancellation, still fails the search.

The client then checks each returned card locally. It combines all supplied
`query`, `email`, `phone`, and `include_groups` conditions. Thus, the server
prefilter does not define the final result.

The client normalizes digits for local phone matching. It never sends phone as
a TEL text predicate. Thus, a phone-only search sends the bounded
VERSION-presence all-card query. A compatible query or email predicate can
reduce the candidate set. The client then applies the phone condition locally.

Local matching is:

- `query`: `i;unicode-casemap`-compatible substring across FN, N, EMAIL, TEL,
  and ORG. When FN is blank, the derived display name is used in its place. The
  local comparator applies per-code-point titlecase, a case-insensitive
  comparison, then NFKD compatibility decomposition. This treats Greek small
  sigma, final sigma, and capital sigma alike and keeps ligature equivalence.
- `email`: case-insensitive EMAIL substring.
- `phone`: digit-normalized TEL substring.
- `include_groups`: false by default.

All selected books share total limits of 2,000 decoded cards and 32 MiB of
REPORT responses. Results sort by normalized display name, then UID, then book.
The default result limit is 50, and the maximum is 100. A call without `cursor`
keeps that single-page result and returns no continuation.

The canonical sort key is `strings.ToLower(strings.TrimSpace(displayName))`,
then UID, then address book. The search of one or several books and the cursor
continuation use the same key.

`cursor="start"` opts into bounded continuation. The first page runs the same
aggregate 2,000-card and 32 MiB scan budget, keeps the complete bounded match
set, and returns one page of at most `limit` summaries. Every later page reads
that retained result set and issues no CardDAV request, so page navigation does
not repeat a REPORT, vCard decode, or sort per book.

`nextCursor` is a signed `c3` token that expires after 300 seconds and binds the
address book, every filter, and the effective `contacts.read` scope. `limit` is
not bound and may change between pages. The token carries only a random entry
identifier and the filter digest; the result set stays in a bounded
per-registration, process-local cache. A forged, expired, cross-filter,
cross-scope, or cross-registration token fails before any backend call.

Cursor snapshot retention is bounded in two dimensions: at most 4 snapshots and
at most 32 MiB of retained summary bytes, with at most 128 cursor entries. The
byte budget equals the existing REPORT scan budget, so a result set that the
scan budget admitted always fits and pagination never fails for size alone. A
snapshot is evicted only with every entry that points into it, so an evicted
generation cannot silently advance inside newer results. A token whose snapshot
left the cache fails closed with a validation error and never rebases onto a
later scan of the same filters. The codec refuses a result set that is empty or
unordered, and then the walk ends without a token.

Snapshot semantics:

- The snapshot is immutable. Contact edits, deletes, and new contacts that
  happen after the first page stay invisible to that walk; a new walk started
  with `cursor=start` observes them.
- All pages of one walk share the snapshot deadline, so a page chain cannot
  extend the 5-minute lifetime.
- A process restart drops every snapshot and every token. A later page of an
  interrupted walk fails closed with a validation error, and the caller
  restarts with `cursor=start`.
- A `scanLimitReached` first page issues no token, because rows beyond the
  budget are not reachable. The same rule applies when the byte budget truncated
  the match set.
- The cache is per registration and per process. Two sessions with different
  filters hold separate snapshots, and a scope change rejects the token.

Decoding a token reveals no contact name, UID, book, or filter value. Snapshot
rows are never written to disk, never logged, and never placed in an error
message. The retained set is a bounded search result, not an address-book
mirror.

The complete bounded match set backs the 256 KiB MCP page budget. Each page
reserves room for the token, and a page byte cut still points to the next
unemitted row.

`truncated` means that the result count or byte limit removed matches.
`scanLimitReached` means that the scan limit excluded selected cards or books,
or that the second read for a full name is incomplete.
Narrow the book or filters when either field is true.

### Cards that do not decode

`search_contacts` and `list_contact_groups` skip a card that does not decode and
return the other cards. This covers an invalid vCard, an unsupported version, a
missing or invalid UID, and a card with more than 10,000 properties. The skip
does not repair the card.

- `undecodableCards` counts the skipped cards. It is absent when the count is
  zero. An empty result without it means that no scanned card matched.
- The local filters cannot read a skipped card. Thus, the count includes each
  skipped card inside the scan limits, and not only matches. A phone-only
  search and a group list scan all cards up to these limits. When
  `scanLimitReached` or `truncated` is true, more such cards can exist.
- The count is the sum over all scanned books. Each page of a cursor walk repeats
  the count of the complete walk, so do not add the pages.
- A skipped card uses the 2,000-card and 32 MiB scan limits like any other card.
- The result, an error, or a log line contains no content, UID, or resource name
  of a skipped card. `get_contact_changes` names the resource of a changed card.
- Resource errors still fail the complete read: a transport or HTTP status
  failure, an incomplete row, an href outside the book, or an invalid ETag. A
  card above the 1 MiB limit still returns `payload_too_large`. The second read
  for a full name is the exception: each such error sets `scanLimitReached`
  instead.
- UID lookups stay strict. `get_contact`, `get_contact_group`, and every write
  fail when a card in the lookup does not decode, and no write is sent.
- Group member resolution is a UID lookup, so it is strict too. A skipped member
  would be counted in `danglingMembers` as a deleted contact, or refused as an
  unknown UID.

To recover, fix or remove the card in the Contacts app or on iCloud.com.

`truncatedFields` reports per-contact field completeness without exposing the
omitted values. Each entry names a field (`emails`, `phones`, `addresses`, or
`urls`), counts omitted items, and sets `valueTruncated` when one value reached
its byte budget. `matchedFieldOmitted` is true when the search matched a raw
value that the bounded output did not include, for example the eleventh email.
These markers describe one contact. They are independent of `truncated` and
`scanLimitReached`, which describe result and scan bounds.

Structured `N`, `ADR`, and `ORG` values decode escaped semicolons, commas,
backslashes, and newlines before the client models them. An escaped semicolon
stays inside its component instead of splitting the value. A patch preserves
the original raw structured property byte for byte, and a targeted name or
address edit escapes embedded separators before the conditional PUT.

Apple grouped properties keep their `itemN` association during a partial
update. When an edited repeated value is byte-identical to an original grouped
value, the client keeps that group and its `itemN.X-ABLabel` companion. When the
value is removed, the client removes the group companion as well instead of
leaving an orphan label. An ambiguous group-to-value correspondence fails
before any PUT.

UID lookup uses the mandatory `i;unicode-casemap` equality filter, which is
case-insensitive, then selects the single byte-exact UID locally. Distinct UIDs
such as `ClientA` and `clienta` therefore resolve correctly. Duplicate exact
UIDs, a truncated result, or a result with no exact match fail closed.

## Conditional writes

Create:

- Generates a random `.vcf` child resource name independently of the contact
  UID.
- Sends `Content-Type: text/vcard; charset=utf-8` and `If-None-Match: *`.
- Does not repeat PUT after a transport failure. An ambiguous transport outcome
  returns `outcome_unknown` with an instruction to read again.
- Sends another GET after definitive success to obtain normalized data and a
  fresh ETag. If GET fails, create stays successful with `resultIncomplete`.

Update/delete:

1. Query the exact UID and get the full returned resource.
2. Require a usable specific strong server ETag.
3. Use a valid caller ETag when supplied. Otherwise, use the GET ETag.
4. Reject wildcard, weak, malformed, and missing ETags.
5. Send a specific `If-Match` on every real PUT/DELETE.
6. Map HTTP 412 to `concurrent_modification`.
7. Re-GET after successful update for normalized data and ETag.

`delete_contact` dry run runs lookup and validation. It sends no DELETE.
DAV `no-uid-conflict`, `valid-address-data`, and `max-resource-size`
preconditions map to `conflict`, `validation`, and `payload_too_large`.
Unknown or malformed preconditions map to `protocol_error`. Results never
contain raw XML.

MCP `update_contact` can return a cached result for `idempotency_key`. This path
sends no new CardDAV mutation. See the
[update idempotency contract](architecture.md#update-idempotency).

## Limits

| Resource | Limit |
|----------|-------|
| Address books | 100 |
| Search summaries | 100, default 50 |
| Group members | 100 |
| Sync changes per report | 1,000 |
| Sync GET resolutions per report | 25 |
| Cards scanned per search | 2,000 |
| Aggregate search REPORT | 32 MiB |
| One vCard | 1 MiB and 10,000 properties |
| PROPFIND response | 8 MiB |
| DAV XML parser | Depth 32; 100,000 tokens; 8,192 propstats; 16,384 properties |
| Serialized result | 256 KiB |
| Query/email/phone | 256/320/64 bytes |
| Display name/general text/notes | 500/500/4,000 bytes |
| Emails/phones/URLs/addresses | 10/10/5/5 |
| Photo payload | 200 KiB |
| Related names/other dates/social profiles/IMPP | 10 each |
| Concurrent DAV requests | 4 |
| Read/write rates | 60/20 per minute, bursts 10/3 |

To detect overflow, byte-limited reads read at most one byte above the limit.
The client truncates remote names and fields only at valid UTF-8 boundaries.
Truncation occurs only where the modeled read contract permits it.

The real-iCloud Contacts integration suite requires the `integration` build tag
and `ICLOUD_MCP_ENABLE_CONTACTS=true`. It tests discovery, bounded search, and
get.

A separate write gate controls its disposable CRUD fixture. The fixture tests
general query matches through FN, N, EMAIL, and ORG. It also tests exact email
search, digit-normalized phone search, UID lookup, update, and exact fixture
cleanup.

The suite is optional and never runs in CI. It does not run without credentials.
