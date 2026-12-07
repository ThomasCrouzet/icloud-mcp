#!/usr/bin/env python3
"""Regression tests that keep the helpers under scripts/ wired in.

Run from the repository root:

    python3 -m unittest scripts/test_scripts_hygiene.py -v

A helper that no target, workflow, or page names is dead weight in a release
procedure. The checks read the tracked tree only. They never run a release
target and use no network.
"""

from pathlib import Path
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[1]
SCRIPTS_DIR = ROOT / "scripts"
MAKEFILE = ROOT / "Makefile"
WORKFLOW_DIR = ROOT / ".github" / "workflows"
HELPER_SUFFIXES = (".py", ".sh")


def tracked(pattern):
    """Return the tracked paths that match one git pathspec."""
    completed = subprocess.run(
        ["git", "ls-files", "-z", "--", pattern],
        cwd=ROOT,
        capture_output=True,
        check=True,
        text=True,
    )
    return [ROOT / name for name in completed.stdout.split("\0") if name]


def tracked_workflows():
    return [
        path
        for path in tracked(".github/workflows")
        if path.suffix in (".yml", ".yaml")
    ]


def reference_texts():
    """Return the naming sources: the Makefile, the workflows, and the pages."""
    sources = {}
    for path in [MAKEFILE, *tracked_workflows(), *tracked("*.md")]:
        if path.is_file():
            sources[path] = path.read_text(encoding="utf-8", errors="replace")
    return sources


def tracked_helpers():
    """Return the tracked helpers that a caller must name."""
    return sorted(
        path
        for path in tracked("scripts")
        if path.suffix in HELPER_SUFFIXES and not path.name.startswith("test_")
    )


class ScriptReachabilityTests(unittest.TestCase):
    def test_every_helper_is_named_outside_itself(self):
        sources = reference_texts()
        unreferenced = [
            str(path.relative_to(ROOT))
            for path in tracked_helpers()
            if not any(path.name in text for text in sources.values())
        ]
        self.assertEqual(
            unreferenced,
            [],
            "no target, workflow, or page names these helpers: delete them "
            "with their doc mentions, or name the caller that still uses them",
        )


if __name__ == "__main__":
    unittest.main()
