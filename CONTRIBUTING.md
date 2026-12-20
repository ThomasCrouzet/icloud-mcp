# Contributing

## Development

New here? Read [Architecture in five minutes](docs/architecture-tour.md),
then pick an open
[good first issue](https://github.com/ThomasCrouzet/icloud-mcp/labels/good%20first%20issue).

```bash
make check   # gofmt, vet, guards, script gates, race tests, protocol evidence, coverage floors
make test    # go test ./... -race -cover
make lint    # go vet + golangci-lint (pinned in Makefile / CI)
make build   # local binary under bin/
```

`make check` uses the same versioned guard tools, protocol evidence runner,
coverage policy, and script gate targets (`check-docs`, `check-platforms`,
`check-workflows`, `check-release-candidates`, `check-release-metadata`) as CI,
so a local pass runs every script suite that the CI jobs run. The guards fail
with the file, location, and violated rule. `scripts/security_guards.py .` runs
only the guards.

You must use Go 1.26.0 or newer. `make release VERSION=v1.2.3` uses a
digest-pinned Go 1.27.5 image. It builds and packages static linux/arm64.
`make release-all VERSION=v1.2.3` uses the host toolchain. It cross-compiles
and packages linux/amd64, linux/arm64, and darwin/arm64. GitHub tag releases
build the binaries, sign and notarize the darwin binary, and package the signed
bytes.
`make release-binaries VERSION=v1.2.3 BINARIES=dir` cross-compiles the three
targets. `release-all` and the CI build job call it, so those two share one copy
of the build flags. `make build` and the container target keep their own.
`make release-package VERSION=v1.2.3 BINARIES=dir` packages binaries that
another step already built. It keeps the `release-all` archive layout and needs
no clean tree.

Release targets require a version such as `v1.2.3` and a clean worktree. They
refuse to replace existing output files. They also make SHA-256 checksums.
`make install` always builds for the current host.

## Release procedure

The release path is local and guarded. The tag, `server.json`, `CHANGELOG.md`,
and the public registry must name the same version. Metadata validation and
published-state verification are separate checks.

1. Set `version` in `server.json` and add a dated, non-empty `CHANGELOG.md`
   section for that version.
2. Build the release archives and MCPB bundles with the pinned Go version,
   then add one `packages` entry per bundle with its immutable URL and
   SHA-256. See [the Registry procedure](docs/distribution/registry.md) for the
   commands. The local `darwin-arm64` bundle is unsigned, so its hash is a
   placeholder that no check compares with the published asset. Keep the local
   value in `server.json`.
3. Run `make check-release-metadata`. It validates local files and uses no
   network. It passes before the tag exists or the registry contains the next
   version.
4. Run
   `python3 scripts/check_release.py packages --dir dist --signed-platform darwin/arm64`
   against the built bundles. A missing bundle, a wrong hash, or a wrong
   platform fails. The darwin bundle hash comes from the local checksums file.
5. Merge the change to `main`. CI and gitleaks must pass. The `release metadata`
   job runs on pull requests and `main`; it does not depend on the registry.
6. Create and push the `vX.Y.Z` tag after the maintainer approves the version.
   The tag run first reruns CI, the secret scan, and release metadata, and
   checks that the tagged commit is an ancestor of `main`; a tag on any other
   commit stops there. It builds the binaries. The signing job runs in the
   `release` environment, which accepts the `main` branch and `v*` tags only and
   requires no reviewer. It signs and notarizes the darwin binary, packages the
   archives and bundles from those signed bytes, runs the native bundle smoke
   matrix, checks the package hashes, signs every asset, creates the GitHub
   Release, and dispatches Registry publication.
7. Watch the Registry workflow. It verifies hashes and signatures with GitHub
   OIDC, reads the signed darwin hash from the published checksums file,
   publishes, and verifies the published packages.
8. Run `make check-registry`. It verifies the published registry state and must
   exit with status zero. The command downloads the published checksums file and
   verifies its cosign signature. Without cosign on `PATH` it warns and trusts
   the HTTPS transport; pass `REQUIRE_COSIGN=1` to fail instead. CI always
   requires cosign, and both workflows install it with the pinned
   `sigstore/cosign-installer` step before the check runs. For `darwin/arm64` it compares the registry hash with
   the published checksums file, not with the local placeholder, so `main` needs
   no follow-up commit. The manual `published registry verification` workflow
   runs the same command.
9. Read the registry API. Confirm the version, packages, and `updatedAt` value.

A `workflow_dispatch` run with `native` builds, packages, and runs the native
smoke matrix on every branch. It signs only on `main`, the only branch that the
`release` environment accepts. On another branch it packages unsigned darwin
bytes and does not compare them with the published hashes, so branch validation
stays available. The smoke job keeps an explicit
`needs.release-candidates.result` check, so a skipped signing job does not skip
it. A dispatch never publishes.

If the Registry workflow fails after the release exists, keep the tag and
release. Fix the failed condition and rerun the workflow for that tag. Do not
move the tag and do not publish the same version again. Manual publication uses
the pinned publisher commands in the Registry procedure; it is a fallback, not
the normal path.

If publication fails or is incomplete, keep the tag and archives. Do not move
the tag and do not publish again with a different version. Fix the registry
account or metadata, rerun `mcp-publisher publish`, then rerun
`make check-registry`. A missing record, a version mismatch, or an unreadable
response is a failure, not a warning.

Never publish a version without a verified release archive. Keep signing keys
outside the repository and outside logs. Do not push a tag or publish to the
registry before the maintainer approves the version.

## Documentation sources of truth

Change the source, not only the guide. `make check-docs` and the package tests
fail when the public documents drift.

| Fact | Source of truth | Enforced by |
|------|-----------------|-------------|
| Environment keys and count | `.env.example` and `internal/config` | `scripts/check_docs.py`, `internal/config` tests |
| Capability and scope tokens | `internal/config` parsers | `scripts/check_docs.py` |
| Tool manifest and counts | `internal/mcptools/register.go` | `TestDocumentedToolManifest` |
| Version | `server.json` and `CHANGELOG.md` | `make check-release-metadata` |
| Supported platforms | `Makefile` targets and the README release archive line | `scripts/check_platforms.py` |
| Registry packages | `server.json` and the release assets | `make check-registry` |

Keep historical observations dated. Do not rewrite a dated snapshot to look
current. Add a new checked date and keep the old record.

## Rules

- Use **English ASCII** in tracked files, commits, and tags. The one exception
  is `docs/fr.md`, the French landing page, which may contain accented letters.
- **No em dash** (U+2014). Use commas, colons, or different wording.
- Do not add automated `Co-Authored-By` trailers to commits or tags.
- Keep the **13 direct requirements** in `go.mod`. All are runtime
  dependencies. If you add one, add a written justification to
  [Architecture](docs/architecture.md#direct-dependencies).
- Do not add `os/exec`, telemetry, private or reverse-engineered Apple APIs,
  browser automation, or UI automation. The server binary adds no network
  destination and no credential. A helper domain that contacts Apple through a
  public framework names that effect in its decision record.
  [Decision 0011](docs/decisions/0011-maps-domain.md) is an example. Do not
  write to disk. Read files only for boot-time `file://` secrets. These reads accept only
  regular files with mode 0600 or stricter. These are the only exceptions:
  - The darwin-only macOS helper launcher and peer check in
    `internal/machelper` (`launcher_darwin.go`, `peer_darwin.go`). They run
    `/usr/bin/open`, `/usr/bin/codesign`, and `/usr/bin/getconf`, and they
    manage the helper socket directory and token file.
  - The credential source in `internal/config` (`secretsource_darwin.go`,
    `secretsource_linux.go`). It runs `/usr/bin/security` or `secret-tool`
    once at boot to read the stored password.
  - The password store in `internal/onboard`. The `setup` command runs the
    same two tools to store the password. The `setup` and `config` commands
    write the host file and the password file that the operator asks for. The
    `os/exec` files are `store_darwin.go` and `store_linux.go`.

  The CI AST guard (`scripts/guards/network_guard.go.txt`) allows `os/exec` in
  those six files only.
- Keep separate credentials, transports, dialers, rate limits, semaphores, and
  destination policies for Calendar, Contacts, IMAP, and SMTP. Do not create
  one authenticated client for multiple domains. Do not make production
  endpoints configurable.
- Do not change the hand-written CalDAV discovery, REPORT, or conditional
  PUT/DELETE without reading
  [CalDAV compatibility](docs/caldav-compatibility.md).
- Retry only Calendar and Contacts reads. Never replay PUT, DELETE, or a
  full-series delete.
  Keep `outcome_unknown` for ambiguous mutations after dispatch.
- Keep the [update idempotency contract](docs/architecture.md#update-idempotency).
  A cached uncertain result must prevent another write with the same key.
- Keep bounds on CardDAV href and redirect validation. Keep strong conditional
  writes. See [CardDAV compatibility](docs/carddav-compatibility.md).
- Keep the IMAP UIDVALIDITY and MODSEQ checks. Keep the decode-time limits and
  the UIDPLUS-only fallback. SMTP must use STARTTLS and must authorize each
  recipient. Never retry SMTP submission. See
  [Mail compatibility](docs/mail-compatibility.md).
- Each production mutation audit must include `domain`, `resourceType`, and the
  opaque HMAC `resourceToken`. Never put raw Calendar paths, UIDs,
  mailbox identities, or recipients in audit records.
- Keep the stdio, result, and protocol parser limits. Keep the recurrence work
  limit. Each parser package must have native fuzz coverage.

## Testing policy

- Never write unit tests after you write code.
- Highly prefer E2E tests as the sole testing mechanism.
- Verify complex features through observable E2E results.
- At the end of each E2E run, save a verifiable and repeatable artifact outside the repository.
- Record the command, source revision, environment, fixtures, and results with the artifact.
- Include the working diff identity when the source has uncommitted changes.
- Keep reports and repeatable evidence in local storage.
- Never upload or archive reports on GitHub.
- Examine assertions, fixtures, mocks, and skips before removing a test.
- Do not treat disabled E2E tests or simulated boundaries as equivalent coverage.
- If isolation is necessary, first document all identified failure modes. Then write the tests and implementation.
- Keep isolated tests only for concrete failures that E2E tests cannot detect.
- Do not add tests for coverage percentages, type contracts, dependency behavior, or mocked call sequences alone.
- Keep the existing package floors and 78% aggregate coverage gate.

Use `make protocol-evidence EVIDENCE_DIR=/external/path` for fixture-only protocol
evidence. Select an absolute output directory outside the repository. The runner
records executable stdio scenarios and in-process idempotency and recurrence
scenarios. These checks do not use live iCloud credentials.

See the [testing guide](docs/testing.md) for commands, artifacts, protocol limits,
and live-integration gates.

## Writing

Use the principles of
[ASD-STE100 Issue 9](https://www.asd-ste100.org/assets/files/ASD-STE100_ISSUE9.pdf)
for project documentation. Use short sentences, active voice, and one term for
each concept. Use a maximum of 20 words in procedural sentences and 25 words in
descriptive sentences. Keep a paragraph to six sentences or fewer. These rules
are project guidelines and do not claim ASD-STE100 certification.

## Security

Report vulnerabilities privately via GitHub
[security advisories](https://github.com/ThomasCrouzet/icloud-mcp/security/advisories/new).
See the [security policy](SECURITY.md) and the [security implementation](docs/security.md).

## Support and maintenance

These voluntary maintainer targets are not a paid SLA:

- **Issue triage:** within 5 business days when capacity allows.
- **PR review:** about 2 weeks for ordinary changes. We aim to review critical
  security fixes in a few days.
- **Supported versions:** the latest minor release line only. See
  [SECURITY.md](SECURITY.md#supported-versions).
- **Breaking changes:** announced in CHANGELOG at least one release in advance
  when practical.
- **Security fixes:** expedited when feasible, on the latest minor release line
  only. An earlier line receives no fix and no backport is promised. See
  [SECURITY.md](SECURITY.md#supported-versions).

## Pull requests

- Prefer small, focused PRs.
- CI must pass all checks. These checks include gofmt, vet, golangci-lint, race
  tests, the coverage gate, and govulncheck. They also include security AST
  guards, multi-architecture builds, gitleaks, and the public-text policy.
  Release-tag CI runs fuzz smoke tests for all seven parser packages. A manual
  workflow option can run the same tests. The build check includes a
  windows/amd64 smoke build. The public-text policy checks the tracked tree.
  It also checks new commit messages in the PR or push range. Coverage must meet
  the package floors and the 78% aggregate threshold.
- A PR that changes documentation only skips the lint, race test, coverage,
  vulnerability, and build steps. See the CI gates section of
  [docs/testing.md](docs/testing.md#ci-gates) for the path rules.
- Tag releases require green CI.
- Do not commit secrets, `.env` files, or local agent notes.
- Do not create or store audit or review reports in this repository.
  Keep them outside it, including reports that Git would ignore.
- Record protocol compatibility changes in the applicable document under `docs/`
  and in [CHANGELOG.md](CHANGELOG.md).
