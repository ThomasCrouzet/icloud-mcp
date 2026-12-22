#!/usr/bin/env python3
"""Offline tests for scripts/mcpb.py. Run from the repository root:

    python3 -m unittest scripts/test_mcpb.py

The tests use synthetic executables and archives. They do not use the network.
"""

import contextlib
import io
import json
import os
import re
import stat
import sys
import tarfile
import tempfile
import unittest
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import mcpb  # noqa: E402

VERSION = "0.5.1"
CONFIG_SOURCE = Path(__file__).resolve().parent.parent / "internal" / "config" / "config.go"
# The three macOS helper domains, as the manifest setting and the constant that
# holds their environment variable in internal/config. The bundle must expose
# each switch, because the server refuses a helper capability without it.
HELPER_GATES = (
    ("enable_reminders", "enableRemindersEnvVar"),
    ("enable_drive", "enableDriveEnvVar"),
    ("enable_photos", "enablePhotosEnvVar"),
    ("enable_maps", "enableMapsEnvVar"),
    ("enable_music", "enableMusicEnvVar"),
)
HELPER_WORDS = ("Reminders", "Drive", "Photos")


def write_server(path, version=VERSION):
    data = {
        "$schema": "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
        "name": "io.github.ThomasCrouzet/icloud-mcp",
        "title": "icloud-mcp",
        "description": "iCloud Calendar, Contacts, Mail, plus Reminders, Drive, and Photos on macOS. Read-only by default.",
        "repository": {
            "url": "https://github.com/ThomasCrouzet/icloud-mcp",
            "source": "github",
        },
        "version": version,
    }
    path.write_text(json.dumps(data), encoding="utf-8")


def write_binary(path, version=VERSION):
    path.write_text(
        "#!/usr/bin/env python3\n"
        "import sys\n"
        "if sys.argv[1:] == ['-version']:\n"
        f"    print('v{version}')\n"
        "    raise SystemExit(0)\n"
        "raise SystemExit(2)\n",
        encoding="utf-8",
    )
    path.chmod(0o755)


def write_source(root, version=VERSION):
    source = root / "source"
    source.mkdir()
    write_binary(source / "icloud-mcp", version)
    (source / "LICENSE").write_text("MIT License\n", encoding="utf-8")
    (source / "THIRD_PARTY_NOTICES.md").write_text(
        "Third party notices.\n", encoding="utf-8"
    )
    return source


def write_zip(path, entries):
    with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        for name, data, mode in entries:
            info = zipfile.ZipInfo(name, date_time=mcpb.ZIP_TIMESTAMP)
            info.compress_type = zipfile.ZIP_DEFLATED
            info.create_system = 3
            info.external_attr = (stat.S_IFREG | mode) << 16
            archive.writestr(info, data)


def read_entries(path):
    with zipfile.ZipFile(path) as archive:
        return [
            (info.filename, archive.read(info.filename), (info.external_attr >> 16) & 0o777)
            for info in archive.infolist()
        ]


class BundleTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.server = self.root / "server.json"
        write_server(self.server)
        self.source = write_source(self.root)

    def tearDown(self):
        self.temp.cleanup()

    def build(self, source=None, target="linux/amd64", version=VERSION, output=None):
        output = output or self.root / mcpb.bundle_filename(version, *target.split("/"))
        return mcpb.build_bundle(
            source or self.source,
            target,
            version,
            self.server,
            output,
        )

    def test_build_and_verify_success(self):
        summary = self.build()
        self.assertEqual(summary["status"], "ok")
        verified = mcpb.verify_bundle(Path(summary["bundle"]), self.server)
        self.assertEqual(verified["status"], "ok")
        self.assertEqual(verified["version"], VERSION)
        self.assertEqual(verified["binaryVersion"], f"v{VERSION}")
        self.assertEqual(
            verified["entries"],
            [
                "LICENSE",
                "THIRD_PARTY_NOTICES.md",
                "manifest.json",
                "server/icloud-mcp",
            ],
        )
        with zipfile.ZipFile(summary["bundle"]) as archive:
            manifest = json.loads(archive.read("manifest.json"))
        self.assertEqual(manifest["manifest_version"], "0.4")
        self.assertEqual(manifest["server"]["type"], "binary")
        self.assertEqual(
            manifest["server"]["mcp_config"]["command"],
            "${__dirname}/server/icloud-mcp",
        )
        self.assertEqual(manifest["user_config"]["read_only"]["default"], "true")
        self.assertTrue(manifest["user_config"]["icloud_password"]["sensitive"])
        # Every product variable the manifest sets must have an owning setting,
        # so an operator can change it without editing the bundle.
        product_keys = {
            "ICLOUD_EMAIL",
            "ICLOUD_PASSWORD",
            "ICLOUD_MCP_READ_ONLY",
            "ICLOUD_MCP_PERMISSIONS",
            "ICLOUD_MCP_RESOURCE_SCOPES",
            "ICLOUD_MCP_DEFAULT_TZ",
            "ICLOUD_MCP_ENABLE_CONTACTS",
            "ICLOUD_MCP_ENABLE_MAIL",
            "ICLOUD_MAIL_ADDRESS",
            "ICLOUD_MAIL_FROM",
            "ICLOUD_MAIL_PASSWORD",
            "ICLOUD_MCP_ENABLE_MAIL_WRITE",
            "ICLOUD_MCP_ENABLE_MAIL_SEND",
            "ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS",
        }
        env = manifest["server"]["mcp_config"]["env"]
        self.assertEqual(set(env), product_keys)
        for name, reference in env.items():
            setting = reference.removeprefix("${user_config.").removesuffix("}")
            self.assertNotEqual(reference, setting, name)
            self.assertIn(setting, manifest["user_config"], name)
        self.assertEqual(
            env["ICLOUD_MAIL_FROM"], "${user_config.mail_from}"
        )
        self.assertFalse(manifest["user_config"]["mail_from"]["sensitive"])
        # Claude Desktop passes an unset setting without a default as the
        # literal "${user_config.<key>}" text, which the server rejects. Every
        # optional setting therefore needs a default; blank means unset.
        for key, option in manifest["user_config"].items():
            self.assertIn("default", option, key)
        for key in (
            "icloud_email",
            "icloud_password",
            "permissions",
            "resource_scopes",
            "mail_address",
            "mail_from",
            "mail_password",
            "smtp_allowed_recipients",
        ):
            self.assertEqual(manifest["user_config"][key]["default"], "", key)
        # #376: the server ignores ICLOUD_MCP_ENABLE_MAIL_WRITE and
        # ICLOUD_MCP_ENABLE_MAIL_SEND and warns when one is set. The settings
        # stay for installed bundles, but a default install leaves both unset.
        for key in ("enable_mail_write", "enable_mail_send"):
            option = manifest["user_config"][key]
            self.assertEqual(option["default"], "", key)
            self.assertTrue(option["title"].startswith("Deprecated:"), key)
            self.assertIn("Ignored", option["description"], key)
            self.assertIn("next major release", option["description"], key)

    def test_build_from_release_archive(self):
        archive = self.root / "release.tar.gz"
        with tarfile.open(archive, "w:gz") as handle:
            for name in ("icloud-mcp", "LICENSE", "THIRD_PARTY_NOTICES.md"):
                handle.add(self.source / name, arcname=name)
        summary = self.build(source=archive)
        self.assertEqual(mcpb.verify_bundle(Path(summary["bundle"]), self.server)["status"], "ok")

    def test_deterministic_rebuild(self):
        first = self.build(output=self.root / "first.mcpb")
        second = self.build(output=self.root / "second.mcpb")
        self.assertEqual(first["sha256"], second["sha256"])
        self.assertEqual(
            (self.root / "first.mcpb").read_bytes(),
            (self.root / "second.mcpb").read_bytes(),
        )

    def test_no_exec_skips_bundled_binary(self):
        source = self.source
        (source / "icloud-mcp").write_text(
            "#!/usr/bin/env python3\nraise SystemExit(7)\n", encoding="utf-8"
        )
        (source / "icloud-mcp").chmod(0o755)
        bundle = self.root / "no-exec.mcpb"
        mcpb.build_bundle(source, "linux/amd64", VERSION, self.server, bundle)
        with self.assertRaises(mcpb.BundleError):
            mcpb.verify_bundle(bundle, self.server)
        summary = mcpb.verify_bundle(bundle, self.server, execute=False)
        self.assertEqual(summary["binaryVersion"], "not-run")
        self.assertEqual(summary["status"], "ok")

    def test_version_mismatch_fails(self):
        self.build()
        other = self.root / "other.json"
        write_server(other, "0.5.2")
        bundle = self.root / mcpb.bundle_filename(VERSION, "linux", "amd64")
        with self.assertRaises(mcpb.BundleError):
            mcpb.verify_bundle(bundle, other)
        with self.assertRaises(mcpb.BundleError):
            self.build(version="0.5.2", output=self.root / "bad.mcpb")

    def test_missing_binary_fails(self):
        (self.source / "icloud-mcp").unlink()
        with self.assertRaises(mcpb.BundleError):
            self.build(output=self.root / "bad.mcpb")

    def test_unsupported_target_fails(self):
        with self.assertRaises(mcpb.BundleError):
            self.build(target="linux/386", output=self.root / "bad.mcpb")

    def test_windows_target_is_refused(self):
        # Windows is a compile check only, so no flag may produce a bundle.
        with self.assertRaises(mcpb.BundleError) as raised:
            self.build(target="windows/amd64", output=self.root / "bad.mcpb")
        self.assertIn("unsupported target", str(raised.exception))

    def test_the_windows_override_flag_is_gone(self):
        parser = mcpb.build_parser()
        with contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit):
                parser.parse_args(
                    [
                        "manifest",
                        "--target",
                        "linux/amd64",
                        "--allow-untested-windows",
                    ]
                )

    def test_absolute_path_entry_is_rejected(self):
        source = self.build(output=self.root / "good.mcpb")
        entries = []
        for name, data, mode in read_entries(source["bundle"]):
            if name == "server/icloud-mcp":
                name = "/server/icloud-mcp"
            entries.append((name, data, mode))
        write_zip(self.root / "absolute.mcpb", entries)
        with self.assertRaises(mcpb.BundleError):
            mcpb.verify_bundle(self.root / "absolute.mcpb", self.server)

        entries = []
        for name, data, mode in read_entries(source["bundle"]):
            if name == "server/icloud-mcp":
                name = "../server/icloud-mcp"
            entries.append((name, data, mode))
        write_zip(self.root / "traversal.mcpb", entries)
        with self.assertRaises(mcpb.BundleError):
            mcpb.verify_bundle(self.root / "traversal.mcpb", self.server)

    def test_archive_traversal_is_rejected(self):
        archive = self.root / "evil.tar.gz"
        payload = self.root / "payload"
        payload.write_bytes(b"x")
        with tarfile.open(archive, "w:gz") as handle:
            info = tarfile.TarInfo("../evil")
            info.size = 1
            with payload.open("rb") as source:
                handle.addfile(info, source)
        with self.assertRaises(mcpb.BundleError):
            self.build(source=archive, output=self.root / "bad.mcpb")

    def test_manifest_absolute_path_is_rejected(self):
        source = self.build(output=self.root / "good.mcpb")
        entries = []
        for name, data, mode in read_entries(source["bundle"]):
            if name == "manifest.json":
                manifest = json.loads(data)
                manifest["homepage"] = "file:///home/user/private"
                data = json.dumps(manifest).encode("utf-8")
            entries.append((name, data, mode))
        write_zip(self.root / "absolute-manifest.mcpb", entries)
        with self.assertRaises(mcpb.BundleError):
            mcpb.verify_bundle(self.root / "absolute-manifest.mcpb", self.server)

    def test_optional_setting_without_default_is_rejected(self):
        source = self.build(output=self.root / "good.mcpb")
        entries = []
        for name, data, mode in read_entries(source["bundle"]):
            if name == "manifest.json":
                manifest = json.loads(data)
                manifest["user_config"]["resource_scopes"].pop("default", None)
                data = json.dumps(manifest).encode("utf-8")
            entries.append((name, data, mode))
        write_zip(self.root / "no-default.mcpb", entries)
        with self.assertRaisesRegex(
            mcpb.BundleError, "resource_scopes must have a default"
        ):
            mcpb.verify_bundle(self.root / "no-default.mcpb", self.server)

    def test_credential_like_value_is_rejected(self):
        source = self.build(output=self.root / "good.mcpb")
        entries = []
        for name, data, mode in read_entries(source["bundle"]):
            if name == "manifest.json":
                manifest = json.loads(data)
                manifest["description"] = "password=abcd1234efgh"  # gitleaks:allow
                data = json.dumps(manifest).encode("utf-8")
            entries.append((name, data, mode))
        write_zip(self.root / "credential.mcpb", entries)
        with self.assertRaises(mcpb.BundleError):
            mcpb.verify_bundle(self.root / "credential.mcpb", self.server)

    def test_non_executable_entry_is_rejected(self):
        source = self.build(output=self.root / "good.mcpb")
        entries = []
        for name, data, mode in read_entries(source["bundle"]):
            if name == "server/icloud-mcp":
                mode = 0o644
            entries.append((name, data, mode))
        write_zip(self.root / "not-executable.mcpb", entries)
        with self.assertRaises(mcpb.BundleError):
            mcpb.verify_bundle(self.root / "not-executable.mcpb", self.server)

    def test_manifest_command_is_stable(self):
        manifest = mcpb.manifest_for("darwin/arm64", f"v{VERSION}")
        self.assertEqual(manifest["compatibility"]["platforms"], ["darwin"])
        self.assertEqual(manifest["server"]["entry_point"], "server/icloud-mcp")
        self.assertEqual(manifest["version"], VERSION)
        self.assertNotIn("/Users/", json.dumps(manifest))


def gate_variables():
    """Read the three gate names from the loader that validates them."""
    text = CONFIG_SOURCE.read_text(encoding="utf-8")
    names = {}
    for setting, constant in HELPER_GATES:
        match = re.search(rf'^\s*{constant}\s*=\s*"([A-Z0-9_]+)"', text, re.MULTILINE)
        if match is None:
            raise AssertionError(f"{constant} is absent from {CONFIG_SOURCE}")
        names[setting] = match.group(1)
    return names


class HelperGateTests(unittest.TestCase):
    """A darwin bundle must offer the three helper switches, others must not."""

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.server = self.root / "server.json"
        write_server(self.server)
        self.source = write_source(self.root)

    def tearDown(self):
        self.temp.cleanup()

    def bundle(self, target="darwin/arm64"):
        output = self.root / f"gates-{target.replace('/', '-')}.mcpb"
        return mcpb.build_bundle(self.source, target, VERSION, self.server, output)["bundle"]

    def mutate(self, bundle, change):
        entries = []
        for name, data, mode in read_entries(bundle):
            if name == "manifest.json":
                manifest = json.loads(data)
                change(manifest)
                data = mcpb.manifest_bytes(manifest)
            entries.append((name, data, mode))
        path = self.root / "mutated.mcpb"
        write_zip(path, entries)
        return path

    def test_darwin_manifest_exposes_the_gates_the_server_reads(self):
        variables = gate_variables()
        self.assertEqual(
            sorted(variables.values()),
            [
                "ICLOUD_MCP_ENABLE_DRIVE",
                "ICLOUD_MCP_ENABLE_MAPS",
                "ICLOUD_MCP_ENABLE_MUSIC",
                "ICLOUD_MCP_ENABLE_PHOTOS",
                "ICLOUD_MCP_ENABLE_REMINDERS",
            ],
        )
        manifest = mcpb.manifest_for("darwin/arm64", f"v{VERSION}")
        env = manifest["server"]["mcp_config"]["env"]
        for setting, variable in variables.items():
            self.assertEqual(env.get(variable), "${user_config.%s}" % setting, variable)
            option = manifest["user_config"][setting]
            self.assertEqual(option["type"], "string", setting)
            self.assertEqual(option["default"], "false", setting)
            self.assertTrue(option["title"].strip(), setting)
            self.assertTrue(option["description"].strip(), setting)
            self.assertFalse(option["sensitive"], setting)

    def test_non_darwin_manifests_offer_no_helper_domain(self):
        variables = gate_variables()
        for target in ("linux/amd64", "linux/arm64"):
            with self.subTest(target=target):
                manifest = mcpb.manifest_for(target, f"v{VERSION}")
                env = manifest["server"]["mcp_config"]["env"]
                text = mcpb.manifest_bytes(manifest).decode("utf-8")
                for setting, variable in variables.items():
                    self.assertNotIn(variable, env, variable)
                    self.assertNotIn(setting, manifest["user_config"], setting)
                for word in HELPER_WORDS:
                    self.assertNotIn(word, manifest["description"], word)
                    self.assertNotIn(word.lower(), manifest["keywords"], word)
                self.assertNotIn("helper", text.lower())

    def test_darwin_description_names_the_helper_domains(self):
        manifest = mcpb.manifest_for("darwin/arm64", f"v{VERSION}")
        for word in HELPER_WORDS:
            self.assertIn(word, manifest["description"], word)
        self.assertIn("helper authorize", manifest["long_description"])

    def test_darwin_long_description_names_the_maps_effect(self):
        # Maps is the one domain that sends data to Apple, so the bundle page
        # says so next to its switch. The short listing text stays unchanged.
        manifest = mcpb.manifest_for("darwin/arm64", f"v{VERSION}")
        self.assertIn("Maps", manifest["long_description"])
        self.assertIn("sends", manifest["long_description"])
        option = manifest["user_config"]["enable_maps"]
        self.assertIn("Apple", option["description"])
        self.assertEqual(str(option.get("default")).lower(), "false")

    def test_verify_requires_each_gate_on_darwin(self):
        bundle = self.bundle()
        self.assertEqual(
            mcpb.verify_bundle(Path(bundle), self.server, execute=False)["status"], "ok"
        )
        for setting, variable in gate_variables().items():
            with self.subTest(setting=setting):
                stripped = self.mutate(
                    bundle, lambda manifest, s=setting, v=variable: manifest[
                        "server"
                    ]["mcp_config"]["env"].pop(v)
                )
                with self.assertRaisesRegex(mcpb.BundleError, variable):
                    mcpb.verify_bundle(stripped, self.server, execute=False)

    def test_verify_rejects_a_gate_outside_darwin(self):
        bundle = self.bundle("linux/amd64")
        setting, variable = next(iter(gate_variables().items()))

        def add(manifest):
            manifest["server"]["mcp_config"]["env"][variable] = (
                "${user_config.%s}" % setting
            )
            manifest["user_config"][setting] = {
                "type": "string",
                "title": "Enable Reminders",
                "description": "Not for this platform.",
                "required": False,
                "default": "false",
                "sensitive": False,
            }

        with self.assertRaisesRegex(mcpb.BundleError, variable):
            mcpb.verify_bundle(self.mutate(bundle, add), self.server, execute=False)

    def test_verify_rejects_a_helper_promise_outside_darwin(self):
        bundle = self.bundle("linux/amd64")
        mutated = self.mutate(
            bundle,
            lambda manifest: manifest.update(
                description=(
                    "iCloud Calendar, Contacts, and Mail, plus Reminders on macOS. "
                    "Read-only by default."
                )
            ),
        )
        with self.assertRaisesRegex(mcpb.BundleError, "Reminders"):
            mcpb.verify_bundle(mutated, self.server, execute=False)


HELPER = "IcloudMcpHelper.app"
HELPER_FILES = {
    f"{HELPER}/Contents/MacOS/icloud-mcp-helper": (b"\xcf\xfa\xed\xfe program", 0o755),
    f"{HELPER}/Contents/Info.plist": (b"<plist/>", 0o644),
    f"{HELPER}/Contents/_CodeSignature/CodeResources": (b"<resources/>", 0o644),
    f"{HELPER}/Contents/CodeResources": (b"ticket", 0o644),
}


def add_helper(source, files=None):
    for name, (data, mode) in (files or HELPER_FILES).items():
        path = source / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        path.chmod(mode)


def write_helper_archive(root, source, name="release.tar.gz"):
    archive = root / name
    with tarfile.open(archive, "w:gz") as handle:
        for entry in ("icloud-mcp", HELPER, "LICENSE", "THIRD_PARTY_NOTICES.md"):
            path = source / entry
            if path.exists():
                handle.add(path, arcname=entry)
    return archive


class HelperBundleTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.server = self.root / "server.json"
        write_server(self.server)
        self.source = write_source(self.root)
        add_helper(self.source)
        self.archive = write_helper_archive(self.root, self.source)

    def tearDown(self):
        self.temp.cleanup()

    def build(self, source=None, target="darwin/arm64", **options):
        output = self.root / f"bundle-{target.replace('/', '-')}.mcpb"
        return mcpb.build_bundle(
            source or self.archive, target, VERSION, self.server, output, **options
        )

    def test_darwin_bundle_carries_the_helper_with_its_modes(self):
        summary = self.build(require_helper=True)
        self.assertTrue(summary["helper"])
        entries = {name: (data, mode) for name, data, mode in read_entries(summary["bundle"])}
        for name, (data, mode) in HELPER_FILES.items():
            stored = entries[f"server/{name}"]
            self.assertEqual(stored[0], data, name)
            self.assertEqual(stored[1], mode, name)
        self.assertEqual(entries["server/icloud-mcp"][1], 0o755)
        verified = mcpb.verify_bundle(
            Path(summary["bundle"]), self.server, execute=False, require_helper=True
        )
        self.assertTrue(verified["helper"])
        self.assertIn(f"server/{HELPER}/Contents/Info.plist", verified["entries"])

    def test_helper_survives_a_directory_source_too(self):
        summary = self.build(source=self.source, require_helper=True)
        self.assertTrue(summary["helper"])

    def test_bundle_with_helper_is_deterministic(self):
        first = self.build()
        again = self.root / "again.mcpb"
        second = mcpb.build_bundle(self.archive, "darwin/arm64", VERSION, self.server, again)
        self.assertEqual(first["sha256"], second["sha256"])

    def test_required_helper_missing_fails(self):
        bare = self.root / "bare"
        bare.mkdir()
        write_binary(bare / "icloud-mcp")
        (bare / "LICENSE").write_text("MIT License\n", encoding="utf-8")
        (bare / "THIRD_PARTY_NOTICES.md").write_text("Notices.\n", encoding="utf-8")
        archive = write_helper_archive(self.root, bare, "bare.tar.gz")
        with self.assertRaisesRegex(mcpb.BundleError, "no IcloudMcpHelper.app"):
            self.build(source=archive, require_helper=True)
        self.assertFalse(self.build(source=archive)["helper"])

    def test_linux_bundle_rejects_the_helper(self):
        with self.assertRaisesRegex(mcpb.BundleError, "only a darwin bundle"):
            self.build(target="linux/amd64")

    def test_incomplete_helper_source_is_rejected(self):
        broken = self.root / "broken"
        broken.mkdir()
        write_binary(broken / "icloud-mcp")
        (broken / "LICENSE").write_text("MIT License\n", encoding="utf-8")
        (broken / "THIRD_PARTY_NOTICES.md").write_text("Notices.\n", encoding="utf-8")
        add_helper(broken, {k: v for k, v in HELPER_FILES.items() if "CodeResources" not in k})
        archive = write_helper_archive(self.root, broken, "broken.tar.gz")
        with self.assertRaisesRegex(mcpb.BundleError, "helper app is not valid"):
            self.build(source=archive)

    def test_verify_rejects_a_helper_program_without_the_exec_bit(self):
        entries = []
        for name, data, mode in read_entries(self.build()["bundle"]):
            if name.endswith("Contents/MacOS/icloud-mcp-helper"):
                mode = 0o644
            entries.append((name, data, mode))
        broken = self.root / "broken.mcpb"
        write_zip(broken, entries)
        with self.assertRaisesRegex(mcpb.BundleError, "not executable"):
            mcpb.verify_bundle(broken, self.server, execute=False)

    def test_verify_rejects_a_helper_in_a_linux_bundle(self):
        entries = read_entries(self.build()["bundle"])
        # A Linux manifest carries no helper switch, so the platform change
        # alone must not be the reason this bundle is rejected.
        manifest = mcpb.manifest_for("linux/amd64", f"v{VERSION}")
        entries = [
            (n, mcpb.manifest_bytes(manifest) if n == "manifest.json" else d, m)
            for n, d, m in entries
        ]
        broken = self.root / "linux.mcpb"
        write_zip(broken, entries)
        with self.assertRaisesRegex(mcpb.BundleError, "only a darwin bundle"):
            mcpb.verify_bundle(broken, self.server, execute=False)

    def test_verify_require_helper_fails_without_it(self):
        entries = [
            entry
            for entry in read_entries(self.build()["bundle"])
            if f"server/{HELPER}/" not in entry[0]
        ]
        bare = self.root / "bare.mcpb"
        write_zip(bare, entries)
        self.assertFalse(mcpb.verify_bundle(bare, self.server, execute=False)["helper"])
        with self.assertRaisesRegex(mcpb.BundleError, "no IcloudMcpHelper.app"):
            mcpb.verify_bundle(bare, self.server, execute=False, require_helper=True)


if __name__ == "__main__":
    unittest.main()
