#!/usr/bin/env python3
"""Validate release metadata or the published MCP Registry state.

Commands:
    metadata   Validate server.json and the matching CHANGELOG.md section.
    packages   Verify built .mcpb files against server.json package hashes.
    registry   Validate the published registry version without changing files.

A signed platform has no reproducible hash before the signature exists. Name it
with --signed-platform; its bundle hash is then read from the release checksums
file, and the executable inside the bundle must equal the digest that the
signing job reported. Publication adds --confirm-signed to record that verified
hash in the runner copy of server.json.

A darwin archive and bundle can carry the macOS helper app. Name the
platform with --require-helper to fail when either file lacks the app. Whenever
an archive and its bundle both exist, their app trees must be equal in file
names, bytes, and executable bits.

The registry command applies the same rule to the Registry record: for a signed
platform, the published fileSha256 must equal the entry in the published release
checksums file, not the local placeholder in server.json. The checksums file is
verified with cosign. Add --require-cosign to fail when the tool is missing; a
local run without it prints a warning and trusts the HTTPS transport.

Run from the repository root. Exit status is zero only on success. Metadata
validation does not use the network. Registry validation needs the Registry API
and the release download, and it fails closed on a missing record, a mismatch,
or an unreadable response.
"""

import argparse
import hashlib
import json
import os
import posixpath
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import urllib.error
import urllib.parse
import urllib.request
import zipfile
from pathlib import Path, PurePosixPath

import helper_bundle
import sbom

DEFAULT_REGISTRY = "https://registry.modelcontextprotocol.io/v0/servers"
DEFAULT_NAME = "io.github.ThomasCrouzet/icloud-mcp"
VERSION_PATTERN = re.compile(r"^[0-9]+\.[0-9]+\.[0-9]+(?:[-.][0-9A-Za-z.-]+)?$")
NAME_PATTERN = re.compile(r"^[A-Za-z0-9.-]+/[A-Za-z0-9._-]+$")
SHA256_PATTERN = re.compile(r"^[a-f0-9]{64}$")
PLATFORM_PATTERN = re.compile(r"-(linux|darwin|windows)-(amd64|arm64)\.mcpb$")
BUNDLE_NAME = re.compile(r"^icloud-mcp-(.+)-(linux|darwin|windows)-(amd64|arm64)\.mcpb$")
ARCHIVE_NAME = re.compile(r"^icloud-mcp-(.+)-(linux|darwin|windows)-(amd64|arm64)\.tar\.gz$")
COSIGN_IDENTITY = "https://github.com/{repo}/.github/workflows/ci.yml@refs/tags/{tag}"
COSIGN_ISSUER = "https://token.actions.githubusercontent.com"
TARGET_PATTERN = re.compile(r"^(linux|darwin|windows)/(amd64|arm64)$")


class MetadataError(Exception):
    pass


def validate_packages(server):
    packages = server.get("packages")
    if packages is None:
        return []
    if not isinstance(packages, list) or not packages:
        raise MetadataError("server.json packages must be a non-empty array")
    if server.get("remotes"):
        raise MetadataError("server.json must not declare remotes with packages")

    seen = set()
    for package in packages:
        if not isinstance(package, dict):
            raise MetadataError("server.json packages entries must be objects")
        if package.get("registryType") != "mcpb":
            raise MetadataError("server.json package registryType must be mcpb")
        identifier = package.get("identifier")
        if not isinstance(identifier, str) or not identifier.startswith("https://"):
            raise MetadataError("server.json package identifier must be an https URL")
        parsed = urllib.parse.urlparse(identifier)
        if parsed.scheme != "https" or not parsed.netloc:
            raise MetadataError("server.json package identifier must be a valid URL")
        if not parsed.path.endswith(".mcpb"):
            raise MetadataError("server.json package identifier must end in .mcpb")
        if "mcp" not in identifier.lower():
            raise MetadataError("server.json package identifier must contain mcp")
        if identifier in seen:
            raise MetadataError("server.json package identifiers must be unique")
        seen.add(identifier)

        if package.get("version") != server["version"]:
            raise MetadataError(
                "server.json package version must equal the server version"
            )
        digest = package.get("fileSha256")
        if not isinstance(digest, str) or not SHA256_PATTERN.match(digest):
            raise MetadataError(
                "server.json package fileSha256 must be 64 lowercase hex characters"
            )
        transport = package.get("transport")
        if not isinstance(transport, dict) or transport.get("type") != "stdio":
            raise MetadataError("server.json package transport type must be stdio")
    return packages


def read_server(root, server_path=None):
    path = Path(server_path) if server_path else root / "server.json"
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise MetadataError(f"cannot read server.json: {exc}") from exc
    if not isinstance(data, dict):
        raise MetadataError("server.json must contain an object")

    name = data.get("name")
    if not isinstance(name, str) or not NAME_PATTERN.match(name):
        raise MetadataError("server.json name must use the namespace/name form")
    version = data.get("version")
    if not isinstance(version, str) or not VERSION_PATTERN.match(version):
        raise MetadataError("server.json version must be a semantic version")
    description = data.get("description")
    if not isinstance(description, str) or not description.strip():
        raise MetadataError("server.json description must not be empty")
    if len(description) > 100:
        raise MetadataError("server.json description must be 100 characters or fewer")
    title = data.get("title")
    if not isinstance(title, str) or not title.strip():
        raise MetadataError("server.json title must not be empty")
    schema = data.get("$schema")
    if not isinstance(schema, str) or not schema.startswith("https://"):
        raise MetadataError("server.json $schema must be an https URL")
    repository = data.get("repository")
    if not isinstance(repository, dict):
        raise MetadataError("server.json repository must be an object")
    url = repository.get("url")
    source = repository.get("source")
    if not isinstance(url, str) or not url.startswith("https://"):
        raise MetadataError("server.json repository.url must be an https URL")
    if not isinstance(source, str) or not source.strip():
        raise MetadataError("server.json repository.source must not be empty")
    validate_packages(data)
    return data


def changelog_section(root, version):
    path = root / "CHANGELOG.md"
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as exc:
        raise MetadataError(f"cannot read CHANGELOG.md: {exc}") from exc
    pattern = re.compile(
        rf"^## \[{re.escape(version)}\] - \d{{4}}-\d{{2}}-\d{{2}}\n(.*?)(?=^## |\Z)",
        re.MULTILINE | re.DOTALL,
    )
    match = pattern.search(text)
    if match is None:
        raise MetadataError(f"CHANGELOG.md has no dated section for {version}")
    section = match.group(1).strip()
    if not section:
        raise MetadataError(f"CHANGELOG.md section for {version} is empty")
    return section


def expected_tag():
    if os.environ.get("GITHUB_REF_TYPE") == "tag":
        return os.environ.get("GITHUB_REF_NAME", "")
    return ""


def validate_metadata(root, tag="", name=DEFAULT_NAME, server_path=None):
    server = read_server(root, server_path)
    section = changelog_section(root, server["version"])
    if server["name"] != name:
        raise MetadataError(
            f"server.json name {server['name']} does not match expected {name}"
        )
    if tag and tag != f"v{server['version']}":
        raise MetadataError(
            f"release tag {tag} does not match server.json version {server['version']}"
        )
    return server, section


def registry_versions(name, registry):
    query = urllib.parse.urlencode({"search": name})
    request = urllib.request.Request(
        f"{registry}?{query}",
        headers={"Accept": "application/json", "User-Agent": "icloud-mcp-release-check"},
    )
    try:
        with urllib.request.urlopen(request, timeout=20) as response:
            data = json.load(response)
    except (urllib.error.URLError, TimeoutError, json.JSONDecodeError) as exc:
        raise MetadataError(f"cannot read the registry: {exc}") from exc

    versions = []
    for entry in data.get("servers", []):
        server = entry.get("server", {})
        if server.get("name") != name:
            continue
        version = server.get("version")
        meta = entry.get("_meta", {}).get(
            "io.modelcontextprotocol.registry/official", {}
        )
        if isinstance(version, str) and version:
            versions.append((version, meta, server))
    return versions


def latest_registry_version(versions, name):
    if not versions:
        raise MetadataError(f"registry has no entry for {name}")
    for version, meta, _server in versions:
        if meta.get("isLatest"):
            return version, meta, _server
    latest = max(
        versions, key=lambda item: str(item[1].get("publishedAt", ""))
    )
    return latest[0], latest[1], latest[2]


def release_asset_base(identifier):
    parsed = urllib.parse.urlparse(identifier)
    directory, _filename = posixpath.split(parsed.path)
    return f"{parsed.scheme}://{parsed.netloc}{directory}"


def published_checksums_name(identifier):
    filename = PurePosixPath(urllib.parse.urlparse(identifier).path).name
    match = ARCHIVE_NAME.match(filename) or BUNDLE_NAME.match(filename)
    if match is None:
        raise MetadataError(
            f"package identifier does not name a release asset: {filename}"
        )
    return f"icloud-mcp-{match.group(1)}-checksums.txt"


def fetch_bytes(url):
    request = urllib.request.Request(
        url, headers={"Accept": "*/*", "User-Agent": "icloud-mcp-release-check"}
    )
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            return response.read()
    except (urllib.error.URLError, TimeoutError) as exc:
        raise MetadataError(f"cannot download {url}: {exc}") from exc


def cosign_verify(path, repository, tag, cosign):
    for suffix in (".pem", ".sig"):
        if not Path(f"{path}{suffix}").is_file():
            raise MetadataError(f"missing cosign sidecar for the checksums file: {path}{suffix}")
    command = [
        cosign,
        "verify-blob",
        "--certificate",
        f"{path}.pem",
        "--signature",
        f"{path}.sig",
        "--certificate-identity",
        COSIGN_IDENTITY.format(repo=repository, tag=tag),
        "--certificate-oidc-issuer",
        COSIGN_ISSUER,
        str(path),
    ]
    result = subprocess.run(command, capture_output=True, text=True)
    if result.returncode != 0:
        raise MetadataError(
            "the published checksums file does not carry a valid cosign signature: "
            f"{(result.stderr or result.stdout).strip()}"
        )


def download_published_checksums(identifier):
    name = published_checksums_name(identifier)
    base = release_asset_base(identifier)
    directory = Path(tempfile.mkdtemp(prefix="icloud-mcp-checksums."))
    for suffix in ("", ".pem", ".sig"):
        target = directory / f"{name}{suffix}"
        target.write_bytes(fetch_bytes(f"{base}/{name}{suffix}"))
    return directory


def verify_published_checksums(directory, repository, tag, require_cosign):
    files = sorted(Path(directory).glob("*checksums.txt"))
    if len(files) != 1:
        raise MetadataError(
            f"expected exactly one checksums file in {directory}, found {len(files)}"
        )
    cosign = shutil.which("cosign")
    if cosign is None:
        if require_cosign:
            raise MetadataError(
                "cosign is required for this check and is not installed: "
                "the published checksums file cannot be trusted on the HTTPS "
                "transport alone"
            )
        print(
            "published checksums: cosign is not installed, so the file is "
            "trusted over HTTPS only"
        )
        return
    cosign_verify(files[0], repository, tag, cosign)
    print(f"published checksums: cosign signature verified with {cosign}")


def validate_registry(
    root,
    registry=DEFAULT_REGISTRY,
    name=DEFAULT_NAME,
    server_path=None,
    signed_platforms=(),
    checksums_dir=None,
):
    server, _ = validate_metadata(root, name=name, server_path=server_path)
    version, _meta, published = latest_registry_version(
        registry_versions(name, registry), name
    )
    if version != server["version"]:
        raise MetadataError(
            f"registry version {version} does not match server.json version {server['version']}"
        )
    local_packages = server.get("packages") or []
    if not local_packages:
        return server["version"]
    published_packages = published.get("packages")
    if not isinstance(published_packages, list) or not published_packages:
        raise MetadataError("registry latest version has no packages")
    by_identifier = {}
    for entry in published_packages:
        if not isinstance(entry, dict) or not entry.get("identifier"):
            raise MetadataError("registry latest version has an invalid package entry")
        by_identifier[entry["identifier"]] = entry
    if len(by_identifier) != len(local_packages):
        raise MetadataError(
            "registry packages do not match server.json identifiers and hashes"
        )

    signed_names = set(signed_platforms or ())
    for value in signed_names:
        if not TARGET_PATTERN.match(value):
            raise MetadataError(f"signed platform must be os/arch: {value}")
    checksums = {}
    if signed_names:
        signed_identifiers = [
            package["identifier"]
            for package in local_packages
            if target_name(*package_platform(package["identifier"])[1:]) in signed_names
        ]
        if not signed_identifiers:
            raise MetadataError("no package matches a signed platform")
        if checksums_dir is None:
            raise MetadataError("a signed platform needs the published checksums file")
        directory = Path(checksums_dir)
        files = sorted(directory.glob("*checksums.txt"))
        if len(files) != 1:
            raise MetadataError(
                f"expected exactly one published checksums file in {directory}"
            )
        checksums = parse_checksums(files[0].read_text(encoding="ascii"), files[0])

    for package in local_packages:
        identifier = package["identifier"]
        filename, os_name, arch = package_platform(identifier)
        platform_name = target_name(os_name, arch)
        entry = by_identifier.get(identifier)
        if entry is None:
            raise MetadataError(
                f"registry does not list the package {identifier}; it lists "
                f"{sorted(by_identifier)}"
            )
        published_hash = entry.get("fileSha256")
        if platform_name in signed_names:
            expected = checksums.get(filename)
            if expected is None:
                raise MetadataError(
                    f"the published checksums file does not list {filename}"
                )
            if published_hash != expected:
                raise MetadataError(
                    "registry bundle hash does not match the published checksums "
                    f"for {platform_name}: {published_hash} != {expected}"
                )
        elif published_hash != package["fileSha256"]:
            raise MetadataError(
                "registry packages do not match server.json identifiers and hashes"
            )
    return server["version"]


def sha256_file(path):
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def package_platform(identifier):
    filename = PurePosixPath(urllib.parse.urlparse(identifier).path).name
    match = PLATFORM_PATTERN.search(filename)
    if match is None:
        raise MetadataError(
            f"package identifier does not name a supported platform: {filename}"
        )
    return filename, match.group(1), match.group(2)


def bundle_manifest(path):
    try:
        with zipfile.ZipFile(path) as archive:
            data = archive.read("manifest.json")
    except (OSError, KeyError, zipfile.BadZipFile) as exc:
        raise MetadataError(f"cannot read bundle manifest {path}: {exc}") from exc
    try:
        manifest = json.loads(data.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise MetadataError(f"bundle manifest is not JSON: {path}: {exc}") from exc
    if not isinstance(manifest, dict):
        raise MetadataError(f"bundle manifest must be an object: {path}")
    return manifest


def target_name(os_name, arch):
    return f"{os_name}/{arch}"


def release_tag(filename):
    match = BUNDLE_NAME.match(filename)
    if match is None:
        raise MetadataError(f"bundle name does not carry a release tag: {filename}")
    return match.group(1)


def parse_checksums(text, label):
    digests = {}
    for line in text.splitlines():
        parts = line.split()
        if len(parts) != 2 or not SHA256_PATTERN.match(parts[0]):
            raise MetadataError(f"malformed checksum line in {label}: {line!r}")
        value, name = parts
        if name in digests:
            raise MetadataError(f"duplicate checksum entry in {label}: {name}")
        digests[name] = value
    if not digests:
        raise MetadataError(f"checksums file is empty: {label}")
    return digests


def release_checksums(dist_dir, filename):
    tag = release_tag(filename)
    path = dist_dir / f"icloud-mcp-{tag}-checksums.txt"
    if not path.is_file():
        raise MetadataError(f"missing release checksums file: {path}")
    try:
        text = path.read_text(encoding="ascii")
    except (OSError, UnicodeDecodeError) as exc:
        raise MetadataError(f"cannot read release checksums {path}: {exc}") from exc
    return parse_checksums(text, path)


def bundle_executable_sha(path, entry):
    try:
        with zipfile.ZipFile(path) as archive:
            data = archive.read(entry)
    except (OSError, KeyError, zipfile.BadZipFile) as exc:
        raise MetadataError(f"cannot read bundle executable {path}: {exc}") from exc
    return hashlib.sha256(data).hexdigest()


def archive_executable_sha(path):
    try:
        with tarfile.open(path, "r:gz") as archive:
            for member in archive.getmembers():
                if member.name in ("icloud-mcp", "./icloud-mcp") and member.isfile():
                    stream = archive.extractfile(member)
                    if stream is None:
                        break
                    digest = hashlib.sha256()
                    for chunk in iter(lambda: stream.read(1024 * 1024), b""):
                        digest.update(chunk)
                    return digest.hexdigest()
    except (OSError, tarfile.TarError) as exc:
        raise MetadataError(f"cannot read release archive {path}: {exc}") from exc
    raise MetadataError(f"release archive has no icloud-mcp executable: {path}")


def archive_helper_digest(path):
    """Return the tree digest of the helper app in a release archive, or None."""
    files = {}
    try:
        with tarfile.open(path, "r:gz") as archive:
            for member in archive.getmembers():
                name = member.name[2:] if member.name.startswith("./") else member.name
                if name.split("/", 1)[0] != helper_bundle.APP_NAME or member.isdir():
                    continue
                if not member.isfile():
                    raise MetadataError(
                        f"release archive helper entry is not a regular file: {name}"
                    )
                stream = archive.extractfile(member)
                files[name] = (member.mode & 0o777, stream.read() if stream else b"")
    except (OSError, tarfile.TarError) as exc:
        raise MetadataError(f"cannot read release archive {path}: {exc}") from exc
    return helper_digest(files, path)


def bundle_helper_digest(path):
    """Return the tree digest of the helper app in a bundle, or None."""
    prefix = f"server/{helper_bundle.APP_NAME}/"
    files = {}
    try:
        with zipfile.ZipFile(path) as archive:
            for info in archive.infolist():
                if not info.filename.startswith(prefix) or info.is_dir():
                    continue
                files[info.filename[len("server/") :]] = (
                    (info.external_attr >> 16) & 0o777,
                    archive.read(info),
                )
    except (OSError, zipfile.BadZipFile) as exc:
        raise MetadataError(f"cannot read bundle {path}: {exc}") from exc
    return helper_digest(files, path)


def helper_digest(files, path):
    if not files:
        return None
    try:
        helper_bundle.check_names({name: mode for name, (mode, _) in files.items()})
    except helper_bundle.HelperError as exc:
        raise MetadataError(f"helper app in {path} is not valid: {exc}") from exc
    return helper_bundle.tree_digest(files)


def record_signed_hashes(root, server, server_path, changes):
    path = Path(server_path) if server_path else root / "server.json"
    path.write_text(json.dumps(server, indent=2, ensure_ascii=True) + "\n",
                    encoding="utf-8")
    for platform, digest in sorted(changes.items()):
        print(f"server.json: recorded {platform} fileSha256 {digest} in {path}")


def validate_packages_dir(
    root,
    dist,
    name=DEFAULT_NAME,
    server_path=None,
    signed_platforms=(),
    signed_digests=None,
    confirm_signed=False,
    require_helper=(),
):
    server, _ = validate_metadata(root, name=name, server_path=server_path)
    packages = server.get("packages")
    if not packages:
        raise MetadataError("server.json has no packages to verify")
    dist_dir = Path(dist)
    if not dist_dir.is_absolute():
        dist_dir = root / dist_dir

    signed_names = set(signed_platforms or ())
    for value in signed_names:
        if not TARGET_PATTERN.match(value):
            raise MetadataError(f"signed platform must be os/arch: {value}")
    helper_platforms = set(require_helper or ())
    for value in helper_platforms:
        if not TARGET_PATTERN.match(value):
            raise MetadataError(f"helper platform must be os/arch: {value}")
        if not value.startswith("darwin/"):
            raise MetadataError(f"only a darwin platform carries the helper: {value}")
    digests = dict(signed_digests or {})
    for value, digest in digests.items():
        if value not in signed_names:
            raise MetadataError(f"signed digest {value} has no matching signed platform")
        if not SHA256_PATTERN.match(digest):
            raise MetadataError(f"signed digest is not a sha256 value: {value}={digest}")

    seen = set()
    bundles = []
    changes = {}
    platform_names = {"linux": "linux", "darwin": "darwin", "windows": "win32"}
    for package in packages:
        identifier = package["identifier"]
        filename, os_name, arch = package_platform(identifier)
        platform = (os_name, arch)
        platform_name = target_name(os_name, arch)
        if platform in seen:
            raise MetadataError(f"server.json claims platform twice: {os_name}/{arch}")
        seen.add(platform)
        path = dist_dir / filename
        if not path.is_file():
            raise MetadataError(f"missing bundle for claimed platform: {path}")
        actual_sha = sha256_file(path)
        checksums = {}
        if platform_name in signed_names:
            checksums = release_checksums(dist_dir, filename)
            expected = checksums.get(filename)
            if expected is None:
                raise MetadataError(
                    f"release checksums do not list the signed bundle: {filename}"
                )
            if actual_sha != expected:
                raise MetadataError(
                    f"bundle hash does not match the release checksums: {path}"
                )
        elif actual_sha != package["fileSha256"]:
            raise MetadataError(
                f"bundle hash does not match server.json: {path}"
            )
        manifest = bundle_manifest(path)
        if manifest.get("version") != server["version"]:
            raise MetadataError(f"bundle version does not match server.json: {path}")
        compatibility = manifest.get("compatibility")
        platforms = (
            compatibility.get("platforms") if isinstance(compatibility, dict) else None
        )
        if platforms != [platform_names[os_name]]:
            raise MetadataError(f"bundle platform does not match its URL: {path}")
        entry = manifest.get("server", {}).get("entry_point")
        expected_entry = (
            "server/icloud-mcp.exe" if os_name == "windows" else "server/icloud-mcp"
        )
        if entry != expected_entry:
            raise MetadataError(f"bundle entry point is wrong: {path}")
        executable_sha = bundle_executable_sha(path, entry)
        archive = dist_dir / filename.replace(".mcpb", ".tar.gz")
        if platform_name in signed_names or platform_name in helper_platforms or archive.exists():
            if not archive.is_file():
                raise MetadataError(
                    f"missing release archive for a signed platform: {archive}"
                )
            if platform_name in signed_names:
                if checksums.get(archive.name) != sha256_file(archive):
                    raise MetadataError(
                        f"release archive does not match the release checksums: "
                        f"{archive}"
                    )
            if archive_executable_sha(archive) != executable_sha:
                raise MetadataError(
                    f"archive and bundle executables differ for {platform_name}: "
                    f"{filename}"
                )
            archive_helper = archive_helper_digest(archive)
            bundle_helper = bundle_helper_digest(path)
            if platform_name in helper_platforms:
                if archive_helper is None:
                    raise MetadataError(
                        f"release archive has no {helper_bundle.APP_NAME}: {archive}"
                    )
                if bundle_helper is None:
                    raise MetadataError(
                        f"bundle has no {helper_bundle.APP_NAME}: {path}"
                    )
            if archive_helper != bundle_helper:
                raise MetadataError(
                    f"archive and bundle helper apps differ for {platform_name}: "
                    f"{filename}"
                )
        if platform_name in digests:
            if executable_sha != digests[platform_name]:
                raise MetadataError(
                    f"packaged executable does not match the signed digest "
                    f"for {platform_name}: {filename}"
                )
        if platform_name in signed_names:
            changes[platform_name] = actual_sha
            if confirm_signed:
                package["fileSha256"] = actual_sha
        bundles.append(
            {
                "path": str(path),
                "platform": platform_name,
                "sha256": actual_sha,
                "version": manifest["version"],
                "signed": platform_name in signed_names,
                "executable_sha256": executable_sha,
            }
        )
    if confirm_signed and changes:
        record_signed_hashes(root, server, server_path, changes)
    return bundles


def command_metadata(args):
    tag = args.tag or expected_tag()
    server, section = validate_metadata(args.root, tag, args.name)
    if args.notes_out:
        repository = server["repository"]["url"].rstrip("/")
        docs_url = f"{repository}/tree/v{server['version']}/docs"
        notes = f"{section}\n\n[Documentation for this release]({docs_url})\n"
        Path(args.notes_out).write_text(notes, encoding="utf-8")
    print(
        f"release metadata: server.json and CHANGELOG.md agree on "
        f"{server['version']}"
    )
    return 0


def selected_identifier(server, platforms):
    for platform in platforms:
        os_name, separator, arch = platform.partition("/")
        if not separator or not os_name or not arch:
            raise MetadataError(f"signed platform must be os/arch: {platform}")
        suffix = f"-{os_name}-{arch}.mcpb"
        for package in server["packages"]:
            if package["identifier"].endswith(suffix):
                return package["identifier"]
        raise MetadataError(
            f"server.json has no package for the signed platform {platform}"
        )
    raise MetadataError("no signed platform was named")


def command_registry(args):
    server, _ = validate_metadata(
        args.root, name=args.name, server_path=getattr(args, "server", "") or None
    )
    checksums_dir = args.checksums_dir
    directory = None
    try:
        repository = server["name"].replace("io.github.", "", 1)
        tag = f"v{server['version']}"
        if args.signed_platform and not checksums_dir:
            directory = download_published_checksums(
                selected_identifier(server, args.signed_platform)
            )
            checksums_dir = str(directory)
        if args.signed_platform:
            verify_published_checksums(
                checksums_dir, repository, tag, args.require_cosign
            )
        version = validate_registry(
            args.root,
            args.registry,
            args.name,
            getattr(args, "server", ""),
            signed_platforms=args.signed_platform,
            checksums_dir=checksums_dir,
        )
    finally:
        if directory is not None:
            shutil.rmtree(directory, ignore_errors=True)
    print(f"release metadata: registry, server.json, and CHANGELOG.md agree on {version}")
    return 0


def sbom_asset_name(tag):
    return f"icloud-mcp-{tag}-sbom.cdx.json"


def command_sbom(args):
    """Fail when the SBOM is missing, unlisted, or does not match the tree."""
    tag = args.tag
    if not tag:
        raise MetadataError("the sbom command needs --tag")
    directory = Path(args.dir)
    if not directory.is_absolute():
        directory = args.root / directory
    path = directory / sbom_asset_name(tag)
    if not path.is_file() or path.is_symlink():
        raise MetadataError(f"missing the release SBOM: {path}")
    checksums_path = directory / f"icloud-mcp-{tag}-checksums.txt"
    if not checksums_path.is_file():
        raise MetadataError(f"missing release checksums file: {checksums_path}")
    try:
        text = checksums_path.read_text(encoding="ascii")
    except (OSError, UnicodeDecodeError) as exc:
        raise MetadataError(f"cannot read release checksums {checksums_path}: {exc}") from exc
    digests = parse_checksums(text, checksums_path)
    expected = digests.get(path.name)
    if expected is None:
        raise MetadataError(
            f"the release checksums do not list the SBOM: {path.name}"
        )
    actual = sha256_file(path)
    if actual != expected:
        raise MetadataError(
            f"the SBOM digest does not match the release checksums: "
            f"{path.name}: {actual} != {expected}"
        )
    module, requirements = sbom.read_go_mod(args.root)
    document = sbom.load_document(path)
    version = tag[1:] if tag.startswith("v") else tag
    try:
        total = sbom.validate(document, module, version, requirements)
    except sbom.SbomError as exc:
        raise MetadataError(f"{path.name}: {exc}") from exc
    print(
        f"release sbom: {path.name} {actual} covers {module} {version}, "
        f"{len(requirements)} direct dependencies, {total} components"
    )
    return 0


def command_packages(args):
    digests = {}
    for value in args.signed_digest or []:
        platform, separator, digest = value.partition("=")
        if not separator or not platform or not digest:
            raise MetadataError(f"signed digest must be os/arch=SHA256: {value}")
        if platform in digests:
            raise MetadataError(f"signed digest named twice: {platform}")
        digests[platform] = digest
    bundles = validate_packages_dir(
        args.root,
        args.dir,
        args.name,
        getattr(args, "server", None),
        signed_platforms=args.signed_platform,
        signed_digests=digests,
        confirm_signed=args.confirm_signed,
        require_helper=args.require_helper,
    )
    print(
        "release packages: "
        + ", ".join(
            f"{bundle['platform']} {bundle['sha256']}"
            + (" (signed, from the release checksums)" if bundle["signed"] else "")
            for bundle in bundles
        )
        + " verified"
    )
    return 0


def build_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path("."))
    parser.add_argument("--name", default=DEFAULT_NAME)
    subcommands = parser.add_subparsers(dest="command", required=True)

    metadata = subcommands.add_parser("metadata", help="validate local release files")
    metadata.add_argument("--tag", default="", help="expected vX.Y.Z tag")
    metadata.add_argument("--notes-out", default="", help="write release notes with the documentation link")
    metadata.set_defaults(func=command_metadata)

    registry = subcommands.add_parser("registry", help="verify published registry state")
    registry.add_argument("--registry", default=DEFAULT_REGISTRY)
    registry.add_argument("--server", default="", help="alternate server.json path")
    registry.add_argument(
        "--signed-platform",
        action="append",
        default=[],
        metavar="OS/ARCH",
        help="platform whose registry hash must equal the published release checksums",
    )
    registry.add_argument(
        "--checksums-dir",
        default="",
        help="directory that holds the published checksums file",
    )
    registry.add_argument(
        "--require-cosign",
        action="store_true",
        help="fail when cosign is missing instead of trusting the HTTPS transport",
    )
    registry.set_defaults(func=command_registry)

    sbom_parser = subcommands.add_parser(
        "sbom", help="verify the release SBOM against the checksums and go.mod"
    )
    sbom_parser.add_argument("--dir", default="dist", help="directory with the SBOM")
    sbom_parser.add_argument("--tag", required=True, help="release tag, for example v1.11.2")
    sbom_parser.set_defaults(func=command_sbom)

    packages = subcommands.add_parser(
        "packages", help="verify built MCPB bundles against server.json"
    )
    packages.add_argument("--dir", default="dist", help="directory with .mcpb files")
    packages.add_argument("--server", default="", help="alternate server.json path")
    packages.add_argument(
        "--signed-platform",
        action="append",
        default=[],
        metavar="OS/ARCH",
        help="platform signed after packaging; compare its bundle with the release checksums",
    )
    packages.add_argument(
        "--signed-digest",
        action="append",
        default=[],
        metavar="OS/ARCH=SHA256",
        help="sha256 of the signed executable that the packaged bytes must equal",
    )
    packages.add_argument(
        "--require-helper",
        action="append",
        default=[],
        metavar="OS/ARCH",
        help="darwin platform whose archive and bundle must carry IcloudMcpHelper.app",
    )
    packages.add_argument(
        "--confirm-signed",
        action="store_true",
        help="record the verified signed bundle hash in server.json",
    )
    packages.set_defaults(func=command_packages)
    return parser


def main(argv=None):
    args = build_parser().parse_args(argv)
    try:
        return args.func(args)
    except MetadataError as exc:
        print(f"release metadata: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
