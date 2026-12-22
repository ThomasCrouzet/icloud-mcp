#!/usr/bin/env python3
"""Check public documentation against the implementation and itself.

Checks:
    Environment keys: .env.example, internal/config source, and the table in
    docs/agent-hosts.md agree on the exact key set. The README, that page,
    docs/architecture.md, and the header line of .env.example state the same
    count. The README has no such table.
    If it gets one, that table must have the same key set.
    Capability tokens: every accepted ICLOUD_MCP_PERMISSIONS token and every
    resource-scope action is documented in docs/agent-hosts.md. The README
    states the permission count.
    Relative links: every local Markdown link target exists. A link with an
    anchor to a Markdown file, or to the same page, names a heading or an
    explicit id attribute of that file.
    README anchors: the README keeps the anchors that server.json and other
    published metadata link to.
    Pull request template: the contributor checklist names local make targets
    that the Makefile defines, and the registry check only for a release pull
    request after publication.
    Bug report form: the form asks for the operating system, the install
    method, the ICLOUD_MCP_PERMISSIONS list with the domain switches, and the
    -doctor output, and it names no environment key that .env.example lacks.
    Fuzz targets: the table in docs/testing.md lists every native fuzz target
    of the tree, and no target that the tree lacks. The fuzz smoke step of
    ci.yml and the weekly fuzz workflow run each package that holds a target.
    Security policy: SECURITY.md states which domains global read-only removes
    and which versions receive a security fix.
    Docker context: .dockerignore keeps local .env files out of the build
    context and keeps .env.example in it.
    Release metadata: server.json and CHANGELOG.md share one version.
    Direct dependencies: the table of docs/architecture.md names each direct
    requirement of go.mod with its exact version, and states their count.
    Quickstart install paragraph: the paragraph on the Linux install and the
    binary path is the same text in the eight host quickstarts of
    docs/quickstart/. A drift in one file fails the check.
    Notices: THIRD_PARTY_NOTICES.md ships in every archive. It names each
    requirement of go.mod, direct or indirect, with its exact version.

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
# The README check also reads a key without backticks or in lowercase.
README_TABLE_KEY = re.compile(
    r"^\|\s*`?(ICLOUD_[A-Z0-9_]+)`?\s*\|", re.MULTILINE | re.IGNORECASE
)
PERMISSION_CASE = re.compile(r'case "([a-z][a-z.]+)":')
SCOPE_ACTION = re.compile(r'Resource\w+\s*=\s*"([a-z][a-z.]+)"')
MARKDOWN_LINK = re.compile(r"!?\[[^\]]*\]\(([^)]+)\)")
HEADING = re.compile(r"^(#{1,6})\s+(.*?)\s*#*\s*$")
EXPLICIT_ID = re.compile(r"""\bid=["']([^"']+)["']""")
# Published links point to these README anchors: server.json websiteUrl and
# the MCPB homepage use quick-start, and older listings use the others.
README_ANCHORS = ("quick-start", "get-started", "configuration", "mcp-tools", "security-summary")
NON_ASCII = re.compile(r"[^\t -~]")
# The French landing page is the one Markdown file that may hold letters
# outside ASCII. French without accents is incorrect French. The
# "public text policy" step in .github/workflows/ci.yml excludes the same path.
NON_ASCII_LETTER_FILES = {"docs/fr.md"}
SKIPPED_DIRS = {".git", "bin", "dist", "node_modules", ".astro"}
PULL_REQUEST_TEMPLATE = Path(".github/PULL_REQUEST_TEMPLATE.md")
MAKE_CALL = re.compile(r"`make ([a-z][a-z0-9-]*)")
# The registry check reads the published release, so its line in the pull
# request template must say that it belongs to a release and follows
# publication. Any wording that says both passes.
REGISTRY_LINE_RELEASE = re.compile(r"\brelease\b", re.IGNORECASE)
REGISTRY_LINE_PUBLICATION = re.compile(r"publish|publication", re.IGNORECASE)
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
FUZZ_FUNCTION = re.compile(r"^func (Fuzz[A-Za-z0-9_]*)\(.*\*testing\.F\)", re.MULTILINE)
FUZZ_ROW = re.compile(r"^\| `(\./[^`]+)` \| (.+) \|$", re.MULTILINE)
FUZZ_NAME = re.compile(r"`(Fuzz[A-Za-z0-9_]+)`")
FUZZ_CI = Path(".github/workflows/ci.yml")
FUZZ_WEEKLY = Path(".github/workflows/fuzz.yml")
FUZZ_WEEKLY_PACKAGES = re.compile(r'^\s*packages="([^"]*)"\s*$', re.MULTILINE)
DOCKERIGNORE = Path(".dockerignore")
SECURITY_PAGE = Path("SECURITY.md")
READ_ONLY_BULLET = "**Global read-only:**"
SUPPORTED_VERSIONS = "## Supported versions"
HELPER_DOMAINS = ("Reminders", "iCloud Drive", "Photos")
HELPER_GATES = (
    "ICLOUD_MCP_ENABLE_REMINDERS",
    "ICLOUD_MCP_ENABLE_DRIVE",
    "ICLOUD_MCP_ENABLE_PHOTOS",
    "ICLOUD_MCP_ENABLE_MUSIC",
)
COUNT_PATTERNS = (
    (Path("README.md"), re.compile(r"exactly \*\*(\d+) product environment variables\*\*")),
    (Path("docs/agent-hosts.md"), re.compile(r"Exactly \*\*(\d+)\*\* product environment variables")),
    (Path("docs/agent-hosts.md"), re.compile(r"for all (\d+) product variables")),
    (Path("docs/architecture.md"), re.compile(r"reads and validates the (\d+) environment variables")),
)
ENV_EXAMPLE_COUNT = re.compile(r"It recognizes only the (\d+) product variables below\.")
README_PERMISSION_COUNT = re.compile(r"\*\*(\d+) permissions\*\*")
DEPENDENCY_PAGE = Path("docs/architecture.md")
GO_MOD_REQUIREMENT = re.compile(r"^(?:require )?\s*([\w.-]+\.[\w.-]+/\S+) (v\S+)", re.MULTILINE)
NOTICE_MODULE = re.compile(r"([\w.-]+\.[\w.-]+/[^\s`]+)`? [`(]?(v\d[\w.+-]*\w)")
DEPENDENCY_SECTION = "## Direct dependencies"
DEPENDENCY_ROW = re.compile(r"^\|\s*`([^`]+)`\s*\|\s*`([^`]+)`\s*\|", re.MULTILINE)
DEPENDENCY_COUNT = re.compile(r"exactly \*\*(\d+)\*\* direct\s+requirements")
GO_REQUIRE = re.compile(r"^(?:require\s+)?(\S+)\s+(v\S+)(\s*//.*)?$")

# Deprecated variables that grant nothing. The host table and the comment
# above the key in .env.example both say so, so neither reads like a switch.
DEPRECATED_IGNORED_KEYS = ("ICLOUD_MCP_ENABLE_MAIL_WRITE", "ICLOUD_MCP_ENABLE_MAIL_SEND")
DEPRECATED_IGNORED_TABLE = "Ignored. Use the `mail.*` permissions."
DEPRECATED_IGNORED_EXAMPLE = "# Ignored. Use the mail.* permissions."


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
    relative = "docs/agent-hosts.md"
    documented = set(TABLE_KEY.findall(read_text(root, relative)))
    missing = sorted(keys - documented)
    extra = sorted(documented - keys)
    if missing or extra:
        raise DocsError(
            f"{relative} environment table disagrees with source "
            f"(missing: {missing}; extra: {extra})"
        )
    # The README has no environment table. If one comes back, it must be exact.
    in_readme = {key.upper() for key in README_TABLE_KEY.findall(read_text(root, "README.md"))}
    if in_readme and in_readme != keys:
        raise DocsError(
            "README.md environment table disagrees with source "
            f"(missing: {sorted(keys - in_readme)}; extra: {sorted(in_readme - keys)})"
        )
    host_rows = {
        match.group(1): match.group(0)
        for match in re.finditer(r"^\|\s*`(ICLOUD_[A-Z0-9_]+)`\s*\|.*$", read_text(root, relative), re.MULTILINE)
    }
    example_lines = read_text(root, ".env.example").splitlines()
    for key in DEPRECATED_IGNORED_KEYS:
        if key not in keys:
            continue
        index = next(i for i, line in enumerate(example_lines) if line.startswith(key + "="))
        comment = []
        for line in reversed(example_lines[:index]):
            if not line.startswith("#"):
                break
            comment.append(line)
        if DEPRECATED_IGNORED_TABLE not in host_rows.get(key, "") or DEPRECATED_IGNORED_EXAMPLE not in comment:
            raise DocsError(
                f"{key} must say {DEPRECATED_IGNORED_TABLE!r} in the {relative} table "
                "and above its key in .env.example"
            )
    # The header of .env.example states the count too. Its line is a claim to a
    # reader who has only that file.
    stated = ENV_EXAMPLE_COUNT.findall(read_text(root, ".env.example"))
    if not stated:
        raise DocsError(".env.example does not state the environment variable count")
    for value in stated:
        if int(value) != len(keys):
            raise DocsError(
                f".env.example states {value} product variables, source has {len(keys)}"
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
    relative = "docs/agent-hosts.md"
    text = read_text(root, relative)
    missing_permissions = sorted(token for token in permissions if f"`{token}`" not in text)
    missing_actions = sorted(action for action in actions if f"`{action}`" not in text)
    if missing_permissions or missing_actions:
        raise DocsError(
            f"{relative} omits capability tokens "
            f"(permissions: {missing_permissions}; scopes: {missing_actions})"
        )
    stated = README_PERMISSION_COUNT.findall(read_text(root, "README.md"))
    if not stated:
        raise DocsError("README.md does not state the permission count")
    for value in stated:
        if int(value) != len(permissions):
            raise DocsError(
                f"README.md states {value} permissions, source has {len(permissions)}"
            )
    return len(permissions), len(actions)


def github_slug(text):
    """Return the anchor that GitHub and the docs site give a heading."""
    text = re.sub(r"!?\[([^\]]*)\]\([^)]*\)", r"\1", text)
    text = text.replace("`", "").replace("**", "").replace("*", "")
    text = re.sub(r"\s+", " ", text).strip().lower()
    return re.sub(r"[^\w\- ]", "", text).replace(" ", "-")


def markdown_anchors(path, cache):
    """Return the heading anchors and the explicit ids of one Markdown file."""
    if path in cache:
        return cache[path]
    anchors = set()
    seen = {}
    in_fence = False
    for line in path.read_text(encoding="utf-8").splitlines():
        if line.lstrip().startswith(("```", "~~~")):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        anchors.update(EXPLICIT_ID.findall(line))
        match = HEADING.match(line)
        if match:
            base = github_slug(match.group(2))
            count = seen.get(base, 0)
            seen[base] = count + 1
            anchors.add(base if count == 0 else f"{base}-{count}")
    cache[path] = anchors
    return anchors


def check_relative_links(root):
    checked = 0
    anchor_cache = {}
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
                if target.startswith(("<", "http://", "https://", "mailto:")):
                    continue
                link = target
                target, _, anchor = target.partition("#")
                target = target.split("?", 1)[0]
                if not target:
                    if anchor and anchor not in markdown_anchors(path, anchor_cache):
                        raise DocsError(f"{relative} links to a missing anchor: {link}")
                    continue
                candidate = (path.parent / target).resolve()
                try:
                    candidate.relative_to(root.resolve())
                except ValueError:
                    raise DocsError(f"{relative} links outside the repository: {target}")
                checked += 1
                if not candidate.exists():
                    raise DocsError(f"{relative} links to a missing target: {target}")
                if (
                    anchor
                    and candidate.suffix == ".md"
                    and candidate.is_file()
                    and anchor not in markdown_anchors(candidate, anchor_cache)
                ):
                    raise DocsError(f"{relative} links to a missing anchor: {link}")
    if checked == 0:
        raise DocsError("no relative Markdown links found")
    return checked


def check_readme_anchors(root):
    """The README keeps the anchors that published metadata links to.

    A registry listing or an installed bundle cannot follow a renamed heading,
    so each of these anchors must stay in README.md.
    """
    anchors = markdown_anchors(root / "README.md", {})
    for anchor in README_ANCHORS:
        if anchor not in anchors:
            raise DocsError(f"README.md has no anchor {anchor}")
    try:
        server = json.loads(read_text(root, "server.json"))
    except json.JSONDecodeError as exc:
        raise DocsError(f"cannot parse server.json: {exc}") from exc
    website = server.get("websiteUrl", "")
    if isinstance(website, str) and "#" in website:
        anchor = website.partition("#")[2]
        if anchor not in anchors:
            raise DocsError(
                f"server.json websiteUrl names the README anchor {anchor}, "
                "which README.md does not define"
            )
    return len(README_ANCHORS)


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
        if "make check-registry" not in line:
            continue
        # The intent matters, not one wording: the registry check reads a
        # published release, so its line must say both.
        if not (
            REGISTRY_LINE_RELEASE.search(line) and REGISTRY_LINE_PUBLICATION.search(line)
        ):
            raise DocsError(
                f"{relative} must qualify 'make check-registry' as a release "
                "step that runs after publication"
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
    ci_text = read_text(root, str(FUZZ_CI))
    ci_calls = set(re.findall(r"^\s*run_fuzz_targets (\S+)\s*$", ci_text, re.MULTILINE))
    weekly = FUZZ_WEEKLY_PACKAGES.findall(read_text(root, str(FUZZ_WEEKLY)))
    weekly_packages = {package for line in weekly for package in line.split()}
    for package in sorted(targets):
        if f"{package}/" not in ci_calls:
            raise DocsError(
                f"{FUZZ_CI} does not run the fuzz targets of {package} in the fuzz smoke step"
            )
        if f"{package}/" not in weekly_packages:
            raise DocsError(f"{FUZZ_WEEKLY} does not run the fuzz targets of {package}")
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


def go_mod_direct_requirements(root):
    """Return the direct requirements of go.mod, module to version."""
    requirements = {}
    in_block = False
    for raw in read_text(root, "go.mod").splitlines():
        line = raw.strip()
        if line.startswith("require ("):
            in_block = True
            continue
        if in_block and line == ")":
            in_block = False
            continue
        if not (in_block or line.startswith("require ")):
            continue
        match = GO_REQUIRE.match(line)
        if match and "indirect" not in (match.group(3) or ""):
            requirements[match.group(1)] = match.group(2)
    if not requirements:
        raise DocsError("go.mod has no direct requirement")
    return requirements


def go_mod_requirements(root):
    """Return every requirement of go.mod, module to version."""
    return dict(GO_MOD_REQUIREMENT.findall(read_text(root, "go.mod")))


def check_third_party_notices(root):
    """Keep the versions of THIRD_PARTY_NOTICES.md equal to go.mod."""
    relative = "THIRD_PARTY_NOTICES.md"
    listed = {}
    for line in read_text(root, relative).splitlines():
        if line.startswith(("- `", "## ")):
            for module, version in NOTICE_MODULE.findall(line):
                if module in listed:
                    raise DocsError(f"{relative} lists {module} more than once")
                listed[module] = version
    required = go_mod_requirements(root)
    for module in sorted(set(listed) - set(required)):
        raise DocsError(f"{relative} lists {module}, which go.mod does not require")
    for module in sorted(set(required) - set(listed)):
        raise DocsError(f"{relative} omits {module}")
    for module in sorted(required):
        if listed[module] != required[module]:
            raise DocsError(
                f"{relative} lists {module} {listed[module]}, "
                f"go.mod requires {required[module]}"
            )
    return len(required)


QUICKSTART_DIR = "docs/quickstart"
QUICKSTART_HOSTS = (
    "claude-code",
    "claude-desktop",
    "codex",
    "cursor",
    "generic",
    "hermes",
    "vscode",
    "zed",
)
QUICKSTART_INSTALL_START = "The cask links `icloud-mcp`"


def quickstart_install_paragraph(root, relative):
    text = read_text(root, relative)
    for paragraph in re.split(r"\n[ \t]*\n", text):
        if paragraph.startswith(QUICKSTART_INSTALL_START):
            return paragraph.strip()
    raise DocsError(f"{relative}: no Linux install paragraph (it starts with {QUICKSTART_INSTALL_START!r})")


def check_quickstart_install_paragraphs(root):
    """The Linux install paragraph is the same text in every host quickstart.

    Eight pages repeat it, and one edit of seven of them leaves the eighth with
    an old claim (#417). The first page is the reference.
    """
    reference = None
    for host in QUICKSTART_HOSTS:
        relative = f"{QUICKSTART_DIR}/{host}.md"
        paragraph = quickstart_install_paragraph(root, relative)
        if reference is None:
            reference = (relative, paragraph)
        elif paragraph != reference[1]:
            raise DocsError(
                f"{relative}: the Linux install paragraph differs from {reference[0]}"
            )
    return len(QUICKSTART_HOSTS)


def check_direct_dependencies(root):
    """Keep the dependency table of docs/architecture.md equal to go.mod.

    A reader uses the table to audit what the binary links. A version that
    differs from go.mod makes the table untrustworthy.
    """
    relative = str(DEPENDENCY_PAGE)
    text = read_text(root, relative)
    if DEPENDENCY_SECTION not in text:
        raise DocsError(f"{relative} has no '{DEPENDENCY_SECTION}' section")
    section = text.partition(DEPENDENCY_SECTION)[2]
    following = re.search(r"^## ", section, re.MULTILINE)
    if following:
        section = section[: following.start()]
    listed = {}
    for module, version in DEPENDENCY_ROW.findall(section):
        listed[module] = version
    required = go_mod_direct_requirements(root)
    for module in sorted(set(listed) - set(required)):
        raise DocsError(
            f"{relative} lists {module}, which go.mod does not require directly"
        )
    for module in sorted(set(required) - set(listed)):
        raise DocsError(f"{relative} omits the direct dependency {module}")
    for module in sorted(required):
        if listed[module] != required[module]:
            raise DocsError(
                f"{relative} lists {module} {listed[module]}, "
                f"go.mod requires {required[module]}"
            )
    stated = DEPENDENCY_COUNT.findall(section)
    if not stated:
        raise DocsError(f"{relative} does not state the direct requirement count")
    for value in stated:
        if int(value) != len(required):
            raise DocsError(
                f"{relative} states {value} direct requirements, go.mod has {len(required)}"
            )
    return len(required)


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    root = Path(argv[0]).resolve() if argv else Path.cwd().resolve()
    try:
        keys = check_env_inventory(root)
        permissions, actions = check_capability_docs(root)
        links = check_relative_links(root)
        readme_anchors = check_readme_anchors(root)
        check_text_policy(root)
        make_targets = check_pull_request_template(root)
        bug_fields = check_bug_report_form(root)
        fuzz = check_fuzz_targets(root)
        read_only_domains = check_security_policy(root)
        docker_patterns = check_docker_context(root)
        version = check_release_version(root)
        quickstarts = check_quickstart_install_paragraphs(root)
        dependencies = check_direct_dependencies(root)
        notices = check_third_party_notices(root)
    except DocsError as exc:
        print(f"documentation error: {exc}", file=sys.stderr)
        return 1
    print(
        "documentation checks passed: "
        f"{keys} environment keys, {permissions} capability tokens, "
        f"{actions} scope actions, {links} relative links, "
        f"{readme_anchors} README anchors, "
        f"{make_targets} pull request make targets, {bug_fields} bug form "
        f"fields, {fuzz} fuzz targets, {read_only_domains} read-only domains, "
        f"{docker_patterns} docker ignore patterns, version {version}, "
        f"{quickstarts} quickstart install paragraphs, "
        f"{dependencies} direct dependencies, {notices} third-party notices"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
