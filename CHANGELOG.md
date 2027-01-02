# Changelog

This file documents all notable project changes. It uses the
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. The project
uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.18.0] - 2027-01-02

This release adds a metadata search of iCloud Drive, album removal and import
for Photos, and a restore of a Drive file version that reports only what it
proves. Update the server and the helper app together.

### Added

- `search_drive_items` finds iCloud Drive items below a folder by name, kind,
  or modification date. It reads metadata only, downloads nothing, applies the
  resource scopes before the limit, and pages in path order. It needs the
  `drive.read` permission and the helper app of the same release. (#440)
- `remove_photos_from_album` takes one photo or video out of a personal album
  and keeps it in the library. (#441)
- `stage_photo` and `import_photo` import one JPEG, HEIC, PNG, MP4, or
  QuickTime file of at most 1 MiB, with an optional album and
  `idempotency_key`. The server drops a staged file 30 minutes after its last
  chunk. The helper refuses an incomplete file, an image above 200,000,000
  decoded bytes, and a file name with a path separator, a control character, or
  an invisible format character. With `ICLOUD_MCP_CONFIRM_EFFECTS=all`, the
  prompt of an import shows the file name and the content type. (#441)

### Changed

- `restore_drive_file_version` returns `local_restored` and `upload_state`. The
  helper now compares the restored file with the version, byte for byte.
  `upload_state` is always `unconfirmed`, because macOS gives no proof that one
  change reached iCloud. (#345)
- Update the server and `IcloudMcpHelper.app` together. When only one of them
  has this release, each `restore_drive_file_version` replaces the file and
  then returns `outcome_unknown`: an older helper reports no read-back, and an
  older server refuses the two new fields. (#345)
- `photos.write` now also grants album removal and import. Both need the helper
  app of the same release. (#441)
- The Photos guide states that hiding a photo needs a confirmation at the Mac,
  can hold later Photos changes of the helper, and can put the item out of reach
  of the tools. (#441)
- The helper stays alive for at most 30 minutes while Photos still uses the file
  of a video import. (#441)
- A failed Photos change now returns the domain and the code of the macOS error,
  and no longer its description, which can name a file. (#441)
- With `ICLOUD_MCP_CONFIRM_EFFECTS=all`, the prompt of `stage_attachment` also
  shows the content type, and the handle of a later chunk. (#441)
- The `full` preset has 74 tools on macOS, and its `tools/list` ceiling is now
  166,021 bytes. (#440, #441)

### Fixed

- A restore no longer reports a success when the file holds other bytes than
  the version, or when the helper sees that the file changed again during the
  read-back or the upload wait. For a package, it checks the folder itself and
  not each file in it. (#345)
- The text of the Drive version tools no longer says that a write creates no
  version. iCloud can keep the replaced text, which these tools do not list.
  (#345)
- `list_drive_items` reports a folder with the suffix `.icloud` as a folder,
  with its full name. (#440)
- A file of `stage_attachment` leaves the server memory 30 minutes after its
  last chunk. An expired file could not be used, but its content stayed in
  memory until the next staging or draft call. (#441)

## [1.17.0] - 2027-01-02

This release makes contacts with a blank full name readable, and keeps a
contact search or group list working when a card does not decode.

### Changed

- The Go dependency `github.com/emersion/go-smtp` moves to v0.26.1. When a
  server answers the AUTH command with an error, the client now returns that
  error at once instead of sending an abort line and waiting for its reply,
  which could hold the send until the tool deadline. The refusal a caller
  sees is unchanged: `authentication` with "SMTP authentication was rejected"
  for a 535 reply, and a retryable `unavailable` with "SMTP authentication is
  temporarily unavailable" for a 454 reply.
- The Go dependency `github.com/emersion/go-ical` moves to
  v0.0.0-20261223184706-a50ced66ec10, whose decoder refuses component nesting
  deeper than 1000 with "ical: exceeded max component depth". The project
  preflight already refuses nesting deeper than 32 with `payload_too_large`
  and "Calendar event data exceeded its component-depth limit" before the
  decoder runs, so the refusal a caller sees is unchanged.
- Repeated tool and parameter descriptions are shorter, with no limit, enum, or
  safety rule dropped. A test now holds each preset below its own `tools/list`
  byte ceiling. (#439, #454)

### Fixed

- A contact or group card with a blank FN is now readable. iCloud returns such
  cards, and the decoder refused them as an invalid vCard. The display name
  comes from N, then the organization, then the first email, then the first
  phone. A search for the full name can also find the card: a query of more
  than one word sends up to one more request to each address book. When the
  scan limits, the time, or an error end that second read early, such a card
  can be missing and `scanLimitReached` is true. An update writes an FN from N
  or the organization in place of the blank one, and is refused with
  `validation` when both are blank and the caller gives no name. Contributed by
  PatrickHastings. (#456, #455)
- One contact card that does not decode no longer fails the complete
  `search_contacts` or `list_contact_groups` call. Both tools skip the card,
  return the others, and report the number of skipped cards in the new
  `undecodableCards` field, which is absent when it is zero. The skip does not
  make the card readable. Exact-UID reads, group member resolution, and every
  write still fail closed. Contributed by PatrickHastings. (#456, #455)
- An `update_contact` call that clears `display_name` on a contact without a
  structured name now writes the organization, when it has one, as the FN. It
  was refused before. The FN that it derives from a structured name with an
  escaped semicolon is now correct. (#455)

## [1.16.0] - 2026-12-31

This release adds a preview of the effective configuration and a retry key for
album creation, and corrects a Mail schema that made a host refuse the tool list.

### Added

- `icloud-mcp config --explain` prints the effective capability plan of a
  configuration: permissions, effects, scopes, platform warnings, tool names,
  and the size of the tool list. It reads no credential, opens no connection,
  and writes no file. The new `--resource-scopes` flag adds
  `ICLOUD_MCP_RESOURCE_SCOPES` to the generated configuration. (#436)
- `create_photo_album` accepts an optional `idempotency_key` of at most 255
  bytes. A retry with the same key and title returns the first outcome and
  creates no second album. The server keeps a known outcome for 15 minutes and
  an uncertain one for 24 hours, and a restart clears every key. The same key
  with a different title returns `conflict`. (#437)

### Fixed

- The `set_message_flags` schema no longer advertises a numeric maximum for
  `expected_modseq`. A host that reads JSON numbers as binary64 rounded that
  maximum out of the unsigned 64-bit range. The server still refuses a value
  above the range. (#450)

## [1.15.1] - 2026-12-29

This release moves the Go, Docker, and docs site dependencies to their patched
versions, splits the CI contract suites and checks into their own jobs, and
fixes the docs site links.

### Fixed

- The docs site build rewrites and checks a link whose label wraps over two
  lines or contains a code span. Two such links returned 404 on the site, and
  one relative link stayed in `/llms-full.txt`. (#434)

### Security

- The docs site overrides `css-select` to 7.0.0. `svgo` 4.1.0, the latest
  release, still requires `css-select` ^6, so Dependabot could not raise
  `domutils` to a corrected version and its security update job failed. The
  override clears six security alerts in the site dependency tree. (#445)

### Changed

- The Go dependency `github.com/emersion/go-webdav` moves to v0.8.2. That
  release limits the depth of a raw XML decode and keeps `negate-condition`
  when a CalDAV server decodes a text-match. This client reaches neither code
  path: it wraps only the HTTP transport and decodes the PROPFIND and REPORT
  responses itself. (#446)
- The `golang:1.27.5` image of the Dockerfile moves to the digest that the
  registry now serves for the tag. (#447)
- The docs site moves to @astrojs/starlight 0.43.4 and astro 7.5.3. (#448)
- CI runs the `internal/mcptools` contract suites in separate processes, moves
  lint, builds, and govulncheck to a checks job, runs the fuzz smoke in its own
  gated job, and installs cosign with the pinned installer action in the
  release job. (#444)

## [1.15.0] - 2026-12-22

This release adds three tools for the earlier versions of an iCloud Drive file,
installs the Linux archives with Homebrew, and adds a privacy policy. A caller
that depends on the earlier behavior must check these Photos changes: the tools
refuse `include_location` unless you set `ICLOUD_MCP_PHOTOS_LOCATION=true`,
`list_photo_albums` returns the kind `shared_album` for a shared album and
applies an album scope before `limit`, and `add_photos_to_album` refuses a shared
album with `validation` in place of `internal_error`. Install the helper app from
the same release as the binary.

### Added

- All Reminders, iCloud Drive, and Photos tools declare an output schema and
  return their result in `structuredContent`. The text copy does not change.
  `export_photo_jpeg` still returns the JPEG as image content only. The tool
  list of the `full` preset on macOS grows by about 19 percent in bytes, which
  includes the three new tools. Contributed by chenxiaokeng666-prog. (#419,
  #420, #421)
- The notes of each GitHub Release link to the `docs/` folder at the release
  tag. The release job refuses notes without the link. Contributed by
  aniket-r2Dev2. (#422)
- `list_drive_file_versions` and `read_drive_file_version` list and read the
  earlier versions of an iCloud Drive file. `restore_drive_file_version`
  replaces the current text with an earlier version. It refuses a conflict
  version and a version with another file name extension, waits up to 120
  seconds until iCloud reports the file as uploaded (no wait when macOS says
  that the file is not an iCloud item), and returns
  `outcome_unknown` when the file state cannot prove the write. A success does
  not prove the upload of the restored text. The `full` preset registers 70 tools on macOS. (#345)
- `list_photo_albums` returns the kind `shared_album` and accepts an optional
  `kind` filter. The filter needs a helper from the same release. (#346)
- The Homebrew cask installs the Linux amd64 and arm64 archives. (#417)
- An opt-in live smoke suite checks Calendar, Contacts, and Mail on
  `icloud-mcp-test-*` resources of a real account and removes them. It runs only
  on a maintainer machine and refuses to run in CI. See `docs/live-smoke.md`.
  (#405)
- Research record 0011 lists the iCloud behaviors that the code assumes, with
  the results of a live run on 2026-12-22, and marks the unmeasured ones. (#392)
- A [privacy policy](docs/privacy.md) states what the software reads, where the
  data goes, and how to withdraw access. The MCPB manifest links to it and to the
  Apple privacy policy.
- The macOS helper gives a reason in the iCloud Drive access prompt.

### Not included

- No Maps domain and no Apple Music domain, because of the Apple Developer
  Program License Agreement. Maps was built after 1.14.0 and removed before a
  release. Apple Music was built on a branch and never merged. The agreement does
  not let an app surface map data without the Apple map, and the Maps tools
  returned text only. For Apple Music, it does not say that an app can give
  playlist data to an AI model. See decisions 0011 and 0012. (#343, #344)

### Changed

- **Photo location needs your consent.** `search_photos` and
  `get_photo_metadata` refuse `include_location` with reason
  `location_not_enabled` unless you set `ICLOUD_MCP_PHOTOS_LOCATION=true`. In
  1.14.0 the argument alone was enough, and the access prompt did not name the
  location. If you use photo location, add the variable.
- The Photos and Reminders access prompts of the macOS helper state that results
  go to your AI app, which can send them to its AI model. The Photos prompt also
  names the hidden flag and the location of photos.
- The FAQ states that tool results go to the AI app that you connect. The README,
  the FAQ, and the site credit the Apple trademarks.
- Update `go-imap` to `v2.0.0-beta.10` and `mcp-go` to `v1.10.0`. (#408, #409)
- `get_contact_changes` reads up to 25 changed cards with one
  `addressbook-multiget` REPORT when the sync report has no card data. It falls
  back to one GET per card when the server refuses the REPORT or omits cards. An
  HTTP 401 or 429 answer returns its error without the fallback.
  (#386)
- The `get_calendar_changes` description states that a deleted UID comes from the
  resource name and can differ from the event UID. (#392)
- The macOS helper starts when the client enables a domain that the helper does
  not serve, and refuses only that domain. The error tells the user to install
  the helper from the same release. A failed launch now names an older helper as
  a possible cause. (#428)
- The release job reads the release of the tag before it creates one, and stops
  before any upload when the assets differ. The release build, SBOM, and release
  jobs do not restore a Go cache. (#382)
- The workflow guard leaves action pinning to the repository setting. It still
  refuses `docker://` steps and job-level container images. (#318)

### Fixed

- `THIRD_PARTY_NOTICES.md` lists the versions that the binary links. Four entries
  were out of date. `make check-docs` now compares each entry with `go.mod`.
- `export_photo_jpeg` refuses a helper reply whose encoded image is above the
  export bound. Before, only the byte count that the helper reported was checked.
- The redactor hides the whole text when replacements keep forming a secret
  again. Before, a secret with a square bracket, such as `]aaa`, could remain in a
  crafted text. An app-specific password has no square bracket.
- `add_photos_to_album` refuses a shared album with `validation` and reason
  `shared_album_read_only`, before any change request. Before, it returned
  `internal_error`. (#346)
- `list_photo_albums` applies a `photos.read` album scope before `limit`. Before,
  an allowed album after the first rows could be missing. (#426)
- The helper does not change the photo library for a write that the server
  abandoned. It replies `timeout` with reason `work_timeout`. (#427)

## [1.14.0] - 2026-12-20

This release gives every tool a title, declares an output schema for the write
tools of Calendar, Contacts, and Mail and for `validate_event`, and improves
interactive setup. No tool is added or removed in any preset. A caller that
depends on the earlier behavior must check these changes: tool results return
compact JSON text, the tool list has new titles, schemas, and shorter
descriptions, a watch URI with an extra leading slash or an encoded `://` and a
reminder recurrence interval of 0 are now refused, and interactive `setup` asks
new questions for the time zone and, with `full` or `custom`, the Mail address.
`ICLOUD_MCP_ENABLE_MAIL_WRITE` and `ICLOUD_MCP_ENABLE_MAIL_SEND` have granted
nothing since 1.0.0. They are now deprecated, a start that sets one of them logs
a warning, and neither adds a boot requirement. The `mail.*` permissions still
grant the Mail changes. The Go dependencies do not change.

### Added
- Every tool now has a short title. A host can show it in place of the raw
  tool name, for example when it asks the user to approve a call. (#379)
- The write tools of Calendar, Contacts, and Mail and `validate_event` now
  declare an output schema: create, update, and delete for events, calendars,
  and contacts, `set_message_flags`, `move_message`, `trash_message`,
  `send_message`, `reply_message`, `stage_attachment`, and `create_draft`. A
  caller reads the new UID, the ETag, or the moved UID from
  `structuredContent`. The result fields do not change. (#379)
- Interactive setup offers the time zone of the host as the default for
  `ICLOUD_MCP_DEFAULT_TZ`, and asks again after an answer that is not an IANA
  zone name. The quickstarts describe the question. (#388)
- Interactive setup now asks for the iCloud Mail address with the `full`
  preset, and with the `custom` preset when its tokens name Mail. Enter keeps
  the Apple Account email. The answer `none` removes every Mail token, the
  Mail gate, the Mail address, and the recipient question. A `custom` list of
  Mail tokens only refuses the answer `none`, because no capability would
  remain. (#389)
- `setup` and `config` print a note on standard error when a preset copies the
  Apple Account email into `ICLOUD_MAIL_ADDRESS`. `icloud-mcp doctor` and
  `icloud-mcp version` print `Use icloud-mcp -doctor` or
  `Use icloud-mcp -version` before the usage line, and the exit status stays 2.
  (#389)
- A start that grants Reminders, iCloud Drive, or Photos on a platform other
  than macOS logs one warning. The tools stay in `tools/list`, and each call
  returns `unavailable` with the reason `not_darwin`. The `server started` log
  line has `remindersEnabled`. (#387)
- New fuzz targets cover the CalDAV REPORT decoder, watch resource URIs, and
  reminder alarm and recurrence JSON. The weekly fuzz workflow and the
  release-tag fuzz smoke now run `internal/watch` and `internal/reminders`, and
  `make check-docs` fails when a package with a fuzz target is missing from
  either. (#380)
- Coverage floors now cover `internal/watch`, `internal/synctoken`,
  `internal/machelper`, `internal/helperclient`, `internal/photos`,
  `internal/onboard`, and `internal/drive`. The coverage check fails when a new
  package has no floor and no reason. (#384)

### Changed
- `ICLOUD_MCP_ENABLE_MAIL_WRITE` and `ICLOUD_MCP_ENABLE_MAIL_SEND` are
  deprecated and ignored. A start with either variable set logs one warning
  that names the variable and no value. Use the `mail.*` permissions. The next
  major release removes both variables, and the product variable count goes
  from 23 to 21. (#376)
- The two deprecated Mail variables no longer add a boot requirement.
  `ICLOUD_MCP_ENABLE_MAIL_SEND=true` without a permission list now starts
  without `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS`. The `mail.send` permission still
  needs the recipient policy. The example profiles no longer set the two
  variables, and the MCPB bundle marks its two settings as deprecated and
  leaves them empty by default, so a default install logs no warning. (#376)
- Tool results now return compact JSON text without indentation. The fields,
  their order, and the structured content do not change. The 256 KiB text
  limit applies to the compact form. (#378)
- `update_contact` refers to `create_contact` for the descriptions of its
  nested fields, and the Calendar end parameters refer to the rule of start.
  The full tool list measures 126,472 bytes, and its test ceiling is now
  132,795 bytes. (#379)
- Mail remembers the IMAP LOGIN form that succeeded for the life of the
  process. An account that refuses the local part no longer sends one refused
  LOGIN per call. (#385)
- Read-only mode now also clears the `mail.archive` capability in the
  capability plan. The exported `mcptools.Register` and
  `mcptools.NewCapabilityPlan` entry points are removed: build a plan with
  `NewCapabilityPlanFromConfig`. (#377)
- The network AST guard now refuses every reference to a `net`, `crypto/tls`,
  or `net/http` egress primitive outside an explicit list of files and
  primitives. A negative fixture proves each shape. (#381)
- CI: the required tag job has a 30 minute limit, and the go test and fuzz
  smoke steps have their own step limits, so a slow runner no longer cancels a
  release run. (#397)
- CI: a pull request that changes documentation only skips lint, race tests,
  coverage, govulncheck, and the builds. A document that a Go test reads still
  runs them. The macOS helper job runs only for helper paths. Scorecard runs
  weekly instead of on each push. (#383)
- `make release` reads the Go builder image from the Dockerfile, so a
  Dependabot digest update no longer fails the required check. (#394)
- The Makefile recipe checks moved from the workflow guard to the script
  hygiene tests. (#318)

### Fixed
- A watch URI with a third leading slash or an encoded `://` is now refused as
  `invalid_uri`. Before, its canonical URI did not parse back, so one calendar
  could hold two watches and an unsubscribe could miss the watch. (#380)
- A reminder recurrence with an interval of 0 under a key in another case, for
  example `Interval`, is now refused. Before, it was accepted as interval 1.
  (#380)

### Documentation
- The README is shorter and starts with the quick start. The table of the 23
  environment variables and the list of the 29 permissions are now in
  `docs/agent-hosts.md` only. `make check-docs` checks the table on that page
  and the two counts in the README. `make check-platforms` checks one release
  archive line in the README in place of the status table. (#399)
- The chat demo in the README has an 18 second loop in place of a 29.5 second
  loop, and it is 500 units high in place of 660. The image now states that
  the chat is a simulation with fictional data.
- Platform support states that a gated Reminders, iCloud Drive, or Photos
  domain registers its tools off macOS, and the agent skill now says the same.
  (#387)
- The French page adds the Mail address confirmation, the first call, the
  helper grant on a Mac, and `-doctor`, and names the release it matches. The
  FAQ holds the one out-of-scope list, and the README, the French page, and the
  feature request form link to it. The setup guide states the measured tool
  list sizes, and a test compares them. The architecture page names every Go
  package, and a test keeps the table complete. (#390)
- CONTRIBUTING.md states that the server binary adds no network destination
  and no credential, and that a helper domain that contacts Apple names that
  effect in its decision record. (#347)
- `make check-docs` verifies the anchor of each relative link and the README
  anchors that published metadata links to. The preset tool counts of the
  README and of each quickstart are tested against the registered tools.
  (#391)
- The direct dependencies table of `docs/architecture.md` matches `go.mod`,
  and `make check-docs` keeps it equal. (#400)
- Decision record 0015 plans the move of go-imap v2 from the beta to a stable
  tag, with migration triggers and a re-check list. (#401)
- Decision record 0016 keeps one documentation site and links each release to
  the docs at its tag. (#402)
- Decision record 0017 covers Linux packaging, with a `systemd --user` timer
  example that runs the read-only diagnostic. (#403)
- The new "Architecture in five minutes" page helps new contributors, and
  CONTRIBUTING.md links to it. (#404)
- The Mail doctor `stage` and `reason` fields are no longer labeled
  unreleased. They shipped in 0.5.2.

## [1.13.0] - 2026-12-17

This release fixes nine bugs in Calendar, Contacts, Drive, Photos, the macOS
helper, and the `setup` and `config` commands. A caller that depends on the
earlier output must check five changes: `get_contact_changes` can return a row
with `undecodable: true`, the Drive `modified` value carries nanoseconds,
Photos and Drive failures use their own reason names, an event URL comes back
without backslashes, and `--permissions` without `--preset custom` is refused.
The Go dependencies do not change.

### Fixed
- Keyed `update_event` and `update_contact` calls no longer fail until restart
  after 1024 interrupted updates. An uncertain or interrupted result now
  expires after 24 hours. A confirmation accepted for a keyed call lasts 24
  hours for an `outcome_unknown` result and 15 minutes for any other result.
  The refusal for a full cache says so and tells the caller to read the
  resource. The health status reports the cache counts, never the keys. (#367)
- Calendar reads no longer fail when one event uses a Windows time zone name.
  A read now maps the name through a static CLDR table, then falls back to a
  `VTIMEZONE` that has one fixed offset. A new event still needs an IANA zone.
  (#368)
- An event URL is now written as a URI, without `VALUE=TEXT` and without TEXT
  escaping, so it no longer comes back with backslashes. A URL stored by an
  earlier version reads back decoded. (#369)
- The macOS helper no longer stays stuck after a request that never finishes.
  A Drive request that passes its budget cancels its file coordination and
  frees the write slot. A late request that runs for 10 times its budget, or
  late requests that fill every connection slot, stop the helper with exit
  status 4, and the next request starts a new one. (#370)
- `setup` and `config` refuse `--permissions` unless `--preset custom` is set.
  They print `--permissions needs --preset custom` and exit with status 2.
  Before, the flag was ignored without a message, and the eight host
  quickstarts gave a hint that registered 14 tools instead of 8. (#371)
- Photos failures now report the reason `photokit_error` and Drive failures
  report `file_error`. Before, both reported `eventkit_error`. Reminders keeps
  `eventkit_error`. The helper protocol version stays 3. (#373)
- One contact card that does not decode no longer fails every
  `get_contact_changes` read. The read reports the card as a changed entry
  with `undecodable: true` and no `uid`, continues, and advances the token.
  (#375)

### Changed
- The Drive `modified` value now carries nanoseconds, and the write
  precondition compares it exactly. Before, two changes inside one millisecond
  passed the check. A `modified` value saved from an earlier version is still
  accepted as input but returns `conflict` with reason `stale`: read the item
  again and retry with the new value. (#374)
- Tests no longer assert tight upper bounds on elapsed time. `make check-docs`
  now rejects a new elapsed-time bound below 2 seconds in a test file. (#372)

## [1.12.2] - 2026-12-14

This release confirms each Photos album add with a read-back, removes three
unchecked integer conversions that CodeQL reported, and moves the Go
dependencies and the docs site packages to their patched versions.

### Security
- Three integer bounds that CodeQL reported are now explicit. The nominal
  iCalendar duration parser bounds its day count by the largest whole-day
  `time.Duration`, an integer tool argument given as a JSON number parses
  directly into `int`, and the grouped vCard property render uses
  `slices.Concat`. No reachable overflow was found; the change removes the
  unchecked conversions.
- The CI SBOM job installs `cyclonedx-gomod` with an unquoted module path, so
  the OpenSSF Scorecard pinned-dependency check reads its pinned version.

### Fixed
- `add_photos_to_album` could report success when PhotoKit returned no change
  request or accepted a change that added nothing. The helper now fails a nil
  change request, and it reads the album back after the change to confirm that
  the asset is present. An absent asset returns `outcome_unknown` with reason
  `unconfirmed`. (#354)
- A Mail watch that stops while an IMAP command is in flight now reports the
  stop. Before, the connection error that the stop caused could surface as an
  IMAP failure.

### Changed
- The Go dependencies move to mcp-go v1.9.0, go-webdav v0.8.1,
  golang.org/x/sys v0.51.0, and golang.org/x/text v0.45.0. (#361)
- The docs site moves to @astrojs/starlight 0.43.3 and astro 7.5.1. (#364)

## [1.12.1] - 2026-12-10

This release builds with Go 1.27.5, which closes four standard library
vulnerabilities. It also carries every change prepared for 1.12.0.

### Security
- The build moves to Go 1.27.5. govulncheck v1.10.0 reported four
  vulnerabilities in the Go 1.27.4 standard library, and Go 1.27.5 fixes all
  four: GO-2026-7052 in `net/http/internal/http2`, GO-2026-7051 and
  GO-2026-7049 in `net/http`, and GO-2026-7038 in `encoding/json`. The
  reported call paths reach `internal/security/allowlist.go`,
  `internal/health/health.go`, and `internal/security/audit.go`.
- The 1.12.0 tag published no release, because govulncheck failed its release
  run before signing. 1.12.1 is therefore the first release that carries the
  1.12.0 changes.

## [1.12.0] - 2026-12-10

This release adds a CycloneDX SBOM to each release, and it fixes the safety
classification of a recurring write whose start falls on another calendar date
in the write zone.

### Added
- Each release now carries a CycloneDX SBOM of the Go module and its dependency
  graph. A job without the release environment builds it with a tool pinned by
  version and module checksum from the Go module proxy, before the release
  checksums exist. The checksums file, the cosign signatures, the provenance
  attestation, and the release asset list include the SBOM, and
  `scripts/check_release.py sbom` fails a release whose SBOM is missing,
  unlisted, or does not match `go.mod`. Starting with 1.12.1. (#317)

### Changed
- The docs site overrides `css-what` to 8.1.0. `svgo` 4.1.0, the latest
  release, still requires `css-what` ^7, so Dependabot could not raise the
  transitive version and its security update job failed. The override clears
  three security alerts in the site dependency tree. (#353)

### Fixed
- A `create_event` or `validate_event` call could receive a recurrence safety
  class that did not match the stored event when the start fell on a different
  calendar date in the write zone than in the zone that parsed it. This
  affected a `timezone` that differs from the default zone and a start with an
  explicit offset and no timezone. Validation now classifies the rule on the
  start in the write zone, as expansion does. (#336)
- The native helper smoke step on macOS expanded an empty bash array with the
  bare form under `set -u`. Bash 3.2, which the macOS runner uses, then stopped
  with an unbound variable before the helper check started. Both smoke steps
  now use the guarded form, and `scripts/check_release_workflow.py` fails a
  step that assigns an empty array and expands it with the bare form. (#351)

## [1.11.1] - 2026-12-09

This release fixes Calendar reads and writes for fixed-offset time zone
identifiers, long notes, recurrence selectors, and repeated daylight-saving
times, and it makes Contacts accept an Apple group card with a bare N.

### Fixed
- A few monthly "nth weekday", yearly month+weekday, or yearly anniversary
  (BYMONTH+BYMONTHDAY) series in one calendar used up the search budget
  ("requires excessive internal selector work"); the selector check now reuses
  identical periods.
  Contributed by sNNNeaker. (#328)
- An event whose notes exceed the write limit failed every read of its calendar
  with `payload_too_large`. Reads now shorten the notes to at most 4,000 bytes
  at a character boundary and set `notesTruncated`. Encoded notes above 64 KiB
  still fail. `update_event` and `delete_event` now work on such an event.
  `update_event` refuses non-empty notes for it; omit notes to keep the stored
  text or pass an empty string to clear it.
  Contributed by sNNNeaker. (#330)
- Events with Apple's fixed-offset TZIDs (such as `GMT+0200`, written for
  events found in Mail) failed to read with "Calendar event start time is
  invalid"; reads, recurrence expansion, occurrence updates and deletes, and
  absolute alarm triggers now resolve them as a fixed offset.
  Contributed by sNNNeaker. (#326)
- A VTIMEZONE whose fixed-offset TZID states a different TZOFFSETTO is
  rejected with `protocol_error` when a date in the object uses that TZID.
- A repeated wall time at the autumn DST change now resolves to the first
  instant in every date path (duration, override match, absolute alarms, and
  the end-after-start check), as the read path already did.
- A recurring write refused valid rules as "excessive internal selector work"
  when the selector check walked across a skipped civil date (for example
  Pacific/Apia, 2011-12-30), and accepted some unreachable BYSETPOS rules after
  a DST change at midnight. The selector check now walks the DTSTART wall
  clock, as expansion already does, so it counts each calendar date once in
  the zone of the event start. (#335)
- Contacts reads accept a group card as Apple's Contacts writes it, with `N`
  holding the bare group name and no components. One such group failed every
  `search_contacts` and `list_contact_groups` call of its address book, and
  `get_contact` and `get_contact_group` on that card, with "invalid vCard".
  A person card still needs the five `N` components.
  Contributed by dortega3000. (#332)

## [1.11.0] - 2026-12-07

This release adds a Sent copy for `reply_message`, makes effect confirmation
fail closed on an accept without content, removes the `create_event` names that
1.10.0 kept for one release, gives `-doctor` enough time for a first helper
launch, and moves the build to Go 1.27.4.

### Added
- `reply_message` accepts the optional `archive_sent` boolean, default false,
  with the same rules as `send_message`: it needs the `mail.archive`
  permission, resolves the Sent mailbox before SMTP, and appends the exact
  accepted reply once. Before, a reply could not be stored in Sent.
  Contributed by sNNNeaker. (#323, #324)

### Changed
- An effect confirmation runs the effect only when the accept carries the
  `confirm` field set to true. An accept with no content, or with any other
  value, counts as `declined_by_user` and runs nothing. Before, an accept
  without content ran the effect. (#320)
- `-doctor` gives each helper status exchange 30 seconds, the bound of
  `icloud-mcp helper status`, and both commands give the helper launch that
  whole bound for the open step and the socket wait. The first launch of a
  quarantined helper copy is therefore no longer cut at 10 seconds. A tool
  call keeps 10 seconds for the open step and 5 seconds for the socket wait,
  and the network probes of `-doctor` keep 10 seconds. (#320)
- On a platform other than macOS, `-doctor` keeps exit status 1 for an enabled
  Reminders, iCloud Drive, or Photos domain, and now prints the next step:
  disable those domains, or use a setup preset that leaves them out. (#320)
- CI tests, CI builds, and the release builder image use Go 1.27.4. The
  lint step keeps its own Go 1.27.3 toolchain. The builder digest is
  pinned in the Makefile and the Dockerfile together, and the workflow check
  rejects a change of one without the other. (#322)
- CI runs govulncheck v1.10.0. The former v1.1.4 crashes on the Go 1.27.4
  standard library.

### Removed
- `create_event` no longer accepts `alarm_minutes_before`, `alarms_minutes`,
  or `client_uid`. 1.10.0 kept them for one release; use `alarms` and
  `idempotency_key`. Input schema validation now refuses the old names.
  `validate_event` and the Contacts create tools keep their own names. (#320)

### Fixed
- `get_attachment` drops the duplicate structured copy before it refuses or
  shortens a result, so a text, image, or resource result that fits the
  result limit on its own now arrives whole. The image and resource refusals
  now say that the base64-encoded payload exceeds the limit. (#320)

## [1.10.0] - 2026-12-07

This release applies a full review of 1.9.0. It fixes result size, confirmation,
calendar watch, Mail send, Drive write, and configuration defects, adds helper
domain reporting to `-doctor`, and tightens the release automation.

### Added
- A weekly fuzz workflow, `.github/workflows/fuzz.yml`, spends about ten minutes
  across the 22 fuzz targets of the five parser packages on a GitHub-hosted
  runner. It runs on a schedule and on demand, keeps a job timeout, gives each
  target a fixed budget, and uploads a new crasher from `testdata/fuzz` as an
  artifact when a target fails.
- `icloud-mcp -doctor` reports every capability and each helper domain. An
  enabled domain gets one local status exchange with the signed helper, which
  gives the helper version, the macOS version, and the privacy grant. A domain
  that is off is never probed, a host without the helper reports `unavailable`
  with reason `not_darwin`, and the watcher line states the limits in force.
- The macOS bundle manifest offers `Enable Reminders`, `Enable iCloud Drive`,
  and `Enable Photos`, each of them false by default. The host cannot answer
  the macOS access prompt, so the grant still needs one `icloud-mcp helper
  authorize` run at a terminal. `scripts/mcpb.py verify` requires the three
  switches in a macOS manifest and rejects them in any other bundle.
- `make check` calls every script gate that the workflows run: `check-docs`,
  `check-platforms`, `check-workflows`, `check-release-candidates`, and
  `check-release-metadata`. A local pass therefore takes longer, and it no
  longer skips a gate that CI requires.
- CI lints the workflows with actionlint at a pinned version. Dependabot
  tracks the pinned container images next to the Go modules and the actions.

### Changed
- The lint job enables gosec. Test fixtures keep narrow, per-rule exclusions,
  and every product finding was reviewed: the checked conversions carry a
  bound in the code, and the others are names, protocol bodies, labels, and
  backoff jitter.
- Decision 0005 part B is now a no-go for invitation replies from an external
  organizer over CalDAV. A live iMIP probe reached iCloud Mail, but CalDAV never
  recorded the invitation, and a local `PARTSTAT` change sent no reply and
  returned no delivery status (#281 #275).
- `create_event` publishes one argument form, `alarms` and `idempotency_key`.
  The three earlier names, `alarm_minutes_before`, `alarms_minutes`, and
  `client_uid`, still reach the same request. A
  legacy alarm name that asks for an alarm, sent beside `alarms`, is refused,
  and so are two different UID names. A legacy alarm value that asks for no
  alarm is read as absent, exactly as the previous release read it.
  `validate_event` and `create_contact` still publish their own names.
- A successful result is bounded at 960 KiB as JSON-RPC sends it: every content
  item, the duplicate text copy, and `structuredContent` together, below the
  1 MiB frame. A result above that budget keeps the text form alone, because
  that copy carries the same JSON. `get_attachment` and a contact photo now
  deliver the 600 KiB and 200 KiB maxima that their descriptions state.
- Every delete tool declares `idempotentHint` true, because a repeated delete
  leaves the target absent and changes nothing.
- On a host that predates multi round-trip requests, one confirmed call stays
  bounded by 45 seconds end to end, and the host receives what the effect
  returned instead of a synthetic timeout. A caller cancellation before the
  tool deadline still stops the effect and ends the call after the grace.
- A timeout that ended before its handler started, because the deadline had
  passed or because every handler slot stayed busy, reports `timeout` with
  `retryable` true and no reconciliation. Nothing ran on those paths.
- Error details keep a deterministic subset when an error carries more than the
  payload keeps, and the reconciliation hint of an ambiguous mutation survives
  the detail limit.
- A text form that lands above the wire budget returns `payload_too_large`
  instead of a framing error, and the refusal for an attachment without text
  names the wire limit only.
- `write_drive_file` reports a text above 262144 bytes as `payload_too_large`
  with reason `field_too_large`, and its argument description states the byte
  limit. The helper accepts a 2 MiB request frame, so the largest write fits
  after JSON escaping.
- A Drive read counts the escaped text before it builds a reply, so a read near
  the maximum returns `payload_too_large` with a hint instead of a framing
  error. A Drive write checks the existence and `if_modified` preconditions
  inside the coordinated write, and a create cannot replace a file that another
  writer created in between.
- A calendar watch holds at most four calendars. It resumes from the last good
  sync token instead of taking a baseline over a change it never reported,
  reports one change before a new baseline when the token can no longer deliver
  the change set, refuses a path that cannot name a calendar before any
  request, and ends the watch of a calendar that disappears after three
  consecutive permanent failures. The progress of a watch is released when the
  watch ends.
- A calendar change set is parsed up to twenty pages of 200 responses. A set
  above that returns the baseline recovery detail, which is the only answer a
  token can give.
- The `archive_sent` option of a send uses the SPECIAL-USE Sent mailbox when
  the server marks one, and the iCloud `Sent Messages` mailbox when LIST reports
  it as selectable. A send that asks for archival with no Sent mailbox fails
  before SMTP with an error that says so. A send refused before the first SMTP
  command releases its `idempotency_key`, so a retry with the same key can
  submit.
- `docs/setup.md` states the serialized size of every tool surface, and a test
  pins the full profile at its measured size plus 5 percent. The contact
  sub-schema descriptions and the three longest tool descriptions are shorter,
  with no limit, enum, or safety rule dropped.
- An unrecognized first argument prints the valid subcommands and exits with
  status 2 instead of starting the stdio server.
- A tag run proves that the tagged commit is an ancestor of `main` before it
  signs, packages, or publishes anything. Auto-merge keeps a 0.x minor update
  and a pre-release update for a human, and still merges a patch update and a
  stable minor update.
- The `reply_message` description states the condition of the recipient
  fallback instead of one example of it: the fallback fires when neither
  `Reply-To` nor `From` holds a third-party address.
- A Reminders client built without a verifier refuses every call instead of
  panicking, and the Reminders domain shares one helper transport with the
  other domains.
- The Docker build context excludes local environment files, so a build never
  carries a local secret into the image, and `make check-docs` fails when the
  exclusion or the exception for `.env.example` is missing.

### Fixed
- A Mail read that reaches its deadline during an IMAP command now reports
  `timeout`. The adapter error for the aborted command no longer replaces the
  code with `protocol_error` or `unavailable`. A dispatched mutation still
  reports `outcome_unknown` (#310).
- Interactive `icloud-mcp setup` no longer asks to write a host file that the
  writer would refuse. Hermes (YAML) and Codex (TOML) keep the printed block,
  and setup prints the file location to paste it into (#313).
- A reply to a message that the account sent answers its original To
  recipients, under the same recipient policy, as a mail client does.
- A malformed `In-Reply-To`, `Message-ID`, `References`, or `Reply-To` value no
  longer hides the body or the attachments. `get_message` and `get_thread`
  report the values they can parse and leave out the rest, and `get_attachment`
  reads its part without them.
- A contact create keeps a department that has no organization. A patch reads
  the stored `ORG` value when it keeps one component, and drops the property
  when it clears both.
- A long calendar path and a long server token no longer seal to a value that
  every later call refuses with `sync_token_invalid`.

### Removed
- `scripts/check_registry.py`, a wrapper that no target, workflow, page, or
  test named. The release registry check stays one command, and a new check
  fails when a helper under `scripts/` is named by no make target, workflow, or
  page.
- The `--allow-untested-windows` flag of `scripts/mcpb.py`, which no target
  used.

### Security
- An elicitation accept needs the confirm box ticked. A form that is not
  ticked, or an answer that is not a form, declines the effect and runs
  nothing. A host that sends no content at all keeps its documented accept,
  because it renders no box to clear.
- The confirmation prompt names the target of the effect: the path, the sender,
  the recipients, the name, the mailbox with its UID, the list, and the album.
  A bidirectional control in a caller value is replaced, so the target a reader
  sees matches the target the call names.
- A recovered panic writes one line to stderr through the redactor: the tool
  name and the panic type, bounded, with no argument value and no panic
  text.
- A lifecycle permission needs its read permission.
  `calendar.collections` and `calendar.collections.delete` need
  `calendar.read`, `reminders.lists` and `reminders.lists.delete` need
  `reminders.read`, and `mail.mailboxes.write` and `mail.mailboxes.delete` need
  `mail.read`.
- A `file:` credential path must be absolute, because the host chooses the
  working directory, and a stored secret shorter than eight characters is
  reported against `ICLOUD_MCP_CREDENTIAL_SOURCE`.

### Documentation
- The README shows an animated chat demo near the top. The demo is a
  simulation with fictional data and real tool names.
  `scripts/demo/make_chat_demo.py` builds the SVG with the Python standard
  library only.
- New docs pages: an FAQ and a French landing page. `docs/fr.md` is the only
  Markdown file allowed to hold non-ASCII letters; dashes and smart quotes stay
  rejected.
- The docs site build writes `/llms-full.txt` next to `/llms.txt`. It
  concatenates the README, the quickstarts, the permission reference, the
  security model, and the tool inventory from the repository sources, so it
  cannot go stale.
- The shipped agent skill lists all six Contacts read tools and all six
  Contacts write and delete tools.
- The historical Calendar alarm entry now gives the five-alarm limit that the
  code enforces.
- The security policy states the reach of read-only mode and the supported
  versions, and it states that a security fix lands on the latest minor line
  only.
- The testing page lists every fuzz target. The compatibility matrix states
  that `ICLOUD_MCP_CREDENTIAL_SOURCE` replaces `ICLOUD_PASSWORD` in every live
  row, and the live run template records the credential source as a gate.
- The macOS helper pages, the cask caveats, and the host profiles name every
  helper domain and point at the release binary path. The FAQ states that each
  helper domain needs its own access prompt.
- The error pages name the code and the reason of every size refusal, including
  the escaped text of a Drive read and the byte limit of a Drive write. The
  Reminders list scope exception sits next to the fallback rule.
- The error codes page and the shipped agent skill name `idempotency_key` for
  `create_event` where they still named `client_uid`, and `client_uid` stays
  named for `create_contact` and `validate_event`, which publish it.
- The bug form asks for the permission model and the install path, and the pull
  request template asks for `make check` and `make lint`.

## [1.9.0] - 2026-12-06

This minor release exposes more of iCloud and shortens the first run. It adds
the iCloud Drive and Photos domains on macOS, calendar and contact collection
management, incremental sync for Calendar and Contacts, Mail threads, flags,
mailboxes, and quota, and Reminders alarms, recurrence, and lists. One signed
helper app, `IcloudMcpHelper.app`, serves Reminders, iCloud Drive, and Photos.
Three commands, `icloud-mcp setup`, `icloud-mcp config --host`, and
`icloud-mcp helper authorize`, replace hand-copied configuration. The release
also adds five MCP prompts, an agent skill, per-host quickstarts, opt-in
change notifications, and opt-in confirmation of effects. The complete surface
grows from 33 to 67 tools, and the product variables grow from 17 to 23. Read
Notes before you upgrade: the helper app has a new name and a new bundle
identifier, so macOS asks for Reminders access again once.

### Added
- Optional iCloud Drive reads on macOS 14 or later (#282).
  `ICLOUD_MCP_ENABLE_DRIVE=true` with `drive.read` registers
  `list_drive_items`, `get_drive_item`, `read_drive_file`, and
  `download_drive_item`. A path is canonicalized inside the iCloud Drive
  folder: `..`, a symbolic link, and an item outside the root are refused. A
  text read is limited to 256 KiB and a file to 4 MiB, and a path outside
  `ICLOUD_MCP_RESOURCE_SCOPES` is refused before the helper. An item that is
  in iCloud only reports `not_downloaded` until `download_drive_item` fetches
  it. Linux and Windows report `unavailable`.
- Optional iCloud Drive writes and delete (#283). `drive.write` registers
  `create_drive_folder`, `write_drive_file`, `move_drive_item`, and
  `evict_drive_item`. `drive.delete` registers `delete_drive_item`. A replace
  needs the `modified` token of `get_drive_item` and returns `conflict` with
  reason `stale` when the item changed since the read. A folder that holds
  entries needs `recursive: true` for a Trash move. One move writes one audit
  record for each end. A lost reply returns `outcome_unknown`, and the server
  never repeats the call.
- Optional Photos reads on macOS 14 or later (#284).
  `ICLOUD_MCP_ENABLE_PHOTOS=true` with `photos.read` registers
  `list_photo_albums`, `search_photos`, `get_photo_metadata`, and
  `export_photo_jpeg`. Search takes a date range, an album, a media type, and
  a favorite or hidden flag; PhotoKit has no search by person, scene, or text.
  Location metadata stays out of an answer that does not ask for it. The
  helper never downloads a full original, so an asset that is in iCloud only
  reports `asset_not_local`. An exported thumbnail is downscaled to at most
  128 KiB.
- Three Photos write tools (#297). `photos.write` registers `update_photo` for
  the favorite and hidden flags, `create_photo_album`, and
  `add_photos_to_album`. ADR 0009 defers caption, keyword, and rating edits,
  metadata edits, import, and delete. Those tools stay absent from
  `tools/list`.
- One signed helper app replaces the Reminders helper (#298).
  `IcloudMcpHelper.app`, with bundle identifier
  `io.github.thomascrouzet.icloud-mcp.helper`, serves Reminders, iCloud Drive,
  and Photos over one private Unix socket, at protocol version 3. The helper
  checks the client code signature from the peer audit token before it reads a
  request, and the client checks the helper signature and the pinned cdhash.
  The helper refuses a request for a domain that the launching client did not
  enable. It asks macOS for one privacy grant per domain, on the first call of
  that domain, and never at install.
- `icloud-mcp helper authorize [reminders|photos|drive]` asks for one grant and
  prints the status (#298). The first `authorize` waits for the macOS dialogs
  for the whole authorize budget, so the first launch of a quarantined copy
  completes in one run (#274). `icloud-mcp reminders authorize` stays as an
  alias.
- Calendar collection lifecycle (#291). `calendar.collections` registers
  `create_calendar` and `update_calendar`. `calendar.collections.delete`
  registers `delete_calendar`. Neither token follows from `calendar.write` or
  `calendar.delete`. `delete_calendar` needs an exact `confirm_name`, rechecks
  the collection CTag, and refuses to delete the last calendar that holds
  events. `list_calendars` returns the collection order next to the color.
- More Calendar event fields (#292). `create_event` and `update_event` take
  `alarms` with a relative or an absolute trigger, `structured_location`, and
  `availability`, and a read returns the alarms. An update preserves
  `X-APPLE-TRAVEL-DURATION`. An event holds at most 5 alarms, and no alarm
  action carries remote content.
- Incremental Calendar sync (#277). `get_calendar_changes` returns the events
  that changed or were deleted since a sealed `sync_token`, with a new token.
  A call without a token returns the current token only, so a first call never
  dumps a collection. A large change set pages with a continuation cursor. A
  token that this process did not seal, or that iCloud no longer accepts,
  returns `sync_token_invalid` with a recovery rule.
- Contact groups (#280). `list_contact_groups`, `get_contact_group`,
  `create_contact_group`, `update_contact_group`, and
  `delete_contact_group` cover the iCloud group vCard, whose members are
  `X-ADDRESSBOOKSERVER-MEMBER` entries. `search_contacts` takes a group filter,
  and a member that does not resolve fails closed.
- Full contact fields and photo write (#295). Related names, custom dates,
  social profiles, instant messaging, the company card flag, nickname,
  phonetic names, department, job title, and note are first-class on read and
  write. `photo` takes JPEG or PNG within the iCloud limits, and `null`
  removes it. A written vCard folds its lines at 75 octets.
- Incremental Contacts sync (#277). `get_contact_changes` follows the
  `get_calendar_changes` contract, including the sealed cursor for a large
  change set.
- Mail threads (#278). `get_thread` returns the ordered conversation of a
  message, with bounded metadata and no bodies. iCloud advertises
  `THREAD=REFERENCES`; the client-side pass on `Message-ID`, `References`, and
  `In-Reply-To` keeps a broken, a missing, or a cyclic header inside one
  answer.
- Mail flags, mailboxes, and quota (#296). `set_message_flags` takes the Apple
  Mail flag color bits and the `$Forwarded`, `$Junk`, and `$NotJunk` keywords.
  `mail.mailboxes.write` registers `create_mailbox` and `rename_mailbox`, and
  `mail.mailboxes.delete` registers `delete_mailbox`, which needs an empty
  mailbox and an exact `confirm_name`. A special-use mailbox is never renamed
  or deleted. `get_mail_quota` returns the storage used and the limit through
  `GETQUOTA`.
- More Reminders fields (#289). `create_reminder` and `update_reminder` take
  `alarms`, `recurrence`, `notify_at_due`, `location`, and `completion_date`,
  and a read returns their full values. An input carries at most 5 alarms.
  `if_last_modified` stays mandatory on update.
- Reminders list lifecycle (#290). `reminders.lists` registers
  `create_reminder_list` and `update_reminder_list`. `reminders.lists.delete`
  registers `delete_reminder_list`, which needs an exact `confirm_title` and,
  for a list that holds reminders, `delete_reminders=true`. A scoped profile
  cannot delete an unscoped list, and the default list is never deleted.
- `icloud-mcp setup` (#299). The command asks for the Apple ID and an
  app-specific password without echo, checks the credential with a read-only
  Calendar call before it saves anything, takes a capability preset, stores
  the password, runs the diagnostic, and offers the host block.
  `--non-interactive` reads the flags and the first line of standard input.
- Capability presets (#299). `read-only`, `assistant`, `full`, and `custom`
  come from one Go table that setup, the generator, and the documentation
  share. Each preset also sets the domain gates its tokens need. The release
  ships `examples/profiles/read-only.json`, `assistant.json`, and `full.json`.
- `ICLOUD_MCP_CREDENTIAL_SOURCE` (#299). `keychain`, `secret-service`, or
  `file:PATH` keeps the password out of the host environment. It needs
  `ICLOUD_EMAIL` and is never combined with `ICLOUD_PASSWORD`.
- `icloud-mcp config --host <name>` (#300). The command prints the
  configuration block of Claude Code, Claude Desktop, Hermes Agent, Codex CLI,
  Cursor, VS Code, or Zed for the current binary path and the chosen preset.
  `--write` backs up the host file and replaces it. The block carries no
  secret.
- Five MCP prompts (#301): `daily_brief`, `plan_week`, `triage_inbox`,
  `schedule_meeting`, and `capture_task`. A prompt is listed only when every
  tool it needs is enabled.
- An Agent Skill at `skills/icloud-mcp/SKILL.md` (#302). It covers the
  read-before-write rules, `outcome_unknown`, cursors, idempotency keys,
  untrusted remote text, and one recipe per prompt. A test fails when the
  skill names a tool that does not exist.
- Per-host quickstarts (#303). The site has one page per host: Claude Code,
  Claude Desktop, Codex, Cursor, Hermes, VS Code, Zed, and a generic page. The
  README points to them and keeps three install paths.
- Opt-in change notifications (#279). `ICLOUD_MCP_ENABLE_WATCHER=true`
  advertises MCP resource subscriptions for `icloud://calendar/<path>` and
  `icloud://mail/<mailbox>`, and sends `notifications/resources/updated` when
  that collection changed. A report carries the URI only. The limits are four
  subscriptions, one report per collection per 5 s, a Calendar poll every
  120 s, and one IMAP IDLE session per watched mailbox, re-issued every
  25 min. The setting adds no tool and no capability.
- Opt-in confirmation of effects (#285). `ICLOUD_MCP_CONFIRM_EFFECTS` takes
  `off`, `destructive`, or `all`. The server sends one MCP elicitation request
  with a bounded summary before an effect, and runs it only on accept. A host
  that declares no elicitation capability fails closed with
  `confirmation_unsupported`. A late answer gives `confirmation_timeout`, and
  a decline or a cancel returns `declined_by_user` or `canceled_by_user` and
  runs nothing.

### Changed
- The macOS helper app is `IcloudMcpHelper.app` (#298). The Homebrew cask
  removes `/Applications/IcloudMcpReminders.app` on upgrade. A manual copy in
  `~/Applications` stays for you to remove.
- The server keeps reading `ICLOUD_MCP_REMINDERS_HELPER` and
  `IcloudMcpReminders.app` for one release and prints a deprecation warning
  (#298).
- `ICLOUD_MCP_HELPER` names the helper app. The server also searches its own
  folder, `/Applications`, and `~/Applications` (#298).
- The complete surface has 67 tools. The default read-only profile has 8, one
  more than before, because `calendar_capabilities` joins the Calendar read
  group (#291).
- The product environment variables are now 23 (#279 #282 #284 #285 #298
  #299).
- The new tokens are `calendar.collections`, `calendar.collections.delete`,
  `mail.mailboxes.write`, `mail.mailboxes.delete`, `reminders.lists`,
  `reminders.lists.delete`, `drive.read`, `drive.write`, `drive.delete`,
  `photos.read`, and `photos.write` (#280 #282 #283 #284 #289 #290 #291 #296
  #297).
- A group update needs a strong ETag, and a concurrent change returns
  `conflict` (#280).

### Security
- The confirmation prompt is the only path to an effect when
  `ICLOUD_MCP_CONFIRM_EFFECTS` is on. The server never falls back to running
  the effect (#285).
- A confirmation answer is single use: an expired, a replayed, or a mismatched
  `requestState` fails with `confirmation_invalid` and no effect (#285).
- Sync tokens are sealed with a process-local key. A token from another
  process or another collection is refused, and the token carries no account
  identifier (#277).
- A Drive or Photos path cannot leave its root and cannot go through a
  symbolic link. Every read has a size bound, and every mutation audit record
  carries the HMAC resource token, never a raw path (#282 #283 #284).
- A password can stay out of the host environment through the keychain or the
  Secret Service, and `setup` reads it from standard input, so it never
  appears in a process list (#299).
- `setup` refuses a credential source combination before it reads a secret,
  and it accepts a symbolic link to a credential file after it resolves the
  link once (#299).

### Notes
- Upgrade from 1.5.0 or earlier: macOS asks for Reminders access once more,
  for `IcloudMcpHelper.app`, and it asks for Photos and iCloud Drive access on
  the first call of each domain. An `icloud-mcp helper authorize` run triggers
  a grant without a tool call (#298 #274).
- `ICLOUD_MCP_CONFIRM_EFFECTS` and `ICLOUD_MCP_ENABLE_WATCHER` are off by
  default. Neither changes a tool list while it is off (#279 #285).
- The release records the live evidence behind the new decisions: the IMAP
  capability probe and the IDLE probe in `docs/research`, and decisions 0005
  to 0010 in `docs/decisions` (#276 #279).
- These decisions defer a feature with no code: invitation replies (#281,
  ADR 0005), CalDAV tasks (#294, ADR 0006), Apple Notes (#286, ADR 0007), and
  the Photos writes outside albums and flags (#297, ADR 0009).
- Mail send from a custom-domain alias stays out, because the release has no
  SMTP proof for it (#296).

## [1.5.0] - 2026-12-05

This minor release makes the Reminders domain work from the release assets.
The darwin/arm64 archive and `.mcpb` bundle now carry the Reminders helper app,
signed with the project Developer ID, notarized, and stapled. A Homebrew cask
installs the binary and the helper. A documentation site built from `docs/`
is now online, and the README is shorter. Tools, arguments, defaults, and
profiles do not change.

### Added
- The darwin/arm64 release archive and `.mcpb` bundle now carry
  `IcloudMcpReminders.app`, signed with the project Developer ID and the
  hardened runtime, notarized, and stapled. The release pipeline checks the
  signature, the ticket, the entitlement, and that the archive and the bundle
  hold the same app.
- Homebrew cask `icloud-mcp` in `ThomasCrouzet/homebrew-tap`. Install with
  `brew install --cask thomascrouzet/tap/icloud-mcp`. It installs the binary
  and puts the helper app in `/Applications`. A new `update-homebrew-tap` job
  updates the cask after each release.
- `scripts/helper_bundle.py` and `scripts/native_helper_smoke.py` check the
  helper layout, modes, and signature without starting the helper.

### Changed
- Packaging scripts copy the helper app bytes and modes without change.
  `scripts/mcpb.py` and `scripts/check_release.py` accept `--require-helper`.
- `scripts/check_release_workflow.py` guards the new jobs, the environment,
  the secret placement, action pinning, and the step order.
- Docs no longer say that the release pipeline skips the helper.

### Documentation
- A documentation site at https://thomascrouzet.github.io/icloud-mcp/. The site
  uses Starlight, builds from `docs/` with a tested sync step in `site/`, adds
  search and an `llms.txt` index, and deploys to GitHub Pages through
  `.github/workflows/docs.yml`. Dependabot watches the site dependencies.

## [1.4.0] - 2026-12-05

This minor release adds an optional macOS Reminders domain with six tools. A
signed helper app owns EventKit and the macOS privacy grant. The release
pipeline does not ship the helper yet. Until it does, the domain needs a
helper signed with the project Developer ID certificate, or a development
build. The release also returns a `timeout` error for a cancelled Calendar
search or Mail read, keeps the error code of a refused IMAP greeting, fixes a
wrong reason in the Mail setup diagnostic, and makes CI more stable. Without `ICLOUD_MCP_ENABLE_REMINDERS`, tools, arguments,
defaults, and profiles do not change.

### Added
- Optional macOS Reminders domain (#254). `ICLOUD_MCP_ENABLE_REMINDERS=true`
  with the `reminders.read`, `reminders.write`, and `reminders.delete`
  permission tokens registers `list_reminder_lists`, `search_reminders`,
  `get_reminder`, `create_reminder`, `update_reminder`, and `delete_reminder`.
  The `reminders.*` resource scopes take list identifiers. A tokens-only
  Reminders profile needs no Apple ID credential. Without the new variable,
  `tools/list` and `icloud_capabilities` stay byte-identical.
  `update_reminder` and `delete_reminder` report `destructiveHint=true`.
- A signed helper app, `IcloudMcpReminders.app` (Swift, `helper/reminders`),
  owns EventKit and the macOS privacy grant. The server starts it on demand
  through LaunchServices, talks to it over a private Unix socket, and checks
  the socket owner, the peer uid, and the peer code signature before it sends
  the session token. The helper checks the client code signature from the
  peer audit token before it reads a request, and accepts only the signed
  `icloud-mcp` binary. Each server process starts its own helper on a new
  random socket name in the private per-user temporary directory.
  `scripts/build-reminders-helper.sh` builds the bundle. The release pipeline
  does not ship the helper yet.
- `icloud-mcp reminders authorize` asks for Reminders access at the Mac and
  prints the status.
- `update_reminder` and `delete_reminder` need `if_last_modified`. The helper
  serializes its writes and reports a merged concurrent save as `conflict`;
  the reminder then keeps the value that EventKit stored. A write that loses
  its reply, or gets a helper `timeout` reply, returns `outcome_unknown` and is
  never repeated. The helper runs one write at a time: while a write still
  runs, also after a timeout, it refuses new writes with `unavailable` and
  reason `busy`. See
  [Reminders](docs/reminders.md) and the
  [Reminders errors](docs/error-codes.md#reminders).
- CI runs the helper Swift tests and builds an ad hoc signed bundle on
  `macos-15`.

### Changed
- `github.com/mark3labs/mcp-go` v1.7.0 (was v1.6.0).
- `golang.org/x/sys` is a direct requirement (13 in total). The macOS binary
  links it for socket peer credentials.
- The product environment variables are now 17.
- CI downloads the Go modules, and the module graphs of golangci-lint and
  govulncheck, in a separate step with at most three attempts. This step
  retries a proxy stream error. The lint and test steps then find the module
  files in the module cache. The download keeps go.sum and checksum
  database verification.
- The Dependabot auto-merge workflow uses `pull_request`. GitHub blocks
  `pull_request_target` on public repositories by default, and each run ended
  in `startup_failure`. Pull requests from other authors now skip the job.
  A `pull_request` run uses the workflow file of the pull request, so the job
  skips Dependabot updates of `dependabot/fetch-metadata`, which runs with the
  write token. Dependabot opens a separate pull request for that action, and
  it needs a manual review.

### Fixed
- A Mail setup failure at the `connect` or `tls` stage reports the reason
  `deadline` or `canceled` when the request context is done. Before, an EOF
  from a server that closed at the same deadline could give the reason `eof`
  with the code `timeout`. (#266)
- `search_events` and `find_free_slots` return a `timeout` error result when
  the request context is done, also when the client cancels during the
  search. Before, a cancelled call could return a result with no `code`
  field. The handlers check the
  context after argument, scope, and cursor validation, and before they list
  calendars or search events. An invalid calendar path now gives a validation
  error instead of a cancellation. (#256)
- `list_mailboxes` and `get_message` return a `timeout` error result when the
  request context is done, and make no mail request when it is already done
  at the start. `list_mailboxes`, `get_message`, and `search_messages` also
  return a `timeout` error result and no data when the client cancels while
  the mail server answers, also when the closed connection makes the read
  fail.
  Argument and scope errors keep priority. (#256)
- A Mail tool returns the error code of an IMAP greeting with BYE, NO, or BAD,
  for example `authentication` for `AUTHENTICATIONFAILED`, also when the server
  closes the connection directly after the greeting. Before, the go-imap
  client could lose the status of a refused greeting, and the tool returned
  `protocol_error` at random. (#262)

### Documentation

- The MCPB walkthrough pins the verified `v1.3.3` darwin-arm64 bundle and its
  SHA-256. The host record adds the published `v1.3.3` check in Claude
  Desktop 18.35363.0 with blank optional settings (#132).

## [1.3.3] - 2026-12-04

This patch release makes the MCPB bundle start in Claude Desktop with the
default Calendar read-only settings, returns a `timeout` error for a cancelled
Contacts or Mail search, and records the Claude Desktop host verification and
the live iCloud RDATE evidence. No tool, argument, default, or profile changes.

### Fixed
- `search_contacts` returns a `timeout` error result when the request context
  is done. Before, the call could return a page. The handler now checks the
  context before the walk and again before it stores a cursor snapshot or
  returns a page, because a transport can answer before it reads the
  cancellation. A cancelled call keeps no cursor snapshot.
- The Contacts client checks the request context before each attempt, so it
  starts no attempt for a cancelled request.
- `search_messages` returns a `timeout` error result when the request context
  is done. Before, the call could return a page.
- The MCPB bundle starts in Claude Desktop when optional settings are blank.
  Claude Desktop passes an optional setting that has no value and no default as
  the literal `${user_config.<key>}` text. The server rejected that text in
  `ICLOUD_MCP_PERMISSIONS` and `ICLOUD_MCP_RESOURCE_SCOPES`, so bundles up to
  1.3.2 failed at startup unless both settings had valid values. Every optional
  setting now has a blank default, and `scripts/mcpb.py verify` rejects an
  optional setting without a default.

### Documentation
- Record the live iCloud evidence for `RDATE` and
  `RECURRENCE-ID;RANGE=THISANDFUTURE` and keep three separate no-go decisions:
  no RDATE read expansion, no ranged read interpretation, and no new write
  operation. The record lists the stored shapes, the provider filter gaps, and
  the evidence that would reopen each decision.
- Keep the sanitized probe record of 2026-12-04 in `docs/research/`, with no
  account identifier, DSID, or host name.
- Prove with tests that each stored shape of the probe fails closed with
  `protocol_error` on search, get, update, and delete, with no partial
  occurrence list and no PUT or DELETE. Prove that an RDATE inside a VTIMEZONE
  sub-component is accepted, because iCloud writes one in every stored
  timezone.

## [1.3.2] - 2026-11-30

This patch release is the first release with a signed macOS binary. The tag
workflow signs and notarizes the `darwin-arm64` executable before it packs the
archive and the MCPB bundle. It also hardens the release workflows and the
release checks. No tool, argument, default, or profile changes.

### Added
- The release workflow signs the `darwin-arm64` executable with a Developer ID
  Application certificate and notarizes it before it is packed into the archive
  and the MCPB bundle. A first launch on macOS passes the Gatekeeper check
  through an online notarization lookup. Releases through `v1.3.1` are unsigned.
- The signing job reports the sha256 of the notarized binary as a job output and
  writes it into the signed artifact. The packaging job requires the packed
  executable to equal that digest.
- `make release-binaries` cross-compiles the three targets. `release-all` and
  the CI build job call it, so those two share one copy of the build flags.
- `make release-package` packages binaries that another step built, with the
  `release-all` archive layout and checksums order.
- `scripts/check_release_workflow.py` and `make check-workflows` guard the
  release workflows and the release checks: no secret reference outside a
  signing step env, no `continue-on-error`, no extra step condition, no
  non-blocking signing gate, no repository code or repository binary in the
  signing job, exact job conditions for the signing, packaging, smoke, and
  release jobs, the signed digest bound to the signing job output, the require
  step that rejects every result except `success`, the unsigned darwin copy
  confined to the skipped-signing step, a cosign-verified checksums loop in the
  publication workflow, exact capability probes, a cosign installer before every
  cosign-required check, and the `--signed-platform` rule in the Makefile. Unit
  tests apply every known mutation and require each one to fail.
- `make check-workflows` also runs `scripts/test_check_release.py`.
- `check_release.py registry` accepts `--require-cosign`. CI passes it and fails
  when cosign is missing; a local run warns and trusts the HTTPS transport. The
  `published-registry` job and the publication workflow install cosign with the
  pinned `sigstore/cosign-installer` step before the check, and the guard
  rejects a cosign-required check without that earlier step.
- The registry verification reports a failed attempt count instead of blaming a
  hash mismatch for every failure.

### Changed
- The tag workflow builds in `release-build`, signs in `sign-macos`, and packages
  in `release-candidates`. The signing job holds the only copy of the Apple
  material, deletes the certificate file after the import and the App Store
  Connect key after the submission, and runs no binary built from this
  repository.
- `scripts/check_release.py packages` accepts `--signed-platform` and
  `--signed-digest`. A signed bundle hash is verified against the release
  checksums, and the packed executable against the digest that the signing job
  reported.
- `scripts/check_release.py registry` accepts `--signed-platform` and
  `--checksums-dir`. The `darwin-arm64` registry hash is compared with the
  published checksums file, which is verified with cosign when available, so
  `main` needs no follow-up commit after a release.
- The publication workflow verifies the checksums file signature and records the
  published darwin hash in its own copy of `server.json`.
- A tag run builds first, then pauses at the signing job until a required
  reviewer approves the `release` environment. A manual `native` dispatch signs
  only on `main`; on another branch it packages unsigned darwin bytes and skips
  the published-hash comparison. The smoke job checks the packaging result
  explicitly, so a skipped signing job no longer skips native validation.

## [1.3.1] - 2026-11-27

This patch release makes the tool error contract exact. Every argument
rejection returns `validation` before any request. Validation messages name
the field or argument group and the rule that failed, and repeat no rejected
value. No default changes, and every profile keeps its tool set. Some message
texts change; the list is below.

### Changed
- The Calendar client methods for create and update also reject a CR in a
  title, location, or notes with `validation` before any request. Notes keep
  LF. The MCP tools already applied this check, so their behavior does not
  change. (#249)
- The jsonschema validator is now a direct runtime import. The MCP SDK already
  links the same module, so the binary gains no new dependency. (#248)

### Fixed
- `create_event`, `update_event`, `delete_event`, `search_events`, and
  `find_free_slots` return `validation` with `retryable: false` for each
  argument check before a request. The message names the field or argument
  group. Before, some of these checks returned an error without a code. Examples
  are a relative calendar path, a NUL in a title, location, notes, or `query`,
  and an `rrule` that does not parse. (#247)
- `search_events` and `find_free_slots` now check every argument before they
  list or search calendars. Before, a check of `query`, `uid`, working hours,
  `days_of_week`, or the duration could follow a calendar request. (#247)
- A calendar selection error in `search_events` now starts with `calendars:`,
  as in `find_free_slots`. A failed calendar listing keeps its own code. (#247)
- An internal `search_events` cursor signing or encoding error after the
  calendar selection now starts with `cursor:`, not `cursor parameter:`. It
  keeps `internal_error`. Other cursor errors keep their prefix. (#247)
- An MCP input schema refusal now returns the `validation` payload for every
  tool. Before, it was plain text without a code. (#247)
- A deadline or cancellation that stops the local RRULE selector check now
  returns `timeout` with `retryable: false`. `create_event` and
  `validate_event` both return an error result. Before, `create_event`
  returned `validation`, and `validate_event` returned a success result that
  reported the event as invalid. The arguments can be valid. Any other failed
  check keeps its result: `validation` from `create_event`, and an invalid-event
  result from `validate_event`. (#247)
- Calendar validation errors name the field or argument group and the rule
  that failed. They repeat no rejected value. An example is `by_day must be one
  of MO, TU, WE, TH, FR, SA, SU`. (#248)
- Before, some Calendar errors repeated a value: `recurrence_by_day`, an
  `rrule` part, working hours, an `alarms_minutes` entry, and the bounds of a
  reversed range. A time in a daylight-saving gap or a second fold was also
  repeated. (#248)
- The Contacts unknown parameter check repeats no key. It runs when no input
  schema refused the key. (#248)
- An MCP input schema refusal names only declared arguments and says `unknown
  argument` for an undeclared key. Before, it could repeat a rejected value or
  an unknown key. The names come from the request keys and the validation
  result, not from the refusal text. Above 64 KiB of arguments, the message
  names only missing and unknown arguments. (#248)
- These validation messages now name the exact argument, the rule, and the
  accepted form. Clients that match message text must update. (#248)
  - UID: `UID must not contain '/', '\', '%', or control characters` and
    `UID must not contain a directory traversal sequence ('..')`. `get_event`
    and `search_events` add the `uid parameter:` prefix. `create_event` uses
    the `client_uid:` prefix.
  - Mail recipients: `to`, `cc`, or `bcc` `must contain only plain
    addr-specs, for example name@example.com`.
  - Mail text: `<argument> must be valid UTF-8 of at most <N> bytes without
    control characters`. `mailbox` and `destination` allow a tab. `body` uses
    `without NUL`.
  - `idempotency_key must be at most 255 bytes without CR, LF, or NUL`.
  - `working_hours_start` or `working_hours_end` `must use HH:MM`, or `must be
    between 00:00 and 24:00`.
  - `timezone must be an IANA timezone name, for example Europe/Paris`.
  - `alarms_minutes must be a comma-separated list of whole minutes from 0 to
    40320`.
  - `days_of_week must be a comma-separated list of days: sun to sat, sunday
    to saturday, or 0 to 6 with 0 for Sunday`.
  - `url must be an absolute http or https URL`.
  - `calendar path must not contain '?', '#', NUL, CR, or LF`.
  - `RRULE parts must use KEY=VALUE with a non-empty key and value`.
  - `recurrence_id must not be empty`.
  - Contacts: `<field>.type must contain only letters, digits, '-', or '_'`.
    The `client_uid` message states its length and character rule.
  - The `search_contacts` cursor message adds `use start or the exact
    nextCursor value`.
  - Mail: `flags must contain only seen, flagged, or answered`, and
    `attachments item <N> must have only mailbox, uid_validity, uid, and
    part_id`.

## [1.3.0] - 2026-11-26

This minor release adds opt-in Mail attachment support without disk access:
read an attachment, attach a message part by reference, and create a draft.
It also keeps historical Calendar events readable when their scheduling
metadata is malformed, and updates go-webdav, go-ical, and mcp-go. No default
changes: Calendar reads stay the only default capability, and every existing
profile keeps its tool set.

### Added
- Add opt-in attachment support without disk access. `get_attachment` reads one
  part with BODY.PEEK and returns images as image content, text and Word
  `.docx` files as bounded text, and other files as an embedded resource.
  `send_message` and `reply_message` accept `attachments` by IMAP reference.
  `stage_attachment` and `create_draft` stage small new files in memory and
  append a draft to the Drafts mailbox. New tokens: `mail.attachments.read`,
  `mail.attachments.send`, and `mail.drafts`. New optional
  `ICLOUD_MCP_DRAFTS_MAILBOX`, because iCloud marks no SPECIAL-USE Drafts
  mailbox. Without the tokens, every profile keeps its tool set. Word text
  extraction accepts at most 4 MiB of document XML, a compression ratio of 100,
  a nesting depth of 128 elements, and 256 attributes for each element. The
  server rejects an image resize when its estimated decode memory is more than
  96 MiB. One image decode or Word text extraction runs at a time. When
  `ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS` is set, `create_draft` recipients must
  pass it. The Drafts mailbox must pass the `mail.mutate` resource scope, with
  the usual fallback to `mail.read`, and the `mail.read` scope. Contributed by
  stonosbv. (#243, #244)

### Changed
- Update mcp-go to v1.6.0. (#240)
- Update `github.com/emersion/go-webdav` to v0.8.0 and `github.com/emersion/go-ical`
  to v0.0.0-20261112170022-46c5b53a1723. The server uses only the go-webdav
  Basic authentication client and CalendarObject type, and they did not change.
  Collection hrefs keep their exact form.
- The go-ical decoder now reports text after a quoted parameter value and a
  parameter list without a colon. The earlier decoder stopped on them with a
  recovered panic, so reads still return `protocol_error` without remote text.
- The go-ical encoder now rejects a CR or LF in a parameter value. A stored
  value of this type blocks `update_event`, for a series or one occurrence, and
  `delete_event` with `scope=occurrence`. They return `protocol_error` before
  any PUT. Before, the PUT sent the bare CR. Reads and a series `delete_event`
  still work.

### Fixed
- `create_event`, `update_event`, and `validate_event` reject a CR in a title,
  location, or notes with `validation` before any request. `create_event` and
  `validate_event` also reject a CR or LF in `rrule`. The message names the
  field and repeats no input. Notes keep LF. Before, the error had no code,
  and some of these values reached the encoder only after the requests that
  the write sends before its PUT. The `update_event` idempotency cache kept an
  encoder failure as an uncertain outcome.
- A Calendar write that iCalendar cannot encode for another reason returns
  `protocol_error` with a fixed message before any PUT. Stored event data causes
  it, so changed arguments cannot fix it. The message repeats no event text,
  remote name, or go-ical error. The `update_event` idempotency cache keeps it
  as a definitive outcome.
- Calendar reads retain historical events with empty or non-URI scheduling
  addresses. Search and availability keep their busy intervals, and
  `isGroupScheduled` remains set without exposing identities. Update and delete
  still reject malformed scheduling metadata before any write. Contributed by
  MaximeGrn. (#242)

## [1.2.0] - 2026-11-19

This minor release adds an optional custom sender address for Mail and
restores guarded `set_message_flags` on CONDSTORE servers. It also publishes
the Calendar, Contacts, Mail, and capability corrections merged since v1.1.1.
No default changes: Calendar reads stay the only default capability, and
every existing profile keeps its tool set.

### Added
- Add optional `ICLOUD_MAIL_FROM` to send from an address other than the login,
  such as an iCloud+ custom-domain address. It sets the From header, `MAIL FROM`
  and the Message-ID domain; AUTH and IMAP stay on `ICLOUD_MAIL_ADDRESS`,
  reply-all drops both identities, and the boot redactor and live-evidence
  guard mask the sender. The address must be ASCII, and an empty `file://`
  sender fails startup. Without it, behavior is unchanged.
  Contributed by patobiskoto. (#219, #226)

### Changed
- find_free_slots collects bounded busy intervals with one final sort and
  merge instead of a full copy and re-sort per read wave, with identical
  results and a new 10,000-interval fail-closed budget. (#222)
- Update `github.com/emersion/go-imap/v2` to v2.0.0-beta.9,
  `github.com/emersion/go-smtp` to v0.26.0, and `golang.org/x/text` to
  v0.44.0. (#230, #231)

### Fixed
- Restore `set_message_flags` on servers that advertise CONDSTORE. The IMAP
  adapter now reads the tagged status of the guarded `UID STORE` it sent. A
  tagged OK without `MODIFIED`, plus a FETCH of that UID with the requested
  flags, proves the conditional success. A tagged `MODIFIED` returns
  `concurrent_modification`. A dispatched STORE that cannot be verified
  returns `outcome_unknown` and is never retried. No path sends an
  unconditional STORE to a CONDSTORE server. (#216)
- The MCP initialize instructions now come from the effective capability plan.
  The server names only the domain tool groups it registered and points the
  host at tools/list and icloud_capabilities. A Mail-only or Contacts-only
  profile no longer receives the claim that Calendar is always available.
  (#218)
- list_mailboxes lists a mailbox only when a granted and enabled Mail
  capability reaches it, and accessModes is the intersection of that grant and
  the action resource scope. A stale mail.mutate or mail.archive scope no
  longer discloses a mailbox or advertises a right under
  ICLOUD_MCP_READ_ONLY=true, an explicit permission subset, or a Mail-send
  profile without mail.archive. (#224)
- search_contacts cursor pages reuse one immutable, per-registration snapshot
  instead of repeating a full multi-book CardDAV REPORT, decode, and sort on
  every page. Later pages issue no CardDAV request. Snapshot retention is
  capped at 4 snapshots, 32 MiB, and 128 cursor entries; stale cursors fail
  closed. (#215)
- search_messages and reply metadata reads no longer request BODYSTRUCTURE.
  Only get_message fetches and processes the MIME tree, so a wide or deep
  structure no longer fails a metadata-only read. (#214)
- A multipart/alternative whose child multipart/mixed branch holds several
  plain segments keeps every segment of the chosen branch in order, and nested
  alternative levels suppress competing branches at every level. (#213)
- search_events cursor pages replay the floating-time and DST warning instead
  of dropping it after the first page. (#217)
- Recurrence overrides are resolved before the occurrence cap applies, so an
  override moved outside the window no longer hides valid occurrences and
  moved-in overrides are selected deterministically. (#221)
- A supplied strong etag is enforced on every delete_event dry run, including
  an already-excluded occurrence; a stale ETag returns concurrent_modification
  instead of a false-positive no-op preview. (#220)
- A DATE-TIME start or end for a VALUE=DATE event is rejected with a typed
  validation error instead of silently discarding the clock; the inverse
  DATE-only rejection for timed events is unchanged. (#225)
- An update or create instant that selects the second occurrence of a DST fold
  on a named-TZID event is rejected before any PUT instead of silently moving
  the event by one hour. First-fold instants, normal hours, UTC events,
  floating values, and all-day creates keep their values. (#223)

## [1.1.1] - 2026-11-15

This patch release rebuilds the published archives and MCPB bundles with Go
1.26.11. It has no change to the tools, configuration, or protocol behavior.

### Security
- Pin CI and the release builder image to Go 1.26.11 for GO-2026-6859, the
  `net/http` `MaxBytesReader` header race. Keep the module minimum at Go 1.26.0.

### Changed
- Update the release pipeline to `actions/upload-artifact` v7.0.2 and
  `actions/download-artifact` v8.0.2.


## [1.1.0] - 2026-11-09

This minor release publishes the merged Calendar, Contacts, Mail, and
distribution corrections. It also makes `calendar.schedule` an explicit
operator grant for group-scheduled mutations. Users who update or delete an
event with `ORGANIZER` or `ATTENDEE` must add that token, keep
`acknowledge_scheduling=true`, and send the current ETag. Calendar reads remain
the default, and no existing read-only profile changes.

### Fixed
- Prevent the free-slot calculator from stalling at a nonexistent local
  midnight, including America/Santiago and skipped civil dates, and add a
  deterministic civil-day work bound.
- Reject a stale caller ETag during `delete_event` dry run, and validate that
  an occurrence target exists or is already excluded before an update or
  delete.
- Classify discovered calendars by DAV resource type instead of path names, so
  a valid calendar under `/inbox/` is not hidden.
- Preserve historical UTC-offset seconds in generated VTIMEZONE properties.
- Report `VALARM` trigger type and START/END relation, with an absolute
  `DATE-TIME` value, instead of normalizing every trigger to minutes before
  start.
- Accept `YYYY-MM-DD` for `update_event` all-day round trips and reject it for a
  timed event.
- Enforce RFC 5545 UNTIL and BYHOUR/BYMINUTE/BYSECOND value forms before a
  recurring write instead of truncating an invalid value.
- Never serialize an unnamed RFC3339 fixed offset as a TZID or VTIMEZONE; a
  recurrence without an IANA zone repeats as a fixed UTC instant with a warning.
- Reuse the handler's RRULE and timezone validation in `create_event`, removing
  a duplicate six-year scan, and add recurrence timezone benchmarks.
- Scope update idempotency claims and structured result replays to each MCP
  registration.
- Match local Contacts filters with RFC 5051 compatibility decomposition, and
  expose `truncated` on free-slot results.
- Document the override-only CalDAV resource no-go decision.
- Use one canonical trimmed sort key for Contacts service ordering,
  cross-book aggregation, and cursor continuation.
- Replace reversible Contacts cursor positions with a per-registration opaque
  token, bind it to the effective `contacts.read` scope, and page beyond the
  service result-byte projection.
- Apply RFC 5051 titlecase preparation to Contacts query and email filters.
- Reach an exact UID after a bounded set of casefold-equivalent CardDAV matches
  and report `partial_failure` when uniqueness cannot be proven.
- Include omitted repeated values and alarm/scheduling semantics in create
  reconciliation fingerprints.
- Require a UTC UNTIL for timed RRULE writes, reject duplicate rule parts and
  COUNT+UNTIL, and enforce selector-frequency compatibility.
- Resolve naive DST folds with the first-occurrence policy; keep explicit
  offsets out of DEFAULT_TZ recurring inference; preserve floating
  RECURRENCE-ID wall time.
- Widen the remote CalDAV candidate window for non-UTC queries and fail
  incomplete PROPFIND collection discovery.
- Keep working-hour boundaries and skipped civil dates out of DST gaps,
  folds, and dateline jumps.
- Refuse unprovable CONDSTORE flag mutations and verify non-CONDSTORE flag
  postconditions.
- Expose `truncated` on free-slot results.
- Decode escaped semicolons in structured vCard `N`, `ADR`, and `ORG` values
  and escape them again on create and targeted patch, so a literal separator
  no longer shifts name, address, or organization components.
- Preserve Apple grouped property labels when a patched value keeps its
  identity, and drop the group companion when the value is removed instead of
  leaving an orphan `itemN.X-ABLabel`.
- Report per-contact `truncatedFields` and `matchedFieldOmitted` in get and
  search results, so bounded emails, phones, addresses, and URLs are no longer
  silently incomplete.
- Resolve case-distinct vCard UIDs by byte-exact match after the
  case-insensitive CardDAV query, and fail closed on duplicate exact UIDs.
- Match SMTP recipients by exact local-part bytes and fold only the ASCII
  domain in the allowlist, duplicate detection, reply self-exclusion, and send
  idempotency fingerprint.
- Report `update_event` and `update_contact` as destructive, and
  `update_contact` as non-idempotent, so host confirmation prompts reflect the
  fields those tools can clear or replace.
- Document the reviewed annotation contract for every mutation tool.
- Keep the search continuation above the lowest selected UID when every chosen
  candidate is expunged before metadata FETCH, so a live match is not skipped.
- Join independent `multipart/mixed` plain parts in order and keep one
  representation per `multipart/alternative` group in `get_message`, with
  explicit omission warnings.
- Read reply threading metadata without fetching message bodies, fall back to
  `In-Reply-To` when `References` is absent, and bound long reference chains
  instead of rejecting them.
- Validate the exact requested flag delta after a conditional IMAP STORE even
  when MODSEQ increased, so an unsolicited FETCH cannot report a false success.
- Reject a VEVENT without exactly one DTSTART, or with duplicate time
  properties, before search, expansion, availability, or mutation.
- Include a zero-duration timed event at the inclusive search start and exclude
  it at the exclusive end.
- Compare VALUE=DATE events as civil days in the effective query timezone, and
  interpret floating events and naive free-slot input in the requested zone
  before filtering.
- Fail a CalDAV or CardDAV REPORT with a failed resource or missing requested
  data as `partial_failure`, so availability cannot advertise free time from an
  incomplete result.
- Reject a recurring-series start move when EXDATE or occurrence overrides
  exist, while keeping title-only and anchor-free series edits.
- Bind cursor tokens to an immutable scan generation and the effective
  timezone; an expired or evicted generation returns `stale_cursor` instead of
  continuing inside a newer snapshot.
- Make `create_event` and `create_contact` reject conflicting `client_uid` and
  `idempotency_key`, reconcile an identical retry, and conflict on different
  content before a second resource is created.
- Require the separate `calendar.schedule` operator grant, in addition to
  `calendar.write` or `calendar.delete`, `acknowledge_scheduling`, and a fresh
  ETag, for group-scheduled mutations.
- Bind the scheduling acknowledgement and effective approval into the
  `update_event` idempotency fingerprint.
- List a mailbox only when an effective capability reaches it and report
  `accessModes` so a mutation target is not mistaken for readable mail.
- Make blocked HTML element removal exact-name and near-linear in the input
  size, so a `</scripture>` prefix cannot expose discarded content.
- Carry one aggregate 2,000-card and 32 MiB scan budget across every authorized
  address book in a scoped `search_contacts` call.
- Process multi-calendar searches in waves of four and stop after a definitive
  overflow, and bound retained cursor snapshots by 32 MiB of row text.
- Add a signed, filter-bound `cursor` continuation to `search_contacts` for
  large result sets within the existing aggregate scan budget.

## [1.0.0] - 2026-11-08

This major release makes read-only the default. Calendar, Contacts, and Mail
effects now require explicit permission tokens. It also adds group-scheduled
mutation approval, floating and DST-aware Calendar time semantics, modern
`2026-07-28` MCP protocol support, bounded cursor snapshots, exact release
candidate provenance, and a new persistent-release path.

### Changed
- **Breaking:** an unset `ICLOUD_MCP_PERMISSIONS` now grants
  reads only. Domain switches, `ICLOUD_MCP_ENABLE_MAIL_WRITE`,
  `ICLOUD_MCP_ENABLE_MAIL_SEND`, and `ICLOUD_MCP_READ_ONLY=false` no longer
  imply an effect. Name `calendar.write`, `calendar.delete`, `contacts.write`,
  `contacts.delete`, `mail.mutate`, `mail.trash`, `mail.send`, or
  `mail.archive` explicitly. Existing v0.x installations that relied on
  implicit Calendar or Contacts writes must add those tokens before upgrading.
  Startup logs one migration warning when a legacy switch is set without an
  explicit list.
- Deny updates and deletes of an event with `ORGANIZER` or `ATTENDEE` by
  default. The approved path needs an explicit `ICLOUD_MCP_PERMISSIONS` grant,
  `acknowledge_scheduling=true`, and the current strong ETag. `get_event` and a
  deletion `dry_run` report a non-sensitive risk without attendee addresses.
- Preserve floating iCalendar values. `isFloating` marks an offset-free local
  value; availability interprets it in the requested timezone.
- Expand zoned recurrences on the wall clock. A spring-gap occurrence uses the
  pre-gap offset and sets `dstAdjusted`; a fold uses the first occurrence.
- Reject an EXDATE whose value type cannot match DTSTART, and an
  agent-supplied local start in a daylight-saving gap.
- `calendar_capabilities.outputFormat` is
  `RFC3339_with_offset_or_floating`. The features map adds `floating_time` and
  `dst_gap_fold_policy`.
- Reuse one bounded process-local scan for `search_events` cursor pages
  instead of querying every selected calendar again. The snapshot lives at most
  300 seconds, holds at most four queries and the existing 10,000-event budget,
  and is never written to disk. A partial failure is not cached. Pagination is
  now snapshot-like for the token lifetime.
- Build release archives and MCPB bundles once per tag, native-test those exact
  bytes on all three platforms, and sign and publish the same bytes. A digest
  mismatch, missing candidate, or substituted asset blocks publication. Only a
  tag or explicit manual `native` run can create the candidate artifact.

### Added
- Verify the modern `2026-07-28` MCP wire protocol on stdio with raw JSON-RPC:
  `server/discover`, stateless `tools/list`, and `tools/call` without an
  `initialize` handshake. Legacy `2025-11-25` still passes. An unknown version
  returns `-32022` with the requested version and supported list.

### Documentation
- Put the MCPB path first in the README with a clearly labelled unverified host
  procedure, exact settings, failure recovery, and release links. Keep the
  archive and `go install` paths visible. Add a synthetic read-only transcript
  and a technical case study with evidence and limitations.
- Record the Windows no-go decision: no observed demand plus an unresolved ACL
  and native-run gap keep `windows/amd64` compile-only. List the evidence
  required to reopen it.
- Record the verified `0.5.2` Registry record, three published MCPB packages,
  hash and signature checks, and the retry after the first Registry asset
  timeout.

## [0.5.2] - 2026-11-08

This minor release adds bounded Calendar search continuation, MCPB distribution
and Registry package publication, a public compatibility evidence matrix,
recurrence and invitation research, and documentation and platform consistency
checks. It keeps the current tool defaults and limits.

### Fixed
- Install pinned lint, gitleaks, and cosign tools through the Go module proxy so a transient GitHub CDN 504 does not block CI or release publication.
- Retry pinned gitleaks and Cosign downloads in CI so a transient GitHub 504 does not fail a pull request or a release.
- Reconcile the documented environment variable count to 14, add
  `mail.archive` to the README permission inventory, and list `reply_message`
  in the read-only Mail tool inventory and SMTP authorization notes.
- Bound SMTP send idempotency. Completed definitive outcomes are retained for 15
  minutes after completion; pending and `outcome_unknown` claims stay until process
  exit. Keep the 128-key cap and reject a full cache before SMTP with
  reconciliation guidance. An old key after expiry or restart can submit again, so
  this is not durable or exactly-once delivery.
- Preserve the complete published Mail uint64 numeric range before SDK validation.
  Normalize integral unsigned JSON number spellings exactly, with bounded exponent
  work. Keep strict types, field limits, schemas, and validation unchanged.
- Preserve canonical bracketed Mail threading identifiers after parsed header reads.
  Keep absent fields, malformed-header refusal, metadata bounds, and strict reply
  validation. Exercise actual replies through a verified STARTTLS synthetic peer.
- Preserve sanitized IMAP connection, TLS, and explicit LOGIN rejection diagnostics
  in Mail doctor output. Add fixed optional stage/reason fields without raw errors,
  changed public codes, or broader probes. Clarify approved direct-egress stdio setup.
  The hosted environment reported in #77 remains unverified.
- Bound `find_free_slots` to 10,000 aggregate events for explicit and implicit
  calendar selections. Retain only four read batches beyond the bounded collector.
  Reject overflow without partial availability and advise narrowing the request.
- Classify mutation timeouts from the registered capability manifests, including
  `reply_message`. Give send and reply timeouts SMTP-specific reconciliation
  guidance without automatic resend or a false failure claim from an absent Sent copy.
- Wire the strict `archive_sent` boolean through `send_message` and keyed request
  fingerprints. Authorize a unique valid Sent destination before SMTP access.
  Pin APPEND to that destination and preserve separate archival outcomes without retries.
- Enforce `mail.read` mailbox scopes before replies access the source message
  or resolve recipients. Denied replies perform no Mail service or SMTP calls.
- Enforce `calendar.read` scopes before implicit availability queries. Share
  Calendar selection with search, reject explicit forbidden paths, and fail
  safely when no permitted calendars remain.

### Added
- Add a real-iCloud compatibility evidence matrix that marks every live
  capability `UNVERIFIED` until a recorded run, plus a privacy-safe live
  evidence harness that checks gates without network access and writes
  sanitized JSON and Markdown artifacts to a directory outside the repository.
- Add deterministic MCPB v0.4 bundles for linux/amd64, linux/arm64, and
  darwin/arm64 with a Calendar read-only install default. The tag workflow
  builds, natively smokes, signs, and publishes the bundles, records their
  hashes in `server.json`, and dispatches a least-privilege Registry
  publication workflow that fails closed on a missing or mismatched asset.
- Record the recurrence and invitation interoperability decision in
  `docs/decisions/0001-recurrence-and-invitations.md`. Characterize RDATE,
  `THISANDFUTURE`, DST, all-day, conflicting overrides, and partial-series
  edits. Keep the fail-closed behavior and report the floating-time read and
  group-scheduled notification gaps. Add synthetic fixtures in
  `internal/icloud/recurrence_research_test.go`.
- Add `make check-docs` and `make check-platforms` consistency gates, a
  documented source-of-truth table, and a native Linux arm64 release smoke. The
  smoke runs the extracted archive through version, fail-closed configuration,
  a spaced path, stdio initialize, read-only `tools/list`, and SIGTERM checks.
  Record the Windows compile-only decision and the compiled, published,
  archive-verified, and native-executed matrix in `docs/platform-support.md`.
- Add opt-in `search_events` continuation beyond the legacy first 400 rows.
  `cursor="start"` begins strict keyset paging; signed 5-minute tokens bind the
  query, explicit calendars, filters, and resource scope. Calls without `cursor`
  keep legacy ordering, duplicate handling, offset behavior, and no
  `nextCursor`. Keep every per-calendar, materialized, byte, recurrence, and
  deadline limit. No cache, snapshot, or exhaustive provider claim is added.
- Add five executable least-privilege stdio profiles with offline startup, manifest,
  scope-denial, and synthetic effect checks. Separate read-only first run from scoped
  write/send opt-ins. Document a future breaking v1.0.0 default-read-only target;
  preserve current legacy defaults and clarify host/model data and doctor boundaries.
- Add manifest-driven offline MCP contract fixtures through real domain services.
  Check published arguments, defaults, boundaries, capability profiles, counted
  backend effects, declared structured outputs, and fixture-coverage controls.
- Add a deterministic offline performance baseline for Calendar recurrence,
  imported UID lookup, fan-out, free slots, Contacts parse and search, Mail
  sparse UID, near-limit body, and synthetic-wire metadata handling, and MCP
  schema, result, refusal, cancellation, and latency paths. Record raw
  measurements outside the source tree with isolated `make bench-smoke` and
  `make bench-full` commands. Reject malformed, empty, or incomplete recorder
  results.

## [0.5.1] - 2026-11-07

This patch includes all 0.5.0 features and fixes without product behavior changes.
The published 0.5.0 release and its tag remain unchanged.

### Fixed
- Use the standard `macos-15` runner for the macOS arm64 archive smoke check.
- Require both native archive smoke matrix jobs to succeed before tag publication.
  Keep CI, secret scanning, metadata validation, and signing requirements.
- Run release metadata validation in manual `native` mode so its dependent
  smoke jobs can run. Keep registry-only verification separate.

### Documentation
- Update release verification for the native publication barrier and manual mode.
- Label the 2026-11-04 registry snapshot as historical, not current publication state.

### Acknowledgments
- Thank Caleb Mennen (@cinnamennen) for the recurrence contribution included from 0.5.0.
- Thank @dortega3000 and @dwlynch055 for their issue reports.

## [0.5.0] - 2026-11-07

### Added
- Add `ICLOUD_MCP_RESOURCE_SCOPES` for per-action Calendar paths, Contacts
  address books, and Mail mailboxes. Enforce scopes in list, search, direct
  read, move source and destination, Trash destination, and Sent archival.
  Ambiguous or stale Contacts names fail closed.

- Add optional `archive_sent` with a separate `mail.archive` permission. After
  definitive SMTP acceptance, APPEND the exact message to the unique
  SPECIAL-USE Sent mailbox. Report stored, failed, unknown, not attempted, or
  disabled without resubmitting mail.
- Include the validated calendar path in every `search_events` row so an agent
  can continue with `get_event` or `update_event` when a UID exists in several
  calendars.
- Add `-doctor` with text or JSON output and bounded read-only probes for
  enabled domains. Enabled domains start as `not_checked`; health polling stays
  local. Report authentication and availability states without secrets.
- Implement conditional IMAP flag updates on CONDSTORE servers. A matching
  MODSEQ permits one UID STORE with UNCHANGEDSINCE; a stale MODSEQ returns
  `concurrent_modification` without changing flags.
- Add `reply_message` with validated source identity, Reply-To or From
  resolution, opt-in reply-all without Bcc, bounded In-Reply-To and References,
  shared recipient authorization, and shared send idempotency.
- Add optional process-local `send_message` idempotency keys. Identical keyed
  calls share one submission and result; changed content returns `conflict`.
  Retain accepted, rejected, and uncertain outcomes until process exit.
  Restart clears the cache; this is not an exactly-once delivery guarantee.
- Add opt-in `get_message` HTML-to-text fallback with bounded local conversion.
  Exclude active content and never fetch remote links, images, or attachments.
- Publish output schemas and `structuredContent` for representative read tools,
  including `search_events`, `search_contacts`, and `search_messages`.
  Keep compatible redacted text output.
- Add an opt-in live Calendar CRUD integration test for timed, all-day, and
  recurring fixtures, strong and stale ETags, occurrence DST behavior, dry-run
  deletion, and conditional cleanup in an explicitly selected calendar.
- Add `ICLOUD_MCP_PERMISSIONS` for explicit Calendar, Contacts, and Mail
  read, write, delete, mutation, trash, and send capabilities. Global read-only
  still overrides every mutation. Unset values keep the documented legacy
  switches.
- Start Calendar, Contacts, and Mail independently. Calendar and Contacts
  discovery is lazy, a failing domain does not stop another, and Mail-only
  operation does not require Calendar credentials.

### Changed
- Cache validated Calendar resource locations by calendar path and exact UID.
  Evict stale locations and preserve validated lookup fallbacks. Cached
  locations do not replace full-object reads or authorize mutations.
- Read multiple calendars concurrently with a four-worker bound in
  `search_events` and `find_free_slots`. Keep the domain-wide read semaphore,
  deterministic result order, partial-failure rules, and free-slot fail-closed
  behavior.
- Separate local release metadata checks from published registry verification.
  A pending next version no longer fails `main`. Add
  `make check-release-metadata` and keep `make check-registry` for published
  state.
- Extract the security AST guards into versioned tools under `scripts/guards/`.
  Add `make check` for gofmt, vet, guards, race tests, protocol evidence, and
  the shared coverage floors. CI invokes the same guard and coverage scripts.
- Add tag-triggered native archive smoke checks for Linux amd64 and macOS
  arm64: checksums, extraction, version output, and offline configuration failure.
  Linux arm64 remains cross-compiled; Windows remains compile-only.
- Make the concurrent ETag regression check deterministic and expand lazy-domain
  and protocol fixture coverage.

### Fixed
- Decode iCalendar TEXT escapes in event titles, locations, notes, search
  matching, and successful delete responses. Accept case-insensitive TEXT value
  types without changing stored properties or text case (#78).
- Sample one period for weekday-only WEEKLY recurrence selectors. Avoid false
  aggregate-work rejection without raising recurrence limits (#76).
- Preserve occurrence duration semantics across DST. A nominal DURATION stays
  nominal, an elapsed DURATION stays elapsed, and a title-only update does not
  change start or end.
- Write DATE bounds for an all-day occurrence without DTEND. Keep zero duration
  for a timed occurrence without an end or duration.
- Accept a vCard 4.0 contact without N. Keep version 3.0 N and FN
  cardinality, and select one deterministic display name from valid FN
  alternatives.
- Return a usable `nextBeforeUid` after an empty bounded mail search. Resume at
  completed scan progress, and at the oldest returned message after count or
  byte truncation.
- Allow `get_message` HTML fallback for blank decoded plain text when
  `allow_html_fallback` is true. Keep meaningful plain text preferred (#79).

### Documentation
- Document credential-free Mail TLS checks, fixed routing, proxy limitations,
  and approved-network deployment (#77). The reported hosting behavior remains
  unconfirmed; the issue stays open pending reporter feedback.
- Record the v0.4.3 registry publication and refresh distribution references
  and the dependency notice version label.

### Removed
- Remove unused tool-name helpers.

### Acknowledgments
- Thank Caleb Mennen (@cinnamennen) for the weekly recurrence contribution (#76).
- Thank @dortega3000 and @dwlynch055 for their issue reports.

## [0.4.3] - 2026-11-04

### Added
- Add a fail-closed registry drift check. It compares the latest tag,
  `server.json`, `CHANGELOG.md`, and the public MCP Registry.
- Run the registry drift check in CI on `main`.
- Add issue forms, a pull request template, and the Contributor Covenant 2.1
  code of conduct.
- Add directory submission material under `docs/distribution/`.

### Changed
- Move the README configuration reference, tool inventory, limits, and
  dependency table into the existing documents. Keep a short quick start first.
- Update mcp-go to v1.4.0. Keep ten direct dependencies.

## [0.4.2] - 2026-10-23

### Added
- Add an external protocol evidence runner for fixture-only stdio and in-process
  MCP scenarios. Record transcripts, run metadata, source revision, working diff,
  fixture SHA-256 values, and results outside the repository.
- Add combined recurrence fixtures for DST, all-day events, overrides, free
  slots, and result and work limits.
- Add protocol scenarios for update idempotency and domain failure isolation.

### Changed
- Update CI and the release builder image to Go 1.26.10. Keep the module minimum at Go 1.26.0.
- Update mcp-go to v1.3.0 and four indirect dependencies. Keep ten direct dependencies.
- Update golangci-lint to v2.15.0 and its CI toolchain to Go 1.27.3.
- Run parser fuzz smoke on release tags and optional manual CI runs.
- Require release tags, registry versions, and changelog entries to match before publication.
- Use the changelog entry as the GitHub Release notes.
- Preserve existing release archives. Keep incomplete builds in a separate staging directory.
- Make `make clean` move build output to a recoverable temporary backup.
- Consolidate host setup instructions and document release signature verification.
- Refresh dependency versions in third-party notices. Preserve all license text.
- Use shared MCP registration and stdio startup code for production and the
  fixture-only executable compiled from `cmd/icloud-mcp` tests.
- For keyed updates, keep success and definitive domain errors for 15 minutes
  after the request completes.
- For keyed updates, keep unknown outcomes, unclassified errors, and internal
  errors until process exit. Response serialization or size errors after a
  successful write also stay until process exit.

### Fixed
- Reject SPECIAL-USE Trash and Junk destinations in `move_message`. Use `trash_message` for intentional deletion.
- Reject canceled requests before mutation handler dispatch.
- Reject ambiguous Calendar discovery responses and duplicate recurrence overrides.
- Require exact `HH:MM` working hours. Reject invalid time and weekday bounds before free-slot calculation.
- Document quoted boolean environment values for YAML hosts.
- Exclude macOS metadata files from release archives.
- Correct the documented retry policy for Contacts reads. Mutations still have no automatic retry.
- Cancel active handlers on stdin closure. Treat SIGTERM and EOF as normal
  shutdown. Preserve terminal framing errors as failures.
- Keep pending update claims when duplicate callers cancel or time out.
- Keep the MCP error flag and apply domain redaction again on cache hits.
- Return `conflict` for Contacts update key conflicts and full-cache claims.
  A full cache prevents new claims before mutation dispatch.
- Document resource reconciliation before a new update key or process restart.

### Removed
- Remove unused idempotency helpers, their redundant isolated tests, and an unused health helper.
- Remove an obsolete ignore entry for internal preparation notes.
- Remove the obsolete roadmap. Keep current behavior and procedures in the
  README, compatibility documents, and contributor guide.
- Remove the completed improvement priorities. Keep their repeatable checks in
  the testing guide and CI.
- Remove GitHub uploads for protocol evidence and coverage reports. CI continues
  to run these checks.

## [0.4.1] - 2026-09-06

### Security
- Require Go 1.25.13 for standard library security fixes.
- Update the fixed release builder image to Go 1.25.13.

### Changed
- Update golangci-lint to v2.13.2 for Go 1.27 support.
- Use shorter English text in documentation and comments.
- Reduce MCP tool schema size without changing tool parameters.
- Document host configuration and publish registry metadata.

### Fixed
- Bound tool execution and idempotency results more strictly.
- Check version injection in CI.
- CI fuzz smoke retries once and uses a 5s/2m budget. Short coordinator shutdown
  flakes no longer fail the job. These flakes report `context deadline exceeded`
  without a crash corpus.

## [0.4.0] - 2026-07-25

Agent maturity, security hardening, and gated tag releases.

### Security
- Calendar retry logs no longer include paths or UIDs (stable `error_code` only).
- Contacts write ambiguity (408 and residual 5xx) maps to `outcome_unknown`.
- Tool timeout is preemptive when handlers ignore context cancellation. A short
  grace period permits real results and mutation reconciliation text.
- Stdio output limits reflected JSON-RPC `id` values and pending frames without
  a newline.
- Idempotency keys use tool namespaces, single-flight processing, and size
  limits. They store only deliverable success payloads.
- IMAP LIST fails closed when the mailbox count exceeds the safety cap.
- Unknown TZID on Calendar mutation fails closed instead of coercing to UTC.
- Multi-calendar search warnings omit raw calendar paths (index only).
- Contacts/Mail registration panics on a nil redactor instead of a no-op one.
- `file://` secrets must be mode 0600 or stricter (group/world access rejected
  with `insecure_permissions`).
- SMTP recipient policy literal `*` emits a boot warning on stderr.
- Multi-calendar `search_events` fails closed at 10_000 filtered events
  (`payload_too_large`) after still querying every selected calendar.
- Per-calendar search materialization bound lowered from 10_000 to 2_500 events.

### Added
- Agent error catalog in `docs/error-codes.md` with retry policy examples.
- `retry_after_seconds` populated on Calendar/Contacts/Mail rate-limit and
  unavailable errors (including local limiter fast-fail and final HTTP 429).
- Timed Calendar MCP times always use RFC3339 with an explicit numeric offset
  in `ICLOUD_MCP_DEFAULT_TZ` (no bare `Z` in responses).
- `calendar_capabilities.outputFormat` = `RFC3339_with_offset`.
- `calendar_capabilities.limits.max_multi_search_materialized`.
- `update_event` and `update_contact` accept an optional process-local
  `idempotency_key`. `create_contact` accepts `idempotency_key` as an alias of
  `client_uid`.
- `-audit-format=json|text` (default JSON NDJSON mutation audit).
- `/healthz` and `/status` return the same rich JSON: status, timestamp, version,
  domain enablement, and multi-domain rate-limit tokens.
- Contacts `hasPhoto` boolean on full contact reads (PHOTO bytes still omitted).
- `docs/agent-hosts.md` host integration notes and tracked `ROADMAP.md`.
- CONTRIBUTING support and maintenance expectations.
- CI coverage floors for `cmd/icloud-mcp` (55%) and `internal/health` (90%).
- CI windows/amd64 build smoke (not packaged in GitHub Release archives).
- Public-text policy checks new commit messages on the PR/push range.

### Changed
- `get_event` response times are string fields formatted like `search_events`.
- Document process-local update `idempotency_key` (15 minute TTL) in README and
  agent docs.
- Imported-UID REPORT fallback window widened from +/-10 years to +/-50 years.
- The CI workflow publishes tag releases only after tests, lint, govulncheck,
  and gitleaks succeed on the same ref. Go setup uses `check-latest: false`.
  Releases require cosign keyless signatures. CI computes them before
  `gh release create`, so a signing failure cannot publish unsigned archives.
  Local `make release` remains the digest-pinned container path for
  linux/arm64. GitHub archives still use host `make release-all`.

### Fixed
- Release workflow downloads the pinned cosign linux/amd64 binary with SHA-256
  verification (the previous `.tar.gz` URL did not match upstream assets).

## [0.3.0] - 2026-07-25

Unified Calendar, Contacts, and Mail MCP server. Default remains Calendar-only
(10 tools). Global read-only with optional domains off exposes 7 tools. The
complete surface is 23 tools when Contacts, Mail read, Mail mutation, and Mail
send are all enabled.

### Added
- Unified Calendar, Contacts, and Mail server in the existing `icloud-mcp`
  binary. Calendar remains always enabled. Validated capability gates
  independently control Contacts, Mail read, Mail mutation, and SMTP
  submission.
- Global local `icloud_capabilities` tool with version, global read-only state,
  enabled domains, effective capability groups, exact sorted tool inventory,
  and count. The default surface is 10 tools, global read-only is 7, and the
  complete surface is 23.
- Six opt-in Contacts tools over CardDAV: `list_address_books`,
  `search_contacts`, `get_contact`, `create_contact`, `update_contact`, and
  `delete_contact`. Contacts uses lazy discovery and caches only successful
  results. It uses opaque address-book identifiers and bounded vCard 3.0/4.0
  reads. It writes vCard 3.0 and uses strong ETags for conditional mutations.
  Contacts uses compatible server-side prefilters and combines bounded local
  filters. Digit-normalized phone search uses a bounded all-card path.
- Three opt-in Mail read tools over IMAP: `list_mailboxes`, `search_messages`,
  and `get_message`. Reads use fresh sessions, UIDVALIDITY identities,
  descending bounded UID windows, and EXAMINE/PEEK. They return curated headers,
  bounded plain text, and attachment metadata. They do not return raw MIME,
  HTML, or attachment payloads.
- Three independently gated IMAP mutation tools: `set_message_flags`,
  `move_message`, and `trash_message`. Mutations check UIDVALIDITY. They fail
  closed with `protocol_error` before STORE when CONDSTORE is advertised.
  go-imap beta.8 cannot expose MODIFIED. Move uses native MOVE or a
  UIDPLUS-only fallback. It never uses plain EXPUNGE. The unavailable CONDSTORE
  flag path does not report `concurrent_modification`.
- Independently gated `send_message` over authenticated SMTP submission with
  mandatory STARTTLS, a boot-validated exact-address recipient allowlist,
  all-RCPT-before-DATA policy, no automatic retry, and explicit
  `outcome_unknown` reconciliation. `to`, `cc`, and `bcc` are each optional,
  with at least one aggregate recipient required.
- Unified 12-variable configuration. It strictly parses all five booleans and
  supports a dedicated Mail identity and password. It also provides a Mail
  password fallback. Every identity and password input supports boot-only
  `file://` loading.
- Per-domain Calendar and Contacts HTTP allowlists plus fixed IMAP and SMTP
  socket destinations. The server requires TLS 1.2 or later. Each domain has
  separate credentials, transports, rates, and semaphores. Mail uses SASL
  redaction. Every Calendar, Contacts, IMAP, and SMTP mutation uses a
  process-local opaque HMAC audit token. Production audit records no longer
  contain raw Calendar paths or UIDs.
- Direct protocol dependencies for vCard, IMAP, MIME, SMTP, and SASL, bringing
  the documented direct dependency set to 10. Added CardDAV and Mail
  compatibility documentation and expanded architecture, security, setup, and
  testing guidance for the unified server.
- Tools: `get_event`, `find_free_slots`, `validate_event`, `calendar_capabilities`.
- `search_events` optional filters: multi-calendar list, UID, status, all-day,
  cancelled, busy-only, compact (omit notes), stable sort by start+UID.
- `search_events` returns `recurrenceId`, `isOverride`, and REPORT `etag` on
  each row. It formats all-day times as `YYYY-MM-DD`. Multi-calendar queries
  always query every calendar and then apply a fair limit. Non-auth failures
  return `partialFailure` and warnings.
- `get_event` returns `overrides[]` with `recurrenceId` for exception targeting.
- `create_event` optional status, transparency, URL, timezone, `client_uid`, and
  `idempotency_key`. An existing UID causes a conflict and never a silent
  overwrite.
- Recurring timed creates write TZID + generated VTIMEZONE (timezone param or
  `ICLOUD_MCP_DEFAULT_TZ` fallback) so wall-clock RRULEs survive DST.
- `update_event` / `delete_event` support `scope=series|occurrence`,
  `recurrence_id`, and optional `etag` (If-Match). Occurrence never deletes
  the whole series. `delete_event` supports `dry_run` (zero PUT/DELETE).
- `ParseRecurrenceID` accepts `YYYY-MM-DD` for all-day occurrence ops.
- Conditional DELETE with If-Match and structured `conflict` for HTTP 409.
- Create PUT sends `If-None-Match: *` (hand-rolled) so concurrent same-UID
  creates cannot silently overwrite (412 maps to `conflict`).
- Expanded structured error codes (`validation`, `authentication`,
  `authorization`, `timeout`, `unavailable`, `partial_failure`,
  `protocol_error`, `internal_error`) with optional `retryable` /
  `retry_after_seconds`.
- Pure free-slot interval merge (buffers, working hours, overnight windows,
  generative tests). Local event validation shared by create/validate tools.
- Native Go fuzz targets (paths, UIDs, RRULE, dates, redaction, hosts) and
  MCP in-process E2E registration tests.
- Docs under `docs/` (architecture, security, CalDAV, CardDAV, Mail, testing).
  CI: mod verify/tidy, fuzz smoke, pinned govulncheck, binary size budget,
  `InsecureSkipVerify` guard.
- `CONTRIBUTING.md` and an integration runbook in `docs/testing.md`.
- Redactor also masks password-only Base64 (Std/RawStd/URL/RawURL).
- Enforced a 1 MiB stdio frame limit and a 64 KiB reflected-error threshold.
  Calendar and MCP results have 256 KiB limits. SMTP inbound responses have a
  1 MiB budget. XML, IMAP, MIME, and iCalendar parsers have depth and item
  limits. Recurrence processing has work limits.
- Native fuzz targets in all five parser/security packages, per-package coverage
  floors, a 78% aggregate coverage gate, and opt-in live Contacts and Mail
  integration gates. Live tests require credentials and are not run in CI.

### Fixed
- SMTP failures or parser panics after DATA starts now retain
  `outcome_unknown`. Cleanup failures cannot overwrite a definitive accepted
  result. Successful IMAP COPY/MOVE with unusable COPYUID metadata also retains
  reconciliation guidance.
- `find_free_slots` now fails closed on any incomplete calendar. It widens its
  query for event buffers. It never reports authoritative availability from a
  truncated recurrence or partial search.
- Calendar recurrence validation rejects unreachable clock and date selectors
  before entering non-interruptible dependency loops. Unsafe non-RFC or
  sub-daily selector combinations fail closed. Search now has aggregate
  event/work bounds and independent 4/2 read/write semaphores. Malformed remote
  objects fail closed instead of disappearing from results.
- iCalendar input is structurally preflighted before recursive decoding.
  VTIMEZONE transitions use exact pre-transition wall times and correct local
  annual rules. All-day EXDATE/UNTIL values preserve DATE form.
- CardDAV REPORT/GET redirects remain inside the selected opaque address book.
  Contacts paths reject encoded traversal/separators and queries, ETags are
  strict and singular, and ambiguous-write reconciliation reaches MCP clients.
- The server redacts every JSON-RPC output frame, including protocol errors
  emitted before tool middleware. It processes overlapping redaction secrets
  longest first.
- Credential files are regular-file-only and capped at 4 KiB. Accepted
  identities are plain addresses, and credential control characters fail at
  boot without leaking values.
- The optional health listener no longer resolves arbitrary hostnames and now
  has read, write, idle, and header limits.
- Local rate limiter fails fast (`rate_limited`) when the next token is more
  than 2s away, instead of blocking toward the 25s tool timeout.
- Calendar retry handling now rewinds only read request bodies. Automatic
  retries apply only to reads. The server never replays PUT, DELETE, or a
  full-series delete. Every ambiguous mutation after dispatch, including a
  redirect, returns `outcome_unknown`.
- Imported-UID fallback scan window widened from +/-5 years to +/-10 years.
- `gofmt` alignment on `Event.ETag` field.
- Occurrence update with only `start` keeps duration (DTEND = start + prior length).
- Client-supplied `etag=*` rejected (no last-writer-wins If-Match).
- Caller-supplied calendar paths now stay in the discovered home-set. The server
  validates REPORT hrefs.
- Expanded occurrences no longer carry the master RRULE. EXDATE re-delete is
  deduplicated. UID rejects backslash and other controls.
- Redactor iterates to a fixed point so secrets re-formed across a previous
  `[REDACTED]` boundary are still masked. Registration rejects secrets with
  newlines because the line-buffered writer cannot mask them.
- Config validation and `file://` load errors no longer embed email, password,
  or filesystem paths. Boot failures log before the process installs the
  Redactor.
- Discovery revalidates port empty-or-443 on production iCloud hostnames
  (principal and home-set), matching the HTTP transport allowlist.
- Calendar paths reject scheme-relative hosts (`//...`), query/fragment, and
  percent-encoded `..`. PUT, REPORT, and DELETE keep the resolved URL on the
  shard.
- `update_event` preserves existing DTSTART/DTEND form (DATE / TZID / Z) instead
  of forcing UTC Z. Occurrence EXDATE/RECURRENCE-ID values match the master
  form.
- Imported-UID lookup (REPORT) always re-GETs before mutate so VTIMEZONE and
  VERSION survive the round-trip.
- `update_event` and series `delete_event` fail closed when no ETag is available
  and never use unconditional PUT/DELETE. Pass `etag` from `get_event`.
- `scope=occurrence` requires a recurring master (RRULE). Override copy skips
  ATTENDEE and ORGANIZER. Duration defaults use nominal DURATION and
  next-civil-day all-day semantics across DST.
- `update_event` rejects non-string optional fields (no silent clear).
- Discovery failures are no longer cached forever (retry after transient errors).
- The server redacts MCP success payloads and path-escaped password forms. It
  limits free-slot duration and buffers to schema maximums. `validate_event`
  accepts `idempotency_key`. `list_calendars` normalizes absolute hrefs to paths.
- Tool dependencies pass the binary version to `calendar_capabilities`. No
  global stores it.

### Changed
- Read-only mode with optional domains disabled now exposes 7 tools instead of
  2. This surface includes the global capability tool. Write tools remain absent.
- Default `ICLOUD_MCP_DEFAULT_TZ` remains UTC for compatibility (operators
  should set the calendar owner timezone explicitly).
- Docs: operator trust for `file://` secrets, read-request body rewind, the
  2s local rate-limit cap, and CONTRIBUTING. The threat model notes `deletedTitle`
  on MCP success (never in audit logs). README and `docs/` refreshed to match
  current behavior (fair multi-calendar search, TZID+VTIMEZONE recurring
  creates, structured recurrence/alarms). Removed internal audit and V2
  migration notes from the tree.
- `file://` load failures report a stable reason code (`not_found`,
  `permission_denied`, or `unreadable`) without the path.
- `make release` pins `golang:1.25` by image digest. `make lint` falls back to
  pinned `golangci-lint` via `go run` when not on PATH.
- `make build` embeds `VERSION` via the same ldflags as release targets
  (`make build VERSION=v0.3.0`).
- Release targets now reject unset/`dev` versions, create `dist/` from a clean
  checkout, package binaries with license notices, and emit SHA-256 checksums.
  `make install` now builds for the host instead of installing linux/arm64.
- Version reporting falls back to Go module build information for
  `go install ...@version` while preserving the release ldflags override.
- CI now checks Darwin arm64 builds, release version injection, public-text
  ASCII policy, forbidden attribution trailers, and unresolved direct network
  destinations.

### Security
- Account identity is never printed on invalid `ICLOUD_EMAIL` at boot.
- Config rejects `file://` credential paths with a `..` segment or an empty
  path.
- Redactor also masks Basic-auth base64 in RawStd, URL, and RawURL encodings.
- Stdio output applies a hard 256 KiB frame cap after redaction so a missed
  domain result budget cannot inflate the JSON-RPC channel.
- Build and CI require Go 1.25.12 so stdlib fixes for known `crypto/tls`,
  `net/url`, and related advisories are in the supported toolchain.

## [0.2.0] - 2026-07-18

### Changed
- `update_event` now sends an opportunistic `If-Match` (ETag) on its PUT,
  re-reading the full object via GET first. A concurrent modification is
  rejected with a stable `concurrent_modification` error instead of silently
  overwriting. go-webdav v0.7.0 `PutCalendarObject` lacks `If-Match` support,
  so the conditional PUT is hand-rolled (consistent with the hand-rolled
  discovery and REPORT). When the server returns no ETag, the PUT degrades to
  unconditional, last-writer-wins, never worse than before.
- The HTTP doer now retries CalDAV `429`, `502`, `503`, and `504` responses. It
  follows `Retry-After` in delta-seconds and HTTP-date forms. Otherwise, it uses
  exponential backoff with jitter. It permits at most 6 attempts within the
  25s tool timeout. `GuardedService` no longer retries classified HTTP errors a
  second time.
- REPORT calendar-query requests `D:getetag` with bare `calendar-data`, so
  imported events found only via REPORT still get conditional PUT when ETag is
  present.
- `findEventByUID` fallback scans about +/-5 years around now (not 1970-2100).
- MCP tool errors are JSON `{"code","message"}` when a classified CalDAV error
  applies. Plain validation errors omit `code`.
- `search_events` multi-calendar mode stops starting new calendars once the
  result reaches the 400-event hard cap (`multiCalendarCapped`).
- `RedactingWriter` emits only complete lines, buffering the trailing partial
  line across `Write` calls, so a secret split mid-stream is still masked. A
  secret never contains a newline, so no line boundary can split one. `Flush`
  drains an unterminated tail.
- Optional `-health` rejects non-loopback binds (`0.0.0.0`, bare `:port`, etc.).
- CI/Makefile pin `golangci-lint` to v2.1.6 (no bare `@latest`).

### Added
- Client-side input validation on CalDAV `Client` methods (path, UID, text
  bounds, range, RRULE) in addition to MCP handlers.
- `search_events` sets `truncatedByExpansion` when a series hits the 2000
  occurrence expansion cap.
- `create_event` supports `all_day` (VALUE=DATE, exclusive end) and an optional
  `rrule` on the master VEVENT. Timed events are still written as UTC.
- Stable, Apple-aware CalDAV error classification with stable codes
  (`authentication_refused`, `forbidden`, `not_found`,
  `concurrent_modification`, `rate_limited`, `server_unavailable`,
  `http_error`).
- Explicit tests cover conditional PUT with `If-Match` and REPORT-path
  If-Match. Two concurrent updates on the same UID give one success and one
  `412 Precondition Failed`. Tests also cover retry behavior on `429` and `503`,
  plus GuardedService SearchEvents composition. They cover redactor split-Write,
  loopback-only health, all-day/RRULE create, and structured tool errors.
- CI: coverage profile upload (`go test -race -coverprofile`),
  `govulncheck` on `go.mod`, and a multi-arch build matrix (linux/amd64 +
  linux/arm64).
- Dependabot for Go modules and GitHub Actions.

## v0.1.0

Initial public release: stdio MCP server that exposes the iCloud calendar over
CalDAV. It supports Calendar only and no other Apple service. It has 5 direct
dependencies and a fixed network allowlist. It provides secret redaction,
mutation audit, rate limiting, and read-only mode.

Recurrence expansion supports RRULE, EXDATE, and RECURRENCE-ID with TZID
preservation. Each tool has a timeout. Idempotent operations use bounded
retries.
