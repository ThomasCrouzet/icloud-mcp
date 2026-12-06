#!/usr/bin/env python3
"""Offline tests for scripts/build-macos-helper.sh. Run from the repository root:

    python3 -m unittest scripts/test_build_macos_helper.py

The script needs macOS and Swift to build. These tests cover what runs before
the build: argument and version validation, and the signing inputs. The bundle
itself is checked on macOS.
"""

import os
import plistlib
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "build-macos-helper.sh"
ENTITLEMENTS = ROOT / "helper" / "macos" / "IcloudMcpHelper.entitlements"


def run(*args, **env):
    environment = {key: value for key, value in os.environ.items() if key != "HELPER_VERSION"}
    environment.update(env)
    return subprocess.run(
        ["sh", str(SCRIPT), *args],
        capture_output=True,
        text=True,
        env=environment,
        check=False,
    )


class BuildHelperScriptTests(unittest.TestCase):
    def test_bad_helper_versions_exit_with_usage_status(self):
        for value in ("v1.5.0", "1.5", "1.5.0-rc.1", "1.5.0 ", "x.y.z", "1.5.0\n2"):
            result = run(HELPER_VERSION=value)
            self.assertEqual(result.returncode, 2, value)
            self.assertIn("HELPER_VERSION must look like 1.2.3", result.stderr)

    @unittest.skipIf(sys.platform == "darwin", "macOS would start the build")
    def test_good_helper_version_reaches_the_platform_check(self):
        result = run(HELPER_VERSION="1.5.0")
        self.assertEqual(result.returncode, 1)
        self.assertIn("macOS is required", result.stderr)

    def test_unknown_argument_fails(self):
        self.assertEqual(run("--unknown").returncode, 2)

    def test_version_sets_both_bundle_version_keys(self):
        text = SCRIPT.read_text(encoding="utf-8")
        self.assertIn("Set :CFBundleShortVersionString $HELPER_VERSION", text)
        self.assertIn("Set :CFBundleVersion $HELPER_VERSION", text)

    def test_signature_carries_the_entitlements_file(self):
        text = SCRIPT.read_text(encoding="utf-8")
        self.assertIn("--entitlements \"$ENTITLEMENTS\"", text)
        self.assertIn("IcloudMcpHelper.entitlements", text)

    def test_entitlements_hold_the_calendars_and_photos_keys(self):
        # Under the hardened runtime macOS denies a privacy prompt without its
        # entitlement and shows no dialog.
        with ENTITLEMENTS.open("rb") as handle:
            data = plistlib.load(handle)
        self.assertEqual(
            data,
            {
                "com.apple.security.personal-information.calendars": True,
                "com.apple.security.personal-information.photos-library": True,
            },
        )

    def test_release_script_never_sets_the_development_pin(self):
        text = SCRIPT.read_text(encoding="utf-8")
        self.assertNotIn("DEV_CLIENT_CDHASH=\"0", text)
        self.assertIn('DEV_CLIENT_CDHASH=""', text)


if __name__ == "__main__":
    unittest.main()
