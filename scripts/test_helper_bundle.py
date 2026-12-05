#!/usr/bin/env python3
"""Offline tests for scripts/helper_bundle.py. Run from the repository root:

    python3 -m unittest scripts/test_helper_bundle.py

The tests build a synthetic app tree. They never run a helper.
"""

import contextlib
import io
import stat
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import helper_bundle  # noqa: E402

APP = helper_bundle.APP_NAME


def app_files(ticket=True):
    files = {
        helper_bundle.EXECUTABLE: (b"\xcf\xfa\xed\xfe program", 0o755),
        helper_bundle.INFO_PLIST: (b"<plist/>", 0o644),
        helper_bundle.SIGNATURE: (b"<resources/>", 0o644),
        f"{APP}/Contents/PkgInfo": (b"APPL????", 0o644),
    }
    if ticket:
        files[helper_bundle.TICKET] = (b"ticket", 0o644)
    return files


def write_tree(root, files):
    for name, (data, mode) in files.items():
        path = Path(root) / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        path.chmod(mode)


def write_zip(path, files, directories=True):
    with zipfile.ZipFile(path, "w") as archive:
        if directories:
            for directory in (f"{APP}/", f"{APP}/Contents/"):
                info = zipfile.ZipInfo(directory)
                info.external_attr = (stat.S_IFDIR | 0o755) << 16
                archive.writestr(info, b"")
        for name, (data, mode) in files.items():
            info = zipfile.ZipInfo(name)
            info.create_system = 3
            info.external_attr = (stat.S_IFREG | mode) << 16
            archive.writestr(info, data)


class HelperBundleTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)

    def tearDown(self):
        self.temp.cleanup()

    def test_unpack_keeps_bytes_and_modes(self):
        archive = self.root / "helper.zip"
        write_zip(archive, app_files())
        app = helper_bundle.unpack_zip(archive, self.root / "out")
        self.assertEqual(app, self.root / "out" / APP)
        program = app / "Contents/MacOS/icloud-mcp-reminders"
        self.assertEqual(program.read_bytes(), b"\xcf\xfa\xed\xfe program")
        self.assertEqual(stat.S_IMODE(program.stat().st_mode), 0o755)
        plist = app / "Contents/Info.plist"
        self.assertEqual(stat.S_IMODE(plist.stat().st_mode), 0o644)

    def test_unpack_rejects_a_zip_without_the_program_mode(self):
        files = app_files()
        data, _ = files[helper_bundle.EXECUTABLE]
        files[helper_bundle.EXECUTABLE] = (data, 0o644)
        archive = self.root / "helper.zip"
        write_zip(archive, files)
        with self.assertRaisesRegex(helper_bundle.HelperError, "not executable"):
            helper_bundle.unpack_zip(archive, self.root / "out")

    def test_unpack_rejects_resource_fork_and_other_roots(self):
        for name in ("__MACOSX/._x", "Other.app/Contents/x", "../escape"):
            files = app_files()
            files[name] = (b"x", 0o644)
            archive = self.root / "bad.zip"
            write_zip(archive, files)
            with self.assertRaises(helper_bundle.HelperError, msg=name):
                helper_bundle.unpack_zip(archive, self.root / "out")

    def test_unpack_rejects_a_symlink_entry(self):
        archive = self.root / "link.zip"
        write_zip(archive, app_files())
        with zipfile.ZipFile(archive, "a") as zipped:
            info = zipfile.ZipInfo(f"{APP}/Contents/link")
            info.create_system = 3
            info.external_attr = (stat.S_IFLNK | 0o755) << 16
            zipped.writestr(info, "target")
        with self.assertRaisesRegex(helper_bundle.HelperError, "regular file"):
            helper_bundle.unpack_zip(archive, self.root / "out")

    def test_check_names_requires_the_signature_and_optional_ticket(self):
        modes = {name: mode for name, (_, mode) in app_files(ticket=False).items()}
        helper_bundle.check_names(modes)
        with self.assertRaisesRegex(helper_bundle.HelperError, "stapled"):
            helper_bundle.check_names(modes, require_ticket=True)
        del modes[helper_bundle.SIGNATURE]
        with self.assertRaisesRegex(helper_bundle.HelperError, "lacks"):
            helper_bundle.check_names(modes)

    def test_check_names_rejects_an_executable_resource(self):
        modes = {name: mode for name, (_, mode) in app_files().items()}
        modes[helper_bundle.INFO_PLIST] = 0o755
        with self.assertRaisesRegex(helper_bundle.HelperError, "must not be executable"):
            helper_bundle.check_names(modes)

    def test_tree_modes_rejects_a_symlink(self):
        write_tree(self.root, app_files())
        (self.root / APP / "Contents" / "link").symlink_to("Info.plist")
        with self.assertRaisesRegex(helper_bundle.HelperError, "symlink"):
            helper_bundle.tree_modes(self.root)

    def test_tree_digest_sees_bytes_and_the_exec_bit(self):
        write_tree(self.root, app_files())
        base = helper_bundle.tree_digest(helper_bundle.read_tree(self.root))
        self.assertEqual(base, helper_bundle.tree_digest(helper_bundle.read_tree(self.root)))
        program = self.root / helper_bundle.EXECUTABLE
        program.chmod(0o644)
        self.assertNotEqual(base, helper_bundle.tree_digest(helper_bundle.read_tree(self.root)))
        program.chmod(0o755)
        program.write_bytes(b"changed")
        self.assertNotEqual(base, helper_bundle.tree_digest(helper_bundle.read_tree(self.root)))

    def test_cli_unpack_then_check(self):
        archive = self.root / "helper.zip"
        write_zip(archive, app_files())
        out = self.root / "out"
        with contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(helper_bundle.main(["unpack", str(archive), str(out)]), 0)
            self.assertEqual(
                helper_bundle.main(["check", "--require-ticket", str(out / APP)]), 0
            )
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(helper_bundle.main(["check", str(self.root / "missing")]), 1)


if __name__ == "__main__":
    unittest.main()
