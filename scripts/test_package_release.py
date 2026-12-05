#!/usr/bin/env python3
"""Offline tests for scripts/package_release.sh. Run from the repository root:

    python3 -m unittest scripts/test_package_release.py

The tests run the script in a temporary directory with synthetic binaries and a
synthetic helper app. They check the archive members, the file modes, and the
checksums. They never run a helper.
"""

import hashlib
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import helper_bundle  # noqa: E402

SCRIPTS = Path(__file__).resolve().parent
VERSION = "v9.9.9"
APP = helper_bundle.APP_NAME
HELPER_FILES = {
    helper_bundle.EXECUTABLE: (b"\xcf\xfa\xed\xfe program", 0o755),
    helper_bundle.INFO_PLIST: (b"<plist/>", 0o644),
    helper_bundle.SIGNATURE: (b"<resources/>", 0o644),
    helper_bundle.TICKET: (b"ticket", 0o644),
}


class PackageReleaseTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.repo = self.root / "repo"
        (self.repo / "cmd" / "icloud-mcp").mkdir(parents=True)
        (self.repo / "scripts").mkdir()
        for name in ("package_release.sh", "helper_bundle.py"):
            shutil.copy(SCRIPTS / name, self.repo / "scripts" / name)
        (self.repo / "LICENSE").write_text("MIT License\n", encoding="utf-8")
        (self.repo / "THIRD_PARTY_NOTICES.md").write_text("Notices.\n", encoding="utf-8")
        self.binaries = self.root / "binaries"
        self.binaries.mkdir()
        for target in ("linux-amd64", "linux-arm64", "darwin-arm64"):
            path = self.binaries / f"icloud-mcp-{target}"
            path.write_bytes(f"binary {target}\n".encode("ascii"))
            path.chmod(0o755)
        self.dist = self.root / "dist"
        self.dist.mkdir()
        self.helper = self.root / "helper"
        for name, (data, mode) in HELPER_FILES.items():
            path = self.helper / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            path.chmod(mode)

    def tearDown(self):
        self.temp.cleanup()

    def package(self, *extra):
        return subprocess.run(
            [
                "bash",
                "scripts/package_release.sh",
                VERSION,
                str(self.binaries),
                str(self.dist),
                *extra,
            ],
            cwd=self.repo,
            capture_output=True,
            text=True,
            check=False,
        )

    def members(self, target):
        path = self.dist / f"icloud-mcp-{VERSION}-{target}.tar.gz"
        with tarfile.open(path, "r:gz") as archive:
            return {member.name: member for member in archive.getmembers()}

    def test_darwin_archive_carries_the_helper_at_the_root(self):
        result = self.package(str(self.helper))
        self.assertEqual(result.returncode, 0, result.stderr)
        members = self.members("darwin-arm64")
        self.assertIn("icloud-mcp", members)
        for name, (_, mode) in HELPER_FILES.items():
            self.assertIn(name, members)
            self.assertEqual(members[name].mode & 0o111 != 0, mode & 0o111 != 0, name)
        self.assertTrue(members[helper_bundle.EXECUTABLE].mode & 0o111)

    def test_helper_bytes_are_unchanged(self):
        self.assertEqual(self.package(str(self.helper)).returncode, 0)
        path = self.dist / f"icloud-mcp-{VERSION}-darwin-arm64.tar.gz"
        with tarfile.open(path, "r:gz") as archive:
            member = archive.extractfile(helper_bundle.TICKET)
            self.assertIsNotNone(member)
            data = member.read() if member else b""
        self.assertEqual(data, b"ticket")

    def test_linux_archives_never_carry_the_helper(self):
        self.assertEqual(self.package(str(self.helper)).returncode, 0)
        for target in ("linux-amd64", "linux-arm64"):
            self.assertFalse(
                [name for name in self.members(target) if name.startswith(APP)], target
            )

    def test_without_a_helper_the_layout_does_not_change(self):
        self.assertEqual(self.package().returncode, 0)
        for target in ("linux-amd64", "linux-arm64", "darwin-arm64"):
            self.assertEqual(
                sorted(self.members(target)),
                ["LICENSE", "THIRD_PARTY_NOTICES.md", "icloud-mcp"],
                target,
            )

    def test_checksums_list_the_three_archives(self):
        self.assertEqual(self.package(str(self.helper)).returncode, 0)
        lines = (self.dist / f"icloud-mcp-{VERSION}-checksums.txt").read_text().splitlines()
        self.assertEqual(len(lines), 3)
        for line in lines:
            value, name = line.split()
            self.assertEqual(hashlib.sha256((self.dist / name).read_bytes()).hexdigest(), value)

    def test_incomplete_helper_fails_before_any_output(self):
        (self.helper / helper_bundle.SIGNATURE).unlink()
        result = self.package(str(self.helper))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("lacks", result.stderr)
        self.assertEqual(list(self.dist.iterdir()), [])

    def test_helper_directory_without_the_app_fails(self):
        empty = self.root / "empty"
        empty.mkdir()
        result = self.package(str(empty))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("HELPER_DIR must hold", result.stderr)


if __name__ == "__main__":
    unittest.main()
