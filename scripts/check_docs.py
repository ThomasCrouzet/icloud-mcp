#!/usr/bin/env python3
"""Check public documentation against the implementation and itself.

Checks:
    Environment keys: .env.example, internal/config source, README, and
    docs/agent-hosts.md agree on the exact key set and the stated count.
    Capability tokens: every accepted ICLOUD_MCP_PERMISSIONS token and every
    resource-scope action is documented in README and docs/agent-hosts.md.
    Relative links: every local Markdown link target exists.
    Pull request template: the contributor checklist names local make targets
    that the Makefile defines, and the registry check only for a release pull
    request after publication.
    Bug report form: the form asks for the operating system, the install
    method, the ICLOUD_MCP_PERMISSIONS list with the domain switches, and the
    -doctor output, and it names no environment key that .env.example lacks.
    Fuzz targets: the table in docs/testing.md lists every native fuzz target
    of the tree, and no target that the tree lacks.
    Security policy: SECURITY.md states which domains global read-only removes
    and which versions receive a security fix.
    Docker context: .dockerignore keeps local .env files out of the build
    context and keeps .env.example in it.
    Other projects: no public page names another iCloud or Apple MCP project,
    except the attribution section of README.md and THIRD_PARTY_NOTICES.md.
    Release metadata: server.json and CHANGELOG.md share one version.

Tool counts and tool names are checked from Go by
internal/mcptools/docs_consistency_test.go.

Run from the repository root:

    python3 scripts/check_docs.py

Exit status is zero only when every check passes. The command uses no network.
"""

import json
import re
import sys
from pathlib import Path

ENV_KEY = re.compile(r"^([A-Z][A-Z0-9_]*)=(.*)$")
GO_ENV_KEY = re.compile(r'"(ICLOUD_[A-Z0-9_]+)"')
TABLE_KEY = re.compile(r"^\|\s*`(ICLOUD_[A-Z0-9_]+)`\s*\|", re.MULTILINE)
PERMISSION_CASE = re.compile(r'case "([a-z][a-z.]+)":')
SCOPE_ACTION = re.compile(r'Resource\w+\s*=\s*"([a-z][a-z.]+)"')
MARKDOWN_LINK = re.compile(r"!?\[[^\]]*\]\(([^)]+)\)")
NON_ASCII = re.compile(r"[^\t -~]")
# The French landing page is the one Markdown file that may hold letters
# outside ASCII. French without accents is incorrect French. The
# "public text policy" step in .github/workflows/ci.yml excludes the same path.
NON_ASCII_LETTER_FILES = {"docs/fr.md"}
SKIPPED_DIRS = {".git", "bin", "dist", "node_modules", ".astro"}
PULL_REQUEST_TEMPLATE = Path(".github/PULL_REQUEST_TEMPLATE.md")
MAKE_CALL = re.compile(r"`make ([a-z][a-z0-9-]*)")
MAKE_TARGET_DEFINITION = re.compile(r"^([a-z][a-z0-9-]*):", re.MULTILINE)
BUG_REPORT_FORM = Path(".github/ISSUE_TEMPLATE/bug.yml")
ENV_NAME = re.compile(r"\bICLOUD_[A-Z0-9_]+\b")
FIELD_ID = re.compile(r"^\s+id: ([a-z][a-z0-9_]*)$", re.MULTILINE)
# The fields that decide whether a reported defect can be diagnosed.
BUG_FORM_FIELDS = {
    "os": "the operating system",
    "install": "the install method",
    "permissions": "the permission list and the domain switches",
    "doctor": "the -doctor output",
}
FUZZ_PAGE = Path("docs/testing.md")
FUZZ_FUNCTION = re.compile(r"^func (Fuzz[A-Za-z0-9_]*)\(f \*testing\.F\)", re.MULTILINE)
FUZZ_ROW = re.compile(r"^\| `(\./[^`]+)` \| (.+) \|$", re.MULTILINE)
FUZZ_NAME = re.compile(r"`(Fuzz[A-Za-z0-9_]+)`")
DOCKERIGNORE = Path(".dockerignore")
PUBLIC_TEXT = ("README.md", "docs/**/*.md", "skills/**/*.md", "site/**/*.mjs")
ATTRIBUTION_PAGE = "THIRD_PARTY_NOTICES.md"
ATTRIBUTION_CUT = "## License"
OTHER_PROJECTS = (
    "MrGo2",
    "mike-tih",
    "epinethrone",
    "eodozzy",
    "sjdonado",
    "supermemoryai",
    "langmail",
    "Wh1isper",
    "dominik1001",
    "ai-zerolab",
    "apple-mcp",
    "caldav-mcp",
    "icloud-headless-mcp",
    "mcp-email-server",
)
SECURITY_PAGE = Path("SECURITY.md")
READ_ONLY_BULLET = "**Global read-only:**"
SUPPORTED_VERSIONS = "## Supported versions"
HELPER_DOMAINS = ("Reminders", "iCloud Drive", "Photos")
HELPER_GATES = (
    "ICLOUD_MCP_ENABLE_REMINDERS",
    "ICLOUD_MCP_ENABLE_DRIVE",
    "ICLOUD_MCP_ENABLE_PHOTOS",
)
COUNT_PATTERNS = (
    (Path("README.md"), re.compile(r"exactly \*\*(\d+) product environment variables\*\*")),
    (Path("docs/agent-hosts.md"), re.compile(r"Exactly \*\*(\d+)\*\* product environment variables")),
    (Path("docs/agent-hosts.md"), re.compile(r"for all (\d+) product variables")),
    (Path("docs/architecture.md"), re.compile(r"reads and validates the (\d+) environment variables")),
)


class DocsError(Exception):
    pass


def read_text(root, relative):
    path = root / relative
    try:
        return path.read_text(encoding="utf-8")
    except OSError as exc:
        raise DocsError(f"cannot read {relative}: {exc}") from exc


def env_source_keys(root):
    example = set()
    for line in read_text(root, ".env.example").splitlines():
        match = ENV_KEY.match(line)
        if match:
            example.add(match.group(1))
    go_keys = set()
    for path in sorted((root / "internal" / "config").glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        go_keys.update(GO_ENV_KEY.findall(path.read_text(encoding="utf-8")))
    if example != go_keys:
        missing = sorted(go_keys - example)
        extra = sorted(example - go_keys)
        raise DocsError(
            ".env.example and internal/config disagree on environment keys "
            f"(missing from .env.example: {missing}; extra: {extra})"
        )
    if not example:
        raise DocsError("no environment keys found")
    return example


def check_env_inventory(root):
    keys = env_source_keys(root)
    for relative in ("README.md", "docs/agent-hosts.md"):
        text = read_text(root, relative)
        documented = set(TABLE_KEY.findall(text))
        missing = sorted(keys - documented)
        extra = sorted(documented - keys)
        if missing or extra:
            raise DocsError(
                f"{relative} environment table disagrees with source "
                f"(missing: {missing}; extra: {extra})"
            )
    for relative, pattern in COUNT_PATTERNS:
        text = read_text(root, relative)
        matches = pattern.findall(text)
        if not matches:
            raise DocsError(f"{relative} does not state the environment variable count")
        for value in matches:
            if int(value) != len(keys):
                raise DocsError(
                    f"{relative} states {value} environment variables, source has {len(keys)}"
                )
    return len(keys)


def permission_tokens(root):
    text = read_text(root, "internal/config/config.go")
    start = text.find("func ParsePermissions(")
    end = text.find("func (p Permissions) Configured()", start)
    if start < 0 or end < 0:
        raise DocsError("cannot locate ParsePermissions in internal/config/config.go")
    return set(PERMISSION_CASE.findall(text[start:end]))


def scope_actions(root):
    text = read_text(root, "internal/config/scopes.go")
    actions = set(SCOPE_ACTION.findall(text))
    if not actions:
        raise DocsError("cannot locate resource scope actions in internal/config/scopes.go")
    return actions


def check_capability_docs(root):
    permissions = permission_tokens(root)
    actions = scope_actions(root)
    for relative in ("README.md", "docs/agent-hosts.md"):
        text = read_text(root, relative)
        missing_permissions = sorted(
            token for token in permissions if f"`{token}`" not in text
        )
        missing_actions = sorted(action for action in actions if f"`{action}`" not in text)
        if missing_permissions or missing_actions:
            raise DocsError(
                f"{relative} omits capability tokens "
                f"(permissions: {missing_permissions}; scopes: {missing_actions})"
            )
    return len(permissions), len(actions)


def check_relative_links(root):
    checked = 0
    for path in sorted(root.rglob("*.md")):
        relative = path.relative_to(root)
        if any(part in SKIPPED_DIRS for part in relative.parts):
            continue
        # The site build copies docs/ here. Its links point to site routes.
        if relative.parts[:4] == ("site", "src", "content", "docs"):
            continue
        text = path.read_text(encoding="utf-8")
        in_fence = False
        for line in text.splitlines():
            if line.lstrip().startswith("```"):
                in_fence = not in_fence
                continue
            if in_fence:
                continue
            for target in MARKDOWN_LINK.findall(line):
                target = target.strip()
                if target.startswith(("<", "http://", "https://", "mailto:", "#")):
                    continue
                target = target.split("#", 1)[0].split("?", 1)[0]
                if not target:
                    continue
                candidate = (path.parent / target).resolve()
                try:
                    candidate.relative_to(root.resolve())
                except ValueError:
                    raise DocsError(f"{relative} links outside the repository: {target}")
                checked += 1
                if not candidate.exists():
                    raise DocsError(f"{relative} links to a missing target: {target}")
    if checked == 0:
        raise DocsError("no relative Markdown links found")
    return checked


def check_text_policy(root):
    """Markdown stays ASCII. The listed files may also hold letters."""
    for path in sorted(root.rglob("*.md")):
        relative = path.relative_to(root)
        if any(part in SKIPPED_DIRS for part in relative.parts):
            continue
        if relative.parts[:4] == ("site", "src", "content", "docs"):
            continue
        letters_allowed = relative.as_posix() in NON_ASCII_LETTER_FILES
        text = path.read_text(encoding="utf-8")
        for number, line in enumerate(text.split("\n"), start=1):
            for char in NON_ASCII.findall(line):
                if letters_allowed and char.isalpha() and 0x00C0 <= ord(char) <= 0x017F:
                    continue
                raise DocsError(
                    f"{relative}:{number} has the non-ASCII character U+{ord(char):04X}"
                )


def check_pull_request_template(root):
    """The contributor checklist names local checks that the Makefile defines.

    A target that the Makefile does not define is a dead instruction. The
    registry check reads the published Registry, so it fits a release pull
    request after publication only.
    """
    relative = str(PULL_REQUEST_TEMPLATE)
    text = read_text(root, relative)
    makefile = read_text(root, "Makefile")
    defined = set(MAKE_TARGET_DEFINITION.findall(makefile))
    if not defined:
        raise DocsError("Makefile defines no target")
    named = set(MAKE_CALL.findall(text))
    for target in ("check", "lint"):
        if target not in named:
            raise DocsError(f"{relative} must ask for 'make {target}'")
    for target in sorted(named - defined):
        raise DocsError(
            f"{relative} names 'make {target}', which the Makefile does not define"
        )
    for line in text.splitlines():
        if "make check-registry" in line and "after publication" not in line:
            raise DocsError(
                f"{relative} must ask for 'make check-registry' only for a "
                "release pull request after publication"
            )
    return len(named)


def check_bug_report_form(root):
    """The bug form asks for what decides the diagnosis of a report.

    A form that predates the permission model hides the cause: the capability
    list, the domain switches, the install path, and the -doctor output decide
    whether the macOS domains can work at all.
    """
    relative = str(BUG_REPORT_FORM)
    try:
        text = read_text(root, relative)
    except DocsError:
        raise DocsError(f"{relative} is missing, so no report can use the form")
    keys = env_source_keys(root)
    for name in sorted(set(ENV_NAME.findall(text)) - keys):
        raise DocsError(
            f"{relative} names {name}, which .env.example does not define"
        )
    fields = set(FIELD_ID.findall(text))
    for field, purpose in sorted(BUG_FORM_FIELDS.items()):
        if field not in fields:
            raise DocsError(f"{relative} has no field for {purpose}")
    if "ICLOUD_MCP_PERMISSIONS" not in text:
        raise DocsError(f"{relative} does not ask for ICLOUD_MCP_PERMISSIONS")
    for gate in HELPER_GATES:
        if gate not in text:
            raise DocsError(f"{relative} does not ask for {gate}")
    if "-doctor" not in text:
        raise DocsError(f"{relative} does not ask for the -doctor output")
    return len(fields)


def fuzz_targets(root):
    """Return the native fuzz targets of the tree, by package directory."""
    targets = {}
    for path in sorted((root / "internal").rglob("*_test.go")):
        names = set(FUZZ_FUNCTION.findall(path.read_text(encoding="utf-8")))
        if names:
            folder = path.parent.relative_to(root).as_posix()
            targets.setdefault(f"./{folder}", set()).update(names)
    if not targets:
        raise DocsError("no native fuzz target found under internal")
    return targets


def check_fuzz_targets(root):
    """Keep the fuzz table of docs/testing.md equal to the tree.

    The CI loop discovers targets, so the row for a package is the whole truth
    of it: a target that the table omits never appears in the documentation
    of the fuzz pass.
    """
    relative = str(FUZZ_PAGE)
    text = read_text(root, relative)
    documented = {}
    for package, cells in FUZZ_ROW.findall(text):
        documented.setdefault(package, set()).update(FUZZ_NAME.findall(cells))
    if not documented:
        raise DocsError(f"{relative} has no fuzz target table")
    targets = fuzz_targets(root)
    for package in sorted(set(documented) - set(targets)):
        raise DocsError(
            f"{relative} lists the package {package}, which holds no fuzz target"
        )
    for package in sorted(set(targets) - set(documented)):
        raise DocsError(f"{relative} omits the fuzz table row for {package}")
    for package in sorted(targets):
        missing = sorted(targets[package] - documented[package])
        if missing:
            raise DocsError(
                f"{relative} omits the fuzz targets {', '.join(missing)} of {package}"
            )
        extra = sorted(documented[package] - targets[package])
        if extra:
            raise DocsError(
                f"{relative} lists the fuzz targets {', '.join(extra)} of {package}, "
                "which the package does not define"
            )
    return sum(len(names) for names in targets.values())


def check_security_policy(root):
    """SECURITY.md states the read-only reach and the supported versions.

    Global read-only removes the helper writes as well, and a reader of the
    security policy must find the version policy here rather than in the
    contribution guide.
    """
    relative = str(SECURITY_PAGE)
    text = read_text(root, relative)
    lines = text.splitlines()
    start = next((index for index, line in enumerate(lines) if READ_ONLY_BULLET in line), None)
    if start is None:
        raise DocsError(f"{relative} has no {READ_ONLY_BULLET} bullet")
    bullet = [lines[start].partition(READ_ONLY_BULLET)[2]]
    for line in lines[start + 1 :]:
        if not line.strip() or line.startswith("- **"):
            break
        bullet.append(line)
    reach = " ".join(bullet)
    for domain in HELPER_DOMAINS:
        if domain not in reach:
            raise DocsError(f"{relative} read-only bullet omits {domain}")
    if SUPPORTED_VERSIONS not in text:
        raise DocsError(f"{relative} has no 'Supported versions' section")
    section = text.partition(SUPPORTED_VERSIONS)[2]
    if "latest minor release line only" not in section:
        raise DocsError(
            f"{relative} supported versions section must state the latest minor "
            "line only"
        )
    return len(HELPER_DOMAINS)


def check_docker_context(root):
    """Local env files stay out of the Docker build context.

    The Dockerfile copies the tree, so an ignored file reaches the build stage
    and the local build cache. The example stays, because the build reads it.
    """
    relative = str(DOCKERIGNORE)
    try:
        text = read_text(root, relative)
    except DocsError:
        raise DocsError(f"{relative} is missing, so docker build copies local secrets")
    lines = [line.strip() for line in text.splitlines()]
    patterns = [line for line in lines if line and not line.startswith("#")]
    if ".env*" not in patterns and ".env" not in patterns:
        raise DocsError(f"{relative} must exclude .env files")
    if ".env*" in patterns and "!.env.example" not in patterns:
        raise DocsError(f"{relative} must keep .env.example in the build context")
    if "!.env.example" in patterns and patterns.index("!.env.example") < patterns.index(
        ".env*" if ".env*" in patterns else ".env"
    ):
        raise DocsError(f"{relative} must keep .env.example after the .env exclusion")
    return len(patterns)


def public_text_files(root):
    """Return the public pages and site modules that the name rule covers."""
    files = []
    for pattern in PUBLIC_TEXT:
        files.extend(
            path
            for path in sorted(root.glob(pattern))
            if not any(part in SKIPPED_DIRS for part in path.relative_to(root).parts)
        )
    return files


def check_other_project_names(root):
    """No public page names another iCloud or Apple MCP server.

    A comparison page dates quickly and speaks for projects that this one does
    not control. The licence attribution stays, and so does the notices file.
    """
    scanned = 0
    for path in public_text_files(root):
        relative = path.relative_to(root).as_posix()
        if relative == ATTRIBUTION_PAGE:
            continue
        text = path.read_text(encoding="utf-8")
        if relative == "README.md" and ATTRIBUTION_CUT in text:
            text = text.partition(ATTRIBUTION_CUT)[0]
        scanned += 1
        for number, line in enumerate(text.split("\n"), start=1):
            for name in OTHER_PROJECTS:
                if name in line:
                    raise DocsError(
                        f"{relative}:{number} names another iCloud MCP project: {name}"
                    )
    if scanned == 0:
        raise DocsError("no public page found")
    return scanned


def check_release_version(root):
    try:
        server = json.loads(read_text(root, "server.json"))
    except json.JSONDecodeError as exc:
        raise DocsError(f"cannot parse server.json: {exc}") from exc
    version = server.get("version")
    if not isinstance(version, str) or not version:
        raise DocsError("server.json version is missing")
    changelog = read_text(root, "CHANGELOG.md")
    if not re.search(rf"^## \[{re.escape(version)}\] - \d{{4}}-\d{{2}}-\d{{2}}$", changelog, re.MULTILINE):
        raise DocsError(f"CHANGELOG.md has no dated section for {version}")
    return version


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    root = Path(argv[0]).resolve() if argv else Path.cwd().resolve()
    try:
        keys = check_env_inventory(root)
        permissions, actions = check_capability_docs(root)
        links = check_relative_links(root)
        check_text_policy(root)
        make_targets = check_pull_request_template(root)
        bug_fields = check_bug_report_form(root)
        fuzz = check_fuzz_targets(root)
        read_only_domains = check_security_policy(root)
        docker_patterns = check_docker_context(root)
        pages = check_other_project_names(root)
        version = check_release_version(root)
    except DocsError as exc:
        print(f"documentation error: {exc}", file=sys.stderr)
        return 1
    print(
        "documentation checks passed: "
        f"{keys} environment keys, {permissions} capability tokens, "
        f"{actions} scope actions, {links} relative links, "
        f"{make_targets} pull request make targets, {bug_fields} bug form "
        f"fields, {fuzz} fuzz targets, {read_only_domains} read-only domains, "
        f"{docker_patterns} docker ignore patterns, {pages} public pages "
        f"without another project, version {version}"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
