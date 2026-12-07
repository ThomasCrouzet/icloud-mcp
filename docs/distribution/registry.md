# Official MCP Registry record

## Current record: 1.1.0 (2026-11-09)

Read on 2026-11-09 from
`https://registry.modelcontextprotocol.io/v0/servers?search=io.github.ThomasCrouzet/icloud-mcp`.
The latest record is version `1.1.0`, published at
`2026-11-09T09:55:36Z`, with three MCPB packages:

```json
{
  "name": "io.github.ThomasCrouzet/icloud-mcp",
  "version": "1.1.0",
  "packages": [
    {
      "registryType": "mcpb",
      "identifier": "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v1.1.0/icloud-mcp-v1.1.0-linux-amd64.mcpb",
      "version": "1.1.0",
      "fileSha256": "1743f28fb3185dc1500117a04f15c6c841f949fe9d2ebeb2d9f785ef9a2a61fa",
      "transport": {"type": "stdio"}
    },
    {
      "registryType": "mcpb",
      "identifier": "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v1.1.0/icloud-mcp-v1.1.0-linux-arm64.mcpb",
      "version": "1.1.0",
      "fileSha256": "874ba208b7974c781565aa134053e45e328b7433da0c74fcfe2bdcbb422d9e9a",
      "transport": {"type": "stdio"}
    },
    {
      "registryType": "mcpb",
      "identifier": "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v1.1.0/icloud-mcp-v1.1.0-darwin-arm64.mcpb",
      "version": "1.1.0",
      "fileSha256": "3f0d78c68eda8908238d2bb80a2a1e2baafbf4e92c8d349c76897b565a53abe3",
      "transport": {"type": "stdio"}
    }
  ],
  "isLatest": true
}
```

The downloaded release assets matched the published checksums, all three Cosign
signatures verified against the `v1.1.0` tag workflow identity, and
`make check-registry` passed.

Previously, `1.0.0` was published at `2026-11-08T19:08:03Z` with the same three
package platforms. Its first publication attempt failed closed on a transient
GitHub asset download HTTP 500; a retry succeeded. No metadata changed between
the attempts. Version `0.5.2` was published at `2026-11-08T11:33:00Z`.

## Historical record: 2026-11-04

Read on 2026-11-04 from
`https://registry.modelcontextprotocol.io/v0/servers?search=io.github.ThomasCrouzet/icloud-mcp`:

```json
{
  "name": "io.github.ThomasCrouzet/icloud-mcp",
  "title": "icloud-mcp",
  "description": "stdio MCP for iCloud Calendar (CalDAV), with optional Contacts and Mail.",
  "repository": {
    "url": "https://github.com/ThomasCrouzet/icloud-mcp",
    "source": "github"
  },
  "version": "0.4.3",
  "websiteUrl": "https://github.com/ThomasCrouzet/icloud-mcp#quick-start",
  "status": "active",
  "publishedAt": "2026-11-04T16:41:16.698962Z",
  "updatedAt": "2026-11-04T16:41:16.698962Z",
  "isLatest": true
}
```

At this snapshot, the repository `server.json` declared version `0.4.3`.
The tag, `server.json`, `CHANGELOG.md`, and the registry agreed, and
`make check-registry` passed. That record had no `packages` or `remotes`.

## How 0.4.3 was published

1. The `v0.4.3` tag published the release archives and cosign signatures.
2. The downloaded archives matched `icloud-mcp-v0.4.3-checksums.txt`.
3. `mcp-publisher` 1.8.7 accepted `server.json` with `validate`.
4. `mcp-publisher publish` ran after GitHub authentication.
5. `make check-registry` passed.

## How 0.4.0 was published

Verified:

- Commit `5d07247` added `server.json` for version `0.4.0` and says "publish
  registry metadata".
- The registry timestamp is `2026-07-25T12:06:22Z`. The commit time is
  `2026-07-25T12:06:44Z`.
- No workflow in `.github/workflows/` publishes to the registry.
- The registry stores no packages or remotes for this entry. It stores metadata
  only.

Unverified:

- The exact operator, command, and authentication token used for 0.4.0.
- Whether the publisher ran before or after the commit.

The likely path is a manual `mcp-publisher publish` from a maintainer
workstation after `mcp-publisher login github`. The repository has no log that
proves it.

## MCPB package publication

Checked on 2026-11-08.

The official Registry schema dated 2025-12-11 accepts a `packages` array. For
`registryType` `mcpb`, it requires `identifier`, `transport`, and
`fileSha256`. The identifier is an HTTPS URL that ends in `.mcpb`. The transport
type is `stdio`. The package version equals the server version. This project has
no remote endpoint and declares no `remotes`.

The official publisher used here is `mcp-publisher` 1.8.8, built from the
`github.com/modelcontextprotocol/registry` module through the Go module proxy
and its checksum database. The verified commands are `init`, `login`, `logout`,
`publish`, `status`, and
`validate`. `login github-oidc` uses GitHub Actions OIDC. The workflow keeps
`permissions: contents: read` and `id-token: write`, and uses no long-lived
token.

### Order of operations

Do not publish before every earlier gate passes. The order is fixed:

1. Build the release archives and bundles locally with the pinned Go version,
   then append the bundle hashes to the checksums file.
2. Put the bundle URLs and SHA-256 values in `server.json`. The local
   `darwin-arm64` value is a placeholder: the release publishes signed bytes, and
   the registry check reads the signed hash from the published checksums file.
3. Validate release metadata and package hashes.
4. Commit and tag. The `release` environment accepts the `main` branch and `v*`
   tags only and requires no reviewer. The run stops unless the tagged commit is
   an ancestor of `main`. CI builds the binaries, signs and
   notarizes the `darwin-arm64` binary, packages the archives and bundles from
   the signed bytes, runs the native bundle smoke matrix, signs everything with
   cosign, and creates the signed GitHub Release.
5. CI dispatches the Registry workflow after the release exists. A release
   created with `GITHUB_TOKEN` does not emit a second workflow run, so the
   dispatch is explicit.
6. The Registry workflow verifies hashes and signatures, including the checksums
   file, records the signed darwin bundle hash, publishes with GitHub OIDC, and
   verifies the published packages and version.
7. Run `make check-registry`. It compares each Linux hash with `server.json` and
   the `darwin-arm64` hash with the published checksums file, so no follow-up
   commit is needed on `main`.

### 1. Build and verify bundles

Use the pinned Go version from `go.mod` and the release flags. Build the
archives first, then build bundles from the archives:

```bash
VERSION=v1.0.0
make release-all VERSION="$VERSION"
for target in linux/amd64 linux/arm64 darwin/arm64; do
  python3 scripts/mcpb.py build \
    --source "dist/icloud-mcp-$VERSION-${target%/*}-${target#*/}.tar.gz" \
    --target "$target" --version "$VERSION"
done
(cd dist && sha256sum icloud-mcp-"$VERSION"-*.mcpb >>"icloud-mcp-$VERSION-checksums.txt")
python3 scripts/mcpb.py verify \
  "dist/icloud-mcp-$VERSION-linux-amd64.mcpb"
```

Run `verify` only on a host of the same platform. Use
`scripts/check_release.py packages` for the other platforms.

A local build is unsigned. The release `darwin-arm64` bytes are signed and
notarized in CI, so their bundle hash exists only after the tag run. Check a
local candidate with `--signed-platform darwin/arm64`, which reads the darwin
bundle hash from the local checksums file and still verifies the Linux hashes
against `server.json`:

```bash
python3 scripts/check_release.py packages --dir dist \
  --signed-platform darwin/arm64
```

### 2. Add package records

Add one `packages` entry for each claimed platform. Use the immutable release
asset URL and the bundle hash:

```bash
sha256sum dist/*.mcpb
```

```json
"packages": [
  {
    "registryType": "mcpb",
    "identifier": "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v1.0.0/icloud-mcp-v1.0.0-linux-amd64.mcpb",
    "version": "1.0.0",
    "fileSha256": "<64 lowercase hex characters>",
    "transport": {
      "type": "stdio"
    }
  }
]
```

Do not include a package for a platform that has no bundle. Do not include a
`remotes` array.

### 3. Validate local files

```bash
make check-release-metadata
python3 scripts/check_release.py packages --dir dist --signed-platform darwin/arm64
python3 -m unittest scripts/test_mcpb.py scripts/test_check_release.py -v
```

`check-release-metadata` rejects a package version mismatch, a non-HTTPS URL, a
URL without `.mcpb`, a bad hash, a non-stdio transport, a duplicate identifier,
and a `remotes` array. `packages` rejects a missing bundle, a hash mismatch, a
wrong bundle version, and a wrong bundle platform.

### 4. Create the release

CI creates the release after the tag passes CI, gitleaks, release metadata, and
the native smoke jobs. The release job then:

1. Builds the binaries and signs and notarizes the `darwin-arm64` binary.
2. Packages every archive and bundle from those bytes.
3. Verifies each bundle, each Linux hash against `server.json`, and the packed
   darwin executable against the signed binary.
4. Appends the MCPB hashes to the checksums file.
5. Signs the archives, bundles, and checksums with cosign keyless.
6. Creates the GitHub Release with all signed assets.
7. Dispatches `.github/workflows/publish-registry.yml` for that tag.

The release fails before cosign signing when a claimed platform is missing, a
Linux bundle hash differs from `server.json`, the packed darwin executable
differs from the signed binary, or a bundle verification fails.

### 5. Publish with least privilege

The workflow `.github/workflows/publish-registry.yml` runs on an explicit
workflow dispatch (and on a published release when a maintainer uses a token
that emits events). It downloads the assets, verifies hashes and signatures,
downloads the pinned publisher, validates `server.json`, logs in with GitHub
OIDC, publishes, and verifies the Registry.

The Registry job needs only:

```yaml
permissions:
  contents: read
  id-token: write
```

The release job needs `actions: write` only to dispatch that workflow. The
Registry workflow does not run on pull requests or `main` pushes. It fails
closed when an asset is missing, a Linux hash differs from the committed
`server.json`, the darwin bundle does not match the signed checksums file, a
signature fails, or the published packages do not match. It records the
verified darwin bundle hash in its copy of `server.json` and prints it in the
workflow summary, because the Apple signature makes that hash unique to the
run.

For a manual publisher run from a workstation, use the device flow:

```bash
GOBIN=/tmp/mcpbin go install \
  github.com/modelcontextprotocol/registry/cmd/publisher@v1.8.8
/tmp/mcpbin/publisher validate server.json
/tmp/mcpbin/publisher login github
/tmp/mcpbin/publisher publish server.json
```

The Go module proxy and checksum database pin the publisher source. The
workflow uses the same command and never downloads an unverified binary from a
release asset.

`login github` prints a device code. Complete the authorization in a browser.
The token stays in the publisher configuration, outside the repository.

### 6. Verify the result

```bash
curl -fsSL \
  'https://registry.modelcontextprotocol.io/v0/servers?search=io.github.ThomasCrouzet/icloud-mcp'
make check-registry
```

`make check-registry` compares the latest published version and, when
`server.json` has packages, the exact identifier set. It compares each Linux
`fileSha256` with `server.json`, and the `darwin-arm64` hash with the published
checksums file, which it downloads and verifies with cosign. A missing package,
an extra package, a hash mismatch, or a failed signature fails. Report success
only after this command passes. No follow-up commit on `main` is needed.

Without cosign on `PATH` the command prints a warning and trusts the HTTPS
transport, because a local checkout may not carry the tool. CI always requires
it: `make check-registry REQUIRE_COSIGN=1` fails when cosign is missing. The
`published-registry` job and the publication workflow install cosign with the
pinned `sigstore/cosign-installer` step before they run the check.

### Rollback

Registry records are append-only in normal use. Correct a bad publication with
the publisher status command, then verify again:

```bash
/tmp/mcpbin/publisher status --status deprecated \
  --message "Superseded by v1.0.0" \
  io.github.ThomasCrouzet/icloud-mcp 0.5.1
```

Use `--status deleted` only for a security or integrity failure. Restore with
`--status active` after the replacement version is verified. Do not delete the
GitHub release if the package URL is already published; delete it only before
publication. Revert a bad `server.json` change with a new commit and a new
version. Do not reuse a published version.

## Fields to review on each release

| Field | Action |
|-------|--------|
| `name` | Never change. It is the registry identity. |
| `version` | Set to the new release without the `v` prefix. It must match the tag, `CHANGELOG.md`, the archive, and each bundle. |
| `title` | Change only when the product name changes. |
| `description` | Keep at 100 characters or fewer. Change only when the product scope changes. |
| `repository.url` | Keep the canonical GitHub URL. |
| `websiteUrl` | Point to the current quick start or product page. |
| `packages` | One `mcpb` entry for each claimed platform. Keep the URL and hash exact. |
| `remotes` | Keep absent. This server is stdio only. |

Run `mcp-publisher validate` before publish. Run `make check-registry` after
publish. A mismatch is an error.
