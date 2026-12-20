# 0017 Linux packaging

- Status: no-go for deb and rpm, go for Homebrew on Linux, accepted 2026-12-20.
- Issue: #403.
- Scope: Linux install paths for the `linux/amd64` and `linux/arm64` release
  archives. No tool, no variable, and no product dependency.
- Decision owner: maintainers.

## Question

Linux users download a release archive, then verify and extract it by hand.
Must the project publish `deb` and `rpm` packages, a Homebrew on Linux
package, or both?

## Decision

- `deb` and `rpm`: no-go for now. A package file without a signed package
  repository gives no update path, and it adds a second signing chain.
- Homebrew on Linux: go, as a follow-up. Extend the existing cask template
  with the two Linux archives. The release job already renders and checks
  that template.
- Service unit: the server is a stdio process that the MCP host starts. The
  docs give an example `systemd --user` timer for the read-only diagnostic,
  not a long-running server unit. See
  [scheduled diagnostic with systemd](../setup.md#scheduled-diagnostic-with-systemd).

Every install path keeps the checksum, the cosign signature, the provenance
attestation, and the SBOM that the release archive has today.

## Evidence

### Upstream, read 2026-12-20

| Fact | Source |
|------|--------|
| The latest nfpm release is `v2.49.2`, published 2026-12-12. The latest GoReleaser release is `v2.20.6`, published 2026-12-10. | `gh api repos/goreleaser/nfpm/releases/latest`, `gh api repos/goreleaser/goreleaser/releases/latest` |
| nfpm signs an `rpm` with a PGP secret key and a `deb` with `debsign` or `dpkg-sig`. The package is signed only if a `key_file` is set. | `goreleaser/nfpm`, `www/content/docs/configuration.md`, `signature` sections |
| The latest Homebrew release is `7.0.21`, published 2026-12-11. | `gh api repos/Homebrew/brew/releases/latest` |
| A cask can support Linux. "`binary` works on either operating system", and cross-platform casks scope OS-specific stanzas in `on_macos` or `on_linux` blocks. | `Homebrew/brew`, `docs/Cask-Cookbook.md`, artifact stanzas and `depends_on` sections |
| The published cask `Casks/icloud-mcp.rb` is version 1.13.0 and has top-level `depends_on arch: :arm64` and `depends_on macos: :sonoma`. | `gh api repos/ThomasCrouzet/homebrew-tap/contents/Casks/icloud-mcp.rb` |

No apt or yum repository host was evaluated. The project has none.

### This repository, at c9cf4c8

| Fact | Source |
|------|--------|
| The release publishes `linux-amd64` and `linux-arm64` archives with a checksums file, cosign signatures, provenance attestations, and a signed CycloneDX SBOM. | `README.md`, `docs/quickstart.md` "Release archive, Linux or macOS" |
| The release binaries come from `make release-binaries`. No GoReleaser or nfpm configuration exists. | `Makefile`, `CONTRIBUTING.md` "Development" |
| `scripts/check_platforms.py` checks the published platforms against the Makefile targets and the README release archive line. | `CONTRIBUTING.md` "Documentation sources of truth", `make check-platforms` |
| The `update-homebrew-tap` job downloads the `darwin-arm64` archive, checks its SHA-256 against the published checksums file, and renders `.github/homebrew/icloud-mcp.rb.template`. | `.github/workflows/ci.yml`, job `update-homebrew-tap` |
| The release signing is keyless: cosign uses the GitHub OIDC identity of `ci.yml` at the tag. No long-lived signing key is stored for Linux assets. | `docs/quickstart.md`, `cosign verify-blob` command |
| The server stops when stdin closes. An offline run with empty stdin and a fake password exited 0 after 33 ms. | `cmd/icloud-mcp/bounded_stdio.go`, `serveBoundedStdio`; run below |
| `-doctor` runs bounded read-only probes and exits 0 when every enabled domain is ready and 1 on a failed probe. | `docs/agent-hosts.md` "Authenticated diagnostics" |
| On Linux the server reads the password from the Secret Service through `secret-tool`. | `.env.example`, `internal/config/secretsource_linux.go` |

The stdin run used a network namespace without a network, so no Apple host
was reached:

```bash
unshare -rn sh -c 'env -i ICLOUD_EMAIL=owner@example.com \
  ICLOUD_PASSWORD=abcd-efgh-ijkl-mnop ./icloud-mcp </dev/null'
```

The example units passed `systemd-analyze --user verify` on Debian 13.

## Options

| Option | Result | Decision |
|--------|--------|----------|
| A. `deb` and `rpm` files on the GitHub Release, built with nfpm | A user still downloads a file by hand and gets no update. A native signature needs a PGP key in CI, beside the keyless cosign chain. `check_platforms.py` and the release checks must learn two new asset types. | No-go |
| B. A signed apt and yum repository | Needs a host, a long-lived repository key, and key rotation. The project has one maintainer. | No-go |
| C. Homebrew on Linux through the existing cask | Reuses the tap, the template, and the checksum check of the release job. `brew upgrade` gives updates. | Go |
| D. A separate Homebrew formula that builds from source | Builds with the user toolchain, so the installed bytes are not the signed release bytes. | No-go |
| E. No change | Keeps the manual path only. | No-go |

## Recommended work

Extend the cask template for Linux in its own pull request:

- Scope the macOS stanzas (`app`, `depends_on macos`, the helper caveats, and
  the uninstall stanza) in `on_macos`.
- Add `on_linux` blocks for `linux-amd64` and `linux-arm64`, each with its
  archive URL and SHA-256.
- Make the `update-homebrew-tap` job check all three archives against the
  published checksums file before it renders the cask.
- Document `brew install --cask thomascrouzet/tap/icloud-mcp` on Linux, and
  keep the manual verification steps for users who check the signature and
  the attestation.

## Reopening conditions

Reopen the `deb` and `rpm` decision when one of these is true:

1. A distribution or a trusted third party offers to host and sign a
   repository.
2. Recorded user demand names a distribution and a host that cannot use
   Homebrew or the archive.
3. The release chain gains a native package signature that needs no
   long-lived key in CI.

## Consequences

- Linux users keep the verified archive, and later get Homebrew on Linux.
- The project adds no packaging tool and no signing key.
- The docs show a `systemd --user` timer for the diagnostic, not a server
  daemon.
