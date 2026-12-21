import hashlib
import json
import os
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts" / "verify_release_candidates.py"
REPO = "owner/repo"
TAG = "v9.9.9"

# A stand-in for the gh command. It answers the release list from a fixture
# directory, records every call, and fails when the fixture asks for it. Any
# other command (release create, workflow run) only records the call, so a test
# sees whether a step reached it.
FAKE_GH = r'''#!/usr/bin/env python3
import json, os, sys
state = os.environ["FAKE_GH_DIR"]
args = sys.argv[1:]
with open(os.path.join(state, "calls.log"), "a", encoding="utf-8") as log:
    log.write(json.dumps(args) + "\n")
if args[:1] == ["api"]:
    mode = open(os.path.join(state, "mode")).read().strip()
    if mode == "error":
        sys.stderr.write("gh: HTTP 502 (fake server error)\n")
        sys.exit(1)
    if mode == "garbage":
        sys.stdout.write("<html>not json</html>")
        sys.exit(0)
    page = int(args[1].rsplit("page=", 1)[1])
    pages = json.load(open(os.path.join(state, "pages.json")))
    sys.stdout.write(json.dumps(pages[page - 1] if page <= len(pages) else []))
    sys.exit(0)
sys.exit(0)
'''


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def candidate_names(tag=TAG):
    return [
        f"icloud-mcp-{tag}-linux-amd64.tar.gz",
        f"icloud-mcp-{tag}-linux-arm64.tar.gz",
        f"icloud-mcp-{tag}-darwin-arm64.tar.gz",
        f"icloud-mcp-{tag}-linux-amd64.mcpb",
        f"icloud-mcp-{tag}-linux-arm64.mcpb",
        f"icloud-mcp-{tag}-darwin-arm64.mcpb",
        f"icloud-mcp-{tag}-checksums.txt",
        f"icloud-mcp-{tag}-sbom.cdx.json",
    ]


def write_dist(directory, tag=TAG):
    """Write the 8 candidate files and the 16 signature files. Return their paths."""
    directory.mkdir(parents=True, exist_ok=True)
    paths = []
    for name in candidate_names(tag):
        (directory / name).write_bytes(b"candidate " + name.encode("ascii"))
        paths.append(directory / name)
    for name in candidate_names(tag):
        for suffix in (".sig", ".pem"):
            path = directory / (name + suffix)
            path.write_bytes(b"second run " + path.name.encode("ascii"))
            paths.append(path)
    return paths


def release_for(paths, tag=TAG, draft=False):
    """The release object that a first run left behind.

    The candidate bytes are equal. The signatures and certificates of the
    first run have other bytes than those of a second run.
    """
    assets = []
    for path in paths:
        if path.suffix in (".sig", ".pem"):
            digest = sha256(b"first run " + path.name.encode("ascii"))
        else:
            digest = sha256(path.read_bytes())
        assets.append({"name": path.name, "digest": f"sha256:{digest}", "state": "uploaded"})
    return {"tag_name": tag, "draft": draft, "assets": assets}


class FakeGh:
    """A temporary directory with a gh stand-in first on PATH."""

    def __init__(self, releases=None, mode="ok", pages=None):
        self.directory = tempfile.TemporaryDirectory()
        self.state = Path(self.directory.name)
        self.bin = self.state / "bin"
        self.bin.mkdir()
        gh = self.bin / "gh"
        gh.write_text(FAKE_GH, encoding="utf-8")
        gh.chmod(gh.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)
        (self.state / "mode").write_text(mode, encoding="utf-8")
        if pages is None:
            pages = [releases or []]
        (self.state / "pages.json").write_text(json.dumps(pages), encoding="utf-8")

    def env(self, **extra):
        env = dict(os.environ)
        env["PATH"] = f"{self.bin}{os.pathsep}{env['PATH']}"
        env["FAKE_GH_DIR"] = str(self.state)
        env["GITHUB_REPOSITORY"] = REPO
        env.update(extra)
        return env

    def calls(self):
        log = self.state / "calls.log"
        if not log.exists():
            return []
        return [json.loads(line) for line in log.read_text(encoding="utf-8").splitlines()]

    def cleanup(self):
        self.directory.cleanup()


class VerifyReleaseCandidatesTest(unittest.TestCase):
    def test_selftest_rejects_altered_and_missing_candidates(self):
        result = subprocess.run(
            [sys.executable, str(SCRIPT), "selftest"],
            cwd=ROOT, capture_output=True, text=True, timeout=60,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("self-test passed", result.stdout)


class ReleaseStateTest(unittest.TestCase):
    """The release-state command against a fake gh.

    The command prints `create` or `skip` and exits 0, or it exits 1 with a
    message. It never prints `create` when the release API failed.
    """

    def setUp(self):
        self.work = tempfile.TemporaryDirectory()
        self.addCleanup(self.work.cleanup)
        self.paths = write_dist(Path(self.work.name) / "dist")

    def fake(self, **kwargs):
        fake = FakeGh(**kwargs)
        self.addCleanup(fake.cleanup)
        return fake

    def run_state(self, fake, paths=None, script=SCRIPT):
        paths = self.paths if paths is None else paths
        return subprocess.run(
            [sys.executable, str(script), "release-state", "--repo", REPO, "--tag", TAG,
             *[str(path) for path in paths]],
            capture_output=True, text=True, timeout=60, env=fake.env(),
        )

    def assertStops(self, result, *fragments):
        self.assertEqual(result.returncode, 1, (result.stdout, result.stderr))
        self.assertEqual(result.stdout.strip(), "", "a stop must not print a state")
        for fragment in fragments:
            self.assertIn(fragment, result.stderr)

    def assertState(self, result, state):
        self.assertEqual((result.returncode, result.stdout.strip()), (0, state), result.stderr)

    def test_an_absent_release_creates(self):
        self.assertState(self.run_state(self.fake(releases=[])), "create")

    def test_other_tags_do_not_count(self):
        other = release_for(self.paths, tag="v9.9.90")
        fake = self.fake(releases=[other, {"tag_name": "v9.9.8", "draft": False, "assets": []}])
        self.assertState(self.run_state(fake), "create")

    def test_equal_assets_skip_although_the_signatures_differ(self):
        # The second run signs again. A keyless signature and its certificate
        # change on every run, so only their names can be equal.
        fake = self.fake(releases=[release_for(self.paths)])
        self.assertState(self.run_state(fake), "skip")

    def test_the_release_on_a_later_page_is_found(self):
        filler = [{"tag_name": f"v1.0.{n}", "draft": False, "assets": []} for n in range(100)]
        fake = self.fake(pages=[filler, [release_for(self.paths)]])
        self.assertState(self.run_state(fake), "skip")

    def test_one_changed_asset_stops(self):
        release = release_for(self.paths)
        victim = f"icloud-mcp-{TAG}-darwin-arm64.tar.gz"
        for asset in release["assets"]:
            if asset["name"] == victim:
                asset["digest"] = "sha256:" + "0" * 64
        result = self.run_state(self.fake(releases=[release]))
        self.assertStops(result, victim, "changed", "before any upload")

    def test_one_missing_asset_stops(self):
        release = release_for(self.paths)
        victim = f"icloud-mcp-{TAG}-sbom.cdx.json"
        release["assets"] = [a for a in release["assets"] if a["name"] != victim]
        result = self.run_state(self.fake(releases=[release]))
        self.assertStops(result, victim, "missing")

    def test_a_missing_signature_stops(self):
        release = release_for(self.paths)
        victim = f"icloud-mcp-{TAG}-checksums.txt.pem"
        release["assets"] = [a for a in release["assets"] if a["name"] != victim]
        result = self.run_state(self.fake(releases=[release]))
        self.assertStops(result, victim, "missing")

    def test_one_extra_asset_stops(self):
        release = release_for(self.paths)
        release["assets"].append(
            {"name": "stray.txt", "digest": "sha256:" + "1" * 64, "state": "uploaded"}
        )
        result = self.run_state(self.fake(releases=[release]))
        self.assertStops(result, "stray.txt", "extra")

    def test_a_repeated_asset_name_stops_in_both_orders(self):
        # A name that the release lists twice must not read as equal because
        # the last entry wins. The wrong entry stops the job in either order.
        name = f"icloud-mcp-{TAG}-checksums.txt"
        for position in ("first", "last"):
            with self.subTest(wrong_entry=position):
                release = release_for(self.paths)
                wrong = {"name": name, "digest": "sha256:" + "0" * 64, "state": "uploaded"}
                if position == "first":
                    release["assets"].insert(0, wrong)
                else:
                    release["assets"].append(wrong)
                result = self.run_state(self.fake(releases=[release]))
                self.assertStops(result, name, "listed twice", "before any upload")

    def test_a_repeated_asset_name_with_equal_entries_stops(self):
        release = release_for(self.paths)
        release["assets"].append(dict(release["assets"][0]))
        result = self.run_state(self.fake(releases=[release]))
        self.assertStops(result, release["assets"][0]["name"], "listed twice")

    def test_an_asset_without_a_digest_stops(self):
        release = release_for(self.paths)
        release["assets"][0]["digest"] = None
        result = self.run_state(self.fake(releases=[release]))
        self.assertStops(result, release["assets"][0]["name"], "digest")

    def test_an_asset_that_is_not_uploaded_stops(self):
        release = release_for(self.paths)
        release["assets"][-1]["state"] = "open"
        result = self.run_state(self.fake(releases=[release]))
        self.assertStops(result, release["assets"][-1]["name"], "not fully uploaded")

    def test_a_draft_stops(self):
        # gh release create uploads to a draft first. A failed upload leaves
        # that draft, and a second create would add a second release.
        result = self.run_state(self.fake(releases=[release_for(self.paths, draft=True)]))
        self.assertStops(result, "draft", TAG)

    def test_two_releases_of_one_tag_stop(self):
        release = release_for(self.paths)
        result = self.run_state(self.fake(releases=[release, release]))
        self.assertStops(result, "more than one")

    def test_an_api_error_never_creates(self):
        result = self.run_state(self.fake(mode="error"))
        self.assertStops(result, "could not read", "HTTP 502")

    def test_an_unreadable_answer_never_creates(self):
        result = self.run_state(self.fake(mode="garbage"))
        self.assertStops(result, "could not read")

    def test_an_answer_of_the_wrong_shape_never_creates(self):
        result = self.run_state(self.fake(pages=[{"message": "Not Found"}]))
        self.assertStops(result, "could not read")

    def test_a_missing_local_file_stops_before_any_call(self):
        fake = self.fake(releases=[])
        result = self.run_state(fake, paths=[*self.paths, Path(self.work.name) / "absent.tar.gz"])
        self.assertStops(result, "absent.tar.gz")
        self.assertEqual(fake.calls(), [])

    def test_the_command_only_reads(self):
        fake = self.fake(releases=[release_for(self.paths)])
        self.run_state(fake)
        calls = fake.calls()
        self.assertTrue(calls)
        for call in calls:
            self.assertEqual(call[0], "api", call)
            for flag in ("-X", "--method", "-f", "-F", "--field", "--raw-field", "--input"):
                self.assertNotIn(flag, call)

    def test_a_script_that_reads_an_error_as_an_absent_release_is_caught(self):
        # The harness must see the failure that it guards against. This copy of
        # the script treats an API failure as an empty list, and the error case
        # must then print `create`.
        text = SCRIPT.read_text(encoding="utf-8")
        marker = 'raise SystemExit(f"could not read the releases of {repo}: {detail}")'
        self.assertIn(marker, text)
        copy = Path(self.work.name) / "mutated.py"
        copy.write_text(text.replace(marker, "return []  # " + marker, 1), encoding="utf-8")
        result = self.run_state(self.fake(mode="error"), script=copy)
        self.assertEqual(result.stdout.strip(), "create")


if __name__ == "__main__":
    unittest.main()
