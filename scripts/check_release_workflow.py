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
    tag run that has no signature.
    Conditions: no continue-on-error, no extra step condition, and an exact
    release job condition, so a dispatch cannot publish.

The parser reads the workflow subset that these files use: mappings, block
scalars, and sequences of mappings. Run from the repository root:

    python3 scripts/check_release_workflow.py .

Exit status is zero only when every check passes. The command uses no network
and no third-party module.
"""

import re
import sys
from pathlib import Path

WORKFLOW_DIR = Path(".github/workflows")
# needs.secrets.result names a job, not a secret, so it must not match.
SECRET_REFERENCE = re.compile(
    r"toJSON\s*\(\s*secrets\s*\)|(?<!needs\.)secrets\s*[.\[]"
)
SECRET_NAME = re.compile(r"secrets\.([A-Za-z0-9_]+)")
PINNED_ARTIFACT = re.compile(r"^actions/(?:download|upload)-artifact@[0-9a-f]{40}$")
BLOCK_SCALAR = ("|", "|-", "|+", ">", ">-", ">+")
SIGN_JOB = "sign-macos"
PACKAGING_JOB = "release-candidates"
RELEASE_JOB = "release"
RELEASE_CONDITION = "github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')"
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
NON_BLOCKING_GATES = ("spctl -a -vvv -t install",)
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
    },
    RELEASE_JOB: {},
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
            if "|| true" in line or "|| :" in line:
                errors.append(f"the gate {gate!r} is not blocking: {line.strip()!r}")
    return errors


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
    if "release-build" not in need_names(signing):
        errors.append(f"{label}: sign-macos must need release-build")
    if signing.get("env") is not None:
        errors.append(f"{label}: sign-macos must not declare a job-level env")
    outputs = signing.get("outputs") or {}
    if outputs.get("signed_sha256") != "${{ steps.record.outputs.sha256 }}":
        errors.append(f"{label}: sign-macos must output the signed digest from steps.record")
    condition = signing.get("if") or ""
    if "github.ref == 'refs/heads/main'" not in condition:
        errors.append(f"{label}: a dispatch may sign only on main")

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

    naming = secret_names(signing, label)
    if naming != EXPECTED_SIGN_SECRETS:
        errors.append(f"{label}: sign-macos secrets are {naming}")

    text = run_text(signing, label)
    errors.extend(f"{label}: sign-macos {error}" for error in gate_line_violations(text))
    if "stapler" in text:
        errors.append(f"{label}: a bare Mach-O file cannot hold a stapled ticket")
    if "-t exec" in text:
        errors.append(f"{label}: spctl -t exec always rejects a bare executable")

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
    notary_step = step_by_name(signing, label, "Notarize the darwin binary")
    notary_body = (notary_step or {}).get("run") or ""
    if 'rm -f "$RUNNER_TEMP/AuthKey.p8"' not in notary_body:
        errors.append(f"{label}: the App Store Connect key must be deleted after the submission")
    record_step = step_by_name(signing, label, "Record the signed digest")
    record_body = (record_step or {}).get("run") or ""
    if "signed.sha256" not in record_body or "$GITHUB_OUTPUT" not in record_body:
        errors.append(f"{label}: the signed digest step must write a file and a job output")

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
    ):
        if required not in cleanup:
            errors.append(f"{label}: the sign-macos cleanup lacks {required!r}")
    if 'grep -Fq -- "$keychain"' not in cleanup:
        errors.append(f"{label}: the sign-macos cleanup does not assert the keychain list")


def check_pipeline(label, workflow, errors):
    all_jobs = jobs(workflow, label)
    for name, job in all_jobs.items():
        if name == SIGN_JOB:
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
    for needed in ("release-build", SIGN_JOB):
        if needed not in packaging_needs:
            errors.append(f"{label}: release-candidates must need {needed}")
    if packaging.get("runs-on") != "ubuntu-latest":
        errors.append(f"{label}: release-candidates must run on ubuntu-latest")

    text = run_text(packaging, label)
    for required in (
        "make release-package",
        "cp signed/icloud-mcp-darwin-arm64 binaries/",
        'test "$(cut -d" " -f1 signed/signed.sha256)" = "$SIGNED_SHA256"',
        'test "$(sha256sum signed/icloud-mcp-darwin-arm64 | cut -d" " -f1)" = "$SIGNED_SHA256"',
        '--signed-digest "darwin/arm64=$SIGNED_SHA256"',
        "--signed-platform darwin/arm64",
    ):
        if required not in text:
            errors.append(f"{label}: release-candidates lacks {required!r}")
    if "cp build/icloud-mcp-darwin-arm64 binaries/" in text:
        errors.append(f"{label}: release-candidates must not package the unsigned darwin bytes")
    if "go build" in text:
        errors.append(f"{label}: release-candidates must not compile the product")
    require = step_by_name(packaging, label, "Require the signed darwin bytes on a tag")
    require_body = (require or {}).get("run") or ""
    if "needs.sign-macos.result" not in require_body or "exit 1" not in require_body:
        errors.append(f"{label}: a tag run must fail without a signed darwin binary")

    names = []
    for step in steps(packaging, label):
        if step.get("uses", "").startswith("actions/download-artifact"):
            names.append(step.get("with", {}).get("name", ""))
    for prefix in ("release-binaries-", "release-signed-darwin-"):
        if not any(name.startswith(prefix) for name in names):
            errors.append(f"{label}: release-candidates does not download {prefix}*")

    smoke = all_jobs.get("native-release-smoke")
    if not isinstance(smoke, dict):
        errors.append(f"{label}: job 'native-release-smoke' is absent")
    elif "release-candidates" not in need_names(smoke):
        errors.append(f"{label}: native-release-smoke must need release-candidates")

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


def check_registry_workflow(label, workflow, errors):
    if workflow.get("permissions") != {"contents": "read", "id-token": "write"}:
        errors.append(f"{label}: publish-registry permissions changed")
    publish = jobs(workflow, label).get("publish")
    if not isinstance(publish, dict):
        errors.append(f"{label}: publish job is absent")
        return
    text = run_text(publish, label)
    for loop in (
        "for file in release-assets/*.tar.gz; do",
        "for file in release-assets/*.mcpb; do",
        "for file in release-assets/*checksums.txt; do",
    ):
        if loop not in text:
            errors.append(f"{label}: publish-registry does not verify {loop.split()[3]}")
    for required in (
        '" verify-blob',
        "--signed-platform darwin/arm64",
        "--confirm-signed",
        '" publish server.json',
    ):
        if required not in text:
            errors.append(f"{label}: publish-registry lacks {required!r}")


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
        check_pipeline("ci.yml", loaded["ci.yml"], errors)
        if "publish-registry.yml" in loaded:
            check_registry_workflow("publish-registry.yml", loaded["publish-registry.yml"], errors)
    except WorkflowError as exc:
        print(f"release workflow error: {exc}", file=sys.stderr)
        return 1
    if errors:
        for error in errors:
            print(f"release workflow error: {error}", file=sys.stderr)
        return 1
    print(
        "release workflow checks passed: "
        f"{len(loaded)} workflows, signing job isolated, gates blocking"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
