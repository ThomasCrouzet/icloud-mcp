#!/usr/bin/env python3
"""Check and unpack the Reminders helper app for the darwin release assets.

The helper is a signed app bundle, IcloudMcpReminders.app. A release archive
and a darwin MCPB bundle carry its files. The code signature and the stapled
notarization ticket cover the file bytes, and the launcher needs the executable
bit on the main program. This module keeps the layout, the bytes, and the modes
intact on every copy. It never runs the helper.

Commands:
    unpack  Extract a ditto zip of the app into a directory.
    check   Check that a directory holds a complete app bundle.

Run from the repository root:

    python3 scripts/helper_bundle.py unpack signed-helper.zip helper
    python3 scripts/helper_bundle.py check helper/IcloudMcpReminders.app
"""

import argparse
import hashlib
import os
import re
import stat
import sys
import tarfile
import zipfile
from pathlib import Path, PurePosixPath

APP_NAME = "IcloudMcpReminders.app"
EXECUTABLE = f"{APP_NAME}/Contents/MacOS/icloud-mcp-reminders"
INFO_PLIST = f"{APP_NAME}/Contents/Info.plist"
SIGNATURE = f"{APP_NAME}/Contents/_CodeSignature/CodeResources"
TICKET = f"{APP_NAME}/Contents/CodeResources"
MAX_MEMBER_BYTES = 64 * 1024 * 1024
MAX_MEMBERS = 64
MAX_TOTAL_BYTES = 128 * 1024 * 1024


class HelperError(Exception):
    pass


def check_member_name(name):
    """Return the name when it is a normalized path inside the app."""
    if not isinstance(name, str) or not name:
        raise HelperError("helper entry name must not be empty")
    if "\\" in name or name.startswith("/") or re.match(r"^[A-Za-z]:", name):
        raise HelperError(f"helper entry is not a relative path: {name}")
    path = PurePosixPath(name)
    if ".." in path.parts or "." in path.parts:
        raise HelperError(f"helper entry is not normalized: {name}")
    if path.parts[0] != APP_NAME:
        raise HelperError(f"helper entry is outside {APP_NAME}: {name}")
    return name


def normal_mode(mode):
    """Return the stored mode: 0755 for an executable file, else 0644."""
    return 0o755 if mode & 0o111 else 0o644


def check_names(modes, require_ticket=False):
    """Check a mapping of file name to mode against the app layout.

    The names are relative to the directory that holds the app. The mapping
    must hold the main program with the executable bit, the Info.plist, and the
    code signature. A signed helper also needs the stapled ticket.
    """
    if not modes:
        raise HelperError("helper bundle has no files")
    if len(modes) > MAX_MEMBERS:
        raise HelperError("helper bundle has too many files")
    for name in modes:
        check_member_name(name)
    for required in (EXECUTABLE, INFO_PLIST, SIGNATURE):
        if required not in modes:
            raise HelperError(f"helper bundle lacks {required}")
    if require_ticket and TICKET not in modes:
        raise HelperError(
            f"helper bundle lacks the stapled notarization ticket {TICKET}"
        )
    if modes[EXECUTABLE] & 0o111 == 0:
        raise HelperError(f"helper program is not executable: {EXECUTABLE}")
    for name, mode in modes.items():
        if name != EXECUTABLE and mode & 0o111:
            raise HelperError(f"helper file must not be executable: {name}")


def tree_modes(root):
    """Return {name: mode} for the app under root, which holds the app."""
    root = Path(root)
    app = root / APP_NAME
    if app.is_symlink() or not app.is_dir():
        raise HelperError(f"{APP_NAME} is missing in {root}")
    modes = {}
    for path in sorted(app.rglob("*")):
        relative = path.relative_to(root).as_posix()
        if path.is_symlink():
            raise HelperError(f"helper bundle must not hold a symlink: {relative}")
        if path.is_dir():
            continue
        if not path.is_file():
            raise HelperError(f"helper bundle holds a special file: {relative}")
        modes[relative] = stat.S_IMODE(path.stat().st_mode)
    return modes


def tree_digest(files):
    """Return one digest for {name: (mode, bytes)}, sensitive to name, bytes, mode."""
    digest = hashlib.sha256()
    for name in sorted(files):
        mode, data = files[name]
        digest.update(name.encode("ascii") + b"\0")
        digest.update(b"x" if mode & 0o111 else b"-")
        digest.update(hashlib.sha256(data).digest())
    return digest.hexdigest()


def read_tree(root):
    """Return {name: (mode, bytes)} for the app under root."""
    modes = tree_modes(root)
    root = Path(root)
    return {name: (mode, (root / name).read_bytes()) for name, mode in modes.items()}


def unpack_zip(archive_path, destination):
    """Extract a zip of the app. Keep the modes. Reject any other layout."""
    destination = Path(destination)
    try:
        archive = zipfile.ZipFile(archive_path)
    except (OSError, zipfile.BadZipFile) as exc:
        raise HelperError(f"cannot read helper archive {archive_path}: {exc}") from exc
    with archive:
        infos = [info for info in archive.infolist() if not info.is_dir()]
        names = [info.filename for info in infos]
        if len(names) != len(set(names)):
            raise HelperError("helper archive contains duplicate entries")
        total = 0
        modes = {}
        for info in infos:
            check_member_name(info.filename)
            kind = stat.S_IFMT(info.external_attr >> 16)
            if kind not in (0, stat.S_IFREG):
                raise HelperError(
                    f"helper archive entry must be a regular file: {info.filename}"
                )
            if info.file_size > MAX_MEMBER_BYTES:
                raise HelperError(f"helper archive entry is too large: {info.filename}")
            total += info.file_size
            modes[info.filename] = (info.external_attr >> 16) & 0o777
        if total > MAX_TOTAL_BYTES:
            raise HelperError("helper archive is too large")
        check_names(modes)
        destination.mkdir(parents=True, exist_ok=True)
        for info in infos:
            target = destination / info.filename
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(archive.read(info))
            os.chmod(target, normal_mode(modes[info.filename]))
    return destination / APP_NAME


def unpack_tar(archive_path, destination):
    """Extract the app from a release tar.gz. Keep the modes."""
    destination = Path(destination)
    files = {}
    try:
        with tarfile.open(archive_path, "r:gz") as archive:
            for member in archive.getmembers():
                name = member.name[2:] if member.name.startswith("./") else member.name
                name = name.rstrip("/")
                if name.split("/", 1)[0] != APP_NAME:
                    continue
                if member.isdir():
                    continue
                check_member_name(name)
                if not member.isfile():
                    raise HelperError(f"archive entry must be a regular file: {name}")
                if member.size > MAX_MEMBER_BYTES:
                    raise HelperError(f"archive entry is too large: {name}")
                stream = archive.extractfile(member)
                files[name] = (member.mode & 0o777, stream.read() if stream else b"")
    except (OSError, tarfile.TarError) as exc:
        raise HelperError(f"cannot read release archive {archive_path}: {exc}") from exc
    check_names({name: mode for name, (mode, _) in files.items()})
    return write_files(files, destination)


def unpack_bundle(bundle_path, destination):
    """Extract the app from a darwin MCPB bundle (server/ prefix). Keep the modes."""
    destination = Path(destination)
    prefix = "server/"
    files = {}
    try:
        with zipfile.ZipFile(bundle_path) as archive:
            for info in archive.infolist():
                if info.is_dir() or not info.filename.startswith(prefix + APP_NAME + "/"):
                    continue
                name = info.filename[len(prefix) :]
                check_member_name(name)
                if info.file_size > MAX_MEMBER_BYTES:
                    raise HelperError(f"bundle entry is too large: {name}")
                files[name] = ((info.external_attr >> 16) & 0o777, archive.read(info))
    except (OSError, zipfile.BadZipFile) as exc:
        raise HelperError(f"cannot read bundle {bundle_path}: {exc}") from exc
    check_names({name: mode for name, (mode, _) in files.items()})
    return write_files(files, destination)


def write_files(files, destination):
    destination.mkdir(parents=True, exist_ok=True)
    for name, (mode, data) in files.items():
        target = destination / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
        os.chmod(target, normal_mode(mode))
    return destination / APP_NAME


def command_unpack(args):
    app = unpack_zip(args.archive, args.destination)
    print(app)
    return 0


def command_check(args):
    app = Path(args.app)
    if app.name != APP_NAME:
        raise HelperError(f"the directory must be named {APP_NAME}")
    check_names(tree_modes(app.parent), require_ticket=args.require_ticket)
    print(f"helper bundle layout ok: {app}")
    return 0


def build_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    unpack = commands.add_parser("unpack", help="extract a ditto zip of the app")
    unpack.add_argument("archive")
    unpack.add_argument("destination")
    unpack.set_defaults(func=command_unpack)
    check = commands.add_parser("check", help="check a bundle directory")
    check.add_argument("app")
    check.add_argument(
        "--require-ticket",
        action="store_true",
        help="also require the stapled notarization ticket",
    )
    check.set_defaults(func=command_check)
    return parser


def main(argv=None):
    args = build_parser().parse_args(argv)
    try:
        return args.func(args)
    except (HelperError, OSError) as exc:
        print(f"helper bundle error: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
