#!/usr/bin/env python3
"""Tests for scripts/check_platforms.py. Run from the repository root:

    python3 -m unittest scripts/test_check_platforms.py

Fixtures are temporary and local. The tests use no network.
"""

import io
import sys
import tempfile
import unittest
from contextlib import redirect_stderr
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_platforms  # noqa: E402

MAKEFILE = "TARGETS  := linux/amd64 linux/arm64 darwin/arm64\n"
README = """# fixture

**Release archives:** Linux amd64, Linux arm64, and macOS arm64. There is no Windows archive and no support claim for Windows.
"""
PLATFORMS = """# Platforms

| Platform | Compiled in CI | Published archive | Archive verified | Native executed | Support claim |
|----------|----------------|-------------------|------------------|-----------------|---------------|
| `linux/amd64` | Yes | Yes | Yes | Yes, ubuntu | Supported |
| `linux/arm64` | Yes | Yes | Yes | Yes, ubuntu arm | Supported |
| `darwin/arm64` | Yes | Yes | Yes | Yes, macos | Supported |
| `windows/amd64` | Yes, compile smoke | No | No | No | Not supported, compile-only |
"""
CI = """jobs:
  native-release-smoke:
    strategy:
      matrix:
        include:
          - runner: ubuntu-latest
            asset_os: linux
            asset_arch: amd64
          - runner: ubuntu-24.04-arm
            asset_os: linux
            asset_arch: arm64
          - runner: macos-15
            asset_os: darwin
            asset_arch: arm64
          - target: windows/amd64
"""


def make_repo(root):
    (root / "docs").mkdir()
    (root / ".github" / "workflows").mkdir(parents=True)
    (root / "Makefile").write_text(MAKEFILE, encoding="utf-8")
    (root / "README.md").write_text(README, encoding="utf-8")
    (root / "docs" / "platform-support.md").write_text(PLATFORMS, encoding="utf-8")
    (root / ".github" / "workflows" / "ci.yml").write_text(CI, encoding="utf-8")


class CheckPlatformsTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        make_repo(self.root)

    def tearDown(self):
        self.temp.cleanup()

    def assertFails(self, fragment):
        stderr = io.StringIO()
        with redirect_stderr(stderr):
            status = check_platforms.main([str(self.root)])
        self.assertEqual(status, 1)
        self.assertIn(fragment, stderr.getvalue())

    def test_fixture_passes(self):
        self.assertEqual(check_platforms.main([str(self.root)]), 0)

    def test_makefile_target_missing_from_ci_fails(self):
        text = CI.replace("            asset_os: linux\n            asset_arch: arm64\n", "")
        (self.root / ".github" / "workflows" / "ci.yml").write_text(text, encoding="utf-8")
        self.assertFails("CI native matrix disagrees")

    def test_readme_missing_published_target_fails(self):
        text = README.replace(" Linux arm64,", "")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README release archive line omits published targets: ['linux/arm64']")

    def test_readme_without_archive_line_fails(self):
        text = README.replace("**Release archives:**", "Release archives:")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("found 0 markers and 0 sentences")

    def test_readme_second_archive_line_without_full_stop_fails(self):
        text = README + "\n**Release archives:** Linux amd64, Linux arm64, macOS arm64, FreeBSD amd64\n"
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("found 2 markers and 1 sentences")

    def test_readme_repeated_entry_fails(self):
        text = README.replace("Linux amd64, Linux arm64,", "Linux amd64, Linux amd64, Linux arm64,")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README release archive line repeats an entry")

    def test_readme_win64_table_row_fails(self):
        text = README + "\n| Win64 | Yes | Runner | Supported |\n"
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README names Windows outside the statement")

    def test_readme_names_other_system_fails(self):
        text = README + "\nFreeBSD amd64 is also published.\n"
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README names unpublished targets: ['freebsd/amd64']")

    def test_readme_names_unpublished_target_fails(self):
        (self.root / "Makefile").write_text("TARGETS  := linux/amd64 darwin/arm64\n", encoding="utf-8")
        text = CI.replace("            asset_os: linux\n            asset_arch: arm64\n", "")
        (self.root / ".github" / "workflows" / "ci.yml").write_text(text, encoding="utf-8")
        self.assertFails("README release archive line names unpublished targets: ['linux/arm64']")

    def test_readme_claims_windows_archive_fails(self):
        text = README.replace("and macOS arm64.", "macOS arm64, and Windows amd64.")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("Windows archive")

    def test_readme_negated_archive_line_fails(self):
        text = README.replace("and macOS arm64.", "and macOS arm64 are not published.")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README release archive line has unknown entries")

    def test_readme_second_sentence_names_unpublished_target_fails(self):
        text = README.replace("and macOS arm64.", "and macOS arm64. macOS amd64 is also published.")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README names unpublished targets: ['darwin/amd64']")

    def test_readme_lowercase_windows_target_fails(self):
        text = README.replace("and macOS arm64.", "macOS arm64, and windows/amd64.")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("Windows archive")

    def test_readme_windows_table_row_fails(self):
        text = README + "\n| Windows amd64 | Yes | Runner | Supported |\n"
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README names Windows outside the statement")

    def test_readme_archive_file_names_pass(self):
        text = README + "\nDownload `linux-amd64`, `linux-arm64`, or `darwin-arm64`.\n"
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertEqual(check_platforms.main([str(self.root)]), 0)

    def test_readme_without_windows_statement_fails(self):
        text = README.replace(" There is no Windows archive and no support claim for Windows.", "")
        (self.root / "README.md").write_text(text, encoding="utf-8")
        self.assertFails("README does not state that Windows has no archive")

    def test_platform_page_missing_native_claim_fails(self):
        text = PLATFORMS.replace(
            "| `linux/arm64` | Yes | Yes | Yes | Yes, ubuntu arm | Supported |",
            "| `linux/arm64` | Yes | Yes | Yes | No | Supported |",
        )
        (self.root / "docs" / "platform-support.md").write_text(text, encoding="utf-8")
        self.assertFails("does not claim native executed")

    def test_platform_page_missing_windows_decision_fails(self):
        text = PLATFORMS.replace("Not supported, compile-only", "Supported")
        (self.root / "docs" / "platform-support.md").write_text(text, encoding="utf-8")
        self.assertFails("does not record the Windows decision")

    def test_ci_without_windows_compile_fails(self):
        text = CI.replace("          - target: windows/amd64\n", "")
        (self.root / ".github" / "workflows" / "ci.yml").write_text(text, encoding="utf-8")
        self.assertFails("windows/amd64")


if __name__ == "__main__":
    unittest.main()
