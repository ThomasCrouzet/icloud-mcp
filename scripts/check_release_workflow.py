#!/usr/bin/env python3
"""Guard the release workflows that build, sign, package, and publish assets.

Checks:
    Secret handling: a secret reference may appear only in a step env or a step
    with value inside sign-macos. A reference in a job env, in a shell line, in
    another job, or in the toJSON(secrets) form is an error. The runner
    substitutes a step env value before the shell starts; a shell line reaches
    the process table and the log.
    Signing isolation: sign-macos runs on GitHub-hosted macOS, declares the
    release environment, reads exactly the seven Apple secrets, and runs no
    checkout, no repository script, no package manager, no cache action, and no
    binary built from this repository.
    Signing gates: the hardened runtime, timestamp, identifier, team identifier,
    architecture, notarization, and install assessment gates are present and
    blocking. The certificate and the App Store Connect key are deleted as soon
    as they are unused. No step staples a bare Mach-O file.
    Order: the packaging job compares the packed executable with the digest that
    the signing job reports, packages it with make release-package, and fails a
    tag run that has no signature. The digest name is bound to the signing job
    output on both consuming steps, and the unsigned bytes may enter the
    packaging input only in the step that runs when signing was skipped.
    Conditions: no continue-on-error, no extra step condition, and exact job
    conditions for the signing, packaging, smoke, and release jobs, so a
    dispatch cannot publish and a skipped signing job cannot skip native
    validation.
    Publication: the checksums loop carries a blocking cosign verification, and
    the registry verification keeps the signed-platform rule. Each capability
    probe names exactly its own flag, so the rule cannot downgrade to a warning.
    A job that passes --require-cosign installs cosign in an earlier step, with
    a commit-pinned installer and the release version that the tests use.
    scripts/test_scripts_hygiene.py checks that the Makefile check-registry and
    check-workflows targets keep their commands, and this guard checks that the
    check-workflows target keeps that test, so neither can leave unseen.
    SBOM: the sbom job holds no environment and no secret, runs only for a tag
    or an explicit native dispatch, and installs one tool pinned by version and
    module checksum through the Go module proxy. Its step builds the SBOM with
    scripts/sbom.py. The packaging job needs that job, adds the SBOM to the
    release checksums, and verifies it with scripts/check_release.py sbom. The
    record step follows every checksums writer and precedes the candidate
    digests. The release job signs, attests, and publishes the SBOM with the
    other assets, tests that every published asset has a signature and a
    certificate, and publishes only after that test. No step of the sbom,
    release-candidates, release, or registry publish job hides a failure with
    `|| true`, `|| :`, `|| exit 0`, or `set +e`.
    Arrays: a step that assigns an empty array expands it with the
    ${name[@]+"${name[@]}"} form. bash 3.2, which the macOS runners use,
    reports an unbound variable for the bare form under set -u.
    Helper: build-helper builds the macOS helper on macOS without Apple
    material and without an environment. sign-macos signs the helper bundle with
    the hardened runtime and the calendars entitlement, notarizes it with the
    binary, staples its ticket, and verifies it with the install and exec
    assessments. The inline entitlements equal helper/macos/
    IcloudMcpHelper.entitlements. The packaging job binds the helper digest to
    the signing job output, unpacks the helper with its modes, and requires it
    in the darwin archive and bundle. The native smoke runs the helper check on
    the darwin leg.
    Helper identity: the ad hoc bundle check, the helper signature check, the
    codesign requirement, and the archive listing filter carry the bundle
    identifier and the app name that helper/macos/Info.plist declares. The
    helper build, sign, and packaging jobs hold no earlier identifier or app
    name, because one stale line fails the ad hoc CI job or a release job.
    Rerun: the release step reads the release of the tag before it creates one.
    It creates only for an absent release, skips for a release that holds the
    candidate assets, and stops before any upload for every other state and for
    every API error. release-build, sbom, and release set cache: false on
    actions/setup-go.
    Cask: update-homebrew-tap runs after release, in the release environment,
    reads only HOMEBREW_TAP_DEPLOY_KEY in one step env, pins the GitHub host key,
    checks the checksum of the darwin-arm64, linux-amd64, and linux-arm64
    archives, refuses an unresolved placeholder, and removes
    the key. No step of ci.yml uses a docker:// reference, quoted or not. The pin of every action to a
    full commit SHA is a repository setting, not a rule of this guard. The cask template
    keeps the app and binary stanzas, the bare macos symbol, and the livecheck.
    The helper app, its uninstall stanza, its caveats, and the macOS
    requirements stay inside on_macos. on_linux holds the on_arm and on_intel
    blocks, each with its own checksum line and archive line, and no other line:
    a comment, an =begin block, or an extra stanza is refused.
    Dependabot: a pull_request run uses the workflow file of the pull request,
    so a job that runs dependabot/fetch-metadata with a write token skips the
    updates of that action, and .github/dependabot.yml keeps that action out of
    every github-actions group, so its branch name stays visible to the job.
    Timeouts: the go test and fuzz smoke steps of the required ci job carry a
    step limit, and the job limit holds both step limits plus the measured
    time of the other steps, so a slow tag run does not stop a release.
    Path filter: the required ci job classifies the changed paths with
    scripts/ci_paths.py in a step that always runs. The job has no needs and
    no condition. Each step condition is the exact heavy condition, except the
    fuzz smoke condition, and the documentation, guard, and text checks always
    run. The macOS helper job runs under the exact helper condition of the
    changes job.

The parser reads the workflow subset that these files use: mappings, block
scalars, and sequences of mappings. Run from the repository root:

    python3 scripts/check_release_workflow.py .

Exit status is zero only when every check passes. The command uses no network
and no third-party module.
"""

import re
import sys
from collections import Counter
from pathlib import Path

WORKFLOW_DIR = Path(".github/workflows")
DEPENDABOT_CONFIG = Path(".github/dependabot.yml")
FETCH_METADATA = "dependabot/fetch-metadata"
FETCH_METADATA_SKIP = "!contains(github.event.pull_request.head.ref, 'dependabot/fetch-metadata')"
# The write-token job runs only under this exact condition. A guard that parses
# expressions can be fooled by literals, interpolation, or inverted groups, so
# any change to the condition must update this constant on purpose.
AUTO_MERGE_CONDITION = " && ".join(
    (
        "github.event.pull_request.user.login == 'dependabot[bot]'",
        "github.event.pull_request.head.repo.full_name == github.repository",
        "startsWith(github.event.pull_request.head.ref, 'dependabot/')",
        FETCH_METADATA_SKIP,
        "github.event.pull_request.draft == false",
    )
)
# A 0.x minor update may break the API, and a pre-release may change without
# notice, so both keep a human decision. A GitHub expression cannot compare the
# previous version, so one step classifies the update and both later steps read
# its output. A missing classification leaves auto-merge off.
AUTO_MERGE_JOB = "enable-auto-merge"
UPDATE_CLASS_STEP = "Classify the update"
AUTO_MERGE_STEP = "Enable auto-merge for an accepted update"
AUTO_APPROVE_STEP = "Approve configured routine updates"
AUTO_MERGE_GATE = "steps.update_class.outputs.auto_merge == 'true'"
AUTO_APPROVE_GATE = "vars.DEPENDABOT_AUTO_APPROVE == 'true' && " + AUTO_MERGE_GATE
UPDATE_CLASS_REQUIRED = (
    "set -euo pipefail",
    "auto_merge=false",
    "''|0.*|*-*) return 1",
    "*-*) return 0 ;;",
    "version-update:semver-patch)",
    'if ! pre_release "$previous" && ! pre_release "$new"; then',
    "version-update:semver-minor)",
    'if stable "$previous" && stable "$new"; then',
    'echo "auto_merge=$auto_merge" >>"$GITHUB_OUTPUT"',
)
# needs.secrets.result names a job, not a secret, so it must not match.
SECRET_REFERENCE = re.compile(
    r"toJSON\s*\(\s*secrets\s*\)|(?<!needs\.)secrets\s*[.\[]"
)
SECRET_NAME = re.compile(r"secrets\.([A-Za-z0-9_]+)")
PINNED_ARTIFACT = re.compile(r"^actions/(?:download|upload)-artifact@[0-9a-f]{40}$")
BLOCK_SCALAR = ("|", "|-", "|+", ">", ">-", ">+")
BUNDLE_ID_PLIST = re.compile(
    r"<key>CFBundleIdentifier</key>\s*<string>([^<]+)</string>"
)
SIGN_JOB = "sign-macos"
HELPER_JOB = "build-helper"
# Joined at run time on purpose: a Go test forbids this word in every build file.
DEV_TAG = "".join(["icloudmcp_dev", "_adhoc_helper"])
TAP_JOB = "update-homebrew-tap"
TAP_SECRET = "HOMEBREW_TAP_DEPLOY_KEY"
TAP_SECRET_STEP = "Update the tap repository"
HELPER_ARTIFACT = "release-helper-unsigned-"
ENTITLEMENTS_FILE = Path("helper/macos/IcloudMcpHelper.entitlements")
CASK_TEMPLATE = Path(".github/homebrew/icloud-mcp.rb.template")
# The helper domains that need a macOS privacy grant.
CAVEAT_DOMAINS = ("Reminders", "iCloud Drive", "Photos")
BUILD_CONDITION = (
    "(github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')) || "
    "(github.event_name == 'workflow_dispatch' && inputs.native)"
)
HELPER_NEEDS = ("ci", "checks", "fuzz-smoke", "secrets", "release-metadata", "reminders-helper")
SIGN_STEP_ORDER = (
    "Unpack the unsigned helper",
    "Import the signing identity",
    "Sign the darwin binary",
    "Sign the Reminders helper",
    "Notarize the darwin binary and the helper",
    "Staple the helper ticket",
    "Verify the signature and the notarization",
    "Record the signed digest",
    "Upload the signed darwin binary",
    "Remove the signing material",
)
GITHUB_HOST_KEY = (
    "github.com ssh-ed25519 "
    "AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
)
PACKAGING_JOB = "release-candidates"
RELEASE_JOB = "release"
BUILD_JOB = "release-build"
# The SBOM job. The tool pin carries the module version and the module
# checksum, and the job holds no environment, so no signing material reaches
# the process that reads the dependency graph.
SBOM_JOB = "sbom"
SBOM_TOOL_MODULE = "github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod"
SBOM_TOOL_VERSION = "v1.12.0"
SBOM_TOOL_MODULE_SUM = "h1:OuFUYNhnjpju7RNArOVPPchFPWNobGfhrHODDPKcgZs="
SBOM_TOOL_INSTALL = (
    'GOBIN="${RUNNER_TEMP}/bin" go install '
    f"{SBOM_TOOL_MODULE}@{SBOM_TOOL_VERSION}"
)
SBOM_STEP = "Build the SBOM"
SBOM_UPLOAD_STEP = "Upload the SBOM"
SBOM_CHECKSUM_STEP = "Record the SBOM in the release checksums"
SBOM_ARTIFACT = "release-sbom-"
SBOM_ASSET = '"dist/icloud-mcp-${tag}-sbom.cdx.json"'
SBOM_ATTEST_PATH = "dist/icloud-mcp-${{ github.ref_name }}-sbom.cdx.json"
SBOM_GENERATE = "python3 scripts/sbom.py build"
SBOM_CHECK = "python3 scripts/check_release.py sbom"
SBOM_NEEDS = ("ci", "checks", "fuzz-smoke", "secrets", "release-metadata")
# The cosign loop, the assets array, and the signature counts must name every
# published file. A new asset changes this number on purpose.
PUBLISH_ASSET_COUNT = "8"
# The release path: these jobs build, package, and publish the assets. A
# suppressed error in one of their steps publishes an unsigned or unlisted
# asset, or skips a check without a message.
RELEASE_PATH_JOBS = (SBOM_JOB, PACKAGING_JOB, RELEASE_JOB)
PUBLISH_JOB = "publish"
# The forms that hide a failure. The shell still exits zero for the line, so a
# later gate sees a clean run.
ERROR_SUPPRESSION = (
    re.compile(r"\|\|\s*(?:\S*/)?(?:true|:)(?:\s|;|$)"),
    re.compile(r"\|\|\s*(?:\S*/)?exit\s+0(?:\s|;|$)"),
    re.compile(r"(?<![\w-])set\s+\+e(?:\s|$)"),
)
# A step that assigns an empty array must expand it with the
# ${name[@]+"${name[@]}"} form. bash 3.2, which the macOS runners use, reports
# an unbound variable for the bare expansion of an empty array under set -u.
EMPTY_ARRAY_ASSIGNMENT = re.compile(r"(\w+)=\(\s*\)")
COSIGN_SIGNATURE_STEP = "Cosign keyless signatures"
# The three consecutive lines that bind the signed set: one assignment, one
# count test, one loop. A line between them, or a slice, narrows the set that
# cosign signs.
COSIGN_FILES_ASSIGNMENT = (
    'files=(icloud-mcp-"$tag"-*.tar.gz icloud-mcp-"$tag"-*.mcpb '
    'icloud-mcp-"$tag"-checksums.txt icloud-mcp-"$tag"-sbom.cdx.json)'
)
COSIGN_COUNT_ASSERTION = f'test "${{#files[@]}}" -eq {PUBLISH_ASSET_COUNT}'
COSIGN_LOOP = 'for f in "${files[@]}"; do'
SIGNED_ASSET_LOOP = 'for asset in "${assets[@]}"; do'
# The version output of the step that resolves the release version.
VERSION_STEP_OUTPUT = "${{ steps.version.outputs.value }}"
CANDIDATE_DIGEST_STEP = "Record candidate digests"
PACKAGE_ARCHIVES_STEP = "Package the archives from the signed binaries"
# A tag name reaches the signing job from any commit. The first release job
# fails a tag that is not an ancestor of origin/main, before any signing,
# notarization, or publication step runs.
TAG_GUARD_STEP = "Verify the tag is on the main branch"
# The step that turns a tag into the release version. The tag reaches the script
# through the environment, because a ref name may hold shell metacharacters.
VERSION_STEP = "Resolve release version"
TAG_BINDING = "${{ github.ref_name }}"
TAG_GUARD_CONDITION = "github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')"
TAG_GUARD_BODY = (
    "set -euo pipefail",
    'git fetch --no-tags --force origin "refs/heads/main:refs/remotes/origin/main"',
    'if ! git merge-base --is-ancestor "$GITHUB_SHA" refs/remotes/origin/main; then',
    'echo "The tagged commit $GITHUB_SHA is not an ancestor of main." >&2',
    "exit 1",
    "fi",
)
RELEASE_CONDITION = "github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')"
# The dispatch leg of the signing job names main. A substring test would accept
# a widened condition, so the whole expression is compared.
SIGN_CONDITION = (
    "(github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')) || "
    "(github.event_name == 'workflow_dispatch' && inputs.native && "
    "github.ref == 'refs/heads/main')"
)
# !cancelled() instead of always(): a cancelled run must not start more jobs.
PACKAGING_CONDITION = (
    "${{ !cancelled() && needs.ci.result == 'success' && "
    "needs.secrets.result == 'success' && "
    "needs.release-metadata.result == 'success' && "
    "needs.release-build.result == 'success' && "
    "needs.sbom.result == 'success' && "
    "needs.build-helper.result == 'success' && "
    "((github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')) || "
    "(github.event_name == 'workflow_dispatch' && inputs.native)) }}"
)
# The explicit result check keeps the smoke job alive when the signing job is
# skipped. The implicit success() would cover the whole needs chain and skip
# native validation of a branch dispatch.
SMOKE_CONDITION = (
    "${{ !cancelled() && needs.release-candidates.result == 'success' && "
    "((github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')) || "
    "(github.event_name == 'workflow_dispatch' && inputs.native)) }}"
)
SIGNED_DIGEST_ENV = "${{ needs.sign-macos.outputs.signed_sha256 }}"
HELPER_DIGEST_ENV = "${{ needs.sign-macos.outputs.helper_sha256 }}"
UNSIGNED_FALLBACK_CONDITION = "needs.sign-macos.result == 'skipped'"
# The helper bundle identity. A rename that misses one workflow line breaks the
# ad hoc CI job or the release jobs, so the exact values are compared and the
# values of the previous helper app fail the check.
HELPER_BUNDLE_ID = "io.github.thomascrouzet.icloud-mcp.helper"
HELPER_APP = "IcloudMcpHelper.app"
HELPER_INFO_PLIST = Path("helper/macos/Info.plist")
AD_HOC_JOB = "reminders-helper"
AD_HOC_STEP = "Build the ad hoc signed helper bundle"
LEGACY_HELPER_NAMES = (
    "io.github.thomascrouzet.icloud-mcp.reminders",
    "IcloudMcpReminders.app",
)
HELPER_IDENTITY_JOBS = (AD_HOC_JOB, HELPER_JOB, SIGN_JOB, PACKAGING_JOB)
REQUIRE_STEP_CONDITION = "github.event_name == 'push'"
REQUIRE_STEP_BODY = (
    "set -euo pipefail",
    "if [ \"${{ needs.sign-macos.result }}\" != 'success' ]; then",
    "echo 'A tag run needs the signed and notarized darwin binary.' >&2",
    "exit 1",
    "fi",
)
COPY_COMMAND = re.compile(r"\b(?:cp|install|mv)\b")
COSIGN_INSTALLER = "sigstore/cosign-installer@"
COSIGN_RELEASE = "v2.4.1"
COSIGN_REQUIRED = ("--require-cosign", "REQUIRE_COSIGN=1")
REGISTRY_PROBES = (
    "supports packages --signed-platform",
    "supports registry --signed-platform",
    "supports registry --require-cosign",
)
REGISTRY_CHECK_COMMAND = "make check-registry REQUIRE_COSIGN=1"
# The required ci job runs go test on every event and fuzz smoke on a tag.
# Measured on GitHub-hosted runners for the tags v1.10.0 to v1.13.0: go test
# took 306 s to 499 s, fuzz smoke 183 s to 192 s, and the other steps together
# 316 s at most. Each of the two steps has its own limit, so a hang fails fast.
# The job limit holds both step limits plus the other steps, so a slow runner
# cannot cancel a tag run that every step would pass.
CI_JOB = "ci"
CHECKS_JOB = "checks"
CHECK_HEAVY_STEPS = (
    "golangci-lint",
    "govulncheck (go.mod vulnerabilities)",
    "build (linux/amd64 + linux/arm64 + darwin/arm64 + windows/amd64 smoke)",
    "binary size budget (linux/arm64)",
)
CI_TIMED_STEPS = ("go test (race + coverprofile)",)
FUZZ_JOB = "fuzz-smoke"
CI_OTHER_STEPS_MINUTES = 6
# A pull request that changes documentation only skips the heavy steps of the
# required ci job. The job classifies the paths in its own first step and never
# skips as a job, because a skipped job reports success to a required check.
# Each other step of the job either always runs or reads the classification
# with the exact condition below. scripts/ci_paths.py runs everything for an
# event other than pull_request.
CHANGES_JOB = "changes"
CHANGES_STEP = "Classify the changed paths"
CHANGES_ID = "changes"
CHANGES_ENV = {
    "EVENT_NAME": "${{ github.event_name }}",
    "BASE_SHA": "${{ github.event.pull_request.base.sha }}",
    "HEAD_SHA": "${{ github.event.pull_request.head.sha }}",
}
CHANGES_COMMAND = (
    'python3 scripts/ci_paths.py --event "$EVENT_NAME" '
    '--base "$BASE_SHA" --head "$HEAD_SHA" --output "$GITHUB_OUTPUT"'
)
HEAVY_CONDITION = "steps.changes.outputs.heavy == 'true'"
HELPER_CONDITION = "needs.changes.outputs.helper == 'true'"
HELPER_OUTPUT = "${{ steps.changes.outputs.helper }}"
FUZZ_STEP = "fuzz smoke"
FUZZ_CONDITION = (
    "startsWith(github.ref, 'refs/tags/v') || "
    "(github.event_name == 'workflow_dispatch' && inputs.fuzz)"
)
# The Makefile command that runs the recipe checks. The hygiene test requires
# the guard command in the same target, so each one keeps the other.
MAKEFILE_HYGIENE_TARGET = "check-workflows"
MAKEFILE_HYGIENE_COMMAND = "python3 -m unittest scripts/test_scripts_hygiene.py"
CI_ALWAYS_STEPS = (
    "gofmt",
    "public text policy",
    "mod verify and tidy",
    "security guardrails",
    "documentation consistency",
    "platform claim consistency",
    "release workflow guard",
)
EXPECTED_SIGN_SECRETS = [
    "APPLE_API_ISSUER",
    "APPLE_API_KEY",
    "APPLE_API_KEY_P8",
    "APPLE_CERTIFICATE",
    "APPLE_CERTIFICATE_PASSWORD",
    "APPLE_SIGNING_IDENTITY",
    "APPLE_TEAM_ID",
]
FORBIDDEN_REPOSITORY_CODE = (
    "actions/checkout",
    "actions/cache",
    "scripts/",
    "make ",
    "go build",
    "go test",
    "go run",
    "cargo",
    "npm ",
    "npx ",
    "pip ",
)
# spctl exits non-zero on a rejection, so its output is captured and the grep
# below is the gate. Every other entry must sit on a blocking line.
NON_BLOCKING_GATES = ("spctl -a -vvv -t install", "spctl -a -vvv -t exec")
REQUIRED_SIGN_GATES = (
    "umask 077",
    "security create-keychain",
    "security set-keychain-settings",
    "security import",
    "security set-key-partition-list",
    "security find-identity -v -p codesigning",
    "codesign --force --options runtime --timestamp",
    "--identifier io.github.thomascrouzet.icloud-mcp",
    "codesign --verify --strict",
    'grep -qx "TeamIdentifier=$APPLE_TEAM_ID"',
    "flags=0x[0-9a-f]+",
    "lipo -archs",
    "spctl -a -vvv -t install",
    "source=Notarized Developer ID",
    "ditto -c -k",
    "xcrun notarytool submit",
    "--wait --timeout 30m --output-format json",
    "xcrun notarytool log",
    # The helper gates: bundle signature, identity, runtime, entitlement,
    # architecture, ticket, and the exec assessment of the notarized app.
    "codesign --verify --strict --deep",
    "Identifier=io.github.thomascrouzet.icloud-mcp.helper",
    "The hardened runtime flag is absent on the helper.",
    "Signature=adhoc",
    "--entitlements",
    "com.apple.security.personal-information.calendars",
    'codesign -d --entitlements - --xml "$app"',
    "Architecture mismatch for the helper",
    "xcrun stapler staple",
    "xcrun stapler validate",
    "spctl -a -vvv -t exec",
    '<<< "$helper_assessment"',
    "certificate leaf[subject.OU]",
)
ALLOWED_STEP_CONDITIONS = {
    SIGN_JOB: {
        "Remove the signing material": "always()",
    },
    PACKAGING_JOB: {
        "Require the signed darwin bytes on a tag": "github.event_name == 'push'",
        "Download the signed darwin binary": "needs.sign-macos.result == 'success'",
        "Assemble the signed release binaries": "needs.sign-macos.result == 'success'",
        "Assemble the unsigned validation binaries": "needs.sign-macos.result == 'skipped'",
        "Download the unsigned helper": "needs.sign-macos.result == 'skipped'",
    },
    RELEASE_JOB: {},
    HELPER_JOB: {},
    BUILD_JOB: {
        TAG_GUARD_STEP: TAG_GUARD_CONDITION,
    },
    TAP_JOB: {
        "Remove the deploy key": "always()",
    },
}


class WorkflowError(Exception):
    pass


def scalar(value):
    if " #" in value:
        value = value.split(" #", 1)[0].rstrip()
    return value


def block_scalar(lines, index, indent, literal):
    block = []
    while index < len(lines) and lines[index][0] > indent:
        block.append(lines[index])
        index += 1
    if not block:
        return "", index
    base = min(item[0] for item in block)
    text = [" " * (item[0] - base) + item[1] for item in block]
    if literal:
        return "\n".join(text) + "\n", index
    return " ".join(line.strip() for line in text if line.strip()), index


def parse_mapping(lines, index, indent):
    result = {}
    while index < len(lines):
        line_indent, content = lines[index]
        if line_indent < indent:
            break
        if line_indent > indent:
            raise WorkflowError(f"unexpected indentation: {content}")
        if content.startswith("- "):
            break
        key, separator, rest = content.partition(":")
        if not separator or not key.strip():
            raise WorkflowError(f"expected key: value: {content}")
        key = key.strip()
        rest = rest.strip()
        if key in result:
            raise WorkflowError(f"duplicate key: {key}")
        index += 1
        if rest in BLOCK_SCALAR:
            result[key], index = block_scalar(lines, index, indent, rest.startswith("|"))
        elif rest == "":
            if index < len(lines) and lines[index][0] > indent:
                result[key], index = parse_block(lines, index, lines[index][0])
            else:
                result[key] = None
        else:
            result[key] = scalar(rest)
    return result, index


def parse_sequence(lines, index, indent):
    items = []
    while index < len(lines):
        line_indent, content = lines[index]
        if line_indent != indent or not content.startswith("- "):
            break
        lines[index] = [indent + 2, content[2:]]
        if ":" in content:
            item, index = parse_mapping(lines, index, indent + 2)
            items.append(item)
        else:
            items.append(scalar(content[2:]))
            index += 1
    return items, index


def parse_block(lines, index, indent):
    if lines[index][1].startswith("- "):
        return parse_sequence(lines, index, indent)
    return parse_mapping(lines, index, indent)


def parse(text, label="workflow"):
    lines = []
    for raw in text.splitlines():
        if not raw.strip() or raw.lstrip().startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        lines.append([indent, raw[indent:].rstrip()])
    if not lines:
        raise WorkflowError(f"{label}: empty document")
    value, index = parse_block(lines, 0, lines[0][0])
    if index != len(lines):
        raise WorkflowError(f"{label}: unparsed line: {lines[index][1]}")
    if not isinstance(value, dict):
        raise WorkflowError(f"{label}: document must be a mapping")
    return value


def load(path):
    try:
        return parse(path.read_text(encoding="utf-8"), str(path))
    except OSError as exc:
        raise WorkflowError(f"cannot read {path}: {exc}") from exc


def jobs(workflow, label):
    value = workflow.get("jobs")
    if not isinstance(value, dict) or not value:
        raise WorkflowError(f"{label}: no jobs")
    return value


def steps(job, label):
    value = job.get("steps") or []
    if not isinstance(value, list):
        raise WorkflowError(f"{label}: steps must be a sequence")
    for step in value:
        if not isinstance(step, dict):
            raise WorkflowError(f"{label}: every step must be a mapping")
    return value


def need_names(job):
    value = job.get("needs")
    if value is None:
        return []
    if isinstance(value, list):
        return value
    text = str(value).strip()
    if text.startswith("[") and text.endswith("]"):
        return [item.strip() for item in text[1:-1].split(",") if item.strip()]
    return [text]


def run_text(job, label):
    return "\n---\n".join(
        step["run"] for step in steps(job, label) if step.get("run")
    )


def logical_lines(body):
    """Join backslash continuations so one command is one line."""
    lines = []
    pending = ""
    for line in body.splitlines():
        text = line.strip()
        if not text:
            continue
        if text.endswith("\\"):
            pending += text[:-1].rstrip() + " "
            continue
        lines.append(pending + text)
        pending = ""
    if pending:
        lines.append(pending.rstrip())
    return lines


def step_by_name(job, label, name):
    for step in steps(job, label):
        if step.get("name") == name:
            return step
    return None


def references_secret(value):
    return bool(SECRET_REFERENCE.search(str(value)))


def secret_names(job, label):
    found = set()
    for step in steps(job, label):
        for value in list((step.get("env") or {}).values()) + list(
            (step.get("with") or {}).values()
        ):
            found.update(SECRET_NAME.findall(str(value)))
    return sorted(found)


def segment(body, start, end):
    index = body.find(start)
    if index < 0:
        return ""
    stop = body.find(end, index + len(start))
    if stop < 0:
        return body[index:]
    return body[index : stop + len(end)]


def suppression_violation(line):
    """Return the error-suppression form in one shell line, or an empty string."""
    for pattern in ERROR_SUPPRESSION:
        match = pattern.search(line)
        if match:
            return match.group(0).strip()
    return ""


def gate_line_violations(body):
    errors = []
    for gate in REQUIRED_SIGN_GATES:
        lines = [line for line in body.splitlines() if gate in line]
        if not lines:
            errors.append(f"the gate {gate!r} is absent")
            continue
        if gate in NON_BLOCKING_GATES:
            continue
        for line in lines:
            if suppression_violation(line):
                errors.append(f"the gate {gate!r} is not blocking: {line.strip()!r}")
    return errors


def check_release_path_suppression(label, workflow, job_names, errors):
    """No step of the release path may hide a failure.

    The shell reports success for a line that ends in `|| true`, `|| :`, or
    `|| exit 0`, and `set +e` removes the exit status for every later line. A
    hidden failure publishes an unsigned or unlisted asset, or skips a check
    without a message. The signing job keeps its gate-level check, which also
    covers the two assessment commands that capture their own output.
    """
    all_jobs = jobs(workflow, label)
    for name in job_names:
        job = all_jobs.get(name)
        if not isinstance(job, dict):
            errors.append(f"{label}: job {name!r} is absent from the release path")
            continue
        for index, step in enumerate(steps(job, label), start=1):
            step_name = step.get("name") or f"step {index}"
            for line in logical_lines(step.get("run") or ""):
                form = suppression_violation(line)
                if form:
                    errors.append(
                        f"{label}: job {name!r} step {step_name!r} suppresses an "
                        f"error with {form!r}: {line!r}"
                    )


def check_empty_array_expansion(label, workflow, errors):
    """A step that assigns an empty array must expand it safely.

    bash 3.2, which the macOS runners use, reports an unbound variable for the
    bare expansion of an empty array under set -u. The
    ${name[@]+"${name[@]}"} form expands to nothing when the array is empty and
    to the elements otherwise.
    """
    for name, job in jobs(workflow, label).items():
        for index, step in enumerate(steps(job, label), start=1):
            body = step.get("run") or ""
            variables = EMPTY_ARRAY_ASSIGNMENT.findall(body)
            if not variables:
                continue
            step_name = step.get("name") or f"step {index}"
            for variable in variables:
                bare = re.compile(r'(?<!\+)"\$\{' + re.escape(variable) + r'\[@\]\}"')
                for line in logical_lines(body):
                    if bare.search(line):
                        errors.append(
                            f"{label}: job {name!r} step {step_name!r} expands the "
                            f"possibly empty array {variable!r} with the bare form, "
                            f"which fails under set -u in bash 3.2: {line!r}"
                        )


def check_secret_scope(label, workflow, errors):
    for name, job in jobs(workflow, label).items():
        for key, value in (job.get("env") or {}).items():
            if references_secret(value):
                errors.append(f"{label}: job {name!r} env {key!r} references a secret")
        for index, step in enumerate(steps(job, label), start=1):
            body = step.get("run") or ""
            if references_secret(body):
                errors.append(
                    f"{label}: job {name!r} step {index} {step.get('name')!r}: "
                    "a shell line references a secret"
                )
            if name == SIGN_JOB:
                continue
            if name == TAP_JOB and step.get("name") == TAP_SECRET_STEP:
                # Only this step may read the deploy key, and only in its env.
                # The tap job check names the one secret that is allowed.
                if (step.get("with") or {}) and any(
                    references_secret(v) for v in (step.get("with") or {}).values()
                ):
                    errors.append(
                        f"{label}: job {name!r} step {index} with references a secret"
                    )
                continue
            for key, value in (step.get("env") or {}).items():
                if references_secret(value):
                    errors.append(
                        f"{label}: job {name!r} step {index} env {key!r} "
                        "references a secret"
                    )
            for key, value in (step.get("with") or {}).items():
                if references_secret(value):
                    errors.append(
                        f"{label}: job {name!r} step {index} with {key!r} "
                        "references a secret"
                    )
    for key, value in (workflow.get("env") or {}).items():
        if references_secret(value):
            errors.append(f"{label}: workflow env {key!r} references a secret")


def check_step_conditions(label, workflow, errors):
    for name, job in jobs(workflow, label).items():
        if name not in ALLOWED_STEP_CONDITIONS:
            continue
        for index, step in enumerate(steps(job, label), start=1):
            if "continue-on-error" in step:
                errors.append(f"{label}: job {name!r} step {index} sets continue-on-error")
            condition = step.get("if")
            if condition is None:
                continue
            expected = ALLOWED_STEP_CONDITIONS.get(name, {}).get(step.get("name", ""))
            if expected is None:
                errors.append(
                    f"{label}: job {name!r} step {index} {step.get('name')!r} "
                    f"has the unexpected condition {condition!r}"
                )
            elif condition != expected:
                errors.append(
                    f"{label}: job {name!r} step {step.get('name')!r} condition "
                    f"must be {expected!r}, not {condition!r}"
                )


def check_signing_job(label, workflow, errors):
    signing = jobs(workflow, label).get(SIGN_JOB)
    if not isinstance(signing, dict):
        errors.append(f"{label}: job {SIGN_JOB!r} is absent")
        return
    if signing.get("environment") != "release":
        errors.append(f"{label}: sign-macos environment must be release")
    if signing.get("runs-on") != "macos-15":
        errors.append(f"{label}: sign-macos must run on macos-15")
    if signing.get("permissions") != {"contents": "read"}:
        errors.append(f"{label}: sign-macos permissions must be contents: read only")
    for needed in ("release-build", HELPER_JOB):
        if needed not in need_names(signing):
            errors.append(f"{label}: sign-macos must need {needed}")
    if signing.get("env") is not None:
        errors.append(f"{label}: sign-macos must not declare a job-level env")
    outputs = signing.get("outputs") or {}
    if outputs.get("signed_sha256") != "${{ steps.record.outputs.sha256 }}":
        errors.append(f"{label}: sign-macos must output the signed digest from steps.record")
    if outputs.get("helper_sha256") != "${{ steps.record.outputs.helper_sha256 }}":
        errors.append(
            f"{label}: sign-macos must output the helper digest from steps.record"
        )
    if signing.get("if") != SIGN_CONDITION:
        errors.append(
            f"{label}: the sign-macos condition must be exactly {SIGN_CONDITION!r}"
        )

    for index, step in enumerate(steps(signing, label), start=1):
        uses = step.get("uses", "")
        if uses and not PINNED_ARTIFACT.match(uses):
            errors.append(f"{label}: sign-macos step {index} uses {uses}")
        body = step.get("run") or ""
        for word in FORBIDDEN_REPOSITORY_CODE:
            if word in body:
                errors.append(
                    f"{label}: sign-macos step {index} runs repository code {word!r}"
                )
        if re.search(r"(^|\n)\s*\./", body) or "-version" in body:
            errors.append(
                f"{label}: sign-macos step {index} executes a binary built from "
                "this repository"
            )
        if "set -x" in body:
            errors.append(f"{label}: sign-macos step {index} traces its commands")

    download = [step for step in steps(signing, label) if step.get("uses", "").startswith(
        "actions/download-artifact") and step.get("with", {}).get("name", "").startswith(
        "release-binaries-")]
    if not download:
        errors.append(f"{label}: sign-macos does not download release-binaries-*")
    upload = [step for step in steps(signing, label) if step.get("uses", "").startswith(
        "actions/upload-artifact") and step.get("with", {}).get("name", "").startswith(
        "release-signed-darwin-")]
    if not upload:
        errors.append(f"{label}: sign-macos does not upload release-signed-darwin-*")

    helper_download = [
        step
        for step in steps(signing, label)
        if step.get("uses", "").startswith("actions/download-artifact")
        and step.get("with", {}).get("name", "").startswith(HELPER_ARTIFACT)
    ]
    if not helper_download:
        errors.append(f"{label}: sign-macos does not download {HELPER_ARTIFACT}*")
    check_sign_order(label, signing, errors)
    check_helper_signing(label, signing, errors)

    naming = secret_names(signing, label)
    if naming != EXPECTED_SIGN_SECRETS:
        errors.append(f"{label}: sign-macos secrets are {naming}")

    text = run_text(signing, label)
    errors.extend(f"{label}: sign-macos {error}" for error in gate_line_violations(text))
    # A bare Mach-O file cannot hold a ticket, and the exec assessment always
    # rejects it. Both tools may name the helper app only.
    for line in logical_lines(text):
        if ("stapler" in line or "-t exec" in line) and "$app" not in line:
            errors.append(
                f"{label}: sign-macos runs {line!r} on something other than the "
                "helper app, but a bare Mach-O file cannot hold a stapled ticket "
                "and spctl -t exec always rejects it"
            )

    submit_failure = segment(text, "if ! submit", "\nfi")
    if "exit 1" not in submit_failure or "notarytool log" not in submit_failure:
        errors.append(f"{label}: a failed notarization request must print the log and exit 1")
    status_gate = segment(text, "if [ \"$status\" != 'Accepted' ]; then", "\nfi")
    if "exit 1" not in status_gate or "notarytool log" not in status_gate:
        errors.append(f"{label}: a rejected notarization must print the log and exit 1")

    import_step = step_by_name(signing, label, "Import the signing identity")
    import_body = (import_step or {}).get("run") or ""
    if 'rm -f "$RUNNER_TEMP/certificate.p12"' not in import_body:
        errors.append(f"{label}: the certificate file must be deleted after the import")
    notary_step = step_by_name(
        signing, label, "Notarize the darwin binary and the helper"
    )
    notary_body = (notary_step or {}).get("run") or ""
    if 'ditto helper-work/IcloudMcpHelper.app "$stage/IcloudMcpHelper.app"' not in notary_body:
        errors.append(f"{label}: the notarization archive must carry the signed helper")
    if 'rm -f "$RUNNER_TEMP/AuthKey.p8"' not in notary_body:
        errors.append(f"{label}: the App Store Connect key must be deleted after the submission")
    record_step = step_by_name(signing, label, "Record the signed digest")
    record_body = (record_step or {}).get("run") or ""
    if "signed.sha256" not in record_body or "$GITHUB_OUTPUT" not in record_body:
        errors.append(f"{label}: the signed digest step must write a file and a job output")
    for required in (
        "helper.sha256",
        'echo "helper_sha256=',
        "ditto -c -k --norsrc --keepParent helper-work/IcloudMcpHelper.app",
    ):
        if required not in record_body:
            errors.append(f"{label}: the signed digest step lacks {required!r}")

    last = steps(signing, label)[-1]
    if last.get("name") != "Remove the signing material":
        errors.append(f"{label}: the last sign-macos step must remove the signing material")
    cleanup = last.get("run") or ""
    for required in (
        "security list-keychains -d user -s",
        "security delete-keychain",
        "rm -f",
        'test ! -e "$keychain"',
        'test ! -e "$RUNNER_TEMP/AuthKey.p8"',
        'test ! -e "$RUNNER_TEMP/helper.entitlements"',
    ):
        if required not in cleanup:
            errors.append(f"{label}: the sign-macos cleanup lacks {required!r}")
    if 'grep -Fq -- "$keychain"' not in cleanup:
        errors.append(f"{label}: the sign-macos cleanup does not assert the keychain list")


def check_sign_order(label, signing, errors):
    """Check that the signing steps keep the order the Apple tools need."""
    names = [step.get("name") for step in steps(signing, label)]
    positions = []
    for name in SIGN_STEP_ORDER:
        if name not in names:
            errors.append(f"{label}: sign-macos step {name!r} is absent")
            return
        positions.append(names.index(name))
    for earlier, later in zip(SIGN_STEP_ORDER, SIGN_STEP_ORDER[1:]):
        if names.index(earlier) > names.index(later):
            errors.append(
                f"{label}: sign-macos step {earlier!r} must run before {later!r}"
            )
    if names[-1] != SIGN_STEP_ORDER[-1]:
        errors.append(f"{label}: the last sign-macos step must remove the signing material")


def entitlement_lines(text):
    return [line.strip() for line in text.splitlines() if line.strip()]


def check_helper_signing(label, signing, errors):
    unpack = step_by_name(signing, label, "Unpack the unsigned helper")
    body = (unpack or {}).get("run") or ""
    for required in (
        "shasum -a 256 -c helper-digest.txt",
        "find \"$app\" -type l",
        "ditto -x -k",
        "The helper archive holds a file outside the app.",
    ):
        if required not in body:
            errors.append(f"{label}: the helper unpack step lacks {required!r}")
    sign = step_by_name(signing, label, "Sign the Reminders helper")
    body = (sign or {}).get("run") or ""
    command = " ".join(logical_lines(body))
    for required in (
        "codesign --force --options runtime --timestamp",
        '--entitlements "$entitlements"',
        '--sign "$APPLE_SIGNING_IDENTITY" "$app"',
    ):
        if required not in command:
            errors.append(f"{label}: the helper signature lacks {required!r}")
    if "--deep" in command:
        errors.append(f"{label}: the helper signature must not use --deep")
    heredoc = segment(body, "<<'ENTITLEMENTS'", "\nENTITLEMENTS")
    if not heredoc:
        errors.append(f"{label}: the helper entitlements must be written inline")
    secret_env = (sign or {}).get("env") or {}
    if "APPLE_SIGNING_IDENTITY" not in secret_env:
        errors.append(f"{label}: the helper signature must read the identity from its env")


def check_helper_entitlements(label, workflow, root, errors):
    """The inline entitlements must equal the file that the repository holds."""
    signing = jobs(workflow, label).get(SIGN_JOB)
    if not isinstance(signing, dict):
        return
    sign = step_by_name(signing, label, "Sign the Reminders helper")
    body = (sign or {}).get("run") or ""
    start = body.find("<<'ENTITLEMENTS'")
    stop = body.find("\nENTITLEMENTS", start + 1) if start >= 0 else -1
    if start < 0 or stop < 0:
        return
    inline = body[body.find("\n", start) + 1 : stop]
    try:
        expected = (root / ENTITLEMENTS_FILE).read_text(encoding="utf-8")
    except OSError as exc:
        errors.append(f"{ENTITLEMENTS_FILE}: cannot read the helper entitlements: {exc}")
        return
    if entitlement_lines(inline) != entitlement_lines(expected):
        errors.append(
            f"{label}: the inline helper entitlements differ from {ENTITLEMENTS_FILE}"
        )


# A flow-style step `- {name: X, uses: docker://...}` parses as one odd key, so
# its text is read as text. The reference may carry quotes and any letter case.
FLOW_DOCKER_USES = re.compile(
    r"""(?<![\w-])["']?uses["']?\s*:\s*["']?\s*(docker://[^\s,}"']*)""", re.IGNORECASE
)


def docker_step_reference(step):
    """Return the docker:// reference of a step, or None.

    Cover the plain form, a quoted value, a quoted key, and a flow-style step.
    """
    for key, value in step.items():
        key = unquote(key)
        if key.lower() == "uses" and isinstance(value, str):
            value = unquote(value)
            if value.lower().startswith("docker://"):
                return value
        elif key.startswith("{"):
            found = FLOW_DOCKER_USES.search(f"{key}: {value}")
            if found:
                return found.group(1)
    return None


def check_docker_step_references(label, workflow, errors):
    """A job of ci.yml runs actions from repositories and on the runner, nothing else.

    The repository setting that requires a full-length commit SHA decides whether
    a tag or branch reference may run (#318). The setting speaks of actions, and
    this guard does not assume that it covers other image references, so the
    refusal stays here:

    - a step `uses: docker://...`, in any letter case, with or without quotes,
      with a quoted key, or as a flow-style step;
    - a job-level `container` or `services` image, with or without a quoted key.

    The parser is the small subset parser of this script. It has no YAML
    library, and CI installs none, so the quotes are cut by `unquote`.

    No job of ci.yml uses any of them today. The guard reads ci.yml only. The
    other workflows hold no such reference today, and this guard does not read
    them.
    """
    for name, job in jobs(workflow, label).items():
        for key in job:
            if unquote(key).lower() in ("container", "services"):
                errors.append(
                    f"{label}: job {name!r} sets {unquote(key).lower()}, which ci.yml must not use"
                )
        for index, step in enumerate(steps(job, label), start=1):
            reference = docker_step_reference(step)
            if reference is not None:
                errors.append(
                    f"{label}: job {name!r} step {index} uses {reference}, "
                    "which ci.yml must not use"
                )


def unescaped(text):
    """Drop the shell backslashes, so an escaped dot cannot hide a name.

    A grep pattern escapes the dot of the app name, and the comparison below
    must still see the app name.
    """
    return text.replace("\\", "")


def info_plist_bundle_id(root):
    """Read CFBundleIdentifier from the helper Info.plist as plain text.

    The guard reads the file instead of importing a plist parser, because the
    file is small and one value is needed.
    """
    try:
        text = (root / HELPER_INFO_PLIST).read_text(encoding="utf-8")
    except OSError as exc:
        raise WorkflowError(f"{HELPER_INFO_PLIST}: cannot read the helper plist: {exc}") from exc
    match = BUNDLE_ID_PLIST.search(text)
    if not match:
        raise WorkflowError(f"{HELPER_INFO_PLIST}: no CFBundleIdentifier value")
    return match.group(1)


def check_helper_identity(label, workflow, root, errors):
    """The helper steps must name the current bundle identifier and app.

    The ad hoc bundle check, the archive listing filter, and the codesign
    requirement are compared with the exact values that helper/macos/Info.plist
    holds. The helper build, sign, and packaging jobs must name no legacy value.
    """
    try:
        declared = info_plist_bundle_id(root)
    except WorkflowError as exc:
        errors.append(str(exc))
        declared = HELPER_BUNDLE_ID
    if declared != HELPER_BUNDLE_ID:
        errors.append(
            f"{HELPER_INFO_PLIST}: CFBundleIdentifier is {declared!r}, "
            f"the workflow guard expects {HELPER_BUNDLE_ID!r}"
        )
    all_jobs = jobs(workflow, label)
    ad_hoc = all_jobs.get(AD_HOC_JOB)
    if not isinstance(ad_hoc, dict):
        errors.append(f"{label}: job {AD_HOC_JOB!r} is absent")
    else:
        step = step_by_name(ad_hoc, label, AD_HOC_STEP)
        if step is None:
            errors.append(f"{label}: {AD_HOC_JOB} step {AD_HOC_STEP!r} is absent")
        else:
            body = step.get("run") or ""
            required = f"'^Identifier={declared}$'"
            if required not in body:
                errors.append(
                    f"{label}: the ad hoc bundle check must require {required}"
                )
            for fragment in ("--verify --strict", "flags=0x10002(adhoc,runtime)"):
                if fragment not in body:
                    errors.append(
                        f"{label}: the ad hoc bundle check lacks {fragment!r}"
                    )

    signing = all_jobs.get(SIGN_JOB)
    if isinstance(signing, dict):
        unpack = step_by_name(signing, label, "Unpack the unsigned helper")
        body = (unpack or {}).get("run") or ""
        filter_line = f"grep -Ev '^{re.escape(HELPER_APP)}/'"
        if filter_line not in body:
            errors.append(
                f"{label}: the helper archive filter must be {filter_line}"
            )
        verify = step_by_name(signing, label, "Verify the signature and the notarization")
        body = (verify or {}).get("run") or ""
        identity = f'Identifier={declared}'
        if f"grep -qx '{identity}' \"$helper_signature\"" not in body:
            errors.append(
                f"{label}: the helper signature check must require {identity!r}"
            )
        requirement = f'identifier \\"{declared}\\"'
        if requirement not in body:
            errors.append(
                f"{label}: the helper codesign requirement must name {declared!r}"
            )

    for name in HELPER_IDENTITY_JOBS:
        job = all_jobs.get(name)
        if not isinstance(job, dict):
            continue
        text = run_text(job, label)
        for legacy in LEGACY_HELPER_NAMES:
            if legacy in unescaped(text):
                errors.append(
                    f"{label}: job {name!r} still runs a command with {legacy!r}; "
                    f"use {HELPER_BUNDLE_ID!r} and {HELPER_APP!r}"
                )


def check_helper_job(label, workflow, errors):
    job = jobs(workflow, label).get(HELPER_JOB)
    if not isinstance(job, dict):
        errors.append(f"{label}: job {HELPER_JOB!r} is absent")
        return
    if job.get("runs-on") != "macos-15":
        errors.append(f"{label}: build-helper must run on macos-15")
    if job.get("if") != BUILD_CONDITION:
        errors.append(f"{label}: the build-helper condition must be exactly {BUILD_CONDITION!r}")
    for needed in HELPER_NEEDS:
        if needed not in need_names(job):
            errors.append(f"{label}: build-helper must need {needed}")
    if job.get("environment") is not None:
        errors.append(f"{label}: build-helper must not declare an environment")
    if job.get("permissions") not in (None, {"contents": "read"}):
        errors.append(f"{label}: build-helper permissions must stay contents: read")
    text = run_text(job, label)
    if "scripts/build-macos-helper.sh" not in text or 'HELPER_VERSION="${VERSION#v}"' not in text:
        errors.append(
            f"{label}: build-helper must build with scripts/build-macos-helper.sh "
            "and the release version"
        )
    if "CODESIGN_IDENTITY" in text or "APPLE_" in text:
        errors.append(f"{label}: build-helper must not sign with a Developer ID identity")
    if "--dev-client-cdhash" in text or DEV_TAG in text:
        errors.append(f"{label}: build-helper must not build a development helper")
    if "ditto -c -k --norsrc --keepParent" not in text:
        errors.append(f"{label}: build-helper must archive the helper with ditto")
    uploads = [
        step
        for step in steps(job, label)
        if step.get("uses", "").startswith("actions/upload-artifact")
        and step.get("with", {}).get("name", "").startswith(HELPER_ARTIFACT)
    ]
    if not uploads:
        errors.append(f"{label}: build-helper does not upload {HELPER_ARTIFACT}*")


def check_tap_job(label, workflow, errors):
    job = jobs(workflow, label).get(TAP_JOB)
    if not isinstance(job, dict):
        errors.append(f"{label}: job {TAP_JOB!r} is absent")
        return
    if job.get("environment") != "release":
        errors.append(f"{label}: {TAP_JOB} environment must be release")
    if job.get("if") != RELEASE_CONDITION:
        errors.append(f"{label}: the {TAP_JOB} condition must be exactly {RELEASE_CONDITION!r}")
    if need_names(job) != [RELEASE_JOB]:
        errors.append(f"{label}: {TAP_JOB} must need only the release job")
    if job.get("permissions") != {"contents": "read"}:
        errors.append(f"{label}: {TAP_JOB} permissions must be contents: read only")
    if job.get("env") is not None:
        errors.append(f"{label}: {TAP_JOB} must not declare a job-level env")
    if secret_names(job, label) != [TAP_SECRET]:
        errors.append(f"{label}: {TAP_JOB} secrets are {secret_names(job, label)}")
    holders = [
        step.get("name")
        for step in steps(job, label)
        if any(
            references_secret(value)
            for value in list((step.get("env") or {}).values())
            + list((step.get("with") or {}).values())
        )
    ]
    if holders != [TAP_SECRET_STEP]:
        errors.append(
            f"{label}: only the step {TAP_SECRET_STEP!r} may read the deploy key, "
            f"found {holders!r}"
        )
    for other_name, other in jobs(workflow, label).items():
        if other_name in (TAP_JOB, SIGN_JOB):
            continue
        if TAP_SECRET in str(secret_names(other, label)):
            errors.append(f"{label}: job {other_name!r} reads the tap deploy key")
    if TAP_JOB in need_names(jobs(workflow, label).get(RELEASE_JOB) or {}):
        errors.append(f"{label}: release must not wait for {TAP_JOB}")
    checkout = [s for s in steps(job, label) if s.get("uses", "").startswith("actions/checkout")]
    for step in checkout:
        if (step.get("with") or {}).get("persist-credentials") != "false":
            errors.append(f"{label}: the {TAP_JOB} checkout must not persist credentials")
    text = run_text(job, label)
    for required in (
        "sha256sum --check --strict",
        "@[A-Z0-9_]*@",
        *(f"-{target}.tar.gz" for target in CASK_CHECKSUMS),
        *(f"s/{placeholder}/" for placeholder in CASK_CHECKSUMS.values()),
        'test "$(wc -l < downloaded/archive.sha256)" = \'3\'',
        "StrictHostKeyChecking=yes",
        GITHUB_HOST_KEY,
        'test "$(git -C tap remote get-url origin)" = \'git@github.com:ThomasCrouzet/homebrew-tap.git\'',
        'git -C tap push origin "HEAD:$branch"',
        "core.hooksPath=/dev/null",
        ".github/homebrew/icloud-mcp.rb.template",
    ):
        if required not in text:
            errors.append(f"{label}: {TAP_JOB} lacks {required!r}")
    if "StrictHostKeyChecking=no" in text or "ssh-keyscan" in text:
        errors.append(f"{label}: {TAP_JOB} must pin the host key")
    if "--force" in text or " -f " in text.replace("rm -f", ""):
        errors.append(f"{label}: {TAP_JOB} must not force a push")
    last = (steps(job, label) or [{}])[-1]
    cleanup = last.get("run") or ""
    if last.get("name") != "Remove the deploy key" or last.get("if") != "always()":
        errors.append(f"{label}: the last {TAP_JOB} step must remove the key and run always")
    for required in (
        'rm -f "$RUNNER_TEMP/tap_deploy_key"',
        'test ! -e "$RUNNER_TEMP/tap_deploy_key"',
        'test ! -e "$RUNNER_TEMP/tap_known_hosts"',
    ):
        if required not in cleanup:
            errors.append(f"{label}: the {TAP_JOB} cleanup lacks {required!r}")


def check_hygiene_command(root, errors):
    """The check-workflows target must run the script hygiene test.

    That test holds the recipe checks of the Makefile. Without this rule, the
    deletion of one recipe line would remove them from the required check.
    """
    path = root / "Makefile"
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as exc:
        errors.append(f"Makefile: cannot read {path}: {exc}")
        return
    recipe = []
    current = None
    for raw in text.splitlines():
        if raw.startswith("\t"):
            if current == MAKEFILE_HYGIENE_TARGET:
                recipe.append(raw.strip())
            continue
        if raw and not raw.startswith((" ", "#")):
            current = raw.split(":", 1)[0].strip() if ":" in raw else None
        elif raw:
            current = None
    if MAKEFILE_HYGIENE_COMMAND not in recipe:
        errors.append(
            f"Makefile: the {MAKEFILE_HYGIENE_TARGET} target must run "
            f"{MAKEFILE_HYGIENE_COMMAND!r}"
        )


CASK_ARCHIVE_URL = (
    "releases/download/v#{version}/icloud-mcp-v#{version}-%s.tar.gz"
)
CASK_URL_PREFIX = "https://github.com/ThomasCrouzet/icloud-mcp/"
CASK_CHECKSUMS = {
    "darwin-arm64": "@SHA256_DARWIN_ARM64@",
    "linux-amd64": "@SHA256_LINUX_AMD64@",
    "linux-arm64": "@SHA256_LINUX_ARM64@",
}
# Stanzas that only a macOS install may hold. The Linux archives hold the
# binary and nothing else, and Homebrew on Linux refuses an app stanza.
CASK_MACOS_ONLY = ('app "IcloudMcpHelper.app"', "uninstall ", "caveats <<~EOS", "depends_on")


def cask_block(text, opener):
    """Return the body of a two-space-indented Ruby block, or None."""
    start = text.find(f"\n  {opener} do\n")
    if start < 0:
        return None
    start += len(f"\n  {opener} do\n")
    end = text.find("\n  end\n", start - 1)
    return text[start:end] if end >= 0 else None


def cask_cpu_block(linux, opener):
    """Return the body of one four-space-indented CPU block of on_linux.

    Return None unless the block stands exactly once.
    """
    marker = f"\n    {opener} do\n"
    text = "\n" + linux + "\n"
    if text.count(marker) != 1:
        return None
    start = text.index(marker) + len(marker)
    end = text.find("\n    end\n", start - 1)
    return text[start:end] if end >= 0 else None


# Each CPU block of on_linux holds the checksum and the archive of its own
# CPU, and nothing of the other one.
CASK_LINUX_CPUS = (("on_arm", "linux-arm64", "linux-amd64"), ("on_intel", "linux-amd64", "linux-arm64"))


def check_cask_linux_pairing(linux, errors):
    for opener, target, other in CASK_LINUX_CPUS:
        block = cask_cpu_block(linux, opener)
        if block is None:
            errors.append(f"{CASK_TEMPLATE}: on_linux must hold exactly one {opener} block")
            continue
        placeholder = CASK_CHECKSUMS[target]
        if block.count(f'sha256 "{placeholder}"') != 1:
            errors.append(
                f"{CASK_TEMPLATE}: {opener} must hold exactly one "
                f"'sha256 \"{placeholder}\"' for {target}"
            )
        if CASK_ARCHIVE_URL % target not in block:
            errors.append(f"{CASK_TEMPLATE}: {opener} must hold the {target} archive URL")
        if CASK_CHECKSUMS[other] in block or CASK_ARCHIVE_URL % other in block:
            errors.append(
                f"{CASK_TEMPLATE}: {opener} must not hold the {other} checksum or archive URL"
            )


def check_cask_linux_lines(linux, errors):
    """Refuse every line of on_linux that the two CPU blocks do not need (#417).

    The lines are compared after the normal whitespace handling: the edges of a
    line are cut and a blank line is dropped. A comment, an =begin block, an
    extra stanza, a second block, and any other line are not blank, so each one
    is refused. Each CPU block holds its checksum line and its archive line, in
    any order, and nothing else.
    """
    blocks = {}
    for opener, target, _ in CASK_LINUX_CPUS:
        blocks[f"{opener} do"] = sorted(
            (
                f'sha256 "{CASK_CHECKSUMS[target]}"',
                f'url "{CASK_URL_PREFIX}{CASK_ARCHIVE_URL % target}"',
            )
        )
    lines = [line.strip() for line in linux.splitlines() if line.strip()]
    seen = set()
    index = 0
    while index < len(lines):
        body = lines[index + 1 : index + 3]
        if (
            lines[index] in blocks
            and lines[index] not in seen
            and len(body) == 2
            and sorted(body) == blocks[lines[index]]
            and lines[index + 3 : index + 4] == ["end"]
        ):
            seen.add(lines[index])
            index += 4
            continue
        errors.append(
            f"{CASK_TEMPLATE}: on_linux holds a line that the cask must not have: "
            f"{lines[index]!r}"
        )
        index += 1


def check_cask_downloads(code, errors):
    """Refuse every url or sha256 line that the cask does not need.

    Homebrew installs what these lines name. Each expected line stands once in
    the whole cask, and no other line outside a comment holds either word.
    """
    expected = ["url :url"]
    for target, placeholder in CASK_CHECKSUMS.items():
        expected.append(f'sha256 "{placeholder}"')
        expected.append(f'url "{CASK_URL_PREFIX}{CASK_ARCHIVE_URL % target}"')
    found = [line.strip() for line in code.splitlines() if re.search(r"\b(?:url|sha256)\b", line)]
    if sorted(found) != sorted(expected):
        wrong = sorted((Counter(found) - Counter(expected)) + (Counter(expected) - Counter(found)))
        errors.append(
            f"{CASK_TEMPLATE}: the cask must hold each download line exactly once and no other: {wrong}"
        )


def check_cask_template(root, errors):
    path = root / CASK_TEMPLATE
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as exc:
        errors.append(f"{CASK_TEMPLATE}: cannot read the cask template: {exc}")
        return
    for required in (
        'cask "icloud-mcp" do',
        'version "@VERSION@"',
        "depends_on macos: :sonoma",
        "depends_on arch: :arm64",
        'app "IcloudMcpHelper.app"',
        'binary "icloud-mcp"',
        "livecheck do",
    ):
        if required not in text:
            errors.append(f"{CASK_TEMPLATE}: the cask lacks {required!r}")
    # cask_block reads the first block only, so a second block, or a decoy in an
    # =begin comment, must not pass unread. Ruby never runs a line that starts
    # with #, so the header comment can name the blocks.
    code = "\n".join(line for line in text.splitlines() if not line.lstrip().startswith("#"))
    for opener in ("on_macos", "on_linux"):
        if len(re.findall(rf"\b{opener}\b", code)) > 1:
            errors.append(f"{CASK_TEMPLATE}: the cask must name {opener} exactly once")
    check_cask_downloads(code, errors)
    macos = cask_block(text, "on_macos")
    linux = cask_block(text, "on_linux")
    for target, placeholder in CASK_CHECKSUMS.items():
        block = macos if target.startswith("darwin") else linux
        if block is None:
            continue
        if f'sha256 "{placeholder}"' not in block:
            errors.append(f"{CASK_TEMPLATE}: the cask lacks 'sha256 \"{placeholder}\"' for {target}")
        if CASK_ARCHIVE_URL % target not in block:
            errors.append(f"{CASK_TEMPLATE}: the cask lacks the {target} archive URL")
    if macos is None:
        errors.append(f"{CASK_TEMPLATE}: the cask has no on_macos block")
    if linux is None:
        errors.append(f"{CASK_TEMPLATE}: the cask has no on_linux block")
    else:
        if "on_arm do" not in linux or "on_intel do" not in linux:
            errors.append(f"{CASK_TEMPLATE}: on_linux must choose the archive with on_arm and on_intel")
        else:
            check_cask_linux_pairing(linux, errors)
        check_cask_linux_lines(linux, errors)
        for stanza in CASK_MACOS_ONLY:
            if stanza in linux:
                errors.append(
                    f"{CASK_TEMPLATE}: on_linux must not hold {stanza.strip()!r}, "
                    "which belongs to the macOS install"
                )
    if macos is not None:
        for stanza in ('app "IcloudMcpHelper.app"', "caveats <<~EOS"):
            if stanza not in macos:
                errors.append(f"{CASK_TEMPLATE}: {stanza.strip()!r} must stay inside on_macos")
    if text.count('binary "icloud-mcp"') != 1 or (
        macos is not None and 'binary "icloud-mcp"' in macos
    ):
        errors.append(f"{CASK_TEMPLATE}: the binary stanza must stand once, outside on_macos")
    if re.search(r"depends_on macos: [\"'>=]", text):
        errors.append(f"{CASK_TEMPLATE}: depends_on macos must use a bare symbol")
    # Every helper domain needs its own macOS grant, so the caveats that every
    # brew user reads must name all three and the command that grants them. The
    # block ends at its terminator: text after it is not a caveat.
    caveats = text.partition("caveats <<~EOS")[2].partition("  EOS")[0]
    if not caveats:
        errors.append(f"{CASK_TEMPLATE}: the cask has no caveats block")
        return
    for domain in CAVEAT_DOMAINS:
        if domain not in caveats:
            errors.append(
                f"{CASK_TEMPLATE}: the caveats omit {domain}, which needs a macOS grant"
            )
    lines = {line.strip() for line in caveats.splitlines()}
    if "icloud-mcp helper authorize" not in lines:
        errors.append(
            f"{CASK_TEMPLATE}: the caveats must name the bare "
            "'icloud-mcp helper authorize' command, which grants every domain"
        )


def check_auto_merge_policy(label, workflow, errors):
    """Only a patch or a minor of a stable dependency merges without a human.

    The classifier step is compared by its decisive lines: fail closed by
    default, a patch stays automatic unless a version carries a pre-release
    marker, and a 0.x or a pre-release version stops the minor rule.
    """
    job = jobs(workflow, label).get(AUTO_MERGE_JOB)
    if not isinstance(job, dict):
        errors.append(f"{label}: job {AUTO_MERGE_JOB!r} is absent")
        return
    step = step_by_name(job, label, UPDATE_CLASS_STEP)
    if step is None:
        errors.append(
            f"{label}: {AUTO_MERGE_JOB} has no step {UPDATE_CLASS_STEP!r}, so a "
            "0.x minor update or a pre-release update merges without a decision"
        )
        return
    if step.get("id") != "update_class":
        errors.append(f"{label}: the {UPDATE_CLASS_STEP!r} step must set id: update_class")
    environment = step.get("env") or {}
    for name, source in (
        ("UPDATE_TYPE", "update-type"),
        ("PREVIOUS_VERSION", "previous-version"),
        ("NEW_VERSION", "new-version"),
    ):
        expected = "${{ steps.metadata.outputs." + source + " }}"
        if " ".join(str(environment.get(name) or "").split()) != expected:
            errors.append(
                f"{label}: the {UPDATE_CLASS_STEP!r} step must read "
                f"{source} into {name}"
            )
    body = "\n".join(logical_lines(step.get("run") or ""))
    for required in UPDATE_CLASS_REQUIRED:
        if required not in body:
            errors.append(f"{label}: the update classification lacks {required!r}")
    if "semver-minor) auto_merge=true" in body:
        errors.append(
            f"{label}: the update classification merges a minor update without "
            "the version rule"
        )
    if "semver-patch) auto_merge=true" in body:
        errors.append(
            f"{label}: the update classification merges a patch update without "
            "the pre-release rule"
        )
    for name, condition in (
        (AUTO_MERGE_STEP, AUTO_MERGE_GATE),
        (AUTO_APPROVE_STEP, AUTO_APPROVE_GATE),
    ):
        later = step_by_name(job, label, name)
        if later is None:
            errors.append(f"{label}: {AUTO_MERGE_JOB} has no step {name!r}")
            continue
        found = " ".join(str(later.get("if") or "").split())
        if found != condition:
            errors.append(
                f"{label}: step {name!r} must run only if {condition!r}, "
                f"found {found!r}"
            )


def check_sbom_job(label, workflow, errors):
    """The SBOM comes from one pinned tool in a job without a secret.

    The job must not hold the release environment, so the process that reads
    the dependency graph never sees the Apple material. The tool is pinned by
    version and module checksum, and scripts/sbom.py refuses a binary that
    reports another pair. The packaging and release jobs must carry the SBOM
    into the checksums, the cosign signatures, the attestation, and the asset
    list.
    """
    job = jobs(workflow, label).get(SBOM_JOB)
    if not isinstance(job, dict):
        errors.append(
            f"{label}: job {SBOM_JOB!r} is absent, so a release ships no SBOM"
        )
        return
    if job.get("runs-on") != "ubuntu-latest":
        errors.append(f"{label}: the sbom job must run on ubuntu-latest")
    if job.get("if") != BUILD_CONDITION:
        errors.append(
            f"{label}: the sbom job condition must be exactly {BUILD_CONDITION!r}"
        )
    for needed in SBOM_NEEDS:
        if needed not in need_names(job):
            errors.append(f"{label}: the sbom job must need {needed}")
    if job.get("environment") is not None:
        errors.append(
            f"{label}: the sbom job must not declare an environment: the "
            "release environment holds the signing material"
        )
    if job.get("permissions") not in (None, {"contents": "read"}):
        errors.append(f"{label}: the sbom job permissions must stay contents: read")
    if job.get("env") is not None:
        errors.append(f"{label}: the sbom job must not declare a job-level env")
    secrets_used = secret_names(job, label)
    if secrets_used:
        errors.append(f"{label}: the sbom job reads a secret: {secrets_used}")

    text = run_text(job, label)
    installs = [
        line
        for line in logical_lines(text)
        if "go install" in line
    ]
    # The install is unquoted so the OpenSSF Scorecard parser reads the pinned
    # version. The install must therefore end its line exactly.
    if SBOM_TOOL_INSTALL not in installs:
        errors.append(
            f"{label}: the SBOM tool must be pinned to {SBOM_TOOL_VERSION} with "
            f"{SBOM_TOOL_MODULE_SUM}, installed as {SBOM_TOOL_INSTALL!r}"
        )
    if "@latest" in text:
        errors.append(f"{label}: the SBOM tool must not install @latest")
    for line in installs:
        if f"@{SBOM_TOOL_VERSION}" not in line and "@latest" not in line:
            errors.append(
                f"{label}: the SBOM tool install is not pinned: {line!r}"
            )
    if "go version -m" not in text or SBOM_TOOL_MODULE_SUM not in text:
        errors.append(
            f"{label}: the sbom job must read the tool module version and "
            f"checksum back with 'go version -m' and require {SBOM_TOOL_MODULE_SUM}"
        )
    for forbidden in ("curl", "wget", "| sh", "|sh"):
        if forbidden in text:
            errors.append(
                f"{label}: the sbom job must install no tool with {forbidden!r}; "
                "the Go module proxy is the only source"
            )

    step = step_by_name(job, label, SBOM_STEP)
    if step is None:
        errors.append(
            f"{label}: job {SBOM_JOB!r} has no step {SBOM_STEP!r}, so a release "
            "ships no SBOM"
        )
    else:
        body = step.get("run") or ""
        if SBOM_GENERATE not in body:
            errors.append(
                f"{label}: step {SBOM_STEP!r} must run {SBOM_GENERATE!r}"
            )
        if '--version "$VERSION"' not in body:
            errors.append(
                f"{label}: step {SBOM_STEP!r} must bind the release version "
                'through --version "$VERSION"'
            )
        if "-sbom.cdx.json" not in body:
            errors.append(
                f"{label}: step {SBOM_STEP!r} must write the SBOM asset, "
                "icloud-mcp-<tag>-sbom.cdx.json"
            )
        expected_env = {
            "VERSION": VERSION_STEP_OUTPUT,
            "SBOM_TOOL": "${{ runner.temp }}/bin/cyclonedx-gomod",
        }
        environment = step.get("env") or {}
        for key, value in expected_env.items():
            if " ".join(str(environment.get(key) or "").split()) != value:
                errors.append(
                    f"{label}: step {SBOM_STEP!r} must set {key}: {value}"
                )

    upload = [
        step
        for step in steps(job, label)
        if str(step.get("uses") or "").startswith("actions/upload-artifact")
        and str((step.get("with") or {}).get("name") or "").startswith(SBOM_ARTIFACT)
    ]
    if not upload:
        errors.append(f"{label}: the sbom job does not upload {SBOM_ARTIFACT}*")
    names = [step.get("name") for step in steps(job, label)]
    if SBOM_STEP in names and SBOM_UPLOAD_STEP in names:
        if names.index(SBOM_STEP) > names.index(SBOM_UPLOAD_STEP):
            errors.append(
                f"{label}: step {SBOM_STEP!r} must run before {SBOM_UPLOAD_STEP!r}"
            )


def checksums_appenders(packaging, label):
    """Return the steps that write to the release checksums file.

    A step appends when its shell text redirects into a checksums file. The
    packaging script writes the first three lines, so the step that runs it
    also counts as a writer. A new asset family that appends must sit before
    the SBOM record step, or the record step sees a file that is not final.
    """
    appenders = []
    for step in steps(packaging, label):
        name = step.get("name")
        if name == SBOM_CHECKSUM_STEP:
            continue
        for line in logical_lines(step.get("run") or ""):
            if ("checksums" in line and ">>" in line) or "make release-package" in line:
                appenders.append(name)
                break
    return appenders


def check_sbom_checksums(label, packaging, errors):
    """The SBOM enters the release checksums before any check reads them.

    The cosign signature covers the checksums file, so a digest that arrives
    after the candidate digests are recorded would publish an unlisted asset.
    The record step must follow every step that writes to the file, not only
    the two steps that existed when the check was written.
    """
    names = [step.get("name") for step in steps(packaging, label)]
    record = step_by_name(packaging, label, SBOM_CHECKSUM_STEP)
    if record is None:
        errors.append(
            f"{label}: release-candidates has no step {SBOM_CHECKSUM_STEP!r}, so "
            "the release checksums do not cover the SBOM"
        )
        return
    body = "\n".join(logical_lines(record.get("run") or ""))
    for required in (
        'sbom="icloud-mcp-${tag}-sbom.cdx.json"',
        'sha256sum "$sbom" >> "$checksums"',
        f'{SBOM_CHECK} --dir dist --tag "$tag"',
    ):
        if required not in body:
            errors.append(
                f"{label}: step {SBOM_CHECKSUM_STEP!r} lacks {required!r}"
            )
    position = names.index(SBOM_CHECKSUM_STEP)
    for appender in checksums_appenders(packaging, label):
        if appender in names and names.index(appender) > position:
            errors.append(
                f"{label}: step {SBOM_CHECKSUM_STEP!r} must run after "
                f"{appender!r}, which appends to the release checksums"
            )
    if CANDIDATE_DIGEST_STEP in names and names.index(CANDIDATE_DIGEST_STEP) < position:
        errors.append(
            f"{label}: the SBOM must enter the release checksums before the "
            f"candidate digests are recorded; step {SBOM_CHECKSUM_STEP!r} must "
            f"run before {CANDIDATE_DIGEST_STEP!r}"
        )


RELEASE_CREATE_STEP = "Create GitHub Release with checksums and signatures"
# The release step ends with these commands, in this order. The signature test
# must run before the signatures join the asset list: after that, it asks for
# "x.sig.sig" and every tag release fails. Each missing file must stop the
# step. Check the documentation link before publishing only the listed files.
# A second run reads the release of the tag after that. The state command
# prints `create` for an absent release and `skip` for a release that holds
# these assets, and it exits with an error in every other case, an API error
# included. The assignment runs under `set -e`, so an error stops the step
# before the create. Only the exact state `create` reaches the create.
RELEASE_STATE_READ = (
    "state=$(python3 scripts/verify_release_candidates.py release-state "
    '--repo "$GITHUB_REPOSITORY" --tag "$tag" "${assets[@]}")'
)
RELEASE_CREATE_TAIL = [
    SIGNED_ASSET_LOOP,
    'test -f "${asset}.sig" || { echo "::error::missing signature for $asset"; exit 1; }',
    'test -f "${asset}.pem" || { echo "::error::missing certificate for $asset"; exit 1; }',
    "done",
    'assets+=("${signatures[@]}" "${certificates[@]}")',
    'grep -Fxq "[Documentation for this release]'
    '(https://github.com/ThomasCrouzet/icloud-mcp/tree/${tag}/docs)" '
    '"${RUNNER_TEMP}/release-notes.md"',
    RELEASE_STATE_READ,
    'if [ "$state" = skip ]; then',
    'echo "Release $tag holds the candidate assets. The job skips the create."',
    "exit 0",
    "fi",
    'test "$state" = create',
    'gh release create "$GITHUB_REF_NAME" --verify-tag --notes-file '
    '"${RUNNER_TEMP}/release-notes.md" --title "$GITHUB_REF_NAME" "${assets[@]}"',
]


def check_release_create_tail(label, publish, errors):
    """Pin the signature and documentation checks before publication."""
    step = step_by_name(publish, label, RELEASE_CREATE_STEP)
    if step is None:
        errors.append(f"{label}: release has no step {RELEASE_CREATE_STEP!r}")
        return
    lines = [
        line
        for line in logical_lines(step.get("run") or "")
        if not line.startswith("#")
    ]
    reads = [line for line in lines if line.startswith("state=")]
    if not reads:
        errors.append(
            f"{label}: step {RELEASE_CREATE_STEP!r} must read the release of the "
            "tag before the create"
        )
    elif reads != [RELEASE_STATE_READ]:
        errors.append(
            f"{label}: step {RELEASE_CREATE_STEP!r} must read the release state "
            "with the exact command, over the full asset list, and must not "
            f"hide an API error; found {reads!r}"
        )
    tail = lines[-len(RELEASE_CREATE_TAIL) :]
    if tail != RELEASE_CREATE_TAIL:
        errors.append(
            f"{label}: step {RELEASE_CREATE_STEP!r} must end with the asset "
            "signature loop, then the signature append, then the documentation link check, "
            "then the release state read with its skip and create gates, then "
            f"gh release create with the asset list only; found {tail!r}"
        )


RELEASE_GO_CACHE_JOBS = ("release-build", "sbom", "release")


def check_release_go_cache(label, workflow, errors):
    """The jobs that build, describe, and publish the release restore no Go cache.

    A cache that an earlier run wrote could feed modules or build output into
    the bytes of a release. Each actions/setup-go step in these jobs sets
    cache: false. The setting is explicit, because the action default is on.
    """
    for name in RELEASE_GO_CACHE_JOBS:
        job = jobs(workflow, label).get(name)
        if not isinstance(job, dict):
            errors.append(f"{label}: job {name!r} is absent")
            continue
        setups = [
            step
            for step in steps(job, label)
            if str(step.get("uses", "")).startswith("actions/setup-go@")
        ]
        if not setups:
            errors.append(f"{label}: job {name!r} has no actions/setup-go step")
        for step in setups:
            value = (step.get("with") or {}).get("cache")
            if scalar(str(value)) != "false":
                errors.append(
                    f"{label}: job {name!r} step {step.get('name')!r} must set "
                    f"cache: false, found {value!r}"
                )


def check_sbom_publication(label, publish, errors):
    """The release job signs, attests, and publishes the SBOM."""
    text = run_text(publish, label)
    if SBOM_ASSET not in text:
        errors.append(f"{label}: release does not publish the SBOM asset")
    for required in (
        'icloud-mcp-"$tag"-sbom.cdx.json',
        f'{SBOM_CHECK} --dir dist --tag "$VERSION"',
        f'test "${{#assets[@]}}" -eq {PUBLISH_ASSET_COUNT}',
        f'test "${{#files[@]}}" -eq {PUBLISH_ASSET_COUNT}',
        f'test "${{#signatures[@]}}" -eq {PUBLISH_ASSET_COUNT}',
        f'test "${{#certificates[@]}}" -eq {PUBLISH_ASSET_COUNT}',
    ):
        if required not in text:
            errors.append(f"{label}: release lacks {required!r}")
    # The count, the loop, and the signed set must name the same files. A slice
    # or a second assignment between the count and the loop signs fewer files
    # than the release publishes.
    cosign = step_by_name(publish, label, COSIGN_SIGNATURE_STEP)
    if cosign is None:
        errors.append(
            f"{label}: release has no step {COSIGN_SIGNATURE_STEP!r}, so the "
            "SBOM has no signature"
        )
    else:
        lines = logical_lines(cosign.get("run") or "")
        if COSIGN_FILES_ASSIGNMENT not in lines:
            errors.append(
                f"{label}: the SBOM cosign loop does not list every release asset"
            )
        else:
            index = lines.index(COSIGN_FILES_ASSIGNMENT)
            if lines[index + 1 : index + 3] != [COSIGN_COUNT_ASSERTION, COSIGN_LOOP]:
                errors.append(
                    f"{label}: the SBOM cosign loop must assign files once, test "
                    f"the count, and iterate that list; found "
                    f"{lines[index + 1 : index + 3]!r}"
                )
    # Every published file needs its own signature and certificate, tested
    # immediately before the release exists. A signature that cosign did not
    # produce leaves an unsigned asset on the release page.
    if SIGNED_ASSET_LOOP not in text:
        errors.append(
            f"{label}: release does not test that every published asset has a "
            "signature"
        )
    else:
        for required in ('test -f "${asset}.sig"', 'test -f "${asset}.pem"'):
            if required not in text:
                errors.append(
                    f"{label}: the release asset loop lacks {required!r}, so an "
                    "asset could be published without its signature"
                )
        if "gh release create" in text and text.index(
            SIGNED_ASSET_LOOP
        ) > text.index("gh release create"):
            errors.append(
                f"{label}: the release must test every asset signature before "
                "gh release create"
            )
    check_release_create_tail(label, publish, errors)
    subjects = "\n".join(
        str((step.get("with") or {}).get("subject-path") or "")
        for step in steps(publish, label)
        if str(step.get("uses") or "").startswith("actions/attest-build-provenance")
    )
    if SBOM_ATTEST_PATH not in subjects:
        errors.append(
            f"{label}: the provenance attestation does not cover the SBOM: "
            f"{SBOM_ATTEST_PATH}"
        )


def check_tag_guard(label, workflow, errors):
    """The build job must reject a tag that is not an ancestor of main.

    The checkout needs the full history and the remote branch, or the ancestor
    test cannot answer. The step condition keeps a branch dispatch out of the
    comparison, which it would fail on a commit main does not hold.
    """
    build = jobs(workflow, label).get(BUILD_JOB)
    if not isinstance(build, dict):
        errors.append(f"{label}: job {BUILD_JOB!r} is absent")
        return
    checkouts = [
        step
        for step in steps(build, label)
        if str(step.get("uses") or "").startswith("actions/checkout")
    ]
    if not checkouts:
        errors.append(f"{label}: {BUILD_JOB} has no checkout step")
    else:
        depth = str((checkouts[0].get("with") or {}).get("fetch-depth", "")).strip()
        if unquote(depth) != "0":
            errors.append(
                f"{label}: the {BUILD_JOB} checkout must set fetch-depth: 0, "
                "so the tag guard can read the history of origin/main"
            )
    step = step_by_name(build, label, TAG_GUARD_STEP)
    if step is None:
        errors.append(
            f"{label}: {BUILD_JOB} has no step {TAG_GUARD_STEP!r}, so a tag "
            "outside main can be signed and published"
        )
        return
    lines = logical_lines(step.get("run") or "")
    if step.get("if") != TAG_GUARD_CONDITION:
        errors.append(
            f"{label}: the tag guard condition must be exactly "
            f"{TAG_GUARD_CONDITION!r}"
        )
    if tuple(lines) != TAG_GUARD_BODY:
        errors.append(
            f"{label}: the tag guard must reject a commit that is not an "
            f"ancestor of origin/main, found {lines!r}"
        )


def check_version_binding(label, workflow, errors):
    """Every version step must bind the tag through the environment.

    A tag name may hold $, parentheses, or a semicolon, and git accepts them in
    a ref. Interpolating the tag into the script text would let a pushed tag run
    commands in the release jobs, so the step reads a quoted shell variable that
    the environment supplies.
    """
    found = False
    for job_name, job in jobs(workflow, label).items():
        if not isinstance(job, dict):
            continue
        for step in steps(job, label):
            if step.get("name") != VERSION_STEP:
                continue
            found = True
            environment = step.get("env") or {}
            if str(environment.get("TAG") or "").strip() != TAG_BINDING:
                errors.append(
                    f"{label}: step {VERSION_STEP!r} of {job_name!r} must set "
                    f"TAG: {TAG_BINDING} in env"
                )
            body = step.get("run") or ""
            if "${{" in body:
                errors.append(
                    f"{label}: step {VERSION_STEP!r} of {job_name!r} must read "
                    "the tag from the environment, not interpolate an expression "
                    "into the script"
                )
    if not found:
        errors.append(
            f"{label}: no step {VERSION_STEP!r} resolves the release version"
        )


def check_pipeline(label, workflow, errors):
    all_jobs = jobs(workflow, label)
    for name, job in all_jobs.items():
        if name in (SIGN_JOB, TAP_JOB):
            continue
        if secret_names(job, label):
            errors.append(f"{label}: job {name!r} reads a secret")
        if job.get("environment") is not None:
            errors.append(f"{label}: job {name!r} declares an environment")

    if workflow.get("permissions") != {"contents": "read"}:
        errors.append(f"{label}: workflow permissions must be contents: read only")

    build = all_jobs.get("release-build")
    if not isinstance(build, dict):
        errors.append(f"{label}: job 'release-build' is absent")
    else:
        for needed in (CI_JOB, CHECKS_JOB, FUZZ_JOB):
            if needed not in need_names(build):
                errors.append(f"{label}: release-build must need {needed}")
        text = run_text(build, label)
        if "make release-binaries" not in text:
            errors.append(f"{label}: release-build must use make release-binaries")
        if "go build" in text:
            errors.append(f"{label}: release-build must not repeat the build flags")

    packaging = all_jobs.get(PACKAGING_JOB)
    if not isinstance(packaging, dict):
        errors.append(f"{label}: job 'release-candidates' is absent")
        return
    packaging_needs = need_names(packaging)
    for needed in ("release-build", HELPER_JOB, SIGN_JOB, SBOM_JOB):
        if needed not in packaging_needs:
            errors.append(f"{label}: release-candidates must need {needed}")
    if packaging.get("runs-on") != "ubuntu-latest":
        errors.append(f"{label}: release-candidates must run on ubuntu-latest")
    registry_job = all_jobs.get("published-registry")
    if isinstance(registry_job, dict):
        registry_step = step_by_name(registry_job, label, "Check published registry state")
        if (registry_step or {}).get("run", "").strip() != REGISTRY_CHECK_COMMAND:
            errors.append(
                f"{label}: the published-registry job must run "
                f"{REGISTRY_CHECK_COMMAND!r}"
            )

    if packaging.get("if") != PACKAGING_CONDITION:
        errors.append(
            f"{label}: the release-candidates condition must be exactly "
            f"{PACKAGING_CONDITION!r}"
        )

    text = run_text(packaging, label)
    for required in (
        "make release-package",
        "cp signed/icloud-mcp-darwin-arm64 binaries/",
        'test "$(cut -d" " -f1 signed/signed.sha256)" = "$SIGNED_SHA256"',
        'test "$(sha256sum signed/icloud-mcp-darwin-arm64 | cut -d" " -f1)" = "$SIGNED_SHA256"',
        'test "$(sha256sum build/icloud-mcp-darwin-arm64 | cut -d" " -f1)" != "$SIGNED_SHA256"',
        '--signed-digest "darwin/arm64=$SIGNED_SHA256"',
        "--signed-platform darwin/arm64",
        "BINARIES=binaries DIST_DIR=dist HELPER=helper",
        '--require-helper darwin/arm64',
        "--require-helper)",
        'test "$(cut -d" " -f1 signed/helper.sha256)" = "$HELPER_SHA256"',
        'test "$(sha256sum signed/IcloudMcpHelper.app.zip | cut -d" " -f1)" = "$HELPER_SHA256"',
        "helper_bundle.py check --require-ticket helper/IcloudMcpHelper.app",
        "helper_bundle.py unpack unsigned-helper/IcloudMcpHelper.app.zip helper",
    ):
        if required not in text:
            errors.append(f"{label}: release-candidates lacks {required!r}")
    if "go build" in text:
        errors.append(f"{label}: release-candidates must not compile the product")

    signed_env_steps = (
        "Assemble the signed release binaries",
        "Build and verify MCPB bundles",
    )
    for name in signed_env_steps:
        step = step_by_name(packaging, label, name)
        if step is None:
            errors.append(f"{label}: step {name!r} is absent")
            continue
        if (step.get("env") or {}).get("SIGNED_SHA256") != SIGNED_DIGEST_ENV:
            errors.append(
                f"{label}: step {name!r} must bind SIGNED_SHA256 to "
                f"{SIGNED_DIGEST_ENV}"
            )
    assemble = step_by_name(packaging, label, "Assemble the signed release binaries")
    if (assemble or {}).get("env", {}).get("HELPER_SHA256") != HELPER_DIGEST_ENV:
        errors.append(
            f"{label}: step 'Assemble the signed release binaries' must bind "
            f"HELPER_SHA256 to {HELPER_DIGEST_ENV}"
        )

    for index, step in enumerate(steps(packaging, label), start=1):
        body = step.get("run") or ""
        if re.search(r"(?m)^\s*(?:export\s+)?HELPER_SHA256=", body):
            errors.append(
                f"{label}: release-candidates step {index} sets HELPER_SHA256 "
                "from the artifact instead of the signing job output"
            )
        if re.search(r"(?m)^\s*(?:export\s+)?SIGNED_SHA256=", body):
            errors.append(
                f"{label}: release-candidates step {index} sets SIGNED_SHA256 "
                "from the artifact instead of the signing job output"
            )
    if "hashFiles(" in text:
        errors.append(f"{label}: release-candidates must not derive the signed digest from a file")

    # The unsigned darwin bytes may enter binaries/ only in the step that runs
    # when the signing job was skipped.
    for index, step in enumerate(steps(packaging, label), start=1):
        for line in logical_lines(step.get("run") or ""):
            if (
                COPY_COMMAND.search(line)
                and "build/icloud-mcp-darwin-arm64" in line
                and "binaries/" in line
                and step.get("if") != UNSIGNED_FALLBACK_CONDITION
            ):
                errors.append(
                    f"{label}: release-candidates step {index} copies the unsigned "
                    f"darwin bytes into binaries/ outside the skipped-signing step: "
                    f"{line!r}"
                )

    require = step_by_name(packaging, label, "Require the signed darwin bytes on a tag")
    if require is None:
        errors.append(f"{label}: the require-signed step is absent")
    else:
        if require.get("if") != REQUIRE_STEP_CONDITION:
            errors.append(
                f"{label}: the require-signed step condition must be exactly "
                f"{REQUIRE_STEP_CONDITION!r}"
            )
        require_lines = logical_lines(require.get("run") or "")
        if tuple(require_lines) != REQUIRE_STEP_BODY:
            errors.append(
                f"{label}: the require-signed step must reject every result except "
                f"success, found {require_lines!r}"
            )

    names = []
    for step in steps(packaging, label):
        if step.get("uses", "").startswith("actions/download-artifact"):
            names.append(step.get("with", {}).get("name", ""))
    for prefix in ("release-binaries-", "release-signed-darwin-", HELPER_ARTIFACT, SBOM_ARTIFACT):
        if not any(name.startswith(prefix) for name in names):
            errors.append(f"{label}: release-candidates does not download {prefix}*")

    check_sbom_checksums(label, packaging, errors)

    smoke = all_jobs.get("native-release-smoke")
    if not isinstance(smoke, dict):
        errors.append(f"{label}: job 'native-release-smoke' is absent")
    else:
        if "release-candidates" not in need_names(smoke):
            errors.append(f"{label}: native-release-smoke must need release-candidates")
        helper_smoke = step_by_name(smoke, label, "Test the helper in the darwin assets")
        if helper_smoke is None:
            errors.append(f"{label}: native-release-smoke lacks the helper check step")
        else:
            body = helper_smoke.get("run") or ""
            if helper_smoke.get("if") != "matrix.asset_os == 'darwin'":
                errors.append(
                    f"{label}: the helper smoke step must run on the darwin leg only"
                )
            for required in ("scripts/native_helper_smoke.py", "--require-signed"):
                if required not in body:
                    errors.append(f"{label}: the helper smoke step lacks {required!r}")
        if smoke.get("if") != SMOKE_CONDITION:
            errors.append(
                f"{label}: the native-release-smoke condition must be exactly "
                f"{SMOKE_CONDITION!r}, so a skipped signing job does not skip "
                "native validation"
            )

    publish = all_jobs.get(RELEASE_JOB)
    if not isinstance(publish, dict):
        errors.append(f"{label}: job {RELEASE_JOB!r} is absent")
        return
    if "native-release-smoke" not in need_names(publish):
        errors.append(f"{label}: release must need native-release-smoke")
    if publish.get("if") != RELEASE_CONDITION:
        errors.append(
            f"{label}: the release condition must be exactly {RELEASE_CONDITION!r}"
        )
    text = run_text(publish, label)
    if "sign-blob --yes" not in text:
        errors.append(f"{label}: release does not sign the candidate bytes")
    if "gh release create" not in text:
        errors.append(f"{label}: release does not create the release")
    check_sbom_publication(label, publish, errors)


def check_registry_workflow(label, workflow, errors):
    if workflow.get("permissions") != {"contents": "read", "id-token": "write"}:
        errors.append(f"{label}: publish-registry permissions changed")
    publish = jobs(workflow, label).get("publish")
    if not isinstance(publish, dict):
        errors.append(f"{label}: publish job is absent")
        return
    text = run_text(publish, label)
    for asset in ("*.tar.gz", "*.mcpb", "*checksums.txt", "*.cdx.json"):
        body = segment(text, f"for file in release-assets/{asset}; do", "\ndone")
        if not body:
            errors.append(
                f"{label}: publish-registry does not verify release-assets/{asset}"
            )
            continue
        if "verify-blob" not in body:
            errors.append(
                f"{label}: the release-assets/{asset} loop does not verify a signature"
            )
        for word in ("continue", "|| true", "|| :"):
            if word in body:
                errors.append(
                    f"{label}: the release-assets/{asset} loop can skip a "
                    f"signature with {word!r}"
                )
    for required in (
        "--signed-platform darwin/arm64",
        "--checksums-dir release-assets",
        "--require-cosign",
        "--confirm-signed",
        '" publish server.json',
    ):
        if required not in text:
            errors.append(f"{label}: publish-registry lacks {required!r}")
    verify = step_by_name(publish, label, "Verify published packages")
    verify_body = (verify or {}).get("run") or ""
    for required in ("--signed-platform darwin/arm64", "--checksums-dir release-assets"):
        if required not in verify_body:
            errors.append(
                f"{label}: the registry verification step lacks {required!r}"
            )
    # Each probe names exactly its own flag. A probe that asks about another
    # flag always fails, so the signed rule would silently downgrade to a
    # warning on the current tag.
    for probe in REGISTRY_PROBES:
        if probe not in text:
            errors.append(f"{label}: publish-registry must probe with {probe!r}")
    if "::error::registry verification failed after 6 attempts" not in text:
        errors.append(
            f"{label}: the registry verification must not blame a hash mismatch "
            "for every failure"
        )


def unquote(value):
    """Return a YAML scalar without surrounding quotes."""
    return str(value or "").strip().strip("\"'").strip()


def yaml_scalar(value):
    """Return a YAML scalar without surrounding quotes, in lower case."""
    return unquote(value).lower()


def check_fetch_metadata_skip(root, label, workflow, errors):
    """Keep Dependabot updates of fetch-metadata out of the write-token job."""
    config_checked = False
    for name, job in jobs(workflow, label).items():
        # Look for the action anywhere in the job body, not only in a parsed
        # uses value: quoted keys and flow mappings parse into other keys.
        body = {key: value for key, value in job.items() if key != "if"}
        if FETCH_METADATA not in repr(body).lower():
            continue
        condition = " ".join(str(job.get("if") or "").split())
        if condition != AUTO_MERGE_CONDITION:
            errors.append(
                f"{label}: job {name} must run only if {AUTO_MERGE_CONDITION!r}, "
                f"which skips {FETCH_METADATA} updates"
            )
        if config_checked:
            continue
        config_checked = True
        config = load(root / DEPENDABOT_CONFIG)
        updates = config.get("updates") or []
        for update in updates:
            if not isinstance(update, dict) or yaml_scalar(update.get("package-ecosystem")) != "github-actions":
                continue
            for group_name, group in (update.get("groups") or {}).items():
                excluded = [unquote(item) for item in (group or {}).get("exclude-patterns") or []]
                if FETCH_METADATA not in excluded:
                    errors.append(
                        f"{DEPENDABOT_CONFIG}: group {group_name} must exclude {FETCH_METADATA}"
                    )


def is_commit_pin(reference):
    _, _, ref = reference.partition("@")
    return bool(re.fullmatch(r"[0-9a-f]{40}", ref))


def check_cosign_installs(label, workflow, errors):
    """A job cannot ask for cosign unless an earlier step installs it.

    check_release.py looks cosign up on PATH. A job that passes --require-cosign
    without installing the tool first fails at runtime, so the installer step
    must come earlier and must pin the release and the commit.
    """
    for name, job in jobs(workflow, label).items():
        job_steps = steps(job, label)
        needed = None
        for index, step in enumerate(job_steps):
            body = step.get("run") or ""
            if any(marker in body for marker in COSIGN_REQUIRED):
                needed = index
                break
        if needed is None:
            continue
        install = None
        for index, step in enumerate(job_steps[:needed]):
            uses = step.get("uses") or ""
            if not uses.startswith(COSIGN_INSTALLER):
                continue
            if not is_commit_pin(uses):
                errors.append(
                    f"{label}: job {name!r} must pin the cosign installer to a commit"
                )
            release = str((step.get("with") or {}).get("cosign-release", "")).strip("'\"")
            if release != COSIGN_RELEASE:
                errors.append(
                    f"{label}: job {name!r} must install cosign {COSIGN_RELEASE}"
                )
            install = index
            break
        if install is None:
            errors.append(
                f"{label}: job {name!r} passes a cosign-required check but installs "
                "cosign in no earlier step"
            )


def minutes(value):
    """Return a positive whole number of minutes, or None."""
    if isinstance(value, str) and re.fullmatch(r"[1-9][0-9]*", value):
        return int(value)
    return None


def check_fuzz_job(label, workflow, errors):
    job = jobs(workflow, label).get(FUZZ_JOB)
    if not isinstance(job, dict):
        errors.append(f"{label}: job {FUZZ_JOB!r} is absent")
        return
    if "if" in job:
        errors.append(
            f"{label}: job {FUZZ_JOB!r} must have no condition, "
            "so a skipped fuzz step cannot skip the release"
        )
    ci = jobs(workflow, label).get(CI_JOB)
    if isinstance(ci, dict) and step_by_name(ci, label, FUZZ_STEP) is not None:
        errors.append(f"{label}: job {CI_JOB!r} still has step {FUZZ_STEP!r}")
    step = step_by_name(job, label, FUZZ_STEP)
    if step is None:
        errors.append(f"{label}: job {FUZZ_JOB!r} has no step {FUZZ_STEP!r}")
        return
    if step.get("if") != FUZZ_CONDITION:
        errors.append(
            f"{label}: job {FUZZ_JOB!r} step {FUZZ_STEP!r} condition must be "
            f"{FUZZ_CONDITION!r}"
        )
    limit = minutes(step.get("timeout-minutes"))
    if limit is None:
        errors.append(
            f"{label}: job {FUZZ_JOB!r} step {FUZZ_STEP!r} needs a whole positive "
            "timeout-minutes, so a hang fails fast"
        )
        return
    job_limit = minutes(job.get("timeout-minutes"))
    if job_limit is None or job_limit < limit:
        errors.append(
            f"{label}: job {FUZZ_JOB!r} timeout-minutes must be at least {limit}: "
            f"the step limit of {FUZZ_STEP!r}"
        )


def check_ci_timeouts(label, workflow, errors):
    job = jobs(workflow, label).get(CI_JOB)
    if not isinstance(job, dict):
        errors.append(f"{label}: job {CI_JOB!r} is absent")
        return
    total = 0
    for name in CI_TIMED_STEPS:
        step = step_by_name(job, label, name)
        if step is None:
            errors.append(f"{label}: job {CI_JOB!r} has no step {name!r}")
            return
        limit = minutes(step.get("timeout-minutes"))
        if limit is None:
            errors.append(
                f"{label}: job {CI_JOB!r} step {name!r} needs a whole positive "
                "timeout-minutes, so a hang fails fast"
            )
            return
        total += limit
    needed = total + CI_OTHER_STEPS_MINUTES
    limit = minutes(job.get("timeout-minutes"))
    if limit is None or limit < needed:
        errors.append(
            f"{label}: job {CI_JOB!r} timeout-minutes must be at least {needed}: "
            f"the step limits of {', '.join(CI_TIMED_STEPS)} plus "
            f"{CI_OTHER_STEPS_MINUTES} minutes for the other steps"
        )


def check_changes_step(label, job_name, job, errors):
    """Return the index of the classification step, or None."""
    for index, step in enumerate(steps(job, label)):
        if step.get("name") != CHANGES_STEP:
            continue
        if step.get("id") != CHANGES_ID:
            errors.append(f"{label}: job {job_name!r} step {CHANGES_STEP!r} must have id {CHANGES_ID!r}")
        if "if" in step or "continue-on-error" in step:
            errors.append(f"{label}: job {job_name!r} step {CHANGES_STEP!r} must always run")
        if step.get("env") != CHANGES_ENV:
            errors.append(
                f"{label}: job {job_name!r} step {CHANGES_STEP!r} must bind exactly "
                f"{CHANGES_ENV!r}, so EVENT_NAME and the commits come from the event"
            )
        if " ".join(logical_lines(step.get("run") or "")) != CHANGES_COMMAND:
            errors.append(
                f"{label}: job {job_name!r} step {CHANGES_STEP!r} must run exactly "
                f"{CHANGES_COMMAND!r}"
            )
        return index
    errors.append(f"{label}: job {job_name!r} has no step {CHANGES_STEP!r}")
    return None


def check_path_filter(label, workflow, errors):
    all_jobs = jobs(workflow, label)
    job = all_jobs.get(CI_JOB)
    if not isinstance(job, dict):
        errors.append(f"{label}: job {CI_JOB!r} is absent")
        return
    if "needs" in job or "if" in job:
        errors.append(
            f"{label}: job {CI_JOB!r} must have no needs and no condition, "
            "because a skipped job passes a required check"
        )
    classify = check_changes_step(label, CI_JOB, job, errors)
    names = set()
    for index, step in enumerate(steps(job, label)):
        name = step.get("name", "")
        names.add(name)
        condition = step.get("if")
        if condition is None:
            continue
        if name == FUZZ_STEP and condition == FUZZ_CONDITION:
            continue
        if condition != HEAVY_CONDITION:
            errors.append(
                f"{label}: job {CI_JOB!r} step {name!r} condition must be "
                f"{HEAVY_CONDITION!r}, not {condition!r}"
            )
        elif classify is None or index < classify:
            errors.append(
                f"{label}: job {CI_JOB!r} step {name!r} runs before {CHANGES_STEP!r}"
            )
        if name in CI_ALWAYS_STEPS:
            errors.append(f"{label}: job {CI_JOB!r} step {name!r} must always run")
    for name in CI_ALWAYS_STEPS:
        if name not in names:
            errors.append(f"{label}: job {CI_JOB!r} has no step {name!r}")

    checks_job = all_jobs.get(CHECKS_JOB)
    if not isinstance(checks_job, dict):
        errors.append(f"{label}: job {CHECKS_JOB!r} is absent")
    else:
        if "needs" in checks_job or "if" in checks_job:
            errors.append(
                f"{label}: job {CHECKS_JOB!r} must have no needs and no condition, "
                "because a skipped job passes a required check"
            )
        checks_classify = check_changes_step(label, CHECKS_JOB, checks_job, errors)
        checks_names = set()
        for index, step in enumerate(steps(checks_job, label)):
            name = step.get("name", "")
            checks_names.add(name)
            condition = step.get("if")
            if condition is None:
                if name in CHECK_HEAVY_STEPS:
                    errors.append(
                        f"{label}: job {CHECKS_JOB!r} step {name!r} condition must be "
                        f"{HEAVY_CONDITION!r}, not None"
                    )
                continue
            if condition != HEAVY_CONDITION:
                errors.append(
                    f"{label}: job {CHECKS_JOB!r} step {name!r} condition must be "
                    f"{HEAVY_CONDITION!r}, not {condition!r}"
                )
            elif checks_classify is None or index < checks_classify:
                errors.append(
                    f"{label}: job {CHECKS_JOB!r} step {name!r} runs before "
                    f"{CHANGES_STEP!r}"
                )
        for name in CHECK_HEAVY_STEPS:
            if name not in checks_names:
                errors.append(f"{label}: job {CHECKS_JOB!r} has no step {name!r}")
            if name in names:
                errors.append(f"{label}: job {CI_JOB!r} still has step {name!r}")

    changes = all_jobs.get(CHANGES_JOB)
    if not isinstance(changes, dict):
        errors.append(f"{label}: job {CHANGES_JOB!r} is absent")
    else:
        if "if" in changes or "needs" in changes:
            errors.append(f"{label}: job {CHANGES_JOB!r} must have no needs and no condition")
        if (changes.get("outputs") or {}).get("helper") != HELPER_OUTPUT:
            errors.append(
                f"{label}: job {CHANGES_JOB!r} output helper must be {HELPER_OUTPUT!r}"
            )
        check_changes_step(label, CHANGES_JOB, changes, errors)
    ad_hoc = all_jobs.get(AD_HOC_JOB)
    if isinstance(ad_hoc, dict):
        if ad_hoc.get("if") != HELPER_CONDITION:
            errors.append(
                f"{label}: job {AD_HOC_JOB!r} condition must be exactly {HELPER_CONDITION!r}"
            )
        if CHANGES_JOB not in need_names(ad_hoc):
            errors.append(f"{label}: job {AD_HOC_JOB!r} must need {CHANGES_JOB!r}")


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    root = Path(argv[0]).resolve() if argv else Path.cwd().resolve()
    workflow_dir = root / WORKFLOW_DIR
    try:
        paths = sorted(workflow_dir.glob("*.yml")) + sorted(workflow_dir.glob("*.yaml"))
        if not paths:
            raise WorkflowError(f"no workflow file in {workflow_dir}")
        errors = []
        loaded = {}
        for path in paths:
            workflow = load(path)
            loaded[path.name] = workflow
            check_secret_scope(path.name, workflow, errors)
            check_step_conditions(path.name, workflow, errors)
        if "ci.yml" not in loaded:
            raise WorkflowError("ci.yml is absent")
        check_signing_job("ci.yml", loaded["ci.yml"], errors)
        check_ci_timeouts("ci.yml", loaded["ci.yml"], errors)
        check_fuzz_job("ci.yml", loaded["ci.yml"], errors)
        check_path_filter("ci.yml", loaded["ci.yml"], errors)
        check_pipeline("ci.yml", loaded["ci.yml"], errors)
        check_helper_job("ci.yml", loaded["ci.yml"], errors)
        check_sbom_job("ci.yml", loaded["ci.yml"], errors)
        check_tag_guard("ci.yml", loaded["ci.yml"], errors)
        check_version_binding("ci.yml", loaded["ci.yml"], errors)
        check_helper_identity("ci.yml", loaded["ci.yml"], root, errors)
        check_tap_job("ci.yml", loaded["ci.yml"], errors)
        check_release_go_cache("ci.yml", loaded["ci.yml"], errors)
        check_docker_step_references("ci.yml", loaded["ci.yml"], errors)
        check_helper_entitlements("ci.yml", loaded["ci.yml"], root, errors)
        check_cask_template(root, errors)
        check_hygiene_command(root, errors)
        if "publish-registry.yml" in loaded:
            check_registry_workflow("publish-registry.yml", loaded["publish-registry.yml"], errors)
            check_release_path_suppression(
                "publish-registry.yml",
                loaded["publish-registry.yml"],
                (PUBLISH_JOB,),
                errors,
            )
        for filename, workflow in loaded.items():
            check_cosign_installs(filename, workflow, errors)
            check_fetch_metadata_skip(root, filename, workflow, errors)
            check_empty_array_expansion(filename, workflow, errors)
        check_release_path_suppression(
            "ci.yml", loaded["ci.yml"], RELEASE_PATH_JOBS, errors
        )
        if "dependabot-auto-merge.yml" in loaded:
            check_auto_merge_policy(
                "dependabot-auto-merge.yml", loaded["dependabot-auto-merge.yml"], errors
            )
    except WorkflowError as exc:
        print(f"release workflow error: {exc}", file=sys.stderr)
        return 1
    if errors:
        for error in errors:
            print(f"release workflow error: {error}", file=sys.stderr)
        return 1
    print(
        "release workflow checks passed: "
        f"{len(loaded)} workflows, signing job isolated, gates blocking, "
        "SBOM pinned and published, "
        "helper and cask guarded"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
