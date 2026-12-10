#!/usr/bin/env python3
"""Build the CycloneDX SBOM of the Go module for a release.

Command:
    build   Generate the SBOM with the pinned tool, stamp the release version,
            and validate the result.

The tool is github.com/CycloneDX/cyclonedx-gomod. The pin carries the module
version and the module checksum, and build refuses a binary that reports
another pair. The tool reads the module graph, so the SBOM covers the module
and the modules of its dependency graph, and it needs no network beyond the Go
module proxy and its checksum database. No download, pipe, or action installs
it.

CycloneDX is the format here because the pinned Go module tool writes it
directly from the module graph, and its JSON schema is versioned. SPDX would
need another toolchain for the same graph.

The document is deterministic for one tree and one tool build. The tool runs
with -noserial, -notimestamp, and -short-purls, so no run identifier, no clock,
and no host platform qualifier reaches it. The metadata still carries the
hashes of the tool executable, and the tool has no flag to omit them, so a
different build of the same tool version writes a different document. build
stamps the release version on the main component, because the tool reads a
version from the local Git checkout and that value is absent in a worktree and
different on a branch dispatch.

Run from the repository root:

    python3 scripts/sbom.py build --tool /path/cyclonedx-gomod \
        --version v1.11.2 --output dist/icloud-mcp-v1.11.2-sbom.cdx.json

Exit status is zero only on success. The command uses the Go module proxy, the
way the release job does, and nothing else.
"""

import argparse
import json
import re
import subprocess
import sys
from pathlib import Path

# The pinned tool. The workflow guard compares the install step with these
# values, and build refuses a binary that reports another version or checksum.
SBOM_TOOL_MODULE = "github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod"
PINNED_TOOL_VERSION = "v1.12.0"
PINNED_TOOL_MODULE_SUM = "h1:OuFUYNhnjpju7RNArOVPPchFPWNobGfhrHODDPKcgZs="
# The flags keep the document stable for one tree. short-purls drops the
# goos/goarch qualifier, so the SBOM does not change with the build host.
TOOL_FLAGS = ("mod", "-json", "-noserial", "-notimestamp", "-short-purls")
SPEC_VERSION = re.compile(r"^1\.[0-9]+$")
MODULE_LINE = re.compile(r"^module\s+(\S+)\s*$")
REQUIRE_LINE = re.compile(r"^\s*([^\s/]+(?:/[^\s]+)+)\s+(v\S+)(\s+//.*)?$")


class SbomError(Exception):
    pass


def read_go_mod(root):
    """Return the module path and the direct requirements of one go.mod."""
    path = Path(root) / "go.mod"
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as exc:
        raise SbomError(f"cannot read {path}: {exc}") from exc
    module = ""
    requirements = {}
    in_block = False
    for raw in text.splitlines():
        line = raw.split("//", 1)[0].rstrip()
        if not line.strip():
            continue
        match = MODULE_LINE.match(line.strip())
        if match:
            module = match.group(1)
            continue
        stripped = line.strip()
        if stripped == "require (":
            in_block = True
            continue
        if in_block and stripped == ")":
            in_block = False
            continue
        if stripped.startswith("require "):
            stripped = stripped[len("require ") :].strip()
            in_block = False
        elif not in_block:
            continue
        if "// indirect" in raw:
            continue
        match = REQUIRE_LINE.match(stripped)
        if match:
            requirements[match.group(1)] = match.group(2)
    if not module:
        raise SbomError(f"{path} has no module directive")
    if not requirements:
        raise SbomError(f"{path} has no direct requirements")
    return module, requirements


def tool_identity(tool):
    """Return the version and the module checksum that the binary reports."""
    try:
        completed = subprocess.run(
            [str(tool), "version"], capture_output=True, text=True, timeout=120
        )
    except OSError as exc:
        raise SbomError(f"cannot run the SBOM tool {tool}: {exc}") from exc
    if completed.returncode != 0:
        raise SbomError(
            f"the SBOM tool {tool} failed its version call: "
            f"{(completed.stderr or completed.stdout).strip()}"
        )
    values = {}
    for line in completed.stdout.splitlines():
        key, separator, value = line.partition(":")
        if separator:
            values[key.strip()] = value.strip()
    version = values.get("Version", "")
    module_sum = values.get("ModuleSum", "")
    if not version or not module_sum:
        raise SbomError(
            f"the SBOM tool {tool} reports no version: {completed.stdout.strip()}"
        )
    return version, module_sum


def check_tool(tool):
    """Refuse a tool that is not the pinned build."""
    version, module_sum = tool_identity(tool)
    if version != PINNED_TOOL_VERSION:
        raise SbomError(
            f"the SBOM tool must be pinned to {PINNED_TOOL_VERSION}, "
            f"but {tool} reports {version}"
        )
    if module_sum != PINNED_TOOL_MODULE_SUM:
        raise SbomError(
            f"the SBOM tool module checksum must be {PINNED_TOOL_MODULE_SUM}, "
            f"but {tool} reports {module_sum}, so the tool came from another "
            "source than the Go module proxy"
        )
    return version


def load_document(path):
    try:
        text = Path(path).read_text(encoding="utf-8")
    except OSError as exc:
        raise SbomError(f"cannot read the SBOM {path}: {exc}") from exc
    try:
        document = json.loads(text)
    except json.JSONDecodeError as exc:
        raise SbomError(f"the SBOM {path} is not JSON: {exc}") from exc
    if not isinstance(document, dict):
        raise SbomError(f"the SBOM {path} is not a JSON object")
    return document


def validate(document, module, version, requirements):
    """Check one document against the module and its direct requirements.

    Returns the number of components. Raises SbomError on the first problem, so
    a release fails on a document that names another module, another format, or
    an incomplete dependency graph.
    """
    if document.get("bomFormat") != "CycloneDX":
        raise SbomError(
            "the SBOM must be CycloneDX JSON, found "
            f"{document.get('bomFormat')!r}"
        )
    spec = str(document.get("specVersion") or "")
    if not SPEC_VERSION.match(spec):
        raise SbomError(f"the SBOM must name a CycloneDX 1.x specVersion, found {spec!r}")
    metadata = document.get("metadata")
    component = metadata.get("component") if isinstance(metadata, dict) else None
    if not isinstance(component, dict):
        raise SbomError("the SBOM has no metadata.component for the module")
    if component.get("name") != module:
        raise SbomError(
            f"the SBOM metadata.component must be the module {module}, "
            f"found {component.get('name')!r}"
        )
    if component.get("version") != version:
        raise SbomError(
            f"the SBOM must name version {version} on the module, "
            f"found {component.get('version')!r}"
        )
    components = document.get("components")
    if not isinstance(components, list):
        raise SbomError("the SBOM has no components array")
    by_name = {}
    for entry in components:
        if not isinstance(entry, dict):
            raise SbomError("the SBOM has a component that is not an object")
        name = entry.get("name")
        if name in by_name:
            raise SbomError(f"the SBOM lists the component {name!r} twice")
        by_name[name] = entry

    root_ref = component.get("bom-ref")
    dependencies = document.get("dependencies")
    if not isinstance(dependencies, list) or not dependencies:
        raise SbomError("the SBOM has no dependency graph")
    edges = [
        entry
        for entry in dependencies
        if isinstance(entry, dict) and entry.get("ref") == root_ref
    ]
    if len(edges) != 1:
        raise SbomError(
            f"the SBOM must hold one dependency edge set for {root_ref!r}, "
            f"found {len(edges)}"
        )
    depends_on = edges[0].get("dependsOn") or []

    for name, required in requirements.items():
        entry = by_name.get(name)
        if entry is None:
            raise SbomError(f"the SBOM does not list the direct dependency {name}")
        if entry.get("version") != required:
            raise SbomError(
                f"the SBOM lists {name} at {entry.get('version')!r}, "
                f"but go.mod requires {required}"
            )
        if entry.get("bom-ref") not in depends_on:
            raise SbomError(
                f"the SBOM does not connect the module to the direct "
                f"dependency {name}"
            )
    return len(components)


def stamp(document, module, version):
    """Name the release version on the module component and its purl."""
    metadata = document.get("metadata") or {}
    component = metadata.get("component")
    if not isinstance(component, dict):
        raise SbomError("the SBOM has no metadata.component to stamp")
    previous = component.get("bom-ref")
    purl = f"pkg:golang/{module}@{version}"
    component["version"] = version
    component["purl"] = purl
    component["bom-ref"] = f"{purl}?type=module"
    for entry in document.get("dependencies") or []:
        if isinstance(entry, dict) and entry.get("ref") == previous:
            entry["ref"] = component["bom-ref"]
    return document


def build(tool, version, output, root="."):
    """Generate, stamp, validate, and write the SBOM. Refuse an existing file."""
    root = Path(root)
    plain = version[1:] if version.startswith("v") else version
    if not re.match(r"^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.]+)?$", plain):
        raise SbomError(f"the release version must be vX.Y.Z, found {version!r}")
    check_tool(tool)
    module, requirements = read_go_mod(root)
    output = Path(output)
    if output.exists() or output.is_symlink():
        raise SbomError(f"the SBOM output already exists: {output}")
    output.parent.mkdir(parents=True, exist_ok=True)
    temporary = output.with_name(output.name + ".tmp")
    if temporary.exists():
        temporary.unlink()
    command = [str(tool), *TOOL_FLAGS, "-output", str(temporary), "."]
    try:
        completed = subprocess.run(
            command, cwd=str(root), capture_output=True, text=True, timeout=600
        )
    except OSError as exc:
        raise SbomError(f"cannot run the SBOM tool {tool}: {exc}") from exc
    if completed.returncode != 0:
        raise SbomError(
            f"the SBOM tool failed: {(completed.stderr or completed.stdout).strip()}"
        )
    # The tool reads the version of the main module from the local Git checkout.
    # A worktree or a branch has none, so that warning is expected and the stamp
    # below supplies the value that the release publishes.
    for line in completed.stderr.splitlines():
        if line.strip() and "failed to determine version" not in line:
            print(line, file=sys.stderr)
    try:
        document = load_document(temporary)
        stamp(document, module, plain)
        total = validate(document, module, plain, requirements)
        output.write_text(
            json.dumps(document, indent=2, ensure_ascii=True) + "\n", encoding="utf-8"
        )
    finally:
        if temporary.exists():
            temporary.unlink()
    print(
        f"release sbom: {output} covers {module} {plain}, "
        f"{len(requirements)} direct dependencies, {total} components"
    )
    return output


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    subcommands = parser.add_subparsers(dest="command", required=True)
    build_parser = subcommands.add_parser("build", help="generate the release SBOM")
    build_parser.add_argument("--tool", required=True, help="cyclonedx-gomod binary")
    build_parser.add_argument("--version", required=True, help="release version, vX.Y.Z")
    build_parser.add_argument("--output", required=True, help="SBOM file to write")
    build_parser.add_argument("--root", default=".", help="module root that holds go.mod")
    args = parser.parse_args(argv)
    try:
        build(
            Path(args.tool),
            args.version,
            Path(args.output),
            Path(args.root),
        )
    except SbomError as exc:
        print(f"release sbom: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
