#!/usr/bin/env python3
"""Native check of the Reminders helper in the darwin release assets.

The test extracts IcloudMcpReminders.app from the release archive and from the
MCPB bundle, with the file modes. It checks the layout, the executable bit of
the helper program, and that both copies are equal. It then runs the macOS
signature tools on each copy. It never starts the helper and never asks for a
privacy grant.

Without --require-signed the helper is an ad hoc validation helper from a run
that has no Apple material. The check then needs a valid signature only.
With --require-signed the helper must also meet the release requirement,
carry a stapled ticket, hold the calendars entitlement, and pass the Gatekeeper
assessment as Notarized Developer ID.

Run it on macOS:

    python3 scripts/native_helper_smoke.py \\
        --archive dist/icloud-mcp-v1.5.0-darwin-arm64.tar.gz \\
        --bundle dist/icloud-mcp-v1.5.0-darwin-arm64.mcpb --require-signed
"""

import argparse
import subprocess
import sys
import tempfile
from pathlib import Path

import helper_bundle

IDENTIFIER = "io.github.thomascrouzet.icloud-mcp.reminders"
TEAM = "7LJSG2GM3X"
REQUIREMENT = (
    f'identifier "{IDENTIFIER}" and anchor apple generic '
    f'and certificate leaf[subject.OU] = "{TEAM}"'
)
ENTITLEMENT = "com.apple.security.personal-information.calendars"
NOTARIZED = "source=Notarized Developer ID"


class SmokeError(Exception):
    pass


def run_tool(command):
    result = subprocess.run(command, capture_output=True, text=True, check=False)
    return result.returncode, (result.stdout or "") + (result.stderr or "")


def check_copy(label, app, signed, run=run_tool):
    """Run the signature tools on one extracted app. Return the report lines."""
    report = []

    def need(command, what):
        code, output = run(command)
        if code != 0:
            raise SmokeError(f"{label}: {what} failed: {output.strip()[:300]}")
        report.append(f"{label}: {what} ok")
        return output

    need(["codesign", "--verify", "--strict", "--deep", str(app)], "codesign verify")
    if not signed:
        report.append(f"{label}: ad hoc validation helper, release checks skipped")
        return report
    need(
        ["codesign", "--verify", "--strict", "--deep", f"-R={REQUIREMENT}", str(app)],
        "release requirement",
    )
    details = need(["codesign", "-dv", "--verbose=4", str(app)], "codesign details")
    if f"Identifier={IDENTIFIER}" not in details.splitlines():
        raise SmokeError(f"{label}: the identifier is not {IDENTIFIER}")
    if f"TeamIdentifier={TEAM}" not in details.splitlines():
        raise SmokeError(f"{label}: the team identifier is not {TEAM}")
    if "runtime" not in details:
        raise SmokeError(f"{label}: the hardened runtime flag is absent")
    entitlements = need(
        ["codesign", "-d", "--entitlements", "-", "--xml", str(app)], "entitlements"
    )
    if ENTITLEMENT not in entitlements:
        raise SmokeError(f"{label}: the {ENTITLEMENT} entitlement is absent")
    need(["xcrun", "stapler", "validate", str(app)], "stapler validate")
    code, output = run(["spctl", "-a", "-vv", "-t", "exec", str(app)])
    if NOTARIZED not in output:
        raise SmokeError(
            f"{label}: spctl did not report {NOTARIZED}: {output.strip()[:300]}"
        )
    report.append(f"{label}: spctl reports {NOTARIZED}")
    return report


def smoke(archive, bundle, signed, run=run_tool):
    report = []
    with tempfile.TemporaryDirectory(prefix="icloud-mcp-helper-smoke-") as temp:
        root = Path(temp)
        try:
            from_archive = helper_bundle.unpack_tar(archive, root / "archive")
            from_bundle = helper_bundle.unpack_bundle(bundle, root / "bundle")
            for label, app in (("tar.gz", from_archive), ("mcpb", from_bundle)):
                modes = helper_bundle.tree_modes(app.parent)
                helper_bundle.check_names(modes, require_ticket=signed)
                report.append(f"{label}: layout and executable bit ok")
            first = helper_bundle.tree_digest(helper_bundle.read_tree(from_archive.parent))
            second = helper_bundle.tree_digest(helper_bundle.read_tree(from_bundle.parent))
        except helper_bundle.HelperError as exc:
            raise SmokeError(str(exc)) from exc
        if first != second:
            raise SmokeError("the helper in the tar.gz and in the mcpb differ")
        report.append("tar.gz and mcpb carry the same helper")
        report.extend(check_copy("tar.gz", from_archive, signed, run))
        report.extend(check_copy("mcpb", from_bundle, signed, run))
    return report


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--archive", required=True, type=Path)
    parser.add_argument("--bundle", required=True, type=Path)
    parser.add_argument("--require-signed", action="store_true")
    args = parser.parse_args(argv)
    if sys.platform != "darwin":
        print("native helper smoke error: macOS is required", file=sys.stderr)
        return 1
    try:
        for line in smoke(args.archive, args.bundle, args.require_signed):
            print(line)
    except SmokeError as exc:
        print(f"native helper smoke error: {exc}", file=sys.stderr)
        return 1
    print("native helper smoke ok: the helper was not started")
    return 0


if __name__ == "__main__":
    sys.exit(main())
