#!/usr/bin/env python3
"""Tests for scripts/check_docs.py. Run from the repository root:

    python3 -m unittest scripts/test_check_docs.py

Every fixture is temporary and local. The tests use no network.
"""

import io
import json
import sys
import tempfile
import unittest
from contextlib import redirect_stderr
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_docs  # noqa: E402

ENV_EXAMPLE = (
    "# It recognizes only the 7 product variables below.\n"
    "ICLOUD_EMAIL=\n"
    "ICLOUD_MCP_READ_ONLY=true\n"
    "ICLOUD_MCP_PERMISSIONS=\n"
    "ICLOUD_MCP_ENABLE_REMINDERS=false\n"
    "ICLOUD_MCP_ENABLE_DRIVE=false\n"
    "ICLOUD_MCP_ENABLE_PHOTOS=false\n"
    "ICLOUD_MCP_ENABLE_MUSIC=false\n"
)
CONFIG_GO = '''package config

const (
	emailEnvVar     = "ICLOUD_EMAIL"
	readOnlyEnvVar  = "ICLOUD_MCP_READ_ONLY"
	permissionsVar  = "ICLOUD_MCP_PERMISSIONS"
	remindersEnvVar = "ICLOUD_MCP_ENABLE_REMINDERS"
	driveEnvVar     = "ICLOUD_MCP_ENABLE_DRIVE"
	photosEnvVar    = "ICLOUD_MCP_ENABLE_PHOTOS"
	musicEnvVar     = "ICLOUD_MCP_ENABLE_MUSIC"
)

func ParsePermissions(value string) (Permissions, error) {
	switch value {
	case "calendar.read":
	case "mail.archive":
	}
}

func (p Permissions) Configured() bool { return false }
'''
SCOPES_GO = '''package config

const (
	ResourceCalendarRead = "calendar.read"
	ResourceMailArchive  = "mail.archive"
)
'''
README = """# fixture

<a id="quick-start"></a><a id="get-started"></a>

The binary reads exactly **7 product environment variables**.

<a id="configuration"></a><a id="mcp-tools"></a><a id="security-summary"></a>

`ICLOUD_MCP_PERMISSIONS` holds a list from the **2 permissions**.

See [host guide](docs/agent-hosts.md).
"""
AGENT_HOSTS = """# Host guide

Exactly **7** product environment variables:

| Variable | Default |
|---|---|
| `ICLOUD_EMAIL` | none |
| `ICLOUD_MCP_READ_ONLY` | false |
| `ICLOUD_MCP_PERMISSIONS` | empty |
| `ICLOUD_MCP_ENABLE_REMINDERS` | false |
| `ICLOUD_MCP_ENABLE_DRIVE` | false |
| `ICLOUD_MCP_ENABLE_PHOTOS` | false |
| `ICLOUD_MCP_ENABLE_MUSIC` | false |

It applies for all 7 product variables.

`ICLOUD_MCP_PERMISSIONS` accepts `calendar.read` and `mail.archive`.

`ICLOUD_MCP_RESOURCE_SCOPES` accepts `calendar.read` and `mail.archive`.
"""
ARCHITECTURE = """# Architecture

`config.Load` reads and validates the 7 environment variables.

## Direct dependencies

The project has one module and exactly **2** direct requirements.

| Dependency | Exact version | Justification |
|------------|---------------|---------------|
| `github.com/mark3labs/mcp-go` | `v1.9.0` | MCP stdio |
| `golang.org/x/sys` | `v0.51.0` | Peer credentials |

## Next section
"""
GO_MOD = """module github.com/example/fixture

go 1.26.0

require (
\tgithub.com/mark3labs/mcp-go v1.9.0
\tgolang.org/x/sys v0.51.0
)

require github.com/google/uuid v1.6.0 // indirect
"""
THIRD_PARTY_NOTICES = """# Third-Party Notices

- `github.com/mark3labs/mcp-go` `v1.9.0`
  - Copyright (c) 2024 Example

## github.com/google/uuid v1.6.0 and golang.org/x/sys v0.51.0
"""
FUZZ_PAGE = """# Testing

Each parser package must have native fuzz targets:

| Package | Targets |
|---------|---------|
| `./internal/icloud` | `FuzzParseDateTime`, `FuzzValidateUID` |
| `./internal/mail` | `FuzzParsePartID` |
"""
ICLOUD_FUZZ_MORE = """package icloud

func FuzzParseDateTime(f *testing.F) {}

func FuzzValidateUID(f *testing.F) {}
"""
MAIL_FUZZ = """package mail

func FuzzParsePartID(f *testing.F) {}
"""
FUZZ_CI = """jobs:
  ci:
    steps:
      - name: fuzz smoke
        run: |
          run_fuzz_targets ./internal/icloud/
          run_fuzz_targets ./internal/mail/
"""
FUZZ_WEEKLY = """jobs:
  fuzz:
    steps:
      - name: Fuzz every target
        run: |
          packages="./internal/icloud/ ./internal/mail/"
"""
DOCKERIGNORE = """.github
docs
.env*
!.env.example
"""
CONTRIBUTING = """# Contributing

## Support and maintenance

- **Supported versions:** the latest minor release line only.
"""
SECURITY = """# Security Policy

## Security boundaries

- **Global read-only:** `ICLOUD_MCP_READ_ONLY=true` removes every Calendar and
  Contacts write, every Mail mutation, every Mail send, and every Reminders,
  iCloud Drive and Photos write from `tools/list`.

## Supported versions

Security fixes target the latest minor release line only. The maintainer
targets are in [CONTRIBUTING.md](CONTRIBUTING.md#support-and-maintenance).
"""
CHANGELOG = "# Changelog\n\n## [0.5.0] - 2026-01-01\n\n### Added\n- Fixture.\n"
MAKEFILE = """check:
\tbash scripts/check.sh

lint: vet
\tgo vet ./...

vet:
\tgo vet ./...

check-release-metadata:
\tpython3 scripts/check_release.py metadata

protocol-evidence:
\tpython3 scripts/protocol_evidence.py

check-registry:
\tpython3 scripts/check_release.py registry
"""
PULL_REQUEST_TEMPLATE = """## Checks

- [ ] `make check`
- [ ] `make lint`
- [ ] `make check-release-metadata` when the change sets a version
- [ ] `make protocol-evidence` when the change touches a protocol path
- [ ] `make check-registry` only for a release pull request, after publication
"""
BUG_REPORT_FORM = """name: Bug report
description: Report a reproducible defect in the MCP server.
body:
  - type: dropdown
    id: os
    attributes:
      label: Operating system
      options:
        - macOS 15
        - Linux
  - type: dropdown
    id: install
    attributes:
      label: Install method
      options:
        - Homebrew cask
        - Release archive
        - go install
  - type: textarea
    id: permissions
    attributes:
      label: Permission list and domain switches
      description: Give ICLOUD_MCP_PERMISSIONS, ICLOUD_MCP_READ_ONLY, and the domain
        switches that are true, such as ICLOUD_MCP_ENABLE_REMINDERS,
        ICLOUD_MCP_ENABLE_DRIVE, ICLOUD_MCP_ENABLE_PHOTOS, or
        ICLOUD_MCP_ENABLE_MUSIC.
  - type: textarea
    id: doctor
    attributes:
      label: icloud-mcp -doctor output
      description: Paste the redacted output of icloud-mcp -doctor.
"""
QUICKSTART_HOSTS = (
    "claude-code",
    "claude-desktop",
    "codex",
    "cursor",
    "generic",
    "hermes",
    "vscode",
    "zed",
)
QUICKSTART_INSTALL = """The cask links `icloud-mcp` into `/opt/homebrew/bin`. On Linux, the same
command installs `icloud-mcp` alone, starting with the release after v1.14.0.
Without Homebrew, or with an earlier release on Linux, install a release archive
instead. See [install methods](../quickstart.md#install-methods). The examples below use
`/opt/homebrew/bin/icloud-mcp` as the binary path."""
QUICKSTART_PAGE = """# Quickstart for {host}

## 1. Install

On macOS arm64, use Homebrew:

```bash
brew install --cask thomascrouzet/tap/icloud-mcp
```

{paragraph}

## 2. Create the credential
"""
SERVER = {
    "$schema": "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
    "name": "io.github.example/fixture",
    "title": "fixture",
    "description": "Fixture server.",
    "repository": {"url": "https://github.com/example/fixture", "source": "github"},
    "websiteUrl": "https://github.com/example/fixture#quick-start",
    "version": "0.5.0",
}


def make_repo(root):
    (root / ".env.example").write_text(ENV_EXAMPLE, encoding="utf-8")
    (root / "internal" / "config").mkdir(parents=True)
    (root / "internal" / "config" / "config.go").write_text(CONFIG_GO, encoding="utf-8")
    (root / "internal" / "config" / "scopes.go").write_text(SCOPES_GO, encoding="utf-8")
    (root / "docs").mkdir()
    (root / "README.md").write_text(README, encoding="utf-8")
    (root / "docs" / "agent-hosts.md").write_text(AGENT_HOSTS, encoding="utf-8")
    (root / "docs" / "architecture.md").write_text(ARCHITECTURE, encoding="utf-8")
    (root / "CHANGELOG.md").write_text(CHANGELOG, encoding="utf-8")
    (root / "go.mod").write_text(GO_MOD, encoding="utf-8")
    (root / "THIRD_PARTY_NOTICES.md").write_text(THIRD_PARTY_NOTICES, encoding="utf-8")
    (root / "Makefile").write_text(MAKEFILE, encoding="utf-8")
    (root / ".github").mkdir()
    (root / ".github" / "PULL_REQUEST_TEMPLATE.md").write_text(
        PULL_REQUEST_TEMPLATE, encoding="utf-8"
    )
    (root / ".github" / "workflows").mkdir()
    (root / ".github" / "workflows" / "ci.yml").write_text(FUZZ_CI, encoding="utf-8")
    (root / ".github" / "workflows" / "fuzz.yml").write_text(FUZZ_WEEKLY, encoding="utf-8")
    (root / ".github" / "ISSUE_TEMPLATE").mkdir()
    (root / ".github" / "ISSUE_TEMPLATE" / "bug.yml").write_text(
        BUG_REPORT_FORM, encoding="utf-8"
    )
    (root / "server.json").write_text(json.dumps(SERVER), encoding="utf-8")
    (root / "docs" / "testing.md").write_text(FUZZ_PAGE, encoding="utf-8")
    (root / "SECURITY.md").write_text(SECURITY, encoding="utf-8")
    (root / ".dockerignore").write_text(DOCKERIGNORE, encoding="utf-8")
    (root / "CONTRIBUTING.md").write_text(CONTRIBUTING, encoding="utf-8")
    (root / "docs" / "quickstart.md").write_text("# Quickstart\n\n## Install methods\n", encoding="utf-8")
    (root / "docs" / "quickstart").mkdir()
    for host in QUICKSTART_HOSTS:
        (root / "docs" / "quickstart" / f"{host}.md").write_text(
            QUICKSTART_PAGE.format(host=host, paragraph=QUICKSTART_INSTALL), encoding="utf-8"
        )
    (root / "internal" / "icloud").mkdir()
    (root / "internal" / "icloud" / "fuzz_test.go").write_text(
        ICLOUD_FUZZ_MORE, encoding="utf-8"
    )
    (root / "internal" / "mail").mkdir()
    (root / "internal" / "mail" / "fuzz_test.go").write_text(MAIL_FUZZ, encoding="utf-8")


class CheckDocsTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        make_repo(self.root)

    def tearDown(self):
        self.temp.cleanup()

    def assertFails(self, fragment):
        stderr = io.StringIO()
        with redirect_stderr(stderr):
            status = check_docs.main([str(self.root)])
        self.assertEqual(status, 1)
        self.assertIn(fragment, stderr.getvalue())

    def test_fixture_passes(self):
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def test_env_source_disagreement_fails(self):
        (self.root / ".env.example").write_text("ICLOUD_EMAIL=\n", encoding="utf-8")
        self.assertFails("disagree on environment keys")

    def test_host_page_table_missing_key_fails(self):
        text = AGENT_HOSTS.replace("| `ICLOUD_MCP_READ_ONLY` | false |\n", "")
        (self.root / "docs" / "agent-hosts.md").write_text(text, encoding="utf-8")
        self.assertFails("docs/agent-hosts.md environment table disagrees")

    def test_readme_table_with_unknown_key_fails(self):
        text = README + "\n| Variable | Default |\n|---|---|\n| `ICLOUD_MCP_BOGUS` | no |\n"
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README.md environment table disagrees")

    def test_readme_table_with_plain_lowercase_key_fails(self):
        text = README + "\n| Variable | Default |\n|---|---|\n| icloud_mcp_bogus | no |\n"
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("extra: ['ICLOUD_MCP_BOGUS']")

    def test_readme_without_the_key_table_passes(self):
        self.assertNotIn("| `ICLOUD_EMAIL` |", README)
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def add_deprecated_mail_gate(self, env_comment, table_text):
        # The fixture gains one deprecated key in every source of the inventory.
        key = "ICLOUD_MCP_ENABLE_MAIL_SEND"
        (self.root / ".env.example").write_text(
            ENV_EXAMPLE.replace("only the 7 product", "only the 8 product")
            + f"# {env_comment}\n{key}=\n",
            encoding="utf-8",
        )
        go = self.root / "internal" / "config" / "config.go"
        go.write_text(
            CONFIG_GO.replace(")\n", f'\tmailSendEnvVar  = "{key}"\n)\n', 1), encoding="utf-8"
        )
        hosts = AGENT_HOSTS.replace("**7**", "**8**").replace("all 7", "all 8").replace(
            "| `ICLOUD_MCP_ENABLE_PHOTOS` | false |\n",
            f"| `ICLOUD_MCP_ENABLE_PHOTOS` | false |\n| `{key}` | false | {table_text} |\n",
        )
        (self.root / "docs" / "agent-hosts.md").write_text(hosts, encoding="utf-8")
        (self.root / "README.md").write_text(README.replace("**7 product", "**8 product"), encoding="utf-8")
        (self.root / "docs" / "architecture.md").write_text(
            ARCHITECTURE.replace("the 7 environment", "the 8 environment"), encoding="utf-8"
        )

    def test_deprecated_mail_gate_with_the_ignored_wording_passes(self):
        self.add_deprecated_mail_gate(
            "Ignored. Use the mail.* permissions.", "Ignored. Use the `mail.*` permissions."
        )
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def test_deprecated_mail_gate_described_as_a_gate_in_the_table_fails(self):
        self.add_deprecated_mail_gate(
            "Ignored. Use the mail.* permissions.", "Compatibility gate. Send tools require `mail.send`."
        )
        self.assertFails("ICLOUD_MCP_ENABLE_MAIL_SEND must say")

    def test_deprecated_mail_gate_described_as_a_gate_in_the_example_fails(self):
        self.add_deprecated_mail_gate(
            "Legacy compatibility gate for send_message.", "Ignored. Use the `mail.*` permissions."
        )
        self.assertFails("ICLOUD_MCP_ENABLE_MAIL_SEND must say")

    def test_env_example_header_with_a_wrong_count_fails(self):
        text = ENV_EXAMPLE.replace("only the 7 product", "only the 6 product")
        (self.root / ".env.example").write_text(text, encoding="utf-8")
        self.assertFails(".env.example states 6 product variables, source has 7")

    def test_env_example_header_that_states_no_count_fails(self):
        text = ENV_EXAMPLE.replace("It recognizes only the 7 product variables below.", "Variables follow.")
        (self.root / ".env.example").write_text(text, encoding="utf-8")
        self.assertFails(".env.example does not state the environment variable count")

    def test_stated_count_mismatch_fails(self):
        text = README.replace("exactly **7 product", "exactly **8 product")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("states 8 environment variables")

    def test_missing_permission_token_fails(self):
        text = AGENT_HOSTS.replace("`mail.archive`", "mail archive")
        (self.root / "docs" / "agent-hosts.md").write_text(text, encoding="utf-8")
        self.assertFails("omits capability tokens")

    def test_missing_scope_action_fails(self):
        text = AGENT_HOSTS.replace(
            "accepts `calendar.read` and `mail.archive`", "accepts `calendar.read`"
        )
        (self.root / "docs" / "agent-hosts.md").write_text(text, encoding="utf-8")
        self.assertFails("scopes: ['mail.archive']")

    def test_readme_permission_count_mismatch_fails(self):
        text = README.replace("the **2 permissions**", "the **3 permissions**")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README.md states 3 permissions, source has 2")

    def test_readme_without_permission_count_fails(self):
        text = README.replace("the **2 permissions**", "the permissions")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README.md does not state the permission count")

    def test_broken_relative_link_fails(self):
        (self.root / "README.md").write_text(
            README + "\nSee [missing](docs/missing.md).\n", encoding="utf-8"
        )
        self.assertFails("links to a missing target")

    def test_link_outside_repository_fails(self):
        (self.root / "README.md").write_text(
            README + "\nSee [outside](../outside.md).\n", encoding="utf-8"
        )
        self.assertFails("links outside the repository")

    def test_link_to_a_missing_anchor_fails(self):
        (self.root / "README.md").write_text(
            README + "\nSee [gone](docs/agent-hosts.md#no-such-heading).\n", encoding="utf-8"
        )
        self.assertFails("links to a missing anchor: docs/agent-hosts.md#no-such-heading")

    def test_same_page_link_to_a_missing_anchor_fails(self):
        (self.root / "README.md").write_text(
            README + "\nSee [gone](#no-such-heading).\n", encoding="utf-8"
        )
        self.assertFails("links to a missing anchor: #no-such-heading")

    def test_links_to_headings_and_explicit_ids_pass(self):
        (self.root / "docs" / "page.md").write_text(
            "# Page\n\n## The `make check` target, step 2!\n\n## Notes\n\n## Notes\n\n"
            "```\n## Not a heading\n```\n\n<a id=\"kept-id\"></a>\n",
            encoding="utf-8",
        )
        (self.root / "README.md").write_text(
            README
            + "\n[a](docs/page.md#the-make-check-target-step-2) [b](docs/page.md#notes-1)"
            " [c](docs/page.md#kept-id) [d](#configuration) [e](docs/page.md#page)\n",
            encoding="utf-8",
        )
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def test_link_to_a_fenced_heading_fails(self):
        (self.root / "docs" / "page.md").write_text(
            "# Page\n\n```\n## Hidden\n```\n", encoding="utf-8"
        )
        (self.root / "README.md").write_text(
            README + "\n[a](docs/page.md#hidden)\n", encoding="utf-8"
        )
        self.assertFails("links to a missing anchor: docs/page.md#hidden")

    def test_readme_without_a_published_anchor_fails(self):
        (self.root / "README.md").write_text(
            README.replace('<a id="security-summary"></a>', ""), encoding="utf-8"
        )
        self.assertFails("README.md has no anchor security-summary")

    def test_server_website_anchor_missing_from_readme_fails(self):
        server = dict(SERVER, websiteUrl="https://github.com/example/fixture#install")
        (self.root / "server.json").write_text(json.dumps(server), encoding="utf-8")
        self.assertFails("server.json websiteUrl names the README anchor install")

    def test_generated_site_files_are_skipped(self):
        for relative in ("site/node_modules/pkg", "site/src/content/docs", "site/.astro"):
            folder = self.root / relative
            folder.mkdir(parents=True)
            (folder / "page.md").write_text("[gone](missing.md)\n", encoding="utf-8")
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def test_site_readme_link_is_checked(self):
        (self.root / "site").mkdir()
        (self.root / "site" / "README.md").write_text("[gone](missing.md)\n", encoding="utf-8")
        self.assertFails("links to a missing target")

    def test_non_ascii_markdown_fails(self):
        (self.root / "docs" / "page.md").write_text("# Page\n\nCaf\u00e9.\n", encoding="utf-8")
        self.assertFails("docs/page.md:3 has the non-ASCII character U+00E9")

    def test_french_page_accepts_letters_only(self):
        page = self.root / "docs" / "fr.md"
        page.write_text("# Page\n\nLecture seule par d\u00e9faut.\n", encoding="utf-8")
        self.assertEqual(check_docs.main([str(self.root)]), 0)
        page.write_text("# Page\n\nLecture \u2014 seule.\n", encoding="utf-8")
        self.assertFails("docs/fr.md:3 has the non-ASCII character U+2014")

    def test_pull_request_template_without_make_check_fails(self):
        text = PULL_REQUEST_TEMPLATE.replace("- [ ] `make check`\n", "")
        (self.root / ".github" / "PULL_REQUEST_TEMPLATE.md").write_text(
            text, encoding="utf-8"
        )
        self.assertFails("must ask for 'make check'")

    def test_pull_request_template_without_make_lint_fails(self):
        text = PULL_REQUEST_TEMPLATE.replace("- [ ] `make lint`\n", "")
        (self.root / ".github" / "PULL_REQUEST_TEMPLATE.md").write_text(
            text, encoding="utf-8"
        )
        self.assertFails("must ask for 'make lint'")

    def test_pull_request_template_with_an_undefined_target_fails(self):
        text = PULL_REQUEST_TEMPLATE.replace(
            "`make protocol-evidence`", "`make protocol-check`"
        )
        (self.root / ".github" / "PULL_REQUEST_TEMPLATE.md").write_text(
            text, encoding="utf-8"
        )
        self.assertFails(
            "names 'make protocol-check', which the Makefile does not define"
        )

    def test_pull_request_template_asking_for_the_registry_check_fails(self):
        text = PULL_REQUEST_TEMPLATE.replace(
            "`make check-registry` only for a release pull request, after publication",
            "`make check-registry` when the change touches release metadata",
        )
        (self.root / ".github" / "PULL_REQUEST_TEMPLATE.md").write_text(
            text, encoding="utf-8"
        )
        self.assertFails("must qualify 'make check-registry' as a release step")

    def test_pull_request_template_registry_line_reworded_passes(self):
        # The guard requires the intent, not one wording: the line must say that
        # the registry check belongs to a released pull request.
        text = PULL_REQUEST_TEMPLATE.replace(
            "`make check-registry` only for a release pull request, after publication",
            "`make check-registry` for a release pull request, once published",
        )
        self.assertNotEqual(text, PULL_REQUEST_TEMPLATE)
        (self.root / ".github" / "PULL_REQUEST_TEMPLATE.md").write_text(
            text, encoding="utf-8"
        )
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def write_bug_form(self, text):
        (self.root / ".github" / "ISSUE_TEMPLATE" / "bug.yml").write_text(
            text, encoding="utf-8"
        )

    def test_bug_form_without_the_permission_list_fails(self):
        self.write_bug_form(
            BUG_REPORT_FORM.replace("ICLOUD_MCP_PERMISSIONS", "capability list")
        )
        self.assertFails("does not ask for ICLOUD_MCP_PERMISSIONS")

    def test_bug_form_without_the_helper_gates_fails(self):
        self.write_bug_form(BUG_REPORT_FORM.replace("ICLOUD_MCP_ENABLE_PHOTOS", "Photos"))
        self.assertFails("does not ask for ICLOUD_MCP_ENABLE_PHOTOS")

    def test_bug_form_without_the_install_method_fails(self):
        self.write_bug_form(BUG_REPORT_FORM.replace("id: install", "id: how"))
        self.assertFails("has no field for the install method")

    def test_bug_form_without_the_doctor_output_fails(self):
        self.write_bug_form(BUG_REPORT_FORM.replace("-doctor", "diagnostics"))
        self.assertFails("does not ask for the -doctor output")

    def test_bug_form_naming_an_unknown_variable_fails(self):
        self.write_bug_form(
            BUG_REPORT_FORM.replace(
                "ICLOUD_MCP_ENABLE_DRIVE", "ICLOUD_MCP_ENABLE_DRIVE, ICLOUD_MCP_ENABLE_OLD"
            )
        )
        self.assertFails(
            "names ICLOUD_MCP_ENABLE_OLD, which .env.example does not define"
        )

    def write_fuzz_page(self, text):
        (self.root / "docs" / "testing.md").write_text(text, encoding="utf-8")

    def test_fuzz_table_that_omits_a_target_fails(self):
        self.write_fuzz_page(FUZZ_PAGE.replace(", `FuzzValidateUID`", ""))
        self.assertFails("omits the fuzz targets FuzzValidateUID of ./internal/icloud")

    def test_fuzz_table_that_omits_a_package_fails(self):
        self.write_fuzz_page(FUZZ_PAGE.replace("| `./internal/mail` | `FuzzParsePartID` |\n", ""))
        self.assertFails("omits the fuzz table row for ./internal/mail")

    def test_fuzz_table_with_a_target_the_code_lacks_fails(self):
        self.write_fuzz_page(
            FUZZ_PAGE.replace(
                "| `./internal/mail` | `FuzzParsePartID` |",
                "| `./internal/mail` | `FuzzParsePartID`, `FuzzMailboxName` |",
            )
        )
        self.assertFails(
            "lists the fuzz targets FuzzMailboxName of ./internal/mail, which the package does not define"
        )

    def test_fuzz_package_missing_from_the_ci_fuzz_smoke_fails(self):
        (self.root / ".github" / "workflows" / "ci.yml").write_text(
            FUZZ_CI.replace("          run_fuzz_targets ./internal/mail/\n", ""),
            encoding="utf-8",
        )
        self.assertFails(
            ".github/workflows/ci.yml does not run the fuzz targets of ./internal/mail"
        )

    def test_fuzz_package_missing_from_the_weekly_fuzz_workflow_fails(self):
        (self.root / ".github" / "workflows" / "fuzz.yml").write_text(
            FUZZ_WEEKLY.replace(" ./internal/mail/", ""), encoding="utf-8"
        )
        self.assertFails(
            ".github/workflows/fuzz.yml does not run the fuzz targets of ./internal/mail"
        )

    def test_fuzz_target_in_the_code_without_a_table_row_fails(self):
        (self.root / "internal" / "mail" / "attachments_fuzz_test.go").write_text(
            "package mail\n\nfunc FuzzDocxText(f *testing.F) {}\n", encoding="utf-8"
        )
        self.assertFails("omits the fuzz targets FuzzDocxText of ./internal/mail")

    def test_a_fuzz_target_with_another_parameter_name_counts(self):
        # CI discovers a target with go test -list, which accepts any parameter
        # name, so the table must count it too.
        (self.root / "internal" / "mail" / "attachments_fuzz_test.go").write_text(
            "package mail\n\nfunc FuzzDocxText(ff *testing.F) {}\n", encoding="utf-8"
        )
        self.assertFails("omits the fuzz targets FuzzDocxText of ./internal/mail")

    def write_security_page(self, text):
        (self.root / "SECURITY.md").write_text(text, encoding="utf-8")

    def test_security_read_only_bullet_without_the_helper_domains_fails(self):
        self.write_security_page(SECURITY.replace("iCloud Drive and Photos", "Drive"))
        self.assertFails("read-only bullet omits iCloud Drive")

    def test_security_page_without_supported_versions_fails(self):
        self.write_security_page(SECURITY.split("## Supported versions")[0])
        self.assertFails("has no 'Supported versions' section")

    def test_security_supported_versions_that_widen_the_policy_fails(self):
        self.write_security_page(
            SECURITY.replace(
                "the latest minor release line only",
                "the latest minor release line and the previous minor line",
            )
        )
        self.assertFails("supported versions section must state the latest minor line only")

    def write_dockerignore(self, text):
        (self.root / ".dockerignore").write_text(text, encoding="utf-8")

    def test_dockerignore_without_the_env_pattern_fails(self):
        self.write_dockerignore(DOCKERIGNORE.replace(".env*\n", ""))
        self.assertFails("must exclude .env files")

    def test_dockerignore_that_drops_the_example_fails(self):
        self.write_dockerignore(DOCKERIGNORE.replace("!.env.example\n", ""))
        self.assertFails("must keep .env.example in the build context")

    def write_architecture(self, text):
        (self.root / "docs" / "architecture.md").write_text(text, encoding="utf-8")

    def test_dependency_version_that_differs_from_go_mod_fails(self):
        self.write_architecture(ARCHITECTURE.replace("`v1.9.0`", "`v1.7.0`"))
        self.assertFails(
            "docs/architecture.md lists github.com/mark3labs/mcp-go v1.7.0, go.mod requires v1.9.0"
        )

    def test_dependency_missing_from_the_table_fails(self):
        self.write_architecture(
            ARCHITECTURE.replace("| `golang.org/x/sys` | `v0.51.0` | Peer credentials |\n", "")
        )
        self.assertFails("docs/architecture.md omits the direct dependency golang.org/x/sys")

    def test_indirect_dependency_in_the_table_fails(self):
        self.write_architecture(
            ARCHITECTURE.replace(
                "| `golang.org/x/sys`",
                "| `github.com/google/uuid` | `v1.6.0` | Not direct |\n| `golang.org/x/sys`",
            )
        )
        self.assertFails(
            "docs/architecture.md lists github.com/google/uuid, which go.mod does not require directly"
        )

    def test_single_line_require_counts(self):
        (self.root / "go.mod").write_text(
            GO_MOD.replace("\tgolang.org/x/sys v0.51.0\n", "")
            + "require golang.org/x/sys v0.52.0\n",
            encoding="utf-8",
        )
        self.assertFails("docs/architecture.md lists golang.org/x/sys v0.51.0, go.mod requires v0.52.0")

    def test_stated_dependency_count_mismatch_fails(self):
        self.write_architecture(ARCHITECTURE.replace("exactly **2**", "exactly **3**"))
        self.assertFails("docs/architecture.md states 3 direct requirements, go.mod has 2")

    def write_notices(self, old, new):
        (self.root / "THIRD_PARTY_NOTICES.md").write_text(
            THIRD_PARTY_NOTICES.replace(old, new), encoding="utf-8"
        )

    def test_notice_version_that_differs_from_go_mod_fails(self):
        self.write_notices("`v1.9.0`", "`v1.7.0`")
        self.assertFails(
            "THIRD_PARTY_NOTICES.md lists github.com/mark3labs/mcp-go v1.7.0, go.mod requires v1.9.0"
        )

    def test_notice_heading_version_that_differs_fails(self):
        self.write_notices("x/sys v0.51.0", "x/sys v0.50.0")
        self.assertFails(
            "THIRD_PARTY_NOTICES.md lists golang.org/x/sys v0.50.0, go.mod requires v0.51.0"
        )

    def test_notice_that_omits_an_indirect_dependency_fails(self):
        self.write_notices("github.com/google/uuid v1.6.0 and ", "")
        self.assertFails("THIRD_PARTY_NOTICES.md omits github.com/google/uuid")

    def test_notice_for_a_removed_dependency_fails(self):
        self.write_notices("## github.com", "## github.com/example/gone v1.0.0, github.com")
        self.assertFails("THIRD_PARTY_NOTICES.md lists github.com/example/gone, which go.mod does not require")

    def test_stale_duplicate_notice_fails(self):
        self.write_notices("- `github.com", "- `github.com/mark3labs/mcp-go` `v1.7.0`\n- `github.com")
        self.assertFails("THIRD_PARTY_NOTICES.md lists github.com/mark3labs/mcp-go more than once")

    def test_notice_heading_punctuation_passes(self):
        self.write_notices("x/sys v0.51.0", "x/sys (v0.51.0).")
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def write_quickstart(self, host, paragraph):
        (self.root / "docs" / "quickstart" / f"{host}.md").write_text(
            QUICKSTART_PAGE.format(host=host, paragraph=paragraph), encoding="utf-8"
        )

    def test_quickstart_install_paragraph_that_drifts_in_one_file_fails(self):
        self.write_quickstart(
            "zed", QUICKSTART_INSTALL.replace("starting with the release after v1.14.0", "now")
        )
        self.assertFails(
            "docs/quickstart/zed.md: the Linux install paragraph differs from "
            "docs/quickstart/claude-code.md"
        )

    def test_quickstart_install_paragraph_that_drifts_by_one_character_fails(self):
        self.write_quickstart("codex", QUICKSTART_INSTALL.replace("alone,", "alone;"))
        self.assertFails("docs/quickstart/codex.md: the Linux install paragraph differs")

    def test_quickstart_install_paragraph_that_wraps_differently_fails(self):
        self.write_quickstart("cursor", QUICKSTART_INSTALL.replace("On Linux, the same\n", "On Linux,\nthe same "))
        self.assertFails("docs/quickstart/cursor.md: the Linux install paragraph differs")

    def test_quickstart_install_paragraph_that_drifts_in_the_first_file_fails(self):
        self.write_quickstart("claude-code", QUICKSTART_INSTALL.replace("alone", "only"))
        self.assertFails("the Linux install paragraph differs")

    def test_quickstart_without_the_install_paragraph_fails(self):
        self.write_quickstart("hermes", "Install with brew.")
        self.assertFails("docs/quickstart/hermes.md: no Linux install paragraph")

    def test_missing_quickstart_file_fails(self):
        (self.root / "docs" / "quickstart" / "vscode.md").unlink()
        self.assertFails("cannot read docs/quickstart/vscode.md")

    def test_quickstart_paragraph_with_other_trailing_blanks_passes(self):
        self.write_quickstart("generic", QUICKSTART_INSTALL)
        (self.root / "docs" / "quickstart" / "generic.md").write_text(
            QUICKSTART_PAGE.format(host="generic", paragraph=QUICKSTART_INSTALL).replace(
                "\n\n## 2.", "\n\n\n\n## 2."
            ),
            encoding="utf-8",
        )
        self.assertEqual(check_docs.main([str(self.root)]), 0)

    def test_changelog_without_version_fails(self):
        (self.root / "CHANGELOG.md").write_text("# Changelog\n", encoding="utf-8")
        self.assertFails("no dated section for 0.5.0")


if __name__ == "__main__":
    unittest.main()
