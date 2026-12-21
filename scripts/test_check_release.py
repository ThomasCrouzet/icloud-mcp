#!/usr/bin/env python3
"""Tests for scripts/check_release.py. Run from the repository root:

    python3 -m unittest scripts/test_check_release.py

The registry is a local loopback HTTP server. The tests never use the public
registry or the network.
"""

import hashlib
import io
import json
import os
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest
import zipfile
from unittest import mock
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_release  # noqa: E402
import helper_bundle  # noqa: E402

NAME = "io.github.ThomasCrouzet/icloud-mcp"
DIGEST = "a" * 64
executable_payload = b"signed executable bytes\n"
VERSION = "0.5.0"


def bundle_name(version, os_name, arch):
    return f"icloud-mcp-v{version}-{os_name}-{arch}.mcpb"


def package_entry(version=VERSION, os_name="linux", arch="amd64", digest=DIGEST,
                  identifier=None):
    if identifier is None:
        identifier = (
            "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/"
            f"v{version}/{bundle_name(version, os_name, arch)}"
        )
    return {
        "registryType": "mcpb",
        "identifier": identifier,
        "version": version,
        "fileSha256": digest,
        "transport": {"type": "stdio"},
    }


def write_release(root, version=VERSION, changelog="", packages=None, remotes=None):
    server = {
        "$schema": "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
        "name": NAME,
        "title": "icloud-mcp",
        "description": "iCloud Calendar, Contacts, Mail, plus Reminders, Drive, and Photos on macOS. Read-only by default.",
        "repository": {"url": "https://github.com/ThomasCrouzet/icloud-mcp", "source": "github"},
        "version": version,
    }
    if packages is not None:
        server["packages"] = packages
    if remotes is not None:
        server["remotes"] = remotes
    (root / "server.json").write_text(json.dumps(server), encoding="utf-8")
    body = changelog or "### Added\n- A verified change.\n"
    (root / "CHANGELOG.md").write_text(
        f"# Changelog\n\n## [{version}] - 2026-11-05\n{body}\n", encoding="utf-8"
    )


def write_bundle(root, filename, version=VERSION, os_name="linux", arch="amd64",
                 payload=executable_payload):
    platform = {"linux": "linux", "darwin": "darwin", "windows": "win32"}[os_name]
    entry = "server/icloud-mcp.exe" if os_name == "windows" else "server/icloud-mcp"
    manifest = {
        "manifest_version": "0.4",
        "name": "icloud-mcp",
        "version": version,
        "description": "test",
        "author": {"name": "test"},
        "compatibility": {"platforms": [platform]},
        "server": {"type": "binary", "entry_point": entry},
    }
    path = root / filename
    with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        archive.writestr("manifest.json", json.dumps(manifest))
        archive.writestr(entry, payload)
    return path


def write_archive(root, filename, payload=executable_payload):
    path = root / filename
    with tarfile.open(path, "w:gz") as archive:
        info = tarfile.TarInfo("icloud-mcp")
        info.size = len(payload)
        archive.addfile(info, io.BytesIO(payload))
    return path


def write_checksums(dist, names):
    lines = [f"{digest_of(dist / name)}  {name}\n" for name in names]
    tag = bundle_name(VERSION, "linux", "amd64").split("-linux-amd64.mcpb")[0]
    (dist / f"{tag}-checksums.txt").write_text("".join(lines), encoding="ascii")


def digest_of_bytes(payload):
    return hashlib.sha256(payload).hexdigest()


def write_published_checksums(root, names, digests=None):
    digests = digests or {}
    directory = root / "published"
    directory.mkdir(exist_ok=True)
    (directory / f"icloud-mcp-v{VERSION}-checksums.txt").write_text(
        "".join(
            f"{digests.get(name, digest_of_bytes(executable_payload))}  {name}\n"
            for name in names
        ),
        encoding="ascii",
    )
    return directory


def digest_of(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class ReleaseNotesTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.notes = self.root / "release-notes.md"
        write_release(self.root)

    def generate(self, *args, ref_type="branch", ref_name="main"):
        return subprocess.run(
            [sys.executable, str(Path(check_release.__file__).resolve()),
             "--root", str(self.root), "metadata", "--notes-out", str(self.notes), *args],
            env={**os.environ, "GITHUB_REF_TYPE": ref_type, "GITHUB_REF_NAME": ref_name},
            capture_output=True, text=True, check=False,
        )

    def test_notes_preserve_changelog_and_link_to_release_tag(self):
        for version in (VERSION, "0.6.0-rc.1"):
            write_release(self.root, version=version)
            tag = f"v{version}"
            expected = (
                "### Added\n- A verified change.\n\n"
                "[Documentation for this release]"
                f"(https://github.com/ThomasCrouzet/icloud-mcp/tree/{tag}/docs)\n"
            )
            for args, ref_type, ref_name in (
                (("--tag", tag), "branch", "main"),
                ((), "tag", tag),
                ((), "branch", "main"),
            ):
                with self.subTest(version=version, args=args, ref_type=ref_type):
                    result = self.generate(*args, ref_type=ref_type, ref_name=ref_name)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(self.notes.read_text(encoding="utf-8"), expected)

    def test_mismatched_tag_does_not_write_notes(self):
        result = self.generate("--tag", "v0.4.3")
        self.assertEqual(result.returncode, 1)
        self.assertIn("does not match server.json version", result.stderr)
        self.assertFalse(self.notes.exists())


class RegistryHandler(BaseHTTPRequestHandler):
    version = VERSION
    packages: list | None = None
    error = None

    def do_GET(self):
        if self.error:
            self.send_error(self.error)
            return
        server = {"name": NAME, "version": self.version}
        if self.packages is not None:
            server["packages"] = self.packages
        payload = {
            "servers": [
                {
                    "server": server,
                    "_meta": {
                        "io.modelcontextprotocol.registry/official": {
                            "isLatest": True,
                            "publishedAt": "2026-11-05T00:00:00Z",
                        }
                    },
                }
            ]
        }
        data = json.dumps(payload).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_args):
        pass


class ReleaseCheckTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        write_release(self.root)
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), RegistryHandler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.registry = f"http://127.0.0.1:{self.server.server_port}/v0/servers"
        RegistryHandler.version = VERSION
        RegistryHandler.packages = None
        RegistryHandler.error = None

    def tearDown(self):
        if self.server is not None:
            self.server.shutdown()
            self.server.server_close()
        self.temp.cleanup()

    def test_pending_release_passes_local_metadata(self):
        # The next version need not exist in the registry or as a Git tag.
        check_release.validate_metadata(self.root)
        check_release.validate_metadata(self.root, tag=f"v{VERSION}")

    def test_tag_mismatch_fails(self):
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_metadata(self.root, tag="v0.4.3")

    def test_complete_publication_passes(self):
        self.assertEqual(check_release.validate_registry(self.root, self.registry), VERSION)

    def test_registry_mismatch_fails(self):
        RegistryHandler.version = "0.4.3"
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)

    def test_registry_unavailable_fails_closed(self):
        self.server.shutdown()
        self.server.server_close()
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)
        self.server = None

    def test_missing_or_empty_changelog_fails(self):
        write_release(self.root, changelog="\n")
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_metadata(self.root)
        write_release(self.root, version="0.5.0", changelog="text")
        text = (self.root / "CHANGELOG.md").read_text(encoding="utf-8")
        (self.root / "CHANGELOG.md").write_text(text.replace("0.5.0", "0.6.0"), encoding="utf-8")
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_metadata(self.root)

    def test_invalid_server_metadata_fails(self):
        data = json.loads((self.root / "server.json").read_text(encoding="utf-8"))
        data["version"] = "next"
        (self.root / "server.json").write_text(json.dumps(data), encoding="utf-8")
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_metadata(self.root)

    def test_packages_metadata_passes(self):
        write_release(self.root, packages=[package_entry()])
        server, _ = check_release.validate_metadata(self.root)
        self.assertEqual(len(server["packages"]), 1)

    def test_invalid_packages_fail(self):
        cases = [
            [package_entry(identifier="http://example.invalid/a.mcpb")],
            [package_entry(identifier="https://example.invalid/a.zip")],
            [package_entry(identifier="https://example.invalid/no-extension")],
            [dict(package_entry(), registryType="npm")],
            [dict(package_entry(), version="0.5.1")],
            [dict(package_entry(), fileSha256="A" * 64)],
            [dict(package_entry(), fileSha256="a" * 63)],
            [dict(package_entry(), transport={"type": "streamable-http"})],
            [package_entry(), package_entry()],
        ]
        for index, packages in enumerate(cases):
            write_release(self.root, packages=packages)
            with self.subTest(index=index):
                with self.assertRaises(check_release.MetadataError):
                    check_release.validate_metadata(self.root)
        write_release(self.root, packages=[], )
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_metadata(self.root)

    def test_packages_cannot_mix_with_remotes(self):
        write_release(
            self.root,
            packages=[package_entry()],
            remotes=[{"type": "streamable-http", "url": "https://example.invalid/mcp"}],
        )
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_metadata(self.root)

    def test_packages_command_passes(self):
        dist = self.root / "dist"
        dist.mkdir()
        entries = []
        for os_name, arch in (("linux", "amd64"), ("linux", "arm64"), ("darwin", "arm64")):
            path = write_bundle(dist, bundle_name(VERSION, os_name, arch), os_name=os_name, arch=arch)
            entries.append(package_entry(os_name=os_name, arch=arch, digest=digest_of(path)))
        write_release(self.root, packages=entries)
        bundles = check_release.validate_packages_dir(self.root, "dist")
        self.assertEqual(len(bundles), 3)
        self.assertEqual(
            {bundle["platform"] for bundle in bundles},
            {"linux/amd64", "linux/arm64", "darwin/arm64"},
        )
        alternate = self.root / "alternate-server.json"
        alternate.write_text(
            (self.root / "server.json").read_text(encoding="utf-8"), encoding="utf-8"
        )
        self.assertEqual(
            len(check_release.validate_packages_dir(
                self.root, "dist", server_path=alternate
            )),
            3,
        )

    def test_packages_command_fails_closed(self):
        dist = self.root / "dist"
        dist.mkdir()
        path = write_bundle(dist, bundle_name(VERSION, "linux", "amd64"))
        good = package_entry(digest=digest_of(path))
        write_release(self.root, packages=[good])
        check_release.validate_packages_dir(self.root, "dist")

        write_release(self.root, packages=[dict(good, fileSha256="b" * 64)])
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(self.root, "dist")

        write_release(self.root, packages=[package_entry(os_name="darwin", arch="arm64")])
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(self.root, "dist")

        write_release(self.root, packages=[dict(good, identifier=good["identifier"].replace(".mcpb", ".zip"))])
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_metadata(self.root)

    def test_packages_command_rejects_wrong_bundle_manifest(self):
        dist = self.root / "dist"
        dist.mkdir()
        path = write_bundle(dist, bundle_name(VERSION, "linux", "amd64"), version="0.5.1")
        write_release(self.root, packages=[package_entry(digest=digest_of(path))])
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(self.root, "dist")

        path = write_bundle(dist, bundle_name(VERSION, "linux", "amd64"), os_name="darwin")
        write_release(self.root, packages=[package_entry(digest=digest_of(path))])
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(self.root, "dist")

    def signed_dist(self):
        dist = self.root / "dist"
        dist.mkdir(exist_ok=True)
        entries = []
        names = []
        for os_name, arch in (("linux", "amd64"), ("linux", "arm64"), ("darwin", "arm64")):
            filename = bundle_name(VERSION, os_name, arch)
            path = write_bundle(dist, filename, os_name=os_name, arch=arch)
            write_archive(dist, filename.replace(".mcpb", ".tar.gz"))
            names.extend([filename, filename.replace(".mcpb", ".tar.gz")])
            entries.append(package_entry(os_name=os_name, arch=arch, digest=digest_of(path)))
        write_checksums(dist, names)
        # The signed darwin hash cannot exist before the signature does.
        for entry in entries:
            if "darwin" in entry["identifier"]:
                entry["fileSha256"] = "0" * 64
        write_release(self.root, packages=entries)
        return dist, entries

    def signed_digests(self, payload=executable_payload):
        return {"darwin/arm64": digest_of_bytes(payload)}

    def test_signed_platform_reads_the_release_checksums(self):
        self.signed_dist()
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(self.root, "dist")
        bundles = check_release.validate_packages_dir(
            self.root,
            "dist",
            signed_platforms=["darwin/arm64"],
            signed_digests=self.signed_digests(),
        )
        self.assertTrue(bundles[2]["signed"])
        self.assertFalse(bundles[0]["signed"])

    def test_unsigned_darwin_bytes_fail_the_signed_digest(self):
        # The defect that B2 reported: an unsigned package must not pass merely
        # because the same job copied the bytes it later compared.
        dist, _ = self.signed_dist()
        for name in (f"icloud-mcp-v{VERSION}-darwin-arm64.mcpb",
                     f"icloud-mcp-v{VERSION}-darwin-arm64.tar.gz"):
            path = dist / name
            if name.endswith(".mcpb"):
                write_bundle(dist, name, os_name="darwin", arch="arm64",
                             payload=b"unsigned bytes\n")
            else:
                write_archive(dist, name, b"unsigned bytes\n")
            self.assertTrue(path.is_file())
        (dist / f"icloud-mcp-v{VERSION}-checksums.txt").unlink()
        write_checksums(dist, [f"icloud-mcp-v{VERSION}-darwin-arm64.mcpb",
                               f"icloud-mcp-v{VERSION}-darwin-arm64.tar.gz"])
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(
                self.root,
                "dist",
                signed_platforms=["darwin/arm64"],
                signed_digests=self.signed_digests(),
            )

    def test_archive_and_bundle_executable_mismatch_fails_unsigned(self):
        dist = self.root / "dist"
        dist.mkdir()
        path = write_bundle(dist, bundle_name(VERSION, "linux", "amd64"))
        write_archive(dist, bundle_name(VERSION, "linux", "amd64").replace(".mcpb", ".tar.gz"),
                      b"different bytes\n")
        write_release(self.root, packages=[package_entry(digest=digest_of(path))])
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(self.root, "dist")

    def test_archive_and_bundle_executable_mismatch_fails_signed(self):
        dist, _ = self.signed_dist()
        name = f"icloud-mcp-v{VERSION}-darwin-arm64"
        write_archive(dist, f"{name}.tar.gz", b"different bytes\n")
        # Keep the checksums file honest so only the executable comparison fails.
        checksums = dist / f"icloud-mcp-v{VERSION}-checksums.txt"
        lines = [
            line for line in checksums.read_text(encoding="ascii").splitlines()
            if f"{name}.tar.gz" not in line
        ]
        lines.insert(0, f"{digest_of(dist / f'{name}.tar.gz')}  {name}.tar.gz")
        checksums.write_text("\n".join(lines) + "\n", encoding="ascii")
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(
                self.root,
                "dist",
                signed_platforms=["darwin/arm64"],
                signed_digests=self.signed_digests(),
            )

    def test_signed_platform_requires_the_listed_checksums(self):
        self.signed_dist()
        (self.root / "dist" / f"icloud-mcp-v{VERSION}-checksums.txt").unlink()
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(
                self.root, "dist", signed_platforms=["darwin/arm64"]
            )

    def test_signed_platform_rejects_a_different_signed_digest(self):
        self.signed_dist()
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(
                self.root,
                "dist",
                signed_platforms=["darwin/arm64"],
                signed_digests=self.signed_digests(b"other bytes"),
            )

    def test_signed_platform_rejects_an_archive_that_differs(self):
        dist, _ = self.signed_dist()
        write_archive(
            dist,
            bundle_name(VERSION, "darwin", "arm64").replace(".mcpb", ".tar.gz"),
            b"other bytes",
        )
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(
                self.root, "dist", signed_platforms=["darwin/arm64"]
            )

    def test_confirm_signed_records_the_verified_hash(self):
        self.signed_dist()
        bundles = check_release.validate_packages_dir(
            self.root, "dist", signed_platforms=["darwin/arm64"], confirm_signed=True
        )
        server = json.loads((self.root / "server.json").read_text(encoding="utf-8"))
        darwin = next(
            package for package in server["packages"] if "darwin" in package["identifier"]
        )
        self.assertEqual(darwin["fileSha256"], bundles[2]["sha256"])
        check_release.validate_packages_dir(self.root, "dist")

    def test_signed_digest_requires_a_signed_platform(self):
        self.signed_dist()
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_packages_dir(
                self.root,
                "dist",
                signed_digests=self.signed_digests(),
            )

    def test_registry_packages_match(self):
        packages = [package_entry()]
        write_release(self.root, packages=packages)
        RegistryHandler.packages = packages
        self.assertEqual(check_release.validate_registry(self.root, self.registry), VERSION)

    def test_published_checksums_name_accepts_bundles(self):
        base = "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v1.3.1"
        for suffix in ("tar.gz", "mcpb"):
            self.assertEqual(
                check_release.published_checksums_name(
                    f"{base}/icloud-mcp-v1.3.1-darwin-arm64.{suffix}"
                ),
                "icloud-mcp-v1.3.1-checksums.txt",
            )
        with self.assertRaises(check_release.MetadataError):
            check_release.published_checksums_name(f"{base}/notes.txt")

    def registry_signed(self, published_digest):
        packages = [package_entry(), package_entry(os_name="darwin", arch="arm64",
                                                  digest="0" * 64)]
        write_release(self.root, packages=packages)
        RegistryHandler.packages = [
            dict(packages[0]),
            dict(packages[1], fileSha256=published_digest),
        ]
        directory = write_published_checksums(
            self.root,
            [bundle_name(VERSION, "linux", "amd64"),
             bundle_name(VERSION, "darwin", "arm64")],
            {bundle_name(VERSION, "darwin", "arm64"): published_digest},
        )
        return directory

    def test_registry_signed_platform_reads_the_published_checksums(self):
        published = hashlib.sha256(b"published darwin bundle").hexdigest()
        directory = self.registry_signed(published)
        self.assertEqual(
            check_release.validate_registry(
                self.root,
                self.registry,
                signed_platforms=["darwin/arm64"],
                checksums_dir=str(directory),
            ),
            VERSION,
        )
        # The Windows-style shortcut must not work: without the rule, the
        # placeholder in server.json is compared and the check fails.
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)

    def test_registry_signed_platform_rejects_a_hash_outside_the_checksums(self):
        published = hashlib.sha256(b"published darwin bundle").hexdigest()
        directory = self.registry_signed(published)
        self.assertNotEqual(published, "e" * 64)
        RegistryHandler.packages[1]["fileSha256"] = "e" * 64
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(
                self.root,
                self.registry,
                signed_platforms=["darwin/arm64"],
                checksums_dir=str(directory),
            )

    def test_registry_signed_platform_requires_the_checksums_entry(self):
        published = hashlib.sha256(b"published darwin bundle").hexdigest()
        self.registry_signed(published)
        directory = write_published_checksums(
            self.root, [bundle_name(VERSION, "linux", "amd64")]
        )
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(
                self.root,
                self.registry,
                signed_platforms=["darwin/arm64"],
                checksums_dir=str(directory),
            )

    def test_registry_unsigned_platform_still_checks_server_json(self):
        published = hashlib.sha256(b"published darwin bundle").hexdigest()
        directory = self.registry_signed(published)
        RegistryHandler.packages[0]["fileSha256"] = "b" * 64
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(
                self.root,
                self.registry,
                signed_platforms=["darwin/arm64"],
                checksums_dir=str(directory),
            )

    def test_registry_packages_mismatch_fails(self):
        packages = [package_entry()]
        write_release(self.root, packages=packages)

        RegistryHandler.packages = [dict(packages[0], fileSha256="b" * 64)]
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)

        RegistryHandler.packages = None
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)

        RegistryHandler.packages = []
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)

        RegistryHandler.packages = packages + [
            package_entry(os_name="linux", arch="arm64", digest="c" * 64)
        ]
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)

        RegistryHandler.packages = [
            package_entry(identifier=packages[0]["identifier"].replace("linux-amd64", "linux-arm64"))
        ]
        with self.assertRaises(check_release.MetadataError):
            check_release.validate_registry(self.root, self.registry)


class CosignTests(unittest.TestCase):
    """The published checksums file must carry a verified cosign signature.

    The fake cosign records its arguments, so the identity and the issuer are
    checked, not only the exit status.
    """

    def setUp(self):
        self.root = Path(tempfile.mkdtemp(prefix="icloud-mcp-cosign-test."))
        self.addCleanup(shutil.rmtree, self.root, ignore_errors=True)
        self.directory = self.root / "release-assets"
        self.directory.mkdir()
        self.checksums = self.directory / f"icloud-mcp-v{VERSION}-checksums.txt"
        self.checksums.write_text(f"{DIGEST}  {bundle_name(VERSION, 'linux', 'amd64')}\n",
                                  encoding="ascii")
        self.repository = "ThomasCrouzet/icloud-mcp"
        self.tag = f"v{VERSION}"

    def write_sidecars(self):
        for suffix in (".pem", ".sig"):
            Path(f"{self.checksums}{suffix}").write_text("sidecar\n", encoding="ascii")

    def fake_cosign(self, temporary, exit_code=0):
        binary = Path(temporary) / "cosign"
        binary.write_text(
            "#!/bin/sh\n"
            "printf '%s\\n' \"$@\" > \"$COSIGN_ARGS_FILE\"\n"
            f"exit {exit_code}\n",
            encoding="ascii",
        )
        binary.chmod(0o755)
        return str(Path(temporary))

    def test_missing_sidecar_is_rejected(self):
        with self.assertRaises(check_release.MetadataError) as raised:
            check_release.cosign_verify(self.checksums, self.repository, self.tag, "cosign")
        self.assertIn("missing cosign sidecar", str(raised.exception))

    def test_cosign_failure_is_rejected(self):
        self.write_sidecars()
        with tempfile.TemporaryDirectory() as temporary:
            path = self.fake_cosign(temporary, exit_code=1)
            with self.assertRaises(check_release.MetadataError) as raised:
                check_release.cosign_verify(
                    self.checksums, self.repository, self.tag, f"{path}/cosign"
                )
        self.assertIn("valid cosign signature", str(raised.exception))

    def test_cosign_success_uses_the_release_identity(self):
        self.write_sidecars()
        arguments = self.root / "args.txt"
        with tempfile.TemporaryDirectory() as temporary:
            path = self.fake_cosign(temporary)
            with mock.patch.dict(os.environ, {
                "PATH": path, "COSIGN_ARGS_FILE": str(arguments),
            }):
                check_release.verify_published_checksums(
                    self.directory, self.repository, self.tag, require_cosign=True
                )
        recorded = arguments.read_text(encoding="utf-8").splitlines()
        identity = (
            f"https://github.com/{self.repository}/.github/workflows/"
            f"ci.yml@refs/tags/{self.tag}"
        )
        self.assertEqual(recorded[0], "verify-blob")
        self.assertIn(identity, recorded)
        self.assertIn("https://token.actions.githubusercontent.com", recorded)
        self.assertEqual(recorded[-1], str(self.checksums))
        self.assertIn("--certificate", recorded)
        self.assertIn("--signature", recorded)

    def test_require_cosign_without_cosign_is_rejected(self):
        self.write_sidecars()
        empty = self.root / "empty-bin"
        empty.mkdir()
        with mock.patch.dict(os.environ, {"PATH": str(empty)}):
            with self.assertRaises(check_release.MetadataError) as raised:
                check_release.verify_published_checksums(
                    self.directory, self.repository, self.tag, require_cosign=True
                )
        self.assertIn("cosign is required", str(raised.exception))

    def test_local_run_without_cosign_warns_and_continues(self):
        self.write_sidecars()
        empty = self.root / "empty-bin"
        empty.mkdir()
        stdout = io.StringIO()
        with mock.patch.dict(os.environ, {"PATH": str(empty)}):
            with mock.patch("sys.stdout", stdout):
                check_release.verify_published_checksums(
                    self.directory, self.repository, self.tag, require_cosign=False
                )
        self.assertIn("trusted over HTTPS only", stdout.getvalue())

    def test_checksums_directory_must_hold_one_file(self):
        self.write_sidecars()
        (self.directory / f"icloud-mcp-v{VERSION}-other-checksums.txt").write_text(
            f"{DIGEST}  {bundle_name(VERSION, 'linux', 'amd64')}\n", encoding="ascii"
        )
        with self.assertRaises(check_release.MetadataError) as raised:
            check_release.verify_published_checksums(
                self.directory, self.repository, self.tag, require_cosign=False
            )
        self.assertIn("exactly one checksums file", str(raised.exception))

    def test_registry_download_directory_is_removed(self):
        server = {"name": NAME, "version": VERSION, "packages": [package_entry()]}
        created = self.root / "download"
        created.mkdir()
        arguments = mock.Mock(
            root=self.root, name=NAME, server="", registry="", signed_platform=["linux/amd64"],
            checksums_dir="", require_cosign=False,
        )
        with mock.patch.object(check_release, "validate_metadata", return_value=(server, "")), \
                mock.patch.object(check_release, "validate_registry", return_value=VERSION), \
                mock.patch.object(
                    check_release, "download_published_checksums", return_value=created
                ) as download, \
                mock.patch.object(check_release, "verify_published_checksums"):
            check_release.command_registry(arguments)
        download.assert_called_once()
        self.assertFalse(created.exists())

    def test_selected_identifier_follows_the_named_platform(self):
        server = {
            "packages": [
                package_entry(os_name="linux", arch="amd64"),
                package_entry(os_name="windows", arch="amd64"),
            ]
        }
        self.assertEqual(
            check_release.selected_identifier(server, ["windows/amd64"]),
            package_entry(os_name="windows", arch="amd64")["identifier"],
        )
        with self.assertRaises(check_release.MetadataError) as raised:
            check_release.selected_identifier(server, ["darwin/arm64"])
        self.assertIn("no package for the signed platform", str(raised.exception))
        with self.assertRaises(check_release.MetadataError) as raised:
            check_release.selected_identifier(server, ["amd64"])
        self.assertIn("must be os/arch", str(raised.exception))


HELPER_TREE = {
    helper_bundle.EXECUTABLE: (b"program bytes", 0o755),
    helper_bundle.INFO_PLIST: (b"<plist/>", 0o644),
    helper_bundle.SIGNATURE: (b"<resources/>", 0o644),
    helper_bundle.TICKET: (b"ticket", 0o644),
}


def add_helper_to_bundle(path, tree):
    import stat as stat_module

    with zipfile.ZipFile(path, "a", compression=zipfile.ZIP_DEFLATED) as archive:
        for name, (data, mode) in tree.items():
            info = zipfile.ZipInfo(f"server/{name}")
            info.create_system = 3
            info.external_attr = (stat_module.S_IFREG | mode) << 16
            archive.writestr(info, data)


def add_helper_to_archive(path, tree):
    entries = []
    with tarfile.open(path, "r:gz") as archive:
        for member in archive.getmembers():
            entries.append((member, archive.extractfile(member).read()))
    with tarfile.open(path, "w:gz") as archive:
        for member, data in entries:
            archive.addfile(member, io.BytesIO(data))
        for name, (data, mode) in tree.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = mode
            archive.addfile(info, io.BytesIO(data))


class HelperPackageTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.dist = self.root / "dist"
        self.dist.mkdir()
        self.filename = bundle_name(VERSION, "darwin", "arm64")

    def tearDown(self):
        self.temp.cleanup()

    def prepare(self, bundle_tree=HELPER_TREE, archive_tree=HELPER_TREE):
        bundle = write_bundle(self.dist, self.filename, os_name="darwin", arch="arm64")
        archive = write_archive(self.dist, self.filename.replace(".mcpb", ".tar.gz"))
        if bundle_tree:
            add_helper_to_bundle(bundle, bundle_tree)
        if archive_tree:
            add_helper_to_archive(archive, archive_tree)
        write_release(
            self.root, packages=[package_entry(os_name="darwin", arch="arm64", digest=digest_of(bundle))]
        )

    def check(self, required=("darwin/arm64",)):
        return check_release.validate_packages_dir(
            self.root, "dist", require_helper=required
        )

    def test_matching_helper_trees_pass(self):
        self.prepare()
        self.assertEqual(len(self.check()), 1)

    def test_required_helper_missing_from_the_archive_fails(self):
        self.prepare(archive_tree=None)
        with self.assertRaisesRegex(check_release.MetadataError, "archive has no"):
            self.check()

    def test_required_helper_missing_from_the_bundle_fails(self):
        self.prepare(bundle_tree=None)
        with self.assertRaisesRegex(check_release.MetadataError, "bundle has no"):
            self.check()

    def test_optional_helper_may_be_absent_from_both(self):
        self.prepare(bundle_tree=None, archive_tree=None)
        self.assertEqual(len(self.check(required=())), 1)

    def test_helper_in_one_file_only_fails_even_when_optional(self):
        self.prepare(archive_tree=None)
        with self.assertRaisesRegex(check_release.MetadataError, "helper apps differ"):
            self.check(required=())

    def test_different_helper_bytes_fail(self):
        changed = dict(HELPER_TREE)
        changed[helper_bundle.EXECUTABLE] = (b"other program", 0o755)
        self.prepare(archive_tree=changed)
        with self.assertRaisesRegex(check_release.MetadataError, "helper apps differ"):
            self.check()

    def test_lost_executable_bit_in_the_bundle_fails(self):
        lost = dict(HELPER_TREE)
        lost[helper_bundle.EXECUTABLE] = (b"program bytes", 0o644)
        self.prepare(bundle_tree=lost)
        with self.assertRaisesRegex(check_release.MetadataError, "not valid"):
            self.check()

    def test_helper_platform_must_be_darwin(self):
        self.prepare()
        with self.assertRaisesRegex(check_release.MetadataError, "only a darwin platform"):
            self.check(required=("linux/amd64",))


GO_MOD = """module example.com/sample

go 1.26.0

require (
\texample.com/alpha v1.2.3
\texample.com/beta v0.4.0
)
"""


def sbom_document(module="example.com/sample", version="0.5.0", requirements=None,
                  bom_format="CycloneDX"):
    requirements = requirements if requirements is not None else {
        "example.com/alpha": "v1.2.3",
        "example.com/beta": "v0.4.0",
    }
    components = [
        {
            "type": "library",
            "bom-ref": f"pkg:golang/{name}@{release}?type=module",
            "name": name,
            "version": release,
            "scope": "required",
            "purl": f"pkg:golang/{name}@{release}",
        }
        for name, release in requirements.items()
    ]
    root_ref = f"pkg:golang/{module}@{version}?type=module"
    return {
        "bomFormat": bom_format,
        "specVersion": "1.6",
        "version": 1,
        "metadata": {
            "tools": [{"vendor": "CycloneDX", "name": "cyclonedx-gomod", "version": "v1.12.0"}],
            "component": {
                "type": "application",
                "name": module,
                "version": version,
                "purl": f"pkg:golang/{module}@{version}",
                "bom-ref": root_ref,
            },
        },
        "components": components,
        "dependencies": [
            {"ref": root_ref, "dependsOn": [entry["bom-ref"] for entry in components]}
        ],
    }


class SbomCheckTests(unittest.TestCase):
    """The release SBOM must exist, match the checksums, and cover the module."""

    TAG = "v0.5.0"

    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        (self.root / "go.mod").write_text(GO_MOD, encoding="utf-8")
        self.dist = self.root / "dist"
        self.dist.mkdir()
        self.name = f"icloud-mcp-{self.TAG}-sbom.cdx.json"
        self.checksums = self.dist / f"icloud-mcp-{self.TAG}-checksums.txt"

    def write(self, payload=None, listed=True, digest=None):
        document_payload = payload if payload is not None else sbom_document()
        target = self.dist / self.name
        target.write_text(json.dumps(document_payload, indent=2) + "\n", encoding="utf-8")
        lines = [f"{DIGEST}  icloud-mcp-{self.TAG}-linux-amd64.tar.gz\n"]
        if listed:
            lines.append(f"{digest or digest_of(target)}  {self.name}\n")
        self.checksums.write_text("".join(lines), encoding="ascii")
        return target

    def check(self):
        return check_release.main(
            ["--root", str(self.root), "sbom", "--dir", str(self.dist), "--tag", self.TAG]
        )

    def test_a_valid_sbom_passes(self):
        self.write()
        self.assertEqual(self.check(), 0)

    def test_a_missing_sbom_fails(self):
        self.write()
        (self.dist / self.name).unlink()
        self.assertEqual(self.check(), 1)

    def test_an_unlisted_sbom_fails(self):
        self.write(listed=False)
        self.assertEqual(self.check(), 1)

    def test_a_digest_mismatch_fails(self):
        self.write(digest="0" * 64)
        self.assertEqual(self.check(), 1)

    def test_another_version_fails(self):
        self.write(payload=sbom_document(version="0.4.0"))
        self.assertEqual(self.check(), 1)

    def test_another_format_fails(self):
        self.write(payload=sbom_document(bom_format="SPDX"))
        self.assertEqual(self.check(), 1)

    def test_a_missing_direct_dependency_fails(self):
        self.write(
            payload=sbom_document(requirements={"example.com/alpha": "v1.2.3"})
        )
        self.assertEqual(self.check(), 1)

    def test_a_requirement_with_another_version_fails(self):
        self.write(
            payload=sbom_document(
                requirements={"example.com/alpha": "v1.2.3", "example.com/beta": "v0.5.0"}
            )
        )
        self.assertEqual(self.check(), 1)

    def test_the_sbom_check_reads_the_tagged_file(self):
        self.assertEqual(
            check_release.main(
                ["--root", str(self.root), "sbom", "--dir", str(self.dist), "--tag", "v0.6.0"]
            ),
            1,
        )


if __name__ == "__main__":
    unittest.main()
