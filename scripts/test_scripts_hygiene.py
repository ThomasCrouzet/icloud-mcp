#!/usr/bin/env python3
"""Regression tests that keep the helpers under scripts/ wired in.

Run from the repository root:

    python3 -m unittest scripts/test_scripts_hygiene.py -v

A helper that no target, workflow, or page names is dead weight in a release
procedure, and a test module that no gate runs hides drift until someone
remembers to run it. The checks read the tracked tree only. They never run a
release target and use no network.
"""

from pathlib import Path
import re
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[1]
SCRIPTS_DIR = ROOT / "scripts"
CHECK_SCRIPT = SCRIPTS_DIR / "check.sh"
MAKEFILE = ROOT / "Makefile"
HELPER_SUFFIXES = (".py", ".sh")
# Targets that reproduce the script checks of the continuous integration jobs.
GATE_TARGETS = (
    "check-docs",
    "check-platforms",
    "check-workflows",
    "check-release-candidates",
    "check-release-metadata",
)
# Commands that a Makefile target must keep. check-registry keeps the signed
# platform rule, so a registry check cannot pass on unsigned darwin bytes.
# check-workflows runs the workflow guard on the tree itself, next to its tests.
REQUIRED_RECIPE_COMMANDS = {
    "check-registry": (
        "python3 scripts/check_release.py registry --signed-platform darwin/arm64",
    ),
    "check-workflows": (
        "python3 scripts/check_release_workflow.py .",
        "python3 -m unittest scripts/test_check_release_workflow.py",
        "python3 -m unittest scripts/test_check_release.py",
    ),
}
SCRIPT_PATH = re.compile(r"scripts/[A-Za-z0-9_./-]+\.(?:py|sh)")
MAKE_CALL = re.compile(r"\bmake\s+([^\n;&|()`]+)")
MAKE_VAR_CALL = re.compile(r"\$\(MAKE\)[^\n;&|()`]*")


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


def tracked_suites():
    """Return the tracked test modules as repository-relative paths."""
    return sorted(
        path.relative_to(ROOT).as_posix()
        for path in tracked("scripts")
        if path.suffix == ".py" and path.name.startswith("test_")
    )


def makefile_recipes(text=None):
    """Return a mapping of target name to its recipe lines.

    ``text`` replaces the tracked Makefile, so a test can check a mutation.
    """
    if text is None:
        text = MAKEFILE.read_text(encoding="utf-8")
    recipes = {}
    current = None
    for raw in text.splitlines():
        if raw.startswith("\t") and current:
            recipes.setdefault(current, []).append(raw.strip())
            continue
        if raw and not raw.startswith((" ", "\t", "#")):
            current = raw.split(":", 1)[0].strip() if ":" in raw else None
        elif raw:
            current = None
    return recipes


def called_targets(text):
    """Return the targets that text invokes through make."""
    names = []
    chunks = MAKE_CALL.findall(text)
    chunks.extend(
        chunk.replace("$(MAKE)", " ") for chunk in MAKE_VAR_CALL.findall(text)
    )
    for chunk in chunks:
        for token in chunk.split():
            if "=" in token or token.startswith("$"):
                continue
            names.append(token)
    return names


def reachable_scripts(text, recipes):
    """Return the script paths that text and the targets it calls run."""
    scripts = set(SCRIPT_PATH.findall(text))
    seen = set()
    pending = called_targets(text)
    while pending:
        target = pending.pop()
        if target in seen:
            continue
        seen.add(target)
        recipe = "\n".join(recipes.get(target, []))
        scripts.update(SCRIPT_PATH.findall(recipe))
        pending.extend(called_targets(recipe))
    return scripts


def gate_scripts():
    """Return the script paths that the continuous integration gates run."""
    recipes = makefile_recipes()
    text = "\n".join("\n".join(recipes.get(target, [])) for target in GATE_TARGETS)
    return reachable_scripts(text, recipes)


class ScriptReachabilityTests(unittest.TestCase):
    def test_every_helper_is_named_outside_itself(self):
        sources = reference_texts()
        unreferenced = [
            path.relative_to(ROOT).as_posix()
            for path in tracked_helpers()
            if not any(path.name in text for text in sources.values())
        ]
        self.assertEqual(
            unreferenced,
            [],
            "no target, workflow, or page names these helpers: delete them "
            "with their doc mentions, or name the caller that still uses them",
        )


class GateCoverageTests(unittest.TestCase):
    def test_every_test_module_runs_in_a_gate(self):
        gate = gate_scripts()
        missing = [suite for suite in tracked_suites() if suite not in gate]
        self.assertEqual(
            missing,
            [],
            "no gate target runs these suites, so continuous integration never "
            "sees their drift: add them to a target in GATE_TARGETS",
        )


def recipe_command_errors(text=None):
    """Return the required commands that the Makefile targets lack."""
    recipes = makefile_recipes(text)
    errors = []
    for target, commands in REQUIRED_RECIPE_COMMANDS.items():
        lines = "\n".join(recipes.get(target, []))
        joined = re.sub(r"\s*\\\n\s*", " ", lines)
        for command in commands:
            if command not in joined:
                errors.append(f"{target}: {command}")
    return errors


class RecipeCommandTests(unittest.TestCase):
    """The Makefile targets keep the commands that the gates rely on."""

    def test_real_makefile_keeps_the_commands(self):
        self.assertEqual(recipe_command_errors(), [])

    def test_a_registry_check_without_the_signed_rule_is_rejected(self):
        text = MAKEFILE.read_text(encoding="utf-8")
        old = "\tpython3 scripts/check_release.py registry --signed-platform darwin/arm64 \\\n"
        self.assertEqual(text.count(old), 1)
        mutated = text.replace(old, "\tpython3 scripts/check_release.py registry \\\n", 1)
        self.assertEqual(
            recipe_command_errors(mutated),
            ["check-registry: " + REQUIRED_RECIPE_COMMANDS["check-registry"][0]],
        )

    def test_each_workflow_gate_command_is_required(self):
        text = MAKEFILE.read_text(encoding="utf-8")
        for command in REQUIRED_RECIPE_COMMANDS["check-workflows"]:
            with self.subTest(command=command):
                line = f"\t{command}\n"
                self.assertEqual(text.count(line), 1)
                self.assertEqual(
                    recipe_command_errors(text.replace(line, "", 1)),
                    [f"check-workflows: {command}"],
                )

    def test_a_command_in_another_target_does_not_count(self):
        text = MAKEFILE.read_text(encoding="utf-8")
        line = "\tpython3 scripts/check_release_workflow.py .\n"
        mutated = text.replace(line, "", 1).replace(
            "check-docs: ##", "check-docs-extra:\n" + line + "\ncheck-docs: ##", 1
        )
        self.assertNotEqual(mutated, text)
        self.assertIn("check-workflows: python3 scripts/check_release_workflow.py .", recipe_command_errors(mutated))


class LocalGateParityTests(unittest.TestCase):
    def test_check_script_covers_every_gate(self):
        recipes = makefile_recipes()
        text = CHECK_SCRIPT.read_text(encoding="utf-8")
        called = set(called_targets(text))
        self.assertEqual(
            [target for target in GATE_TARGETS if target not in called],
            [],
            "scripts/check.sh must call these targets, so a local pass covers "
            "the same script checks as continuous integration",
        )
        local = reachable_scripts(text, recipes)
        missing = [
            suite
            for suite in sorted(gate_scripts())
            if suite.startswith("scripts/test_") and suite not in local
        ]
        self.assertEqual(
            missing,
            [],
            "make check does not reach these suites that a gate target runs: "
            "call the target from scripts/check.sh instead of repeating its "
            "commands",
        )


if __name__ == "__main__":
    unittest.main()
