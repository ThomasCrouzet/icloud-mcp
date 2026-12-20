# 0016 Versioned documentation

- Status: no-go for a versioned site, go for a docs link per release, accepted
  2026-12-20.
- Issue: #402.
- Scope: the documentation site in `site/`, the release notes, and the README
  links. No tool, no variable, and no product dependency.
- Decision owner: maintainers.

## Question

The documentation site follows `main`. A user of an older release can read
tool counts, variables, or compatibility evidence of a newer release. Must the
site publish one documentation version for each release?

## Decision

No-go for a versioned site. Keep one site that follows `main`. Go for a
smaller change: each GitHub Release links to the `docs/` folder at its own
tag. The project never moves a release tag, so that link always matches the
release.

The README keeps its link to the current site. It does not get a version
selector.

## Evidence

### Upstream, read 2026-12-20

| Fact | Source |
|------|--------|
| The latest Starlight release is `@astrojs/starlight@0.43.3`, published 2026-12-11. | `gh api repos/withastro/starlight/releases` |
| Starlight has no built-in versioning. Issue #372 "Support for Versioned Docs" closed on 2023-10-23. The discussion moves versioning to plugins and to separate builds. | https://github.com/withastro/starlight/issues/372 |
| The Starlight plugin list names the community plugin `starlight-versions`. | `withastro/starlight`, `docs/src/content/docs/resources/plugins.mdx` |
| `starlight-versions` 0.10.2 was published 2026-10-30. It needs `@astrojs/starlight` 0.39.0 or newer. | `gh api repos/HiDeoo/starlight-versions/releases`, `packages/starlight-versions/package.json` |
| Its README says that the plugin "is still in early development" and to "expect frequent updates and changes". | https://github.com/HiDeoo/starlight-versions |
| The plugin archives `src/content/docs/` into a version directory when the development server starts. Its guide warns of "increasing complexity, slower build times, and more maintenance overhead". | `docs/src/content/docs/guides/about-versioning.mdx` and `create-new-version.md` of the plugin repository |

### This repository, at c9cf4c8

| Fact | Source |
|------|--------|
| The site uses Astro 7.5.1 and Starlight 0.43.3. | `site/package.json`, `site/package-lock.json` |
| The sync step writes `site/src/content/docs/` from `docs/` at each build. Git ignores that directory. | `site/scripts/sync-docs.mjs`, `site/.gitignore` |
| The sidebar check rejects a page that no sidebar entry covers. | `site/nav.mjs`, `uncoveredSlugs` |
| The site deploys from `main` only. A pull request builds without a deployment. | `.github/workflows/docs.yml` |
| The release notes are the `CHANGELOG.md` section of the tag. | `.github/workflows/ci.yml`, `check_release.py metadata --notes-out`, then `gh release create --notes-file` |
| Security fixes target the latest minor release line only. | `SECURITY.md`, "Supported versions" |
| Historical observations stay dated, and a new check adds a new date. | `CONTRIBUTING.md`, "Documentation sources of truth" |
| The project never moves a release tag. | `CONTRIBUTING.md`, "Release procedure" |
| The tag `v1.13.0` holds 31 entries under `docs/`, and `https://github.com/ThomasCrouzet/icloud-mcp/tree/v1.13.0/docs` answers HTTP 200 on 2026-12-20. | `gh api 'repos/ThomasCrouzet/icloud-mcp/contents/docs?ref=v1.13.0'`, `curl` |
| The project published 27 releases from v0.1.0 (2026-07-12) to v1.13.0 (2026-12-17). | `gh api repos/ThomasCrouzet/icloud-mcp/releases` |

## Options

| Option | Result | Decision |
|--------|--------|----------|
| A. `starlight-versions` plugin | The plugin archives `src/content/docs/`, which the sync step overwrites and Git ignores. The archive would need a second copy of `docs/` in the tree for each version. It adds a pre-1.0 dependency. | No-go |
| B. One build for each tag, deployed under `/v<X.Y>/` | The docs job uploads one Pages artifact from one checkout. To keep old versions, each deployment must rebuild every kept tag. The build time and the link check grow with each release. | No-go |
| C. Versioned site for supported lines only | Only the latest minor line is supported. A selector would show one version and one archive at most. | No-go |
| D. One site on `main`, and a release link to `docs/` at the tag | GitHub shows the Markdown of the tag. No site change and no new dependency. | Go |

## Recommended work

Add one line to the release notes. The line links to
`https://github.com/ThomasCrouzet/icloud-mcp/tree/<tag>/docs`. The change
touches the release notes step, so it needs its own reviewed pull request.

The README needs no change: a user who reads it on a tag page already reads
the documentation of that tag.

## Reopening conditions

Reopen this record when one of these is true:

1. The project supports more than one release line, for example a long-term
   support line.
2. A breaking change makes the tool names or the variables of two supported
   releases incompatible.
3. Starlight ships built-in versioning, or `starlight-versions` reaches 1.0
   and supports a generated content directory.
4. Recorded user reports show that the release link does not solve the drift.

## Consequences

- The site keeps one version and one build.
- Each release has a stable documentation link through its tag.
- Dated observations stay the rule for evidence that ages.
