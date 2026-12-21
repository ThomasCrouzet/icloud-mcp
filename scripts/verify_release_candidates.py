#!/usr/bin/env python3
"""Verify the exact release candidate bytes promoted to a GitHub Release.

The candidate job builds once, writes a digest manifest, and uploads the
directory. Native jobs and the publication job download that same artifact and
call this verifier. Any missing, extra, stale, or altered file fails closed.

The release-state command serves a second run of the release job. It reads the
GitHub Release of the tag and prints `create` when no release exists, or `skip`
when the release holds the candidate set. Every other state stops with a
message before any upload. A failed API call is not an absent release: the
command exits with an error and never prints `create`.

What a second run can reproduce. The job downloads the candidate artifact of
the same workflow run, so the archives, bundles, checksums file, and SBOM keep
their bytes: the command compares their names and SHA-256 digests. The job
signs again, and a keyless signature and its certificate change on every run,
so for those files the command compares the names only. The attestations are
not release assets. The Registry job checks the signatures again before it
publishes.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

TARGETS = ("linux/amd64", "linux/arm64", "darwin/arm64")
SIGNATURE_SUFFIXES = (".sig", ".pem")
RELEASE_PAGE_SIZE = 100
RELEASE_MAX_PAGES = 50
RELEASE_DIGEST = re.compile(r"^sha256:([0-9a-f]{64})$")
RECOVERY_DOC = "docs/testing.md, section \"Recover a partial release\""


def digest(path: Path) -> str:
    value = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1 << 20), b""):
            value.update(block)
    return value.hexdigest()


def expected_names(tag: str) -> set[str]:
    names = {f"icloud-mcp-{tag}-checksums.txt", sbom_name(tag)}
    for target in TARGETS:
        os_name, arch = target.split("/")
        names.add(f"icloud-mcp-{tag}-{os_name}-{arch}.tar.gz")
        names.add(f"icloud-mcp-{tag}-{os_name}-{arch}.mcpb")
    return names


def sbom_name(tag: str) -> str:
    return f"icloud-mcp-{tag}-sbom.cdx.json"


def collect(directory: Path, tag: str) -> dict[str, str]:
    if not directory.is_dir():
        raise SystemExit(f"candidate directory is missing: {directory}")
    found = {}
    for name in sorted(expected_names(tag)):
        path = directory / name
        if not path.is_file() or path.is_symlink():
            raise SystemExit(f"candidate file is missing or not regular: {name}")
        found[name] = digest(path)
    ignored = {"candidate-digests.txt"}
    for path in directory.iterdir():
        if path.name in ignored or path.name.startswith("native-digests-"):
            continue
        if path.name not in found:
            raise SystemExit(f"unexpected candidate file: {path.name}")
    checksums = parse_checksums((directory / f"icloud-mcp-{tag}-checksums.txt").read_text(encoding="ascii"))
    for name, value in found.items():
        if name.endswith("-checksums.txt"):
            continue
        if checksums.get(name) != value:
            raise SystemExit(f"checksums.txt disagrees for {name}")
    if set(checksums) != {name for name in found if not name.endswith("-checksums.txt")}:
        raise SystemExit("checksums.txt does not list exactly the candidate archives, bundles, and SBOM")
    return found


def parse_checksums(text: str) -> dict[str, str]:
    out = {}
    for line in text.splitlines():
        parts = line.split()
        if len(parts) != 2 or len(parts[0]) != 64:
            raise SystemExit(f"malformed checksum line: {line!r}")
        value, name = parts
        if name in out:
            raise SystemExit(f"duplicate checksum entry: {name}")
        int(value, 16)
        out[name] = value
    return out


def write_manifest(path: Path, digests: dict[str, str]) -> None:
    path.write_text("".join(f"{value}  {name}\n" for name, value in sorted(digests.items())), encoding="ascii")


def read_manifest(path: Path) -> dict[str, str]:
    if not path.is_file():
        raise SystemExit(f"digest manifest is missing: {path}")
    return parse_checksums(path.read_text(encoding="ascii"))


def verify(directory: Path, tag: str, manifest: Path) -> None:
    expected = read_manifest(manifest)
    actual = collect(directory, tag)
    if expected != actual:
        missing = sorted(set(expected) - set(actual))
        extra = sorted(set(actual) - set(expected))
        changed = sorted(name for name in set(expected) & set(actual) if expected[name] != actual[name])
        raise SystemExit(
            f"candidate digest mismatch: missing={missing} extra={extra} changed={changed}")


def list_releases(repo: str) -> list[dict]:
    """Return every release of the repository, drafts included.

    An answer that is not a list of objects is an error. The caller never sees
    an empty list for a failed call.
    """
    releases: list[dict] = []
    for page in range(1, RELEASE_MAX_PAGES + 1):
        endpoint = f"repos/{repo}/releases?per_page={RELEASE_PAGE_SIZE}&page={page}"
        try:
            result = subprocess.run(
                ["gh", "api", endpoint], capture_output=True, text=True, timeout=120)
        except (OSError, subprocess.SubprocessError) as exc:
            raise SystemExit(f"could not read the releases of {repo}: {exc}")
        if result.returncode != 0:
            detail = result.stderr.strip() or f"gh exited with {result.returncode}"
            raise SystemExit(f"could not read the releases of {repo}: {detail}")
        try:
            batch = json.loads(result.stdout)
        except ValueError as exc:
            raise SystemExit(f"could not read the releases of {repo}: answer is not JSON ({exc})")
        if not isinstance(batch, list) or not all(isinstance(item, dict) for item in batch):
            raise SystemExit(f"could not read the releases of {repo}: answer is not a list of releases")
        releases.extend(batch)
        if len(batch) < RELEASE_PAGE_SIZE:
            return releases
    raise SystemExit(f"could not read the releases of {repo}: more than {RELEASE_MAX_PAGES} pages")


def candidate_set(paths: list[Path]) -> dict[str, str | None]:
    """Map each file name to its digest, or to None for a signature file."""
    found: dict[str, str | None] = {}
    for path in paths:
        if not path.is_file() or path.is_symlink():
            raise SystemExit(f"candidate file is missing or not regular: {path}")
        if path.name in found:
            raise SystemExit(f"candidate name is listed twice: {path.name}")
        found[path.name] = None if path.name.endswith(SIGNATURE_SUFFIXES) else digest(path)
    if not found:
        raise SystemExit("no candidate file was given")
    return found


def release_state(repo: str, tag: str, paths: list[Path]) -> str:
    """Return `create` or `skip`. Stop with a message in every other case."""
    candidates = candidate_set(paths)
    matching = [item for item in list_releases(repo) if item.get("tag_name") == tag]
    if not matching:
        return "create"
    if len(matching) > 1:
        raise SystemExit(
            f"more than one release has the tag {tag}. No upload was made. Follow {RECOVERY_DOC}.")
    release = matching[0]
    if release.get("draft"):
        raise SystemExit(
            f"release {tag} exists as a draft, which a failed upload leaves behind. "
            f"The job stops before any upload. Follow {RECOVERY_DOC}.")
    published: dict[str, str | None] = {}
    problems = []
    for asset in release.get("assets") or []:
        name = asset.get("name")
        if not isinstance(name, str) or not name:
            raise SystemExit(f"release {tag} lists an asset without a name")
        if name in published:
            problems.append(f"asset {name} is listed twice")
        if asset.get("state") != "uploaded":
            problems.append(f"asset {name} is not fully uploaded")
        if name.endswith(SIGNATURE_SUFFIXES):
            published[name] = None
            continue
        match = RELEASE_DIGEST.match(str(asset.get("digest") or ""))
        if not match:
            problems.append(f"asset {name} has no usable digest on the release")
        published[name] = match.group(1) if match else None
    missing = sorted(set(candidates) - set(published))
    extra = sorted(set(published) - set(candidates))
    changed = sorted(
        name for name in set(candidates) & set(published)
        if candidates[name] is not None and candidates[name] != published[name])
    if problems or missing or extra or changed:
        raise SystemExit(
            f"release {tag} exists, but its assets differ from the candidates: "
            f"missing={missing} extra={extra} changed={changed} problems={problems}. "
            f"The job stops before any upload. Follow {RECOVERY_DOC}.")
    print(f"release {tag} already holds the candidate assets", file=sys.stderr)
    return "skip"


def selftest() -> None:
    tag = "v9.9.9"
    with tempfile.TemporaryDirectory() as temporary:
        root = Path(temporary)
        good = root / "good"
        good.mkdir()
        lines = []
        for name in sorted(expected_names(tag)):
            if name.endswith("-checksums.txt"):
                continue
            path = good / name
            path.write_bytes(f"synthetic {name}\n".encode("ascii"))
            lines.append(f"{digest(path)}  {name}\n")
        (good / f"icloud-mcp-{tag}-checksums.txt").write_text("".join(lines), encoding="ascii")
        digests = collect(good, tag)
        manifest = root / "candidate-digests.txt"
        write_manifest(manifest, digests)
        verify(good, tag, manifest)

        altered = root / "altered"
        shutil.copytree(good, altered)
        target = altered / f"icloud-mcp-{tag}-linux-amd64.tar.gz"
        target.write_bytes(target.read_bytes() + b"tamper")
        try:
            verify(altered, tag, manifest)
        except SystemExit:
            pass
        else:
            raise SystemExit("altered candidate passed verification")

        missing = root / "missing"
        shutil.copytree(good, missing)
        (missing / f"icloud-mcp-{tag}-darwin-arm64.mcpb").unlink()
        try:
            verify(missing, tag, manifest)
        except SystemExit:
            pass
        else:
            raise SystemExit("missing candidate passed verification")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    collect_parser = sub.add_parser("collect")
    collect_parser.add_argument("--dir", type=Path, required=True)
    collect_parser.add_argument("--tag", required=True)
    collect_parser.add_argument("--manifest", type=Path, required=True)
    collect_parser.add_argument("--github-output", type=Path)
    verify_parser = sub.add_parser("verify")
    verify_parser.add_argument("--dir", type=Path, required=True)
    verify_parser.add_argument("--tag", required=True)
    verify_parser.add_argument("--manifest", type=Path, required=True)
    state_parser = sub.add_parser("release-state", help="read the release of a tag: create or skip")
    state_parser.add_argument("--repo", required=True)
    state_parser.add_argument("--tag", required=True)
    state_parser.add_argument("files", nargs="+", type=Path, help="every file the job uploads")
    sub.add_parser("selftest")
    args = parser.parse_args()

    if args.command == "collect":
        digests = collect(args.dir, args.tag)
        write_manifest(args.manifest, digests)
        if args.github_output:
            with args.github_output.open("a", encoding="ascii") as output:
                for name, value in sorted(digests.items()):
                    key = name.replace(".", "_").replace("-", "_").upper()
                    output.write(f"{key}={value}\n")
        for name, value in sorted(digests.items()):
            print(f"{value}  {name}")
    elif args.command == "release-state":
        print(release_state(args.repo, args.tag, args.files))
    elif args.command == "verify":
        verify(args.dir, args.tag, args.manifest)
        print("release candidates verified")
    else:
        selftest()
        print("release candidate verifier self-test passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
