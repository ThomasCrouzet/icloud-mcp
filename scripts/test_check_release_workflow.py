#!/usr/bin/env python3
"""Tests for scripts/check_release_workflow.py. Run from the repository root:

    python3 -m unittest scripts/test_check_release_workflow.py

The tests read the real workflows and mutate them in memory, so a check cannot
pass by accident on a synthetic copy. One test writes an injected secret to a
temporary workflow directory and requires the guard to fail.
"""

import contextlib
import io
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_release_workflow as guard  # noqa: E402
import test_verify_release_candidates as fixtures  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
WORKFLOWS = ROOT / ".github" / "workflows"
CI = WORKFLOWS / "ci.yml"


def load_real():
    return guard.load(CI)


def ci_text():
    return CI.read_text(encoding="utf-8")


def signing_job(workflow):
    return workflow["jobs"]["sign-macos"]


@contextlib.contextmanager
def mutated_tree(
    mutated, name, makefile=None, dependabot_config=None, extra_files=None, dockerfile=None
):
    """Write every workflow plus the Makefile into a temporary tree.

    ``mutated`` replaces the workflow called ``name``. With ``name`` None the
    workflows stay as they are and ``makefile`` replaces the real Makefile.
    ``dependabot_config`` replaces the real .github/dependabot.yml.
    ``dockerfile`` replaces the real Dockerfile.
    ``extra_files`` maps the entitlements, the cask template, and the helper
    Info.plist paths to text.
    """
    extra_files = extra_files or {}
    with tempfile.TemporaryDirectory() as temporary:
        target = Path(temporary) / ".github" / "workflows"
        target.mkdir(parents=True)
        for path in WORKFLOWS.glob("*.yml"):
            text = mutated if path.name == name else path.read_text(encoding="utf-8")
            (target / path.name).write_text(text, encoding="utf-8")
        dependabot = ROOT / ".github" / "dependabot.yml"
        if dependabot_config is None:
            dependabot_config = dependabot.read_text(encoding="utf-8")
        (Path(temporary) / ".github" / "dependabot.yml").write_text(
            dependabot_config, encoding="utf-8"
        )
        if makefile is None:
            makefile = (ROOT / "Makefile").read_text(encoding="utf-8")
        (Path(temporary) / "Makefile").write_text(makefile, encoding="utf-8")
        if dockerfile is None:
            dockerfile = (ROOT / "Dockerfile").read_text(encoding="utf-8")
        (Path(temporary) / "Dockerfile").write_text(dockerfile, encoding="utf-8")
        for relative in (
            guard.ENTITLEMENTS_FILE,
            guard.CASK_TEMPLATE,
            guard.HELPER_INFO_PLIST,
        ):
            source = extra_files.get(relative)
            if source is None:
                source = (ROOT / relative).read_text(encoding="utf-8")
            (Path(temporary) / relative).parent.mkdir(parents=True, exist_ok=True)
            (Path(temporary) / relative).write_text(source, encoding="utf-8")
        yield temporary


class ParserTests(unittest.TestCase):
    def test_mappings_block_scalars_and_steps(self):
        document = """
name: Fixture
on:
  push:
    branches: [main]
jobs:
  build:
    runs-on: ubuntu-latest
    outputs:
      value: ${{ steps.version.outputs.value }}
    steps:
      - name: Resolve
        id: version
        shell: bash
        run: |
          echo "one" >> "$GITHUB_OUTPUT"
          echo "two" >> "$GITHUB_OUTPUT"
      - name: Action
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7
        with:
          fetch-depth: 0
"""
        workflow = guard.parse(document, "fixture")
        build = workflow["jobs"]["build"]
        self.assertEqual(build["runs-on"], "ubuntu-latest")
        self.assertEqual(len(build["steps"]), 2)
        self.assertIn('echo "two" >> "$GITHUB_OUTPUT"', build["steps"][0]["run"])
        self.assertIn("actions/checkout@", build["steps"][1]["uses"])
        self.assertEqual(build["steps"][1]["with"]["fetch-depth"], "0")

    def test_unparsed_line_fails(self):
        with self.assertRaises(guard.WorkflowError):
            guard.parse("jobs:\n  build:\n    runs-on: x\n   steps: []\n", "fixture")

    def test_repository_workflows_pass(self):
        self.assertEqual(guard.main([str(ROOT)]), 0)



class DependabotTests(unittest.TestCase):
    AUTO_MERGE = WORKFLOWS / "dependabot-auto-merge.yml"
    SKIP = "      !contains(github.event.pull_request.head.ref, 'dependabot/fetch-metadata') &&\n"

    def run_guard(self, workflow=None, dependabot_config=None):
        text = workflow if workflow is not None else self.AUTO_MERGE.read_text(encoding="utf-8")
        with mutated_tree(text, self.AUTO_MERGE.name, dependabot_config=dependabot_config) as root:
            with contextlib.redirect_stderr(None), contextlib.redirect_stdout(None):
                return guard.main([root])

    def test_real_files_pass(self):
        self.assertEqual(self.run_guard(), 0)

    def test_job_without_the_fetch_metadata_skip_is_rejected(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8")
        self.assertIn(self.SKIP, text)
        self.assertEqual(self.run_guard(workflow=text.replace(self.SKIP, "")), 1)

    def test_skip_inside_an_or_is_rejected(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8")
        widened = text.replace(
            self.SKIP,
            "      (!contains(github.event.pull_request.head.ref, 'dependabot/fetch-metadata') || true) &&\n",
        )
        self.assertNotEqual(widened, text)
        self.assertEqual(self.run_guard(workflow=widened), 1)

    def test_negated_group_around_the_skip_is_rejected(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8")
        negated = text.replace(
            self.SKIP,
            "      !(true && !contains(github.event.pull_request.head.ref, 'dependabot/fetch-metadata') && true) &&\n",
        )
        self.assertNotEqual(negated, text)
        self.assertEqual(self.run_guard(workflow=negated), 1)

    def test_inverted_group_around_the_skip_is_rejected(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8")
        inner = "(true && !contains(github.event.pull_request.head.ref, 'dependabot/fetch-metadata') && true)"
        for wrapped in (inner + " == false", inner + " != true", "(false == " + inner + ")"):
            with self.subTest(wrapped=wrapped):
                changed = text.replace(self.SKIP, "      " + wrapped + " &&\n")
                self.assertNotEqual(changed, text)
                self.assertEqual(self.run_guard(workflow=changed), 1)

    def test_condition_tricks_are_rejected(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8")
        tricks = (
            "      ${{ true }} &&\n" + self.SKIP,
            "      contains(github.event.pull_request.title, ')') &&\n"
            "      !(true && !contains(github.event.pull_request.head.ref, 'dependabot/fetch-metadata') && true) &&\n",
            "      startsWith(github.head_ref, ')') &&\n"
            "      (true && !contains(github.event.pull_request.head.ref, 'dependabot/fetch-metadata') && true) == false &&\n",
        )
        for trick in tricks:
            with self.subTest(trick=trick):
                changed = text.replace(self.SKIP, trick)
                self.assertNotEqual(changed, text)
                self.assertEqual(self.run_guard(workflow=changed), 1)

    def test_other_yaml_spellings_still_need_the_skip(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8").replace(self.SKIP, "")
        uses = re.search(r"uses: (dependabot/fetch-metadata@[0-9a-f]{40})", text)
        self.assertIsNotNone(uses)
        ref = uses.group(1)
        self.assertIn("    steps:\n", text)
        flow = text.replace(ref, "actions/other@" + "0" * 40).replace(
            "    steps:\n", "    steps:\n      - {name: metadata, uses: " + ref + "}\n", 1
        )
        variants = (
            text.replace("uses: " + ref, '"uses": ' + ref),
            text.replace("uses: " + ref, "'uses': " + ref),
            flow,
        )
        for index, variant in enumerate(variants):
            with self.subTest(variant=index):
                self.assertNotEqual(variant, text)
                self.assertEqual(self.run_guard(workflow=variant), 1)

    def test_duplicate_key_is_rejected(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8")
        self.assertIn("    if: >-\n", text)
        changed = text.replace("    if: >-\n", "    if: true\n    if: >-\n", 1)
        self.assertEqual(self.run_guard(workflow=changed), 1)

    def test_exclude_pattern_keeps_its_case(self):
        config = (ROOT / ".github" / "dependabot.yml").read_text(encoding="utf-8")
        exact = '          - "dependabot/fetch-metadata"\n'
        self.assertIn(exact, config)
        changed = config.replace(exact, '          - "Dependabot/Fetch-Metadata"\n')
        self.assertEqual(self.run_guard(dependabot_config=changed), 1)

    def test_quoted_or_upper_case_uses_still_needs_the_skip(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8").replace(self.SKIP, "")
        uses = re.search(r"uses: (dependabot/fetch-metadata@[0-9a-f]{40})", text)
        self.assertIsNotNone(uses)
        for variant in (f"'{uses.group(1)}'", f'"{uses.group(1)}"', "D" + uses.group(1)[1:]):
            with self.subTest(variant=variant):
                changed = text.replace("uses: " + uses.group(1), "uses: " + variant)
                self.assertEqual(self.run_guard(workflow=changed), 1)

    def test_unquoted_ecosystem_still_needs_the_exclusion(self):
        config = (ROOT / ".github" / "dependabot.yml").read_text(encoding="utf-8")
        exclusion = '        exclude-patterns:\n          - "dependabot/fetch-metadata"\n'
        stripped = config.replace(exclusion, "")
        self.assertIn('package-ecosystem: "github-actions"', stripped)
        for variant in ("github-actions", "'github-actions'", "GitHub-Actions"):
            with self.subTest(variant=variant):
                changed = stripped.replace('package-ecosystem: "github-actions"', "package-ecosystem: " + variant)
                self.assertEqual(self.run_guard(dependabot_config=changed), 1)

    def test_grouped_fetch_metadata_is_rejected(self):
        config = (ROOT / ".github" / "dependabot.yml").read_text(encoding="utf-8")
        exclusion = '        exclude-patterns:\n          - "dependabot/fetch-metadata"\n'
        self.assertIn(exclusion, config)
        self.assertEqual(self.run_guard(dependabot_config=config.replace(exclusion, "")), 1)


class AutoMergePolicyTests(unittest.TestCase):
    """A 0.x minor update and a pre-release update keep a human decision.

    The classification is a shell step, because a GitHub expression cannot
    compare the previous version. The tests run that step for the cases the
    review names.
    """

    AUTO_MERGE = WORKFLOWS / "dependabot-auto-merge.yml"

    def classifier(self):
        workflow = guard.load(self.AUTO_MERGE)
        job = workflow["jobs"]["enable-auto-merge"]
        step = guard.step_by_name(job, self.AUTO_MERGE.name, guard.UPDATE_CLASS_STEP)
        self.assertIsNotNone(
            step, f"the workflow has no step {guard.UPDATE_CLASS_STEP!r}"
        )
        self.assertEqual(step.get("id"), "update_class")
        return step["run"]

    def classify(self, update_type, previous, new):
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "output"
            output.write_text("", encoding="utf-8")
            environment = {
                "PATH": "/usr/bin:/bin:/usr/local/bin",
                "GITHUB_OUTPUT": str(output),
                "UPDATE_TYPE": update_type,
                "PREVIOUS_VERSION": previous,
                "NEW_VERSION": new,
            }
            result = subprocess.run(
                ["bash", "-c", self.classifier()],
                env=environment,
                capture_output=True,
                text=True,
                timeout=60,
                check=False,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            values = dict(
                line.split("=", 1)
                for line in output.read_text(encoding="utf-8").splitlines()
                if "=" in line
            )
        return values

    def auto_merge(self, update_type, previous, new):
        return self.classify(update_type, previous, new).get("auto_merge")

    def test_a_patch_update_stays_automatic(self):
        for previous, new in (("1.2.3", "1.2.4"), ("0.7.0", "0.7.1"), ("0.0.5", "0.0.6")):
            with self.subTest(previous=previous):
                self.assertEqual(
                    self.auto_merge("version-update:semver-patch", previous, new),
                    "true",
                )

    def test_a_minor_update_of_a_stable_dependency_stays_automatic(self):
        for previous, new in (("1.2.3", "1.3.0"), ("12.0.1", "12.1.0")):
            with self.subTest(previous=previous):
                self.assertEqual(
                    self.auto_merge("version-update:semver-minor", previous, new),
                    "true",
                )

    def test_a_minor_update_of_a_0x_dependency_needs_a_decision(self):
        for previous, new in (
            ("0.7.0", "0.8.0"),
            ("0.0.5", "0.1.0"),
            ("v0.9.0", "v0.10.0"),
        ):
            with self.subTest(previous=previous, new=new):
                self.assertEqual(
                    self.auto_merge("version-update:semver-minor", previous, new),
                    "false",
                )

    def test_a_minor_update_of_a_pre_release_dependency_needs_a_decision(self):
        for previous, new in (
            ("0.9.0-beta.9", "0.9.0-beta.10"),
            ("1.0.0-rc.1", "1.1.0-rc.2"),
            ("2.0.0-beta.1", "2.1.0"),
        ):
            with self.subTest(previous=previous):
                self.assertEqual(
                    self.auto_merge("version-update:semver-minor", previous, new),
                    "false",
                )

    def test_a_new_pre_release_needs_a_decision(self):
        self.assertEqual(
            self.auto_merge("version-update:semver-minor", "1.2.3", "1.3.0-beta.1"),
            "false",
        )

    def test_a_patch_update_of_a_pre_release_dependency_needs_a_decision(self):
        # Dependabot labels a beta-to-beta bump as a patch update, so the patch
        # rule needs the pre-release test the minor rule already holds.
        for previous, new in (
            ("0.9.0-beta.9", "0.9.0-beta.10"),
            ("2.0.0-beta.9", "2.0.0-beta.10"),
            ("1.2.3", "1.2.4-rc.1"),
            ("1.2.3-beta.1", "1.2.3"),
        ):
            with self.subTest(previous=previous, new=new):
                self.assertEqual(
                    self.auto_merge("version-update:semver-patch", previous, new),
                    "false",
                )

    def test_a_patch_update_without_versions_stays_automatic(self):
        # A GitHub Actions update pins a commit, so Dependabot reports no
        # version and no pre-release marker can exist.
        for previous, new in (("", ""),):
            with self.subTest(previous=previous, new=new):
                self.assertEqual(
                    self.auto_merge("version-update:semver-patch", previous, new),
                    "true",
                )

    def test_an_unknown_or_absent_version_keeps_the_decision(self):
        for update_type, previous, new in (
            ("version-update:semver-major", "1.2.3", "2.0.0"),
            ("", "1.2.3", "1.3.0"),
            ("version-update:semver-minor", "", "1.3.0"),
            ("version-update:semver-minor", "1.2.3", ""),
        ):
            with self.subTest(update_type=update_type, previous=previous):
                self.assertEqual(self.auto_merge(update_type, previous, new), "false")

    def test_both_later_steps_read_the_classification(self):
        workflow = guard.load(self.AUTO_MERGE)
        job = workflow["jobs"]["enable-auto-merge"]
        for name in (guard.AUTO_MERGE_STEP, guard.AUTO_APPROVE_STEP):
            step = guard.step_by_name(job, self.AUTO_MERGE.name, name)
            self.assertIsNotNone(step, name)
            condition = " ".join(str(step.get("if") or "").split())
            self.assertIn("steps.update_class.outputs.auto_merge == 'true'", condition, name)
            self.assertNotIn("semver-minor", condition, name)

    def test_a_workflow_without_the_classification_is_rejected(self):
        text = self.AUTO_MERGE.read_text(encoding="utf-8")
        self.assertIn(guard.UPDATE_CLASS_STEP, text)
        with mutated_tree(text, self.AUTO_MERGE.name) as root:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(guard.main([root]), 0)
        broken = text.replace(
            "        if: steps.update_class.outputs.auto_merge == 'true'\n",
            "        if: steps.metadata.outputs.update-type == 'version-update:semver-minor'\n",
        )
        self.assertNotEqual(broken, text)
        with mutated_tree(broken, self.AUTO_MERGE.name) as root:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(guard.main([root]), 1)


class VersionBindingTests(unittest.TestCase):
    """The tag name reaches the version steps through the environment.

    git accepts $, parentheses, and a semicolon in a ref name, so a raw
    interpolation would run commands in the release jobs.
    """

    BINDING = "          TAG: ${{ github.ref_name }}\n"

    def run_guard(self, workflow=None):
        text = workflow if workflow is not None else ci_text()
        with mutated_tree(text, CI.name) as root:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                return guard.main([root])

    def test_real_files_pass(self):
        # One environment binding for each job that resolves the version from
        # the tag: release-build, sbom, build-helper, release-candidates, and
        # native-release-smoke.
        self.assertEqual(ci_text().count(self.BINDING), 5)
        self.assertEqual(self.run_guard(), 0)

    def test_a_step_without_the_environment_binding_is_rejected(self):
        text = ci_text()
        self.assertIn(self.BINDING, text)
        self.assertEqual(self.run_guard(text.replace(self.BINDING, "", 1)), 1)

    def test_a_script_interpolation_is_rejected(self):
        text = ci_text()
        broken = text.replace('version="$TAG"', 'version="${{ github.ref_name }}"', 1)
        self.assertNotEqual(broken, text)
        self.assertEqual(self.run_guard(broken), 1)


class CiTimeoutTests(unittest.TestCase):
    """The required ci job has room for a slow tag run, and a hang fails fast.

    The go test step carries a step limit. The job limit holds that limit
    plus the measured time of the other steps.
    """

    def run_guard(self, workflow):
        with mutated_tree(workflow, "ci.yml") as root:
            with contextlib.redirect_stderr(io.StringIO()) as stderr, contextlib.redirect_stdout(io.StringIO()):
                status = guard.main([root])
        return status, stderr.getvalue()

    def step_limit(self, name):
        job = load_real()["jobs"][guard.CI_JOB]
        step = guard.step_by_name(job, "ci.yml", name)
        self.assertIsNotNone(step, name)
        return step.get("timeout-minutes")

    def test_real_workflow_passes(self):
        self.assertEqual(self.run_guard(ci_text())[0], 0)

    def test_the_job_limit_holds_both_step_limits(self):
        job = load_real()["jobs"][guard.CI_JOB]
        total = sum(int(self.step_limit(name)) for name in guard.CI_TIMED_STEPS)
        self.assertGreaterEqual(
            int(job["timeout-minutes"]), total + guard.CI_OTHER_STEPS_MINUTES
        )

    def test_a_step_without_a_limit_is_rejected(self):
        text = ci_text()
        for name in guard.CI_TIMED_STEPS:
            with self.subTest(step=name):
                limit = self.step_limit(name)
                line = f"      - name: {name}\n        timeout-minutes: {limit}\n"
                self.assertIn(line, text)
                broken = text.replace(line, f"      - name: {name}\n", 1)
                status, message = self.run_guard(broken)
                self.assertEqual(status, 1)
                self.assertIn("timeout-minutes", message)

    def test_the_old_fifteen_minute_job_limit_is_rejected(self):
        text = ci_text()
        job = load_real()["jobs"][guard.CI_JOB]
        start = text.index(f"\n  {guard.CI_JOB}:\n")
        line = f"\n    timeout-minutes: {job['timeout-minutes']}\n"
        position = text.index(line, start)
        self.assertLess(position, text.index("\n    steps:\n", start))
        broken = text[:position] + "\n    timeout-minutes: 15\n" + text[position + len(line):]
        status, message = self.run_guard(broken)
        self.assertEqual(status, 1)
        self.assertIn("job 'ci' timeout-minutes", message)

    def test_a_non_numeric_limit_is_rejected(self):
        name = guard.CI_TIMED_STEPS[0]
        limit = self.step_limit(name)
        line = f"      - name: {name}\n        timeout-minutes: {limit}\n"
        broken = ci_text().replace(line, f"      - name: {name}\n        timeout-minutes: soon\n", 1)
        self.assertEqual(self.run_guard(broken)[0], 1)


class FuzzSmokeTests(unittest.TestCase):
    """The fuzz smoke step has its own job and keeps the exact condition."""

    def run_guard(self, workflow):
        with mutated_tree(workflow, "ci.yml") as root:
            with contextlib.redirect_stderr(io.StringIO()) as stderr, contextlib.redirect_stdout(io.StringIO()):
                status = guard.main([root])
        return status, stderr.getvalue()

    def test_real_workflow_passes(self):
        self.assertEqual(self.run_guard(ci_text())[0], 0)

    def test_the_job_cannot_be_skipped_as_a_job(self):
        text = ci_text()
        old = f"\n  {guard.FUZZ_JOB}:\n"
        self.assertIn(old, text)
        broken = text.replace(
            old, old + "    if: github.event_name == 'push'\n", 1
        )
        status, message = self.run_guard(broken)
        self.assertEqual(status, 1)
        self.assertIn("must have no condition", message)

    def test_the_step_condition_is_required(self):
        text = ci_text()
        line = f"        if: {guard.FUZZ_CONDITION}\n"
        self.assertIn(line, text)
        status, message = self.run_guard(text.replace(line, "", 1))
        self.assertEqual(status, 1)
        self.assertIn("condition must be", message)

    def test_a_step_without_a_limit_is_rejected(self):
        text = ci_text()
        line = f"      - name: {guard.FUZZ_STEP}\n        timeout-minutes: 8\n"
        self.assertIn(line, text)
        status, message = self.run_guard(
            text.replace(line, f"      - name: {guard.FUZZ_STEP}\n", 1)
        )
        self.assertEqual(status, 1)
        self.assertIn("timeout-minutes", message)


class PathFilterTests(unittest.TestCase):
    """A documentation-only pull request skips the heavy steps of ci only.

    The required ci job classifies the paths in its own first step and never
    skips as a job. Only the heavy steps read the classification. The macOS
    helper job reads the output of the changes job.
    """

    def run_guard(self, workflow):
        with mutated_tree(workflow, "ci.yml") as root:
            with contextlib.redirect_stderr(io.StringIO()) as stderr, contextlib.redirect_stdout(io.StringIO()):
                status = guard.main([root])
        return status, stderr.getvalue()

    def assert_rejected(self, old, new, fragment, count=1):
        text = ci_text()
        self.assertEqual(text.count(old), count, old)
        status, message = self.run_guard(text.replace(old, new, 1))
        self.assertEqual(status, 1, f"the guard accepted: {new!r}")
        self.assertIn(fragment, message)

    def test_real_workflow_passes(self):
        self.assertEqual(self.run_guard(ci_text())[0], 0)

    def test_the_classification_step_cannot_be_removed(self):
        self.assert_rejected("        id: changes\n", "        id: paths\n", "Classify the changed paths", count=3)

    def test_the_classification_step_cannot_be_skipped(self):
        self.assert_rejected(
            "        id: changes\n",
            "        id: changes\n        if: github.event_name == 'push'\n",
            "Classify the changed paths",
            count=3,
        )

    def test_the_event_cannot_be_fixed(self):
        self.assert_rejected(
            "          EVENT_NAME: ${{ github.event_name }}\n          BASE_SHA:",
            "          EVENT_NAME: pull_request\n          BASE_SHA:",
            "EVENT_NAME",
            count=3,
        )

    def test_an_always_step_cannot_read_the_classification(self):
        for name in guard.CI_ALWAYS_STEPS:
            with self.subTest(step=name):
                self.assert_rejected(
                    f"      - name: {name}\n",
                    f"      - name: {name}\n        if: {guard.HEAVY_CONDITION}\n",
                    name,
                )

    def test_a_heavy_step_takes_only_the_exact_condition(self):
        self.assert_rejected(
            f"      - name: golangci-lint\n        if: {guard.HEAVY_CONDITION}\n",
            "      - name: golangci-lint\n        if: steps.changes.outputs.heavy != 'false' && github.event_name == 'push'\n",
            "golangci-lint",
        )

    def test_the_checks_job_cannot_need_or_skip_as_a_job(self):
        line = "    name: checks\n"
        for extra in ("    needs: [changes]\n", "    if: github.event_name != 'pull_request'\n"):
            with self.subTest(extra=extra):
                self.assert_rejected(line, line + extra, "job 'checks'")

    def test_the_checks_job_keeps_its_heavy_steps(self):
        self.assert_rejected(
            "      - name: golangci-lint\n",
            "      - name: lint\n",
            "job 'checks' has no step 'golangci-lint'",
        )

    def test_the_ci_job_cannot_need_or_skip_as_a_job(self):
        line = "    name: gofmt / vet / lint / test / build\n"
        for extra in ("    needs: [changes]\n", "    if: github.event_name != 'pull_request'\n"):
            with self.subTest(extra=extra):
                self.assert_rejected(line, line + extra, "job 'ci'")

    def test_the_helper_job_condition_is_exact(self):
        self.assert_rejected(
            f"    if: {guard.HELPER_CONDITION}\n",
            "    if: needs.changes.outputs.helper == 'true' && github.event_name == 'pull_request'\n",
            "reminders-helper",
        )

    def test_the_helper_job_needs_the_changes_job(self):
        self.assert_rejected(
            f"    needs: [changes]\n    if: {guard.HELPER_CONDITION}\n",
            f"    if: {guard.HELPER_CONDITION}\n",
            "reminders-helper",
        )

    def test_the_changes_job_exports_its_step_output(self):
        self.assert_rejected(
            "      helper: ${{ steps.changes.outputs.helper }}\n",
            "      helper: 'true'\n",
            "changes",
        )


class BuilderImageTests(unittest.TestCase):
    """make release reads the Go builder image from the Dockerfile only.

    Dependabot updates the Dockerfile digest and nothing else, so a second
    copy in the Makefile drifts at each bump. The tests run make in a
    temporary copy of the Makefile and the Dockerfile. They never run Docker.
    """

    BUILD_STAGE = re.compile(r"^FROM (\S+) AS build$", re.MULTILINE)

    @classmethod
    def setUpClass(cls):
        cls.makefile = (ROOT / "Makefile").read_text(encoding="utf-8")
        cls.dockerfile = (ROOT / "Dockerfile").read_text(encoding="utf-8")
        match = cls.BUILD_STAGE.search(cls.dockerfile)
        if match is None:
            raise AssertionError("the Dockerfile has no 'FROM <image> AS build' line")
        cls.image = match.group(1)

    def run_guard(self, dockerfile=None):
        with mutated_tree(None, None, dockerfile=dockerfile) as root:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                return guard.main([root])

    def run_make(self, dockerfile, *arguments):
        with tempfile.TemporaryDirectory() as temporary:
            (Path(temporary) / "Makefile").write_text(self.makefile, encoding="utf-8")
            (Path(temporary) / "Dockerfile").write_text(dockerfile, encoding="utf-8")
            environment = {"PATH": "/usr/bin:/bin:/usr/local/bin", "LC_ALL": "C"}
            return subprocess.run(
                ["make", "--no-print-directory", *arguments],
                cwd=temporary,
                env=environment,
                capture_output=True,
                text=True,
                timeout=60,
                check=False,
            )

    def bumped(self):
        repository, rest = self.image.split(":", 1)
        tag = rest.split("@", 1)[0]
        image = f"{repository}:{tag}-next@sha256:{'2' * 64}"
        dockerfile = self.dockerfile.replace(self.image, image, 1)
        self.assertNotEqual(dockerfile, self.dockerfile)
        return image, dockerfile

    def test_real_builder_image_is_pinned(self):
        result = self.run_make(self.dockerfile, "check-builder-image")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_a_dockerfile_bump_alone_passes_the_guard(self):
        # Dependabot moves the tag and the digest together, in the Dockerfile
        # only. Such a pull request must pass make check-workflows.
        self.assertEqual(self.run_guard(dockerfile=self.bumped()[1]), 0)

    def test_make_release_builds_in_the_dockerfile_image(self):
        image, dockerfile = self.bumped()
        result = self.run_make(dockerfile, "-n", "release", "VERSION=v0.0.1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.count("docker run"), 1, result.stdout)
        self.assertRegex(result.stdout, rf"(?m)^\s+{re.escape(image)} \\$")
        self.assertNotIn(self.image, result.stdout)

    def test_an_unpinned_builder_image_is_rejected(self):
        repository, rest = self.image.split(":", 1)
        tag = rest.split("@", 1)[0]
        for image in (f"{repository}:{tag}", f"{repository}@sha256:{'3' * 63}"):
            with self.subTest(image=image):
                result = self.run_make(
                    self.dockerfile.replace(self.image, image, 1), "check-builder-image"
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("GOLANG_IMAGE", result.stderr)

    def test_a_dockerfile_without_a_build_stage_is_rejected(self):
        dockerfile = self.dockerfile.replace(" AS build\n", "\n", 1)
        self.assertNotEqual(dockerfile, self.dockerfile)
        result = self.run_make(dockerfile, "check-builder-image")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("GOLANG_IMAGE", result.stderr)

    def test_release_checks_the_builder_image(self):
        release = [line for line in self.makefile.splitlines() if line.startswith("release:")]
        self.assertEqual(len(release), 1)
        self.assertIn("check-builder-image", release[0].split("##", 1)[0])


class SecretTests(unittest.TestCase):
    def scope_errors(self, document):
        errors = []
        guard.check_secret_scope("fixture", guard.parse(document, "fixture"), errors)
        return errors

    def test_secret_scope_allows_only_signing_step_env(self):
        document = """
jobs:
  sign-macos:
    steps:
      - name: allowed
        env:
          CERTIFICATE_P12: ${{ secrets.APPLE_CERTIFICATE }}
        run: echo ok
  other:
    env:
      TOKEN: ${{ secrets.JOB_TOKEN }}
    steps:
      - name: shell
        run: echo "${{ secrets.RUN_TOKEN }}"
      - name: step-env
        env:
          TOKEN: ${{ secrets.STEP_TOKEN }}
        run: echo ok
      - name: action
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9
        with:
          name: ${{ secrets.WITH_TOKEN }}
"""
        errors = self.scope_errors(document)
        self.assertEqual(len(errors), 4, errors)
        self.assertTrue(all("'other'" in error for error in errors), errors)
        self.assertEqual(
            guard.secret_names(guard.parse(document, "fixture")["jobs"]["other"], "fixture"),
            ["STEP_TOKEN", "WITH_TOKEN"],
        )

    def test_job_result_named_secrets_is_not_a_secret(self):
        document = """
jobs:
  other:
    steps:
      - name: report
        run: echo "${{ needs.secrets.result }}"
"""
        self.assertEqual(self.scope_errors(document), [])

    def test_tojson_and_bracket_forms_are_reported(self):
        document = """
jobs:
  build:
    steps:
      - name: all secrets
        env:
          ALL: ${{ toJSON(secrets) }}
        run: echo "${{ secrets['APPLE_API_KEY_P8'] }}"
"""
        errors = self.scope_errors(document)
        self.assertEqual(len(errors), 2, errors)
        self.assertTrue(any("env 'ALL'" in error for error in errors), errors)
        self.assertTrue(any("shell line" in error for error in errors), errors)

    def test_injected_secret_in_a_run_body_fails_the_guard(self):
        injected = ci_text().replace(
            "      - name: Write the transfer checksums\n",
            "      - name: Injected leak\n"
            "        run: echo \"${{ secrets.APPLE_CERTIFICATE }}\"\n\n"
            "      - name: Write the transfer checksums\n",
            1,
        )
        self.assertIn("Injected leak", injected)
        with mutated_tree(injected, "ci.yml") as temporary:
            self.assertEqual(guard.main([temporary]), 1)


class SigningJobTests(unittest.TestCase):
    def check(self, workflow):
        errors = []
        guard.check_signing_job("ci.yml", workflow, errors)
        return errors

    def test_real_signing_job_passes(self):
        self.assertEqual(self.check(load_real()), [])

    def test_checkout_step_is_rejected(self):
        workflow = load_real()
        job = signing_job(workflow)
        job["steps"].insert(0, {
            "name": "Checkout",
            "uses": "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1",
        })
        errors = self.check(workflow)
        self.assertTrue(any("repository code" in error or "uses" in error for error in errors),
                        errors)

    def test_repository_script_is_rejected(self):
        workflow = load_real()
        job = signing_job(workflow)
        job["steps"].insert(0, {"name": "Verify", "run": "bash scripts/package_release.sh"})
        errors = self.check(workflow)
        self.assertTrue(any("scripts/" in error for error in errors), errors)

    def test_binary_execution_is_rejected(self):
        workflow = load_real()
        job = signing_job(workflow)
        job["steps"].insert(-1, {"name": "Run it", "run": './icloud-mcp-darwin-arm64 -version'})
        errors = self.check(workflow)
        self.assertTrue(any("executes a binary" in error for error in errors), errors)

    def test_job_environment_secret_is_rejected(self):
        workflow = load_real()
        signing_job(workflow)["env"] = {"TOKEN": "${{ secrets.APPLE_CERTIFICATE }}"}
        errors = self.check(workflow)
        self.assertTrue(any("job-level env" in error for error in errors), errors)

    def test_missing_gate_is_rejected(self):
        workflow = load_real()
        job = signing_job(workflow)
        job["steps"] = [step for step in job["steps"] if step.get("name") != "Notarize the darwin binary and the helper"]
        errors = self.check(workflow)
        self.assertTrue(any("notarytool" in error for error in errors), errors)

    def test_stapling_is_rejected(self):
        workflow = load_real()
        job = signing_job(workflow)
        job["steps"].insert(-1, {"name": "Staple", "run": "xcrun stapler staple icloud-mcp-darwin-arm64"})
        errors = self.check(workflow)
        self.assertTrue(any("cannot hold a stapled ticket" in error for error in errors), errors)

    def test_unpinned_action_is_rejected(self):
        workflow = load_real()
        job = signing_job(workflow)
        job["steps"].insert(0, {"name": "Download", "uses": "actions/download-artifact@v8"})
        errors = self.check(workflow)
        self.assertTrue(any("actions/download-artifact@v8" in error for error in errors), errors)

    def test_secret_set_is_exact(self):
        workflow = load_real()
        job = signing_job(workflow)
        for step in job["steps"]:
            if "env" in step:
                step["env"].pop("APPLE_TEAM_ID", None)
        errors = self.check(workflow)
        self.assertTrue(any("secrets are" in error for error in errors), errors)


class PipelineTests(unittest.TestCase):
    def check(self, workflow):
        errors = []
        guard.check_pipeline("ci.yml", workflow, errors)
        return errors

    def test_real_pipeline_passes(self):
        self.assertEqual(self.check(load_real()), [])

    def test_packaging_job_must_need_signing(self):
        workflow = load_real()
        job = workflow["jobs"]["release-candidates"]
        job["needs"] = "[ci, secrets, release-metadata, release-build]"
        errors = self.check(workflow)
        self.assertTrue(any("must need sign-macos" in error for error in errors), errors)

    def test_build_job_must_not_read_secrets(self):
        workflow = load_real()
        workflow["jobs"]["release-build"]["steps"].append({
            "name": "Leak",
            "env": {"TOKEN": "${{ secrets.APPLE_TEAM_ID }}"},
            "run": "true",
        })
        errors = self.check(workflow)
        self.assertTrue(any("reads a secret" in error for error in errors), errors)


class TagGuardTests(unittest.TestCase):
    """A tag run must prove the tagged commit is on main before it signs.

    A tag name reaches the signing job from any commit. The guard step in
    release-build stops the run when the commit is not an ancestor of main.
    """

    GUARD_STEP = (
        "      - name: Verify the tag is on the main branch\n"
        "        # A tag can name any commit. The signing, packaging, and publication\n"
        "        # jobs all need this one, so a tag outside main stops here.\n"
        "        if: github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')\n"
        "        shell: bash\n"
        "        run: |\n"
        "          set -euo pipefail\n"
        "          git fetch --no-tags --force origin \"refs/heads/main:refs/remotes/origin/main\"\n"
        "          if ! git merge-base --is-ancestor \"$GITHUB_SHA\" refs/remotes/origin/main; then\n"
        "            echo \"The tagged commit $GITHUB_SHA is not an ancestor of main.\" >&2\n"
        "            exit 1\n"
        "          fi\n"
    )

    def run_guard(self, mutate):
        text = ci_text()
        changed = mutate(text)
        self.assertNotEqual(changed, text, "the mutation target is gone")
        with mutated_tree(changed, "ci.yml") as root:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                return guard.main([root])

    def test_real_ci_passes(self):
        self.assertEqual(guard.main([str(ROOT)]), 0)

    def test_the_guard_step_is_in_the_build_job(self):
        self.assertIn(self.GUARD_STEP, ci_text())

    def test_a_missing_guard_step_is_rejected(self):
        self.assertEqual(self.run_guard(lambda text: text.replace(self.GUARD_STEP, "")), 1)

    def test_a_shallow_checkout_is_rejected(self):
        old = (
            "        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
            "        with:\n"
            "          # The tag guard compares the tagged commit with the history of main.\n"
            "          fetch-depth: 0\n"
        )
        new = (
            "        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
            "        with:\n"
            "          # The tag guard compares the tagged commit with the history of main.\n"
            "          fetch-depth: 1\n"
        )
        self.assertIn(old, ci_text())
        self.assertEqual(self.run_guard(lambda text: text.replace(old, new)), 1)

    def test_a_checkout_without_the_full_history_is_rejected(self):
        old = (
            "        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
            "        with:\n"
            "          # The tag guard compares the tagged commit with the history of main.\n"
            "          fetch-depth: 0\n"
        )
        new = (
            "        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
        )
        self.assertIn(old, ci_text())
        self.assertEqual(self.run_guard(lambda text: text.replace(old, new)), 1)

    def test_a_guard_that_runs_on_every_ref_is_rejected(self):
        old = (
            "        if: github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')\n"
            "        shell: bash\n"
            "        run: |\n"
            "          set -euo pipefail\n"
            "          git fetch --no-tags --force origin"
        )
        new = (
            "        shell: bash\n"
            "        run: |\n"
            "          set -euo pipefail\n"
            "          git fetch --no-tags --force origin"
        )
        self.assertIn(old, ci_text())
        self.assertEqual(self.run_guard(lambda text: text.replace(old, new)), 1)

    def test_a_guard_without_the_ancestor_test_is_rejected(self):
        old = '          if ! git merge-base --is-ancestor "$GITHUB_SHA" refs/remotes/origin/main; then\n'
        for weaker in (
            "          if false; then\n",
            '          if ! git log --format=%H "$GITHUB_SHA" >/dev/null; then\n',
            '          if ! git merge-base --is-ancestor "$GITHUB_SHA" HEAD; then\n',
        ):
            with self.subTest(weaker=weaker):
                self.assertIn(old, ci_text())
                self.assertEqual(
                    self.run_guard(lambda text, w=weaker: text.replace(old, w)), 1
                )

    def test_a_guard_that_does_not_stop_the_run_is_rejected(self):
        old = (
            "            echo \"The tagged commit $GITHUB_SHA is not an ancestor of main.\" >&2\n"
            "            exit 1\n"
            "          fi\n"
        )
        new = (
            "            echo \"The tagged commit $GITHUB_SHA is not an ancestor of main.\" >&2\n"
            "          fi\n"
        )
        self.assertIn(old, ci_text())
        self.assertEqual(self.run_guard(lambda text: text.replace(old, new)), 1)



class MutationTests(unittest.TestCase):
    """Every mutation that the review applied must fail the guard.

    Each case rewrites one workflow in a temporary directory and runs the same
    entry point that make check-workflows runs.
    """

    @classmethod
    def setUpClass(cls):
        cls.files = {
            path.name: path.read_text(encoding="utf-8")
            for path in WORKFLOWS.glob("*.yml")
        }
        cls.makefile = (ROOT / "Makefile").read_text(encoding="utf-8")

    def run_mutation(self, name, old, new, count=1):
        source = self.makefile if name == "Makefile" else self.files[name]
        self.assertIn(old, source, f"the mutation target is gone: {name}")
        mutated = source.replace(old, new, count)
        self.assertNotEqual(mutated, source)
        makefile = mutated if name == "Makefile" else None
        workflow_name = None if name == "Makefile" else name
        with mutated_tree(mutated, workflow_name, makefile=makefile) as temporary:
            return guard.main([temporary])

    def test_a_makefile_without_the_hygiene_test_is_rejected(self):
        # scripts/test_scripts_hygiene.py holds the recipe checks. Without its
        # line, the deletion of a guard command would pass the required check.
        line = "\t" + guard.MAKEFILE_HYGIENE_COMMAND + "\n"
        self.assertEqual(self.run_mutation("Makefile", line, ""), 1)

    def test_the_hygiene_test_in_another_target_does_not_count(self):
        line = "\t" + guard.MAKEFILE_HYGIENE_COMMAND + "\n"
        self.assertIn(line, self.makefile)
        moved = self.makefile.replace(line, "", 1) + "\nother-target:\n" + line
        with mutated_tree(None, None, makefile=moved) as temporary:
            self.assertEqual(guard.main([temporary]), 1)

    def test_the_hygiene_test_as_a_comment_does_not_count(self):
        line = "\t" + guard.MAKEFILE_HYGIENE_COMMAND + "\n"
        commented = "\t# " + guard.MAKEFILE_HYGIENE_COMMAND + "\n"
        self.assertEqual(self.run_mutation("Makefile", line, commented), 1)

    def test_m1_continue_on_error_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "      - name: Notarize the darwin binary and the helper\n",
                "      - name: Notarize the darwin binary and the helper\n        continue-on-error: true\n",
            ),
            1,
        )

    def test_m2_ignored_notarization_failure_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "            exit 1\n          fi\n          status=$(jq",
                "            true\n          fi\n          status=$(jq",
            ),
            1,
        )

    def test_m3_dispatch_publication_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "    name: sign and publish release candidates\n    if: github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')",
                "    name: sign and publish release candidates\n    if: (github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')) || inputs.native",
            ),
            1,
        )

    def test_m4_always_release_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "    name: sign and publish release candidates\n    if: github.event_name == 'push'",
                "    name: sign and publish release candidates\n    if: always() && github.event_name == 'push'",
            ),
            1,
        )

    def test_m5_unsigned_darwin_packaging_is_rejected(self):
        # The round-1 form: package build/ and neutralise the inequality test.
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "          cp signed/icloud-mcp-darwin-arm64 binaries/\n",
                "          cp build/icloud-mcp-darwin-arm64 binaries/\n",
            ),
            1,
        )
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                '          test "$(sha256sum build/icloud-mcp-darwin-arm64 | cut -d" " -f1)" != "$SIGNED_SHA256"\n',
                "          true\n",
            ),
            1,
        )

    def test_m5b_unsigned_darwin_copy_after_the_signed_copy_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "          cp signed/icloud-mcp-darwin-arm64 binaries/\n",
                "          cp signed/icloud-mcp-darwin-arm64 binaries/\n"
                "          cp -f build/icloud-mcp-darwin-arm64 binaries/\n",
            ),
            1,
        )

    def test_n1_signed_digest_read_from_the_artifact_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                '          test -n "$SIGNED_SHA256"\n',
                '          SIGNED_SHA256=$(cut -d" " -f1 signed/signed.sha256)\n'
                '          test -n "$SIGNED_SHA256"\n',
            ),
            1,
        )

    def test_n1b_signed_digest_env_from_a_file_hash_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "          SIGNED_SHA256: ${{ needs.sign-macos.outputs.signed_sha256 }}\n"
                "        run: |\n          set -euo pipefail\n          tag=",
                "          SIGNED_SHA256: ${{ hashFiles('binaries/icloud-mcp-darwin-arm64') }}\n"
                "        run: |\n          set -euo pipefail\n          tag=",
            ),
            1,
        )

    def test_n2_require_step_early_exit_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "          set -euo pipefail\n          if [ \"${{ needs.sign-macos.result }}\" != 'success' ]; then\n",
                "          set -euo pipefail\n          exit 0\n"
                "          if [ \"${{ needs.sign-macos.result }}\" != 'success' ]; then\n",
            ),
            1,
        )

    def test_n2b_require_step_that_only_rejects_failure_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "if [ \"${{ needs.sign-macos.result }}\" != 'success' ]; then",
                "if [ \"${{ needs.sign-macos.result }}\" = 'failure' ]; then",
            ),
            1,
        )

    def test_n3_widened_sign_condition_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "|| (github.event_name == 'workflow_dispatch' && inputs.native && github.ref == 'refs/heads/main')",
                "|| (github.event_name == 'workflow_dispatch' && inputs.native) || github.ref == 'refs/heads/main'",
            ),
            1,
        )

    def test_n3b_negated_main_check_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "&& inputs.native && github.ref == 'refs/heads/main')",
                "&& inputs.native && !(github.ref == 'refs/heads/main') || github.ref == 'refs/heads/main')",
            ),
            1,
        )

    def test_n4c_registry_verify_step_without_the_signed_rule_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "            registry_args+=(--signed-platform darwin/arm64 --checksums-dir release-assets)\n",
                "",
            ),
            1,
        )

    def test_n5a_checksums_loop_that_continues_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "          for file in release-assets/*checksums.txt; do\n",
                "          for file in release-assets/*checksums.txt; do\n            continue\n",
            ),
            1,
        )

    def test_n5b_non_blocking_checksums_verification_is_rejected(self):
        text = self.files["publish-registry.yml"]
        needle = '--certificate-oidc-issuer "$issuer" "$file"\n'
        # One loop for each signed asset family: archives, bundles, checksums,
        # and the SBOM.
        self.assertEqual(text.count(needle), 4)
        last = text.rindex(needle)
        mutated = text[:last] + needle.replace("\n", " || true\n") + text[last + len(needle):]
        with mutated_tree(mutated, "publish-registry.yml") as temporary:
            self.assertEqual(guard.main([temporary]), 1)

    def test_r3_1_publish_registry_without_the_cosign_installer_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "      - name: Install pinned cosign\n"
                "        # The installer puts cosign on PATH for every later step, which the\n"
                "        # registry check needs because it looks the tool up on PATH.\n"
                "        uses: sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4\n"
                "        with:\n"
                "          cosign-release: 'v2.4.1'\n",
                "",
            ),
            1,
        )

    def test_r3_1_published_registry_job_without_the_installer_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "      - name: Install pinned cosign\n"
                "        uses: sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4\n"
                "        with:\n"
                "          cosign-release: 'v2.4.1'\n\n",
                "",
            ),
            1,
        )

    def test_r3_1_installer_without_a_commit_pin_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4",
                "sigstore/cosign-installer@v4 # v4.1.4",
            ),
            1,
        )

    def test_r3_1_installer_with_another_release_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "          cosign-release: 'v2.4.1'\n",
                "          cosign-release: 'v2.6.0'\n",
            ),
            1,
        )

    def test_r3_2_packages_probe_that_names_another_flag_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "          if supports packages --signed-platform; then\n",
                "          if supports packages --no-such-flag; then\n",
            ),
            1,
        )

    def test_r3_2_signed_platform_probe_that_names_another_flag_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "          if supports registry --signed-platform; then\n            registry_args+=",
                "          if supports registry --no-such-flag; then\n            registry_args+=",
            ),
            1,
        )

    def test_r3_2_require_cosign_probe_that_names_another_flag_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "          if supports registry --require-cosign; then\n",
                "          if supports registry --no-such-flag; then\n",
            ),
            1,
        )

    def test_r3_2_published_registry_job_without_require_cosign_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "        run: make check-registry REQUIRE_COSIGN=1\n",
                "        run: make check-registry\n",
            ),
            1,
        )

    def test_r3_1_registry_verify_message_names_the_attempts(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "          echo \"::error::registry verification failed after 6 attempts; see the errors above\"\n",
                "          echo \"::error::published registry state does not match server.json\"\n",
            ),
            1,
        )

    def test_n2_smoke_job_that_loses_the_result_check_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "    if: ${{ !cancelled() && needs.release-candidates.result == 'success' && ",
                "    if: ${{ (",
            ),
            1,
        )

    def test_m6_tojson_secret_env_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "      - name: Build the release binaries\n        env:\n",
                "      - name: Build the release binaries\n        env:\n          ALL: ${{ toJSON(secrets) }}\n",
            ),
            1,
        )

    def test_m7_bracket_secret_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "          make release-binaries VERSION=\"$VERSION\" BINARIES=build\n",
                "          echo ${{ secrets['APPLE_API_KEY_P8'] }}\n          make release-binaries VERSION=\"$VERSION\" BINARIES=build\n",
            ),
            1,
        )

    def test_m8_non_blocking_spctl_gate_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "          grep -q 'source=Notarized Developer ID' <<< \"$assessment\"\n",
                "          grep -q 'source=Notarized Developer ID' <<< \"$assessment\" || true\n",
            ),
            1,
        )

    def test_m9_dropped_mcpb_signature_loop_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "publish-registry.yml",
                "          for file in release-assets/*.mcpb; do\n",
                "          for file in release-assets/none-*.mcpb; do\n",
            ),
            1,
        )

    def test_m10_skipped_sign_step_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "      - name: Sign the darwin binary\n",
                "      - name: Sign the darwin binary\n        if: false\n",
            ),
            1,
        )


class HelperMutationTests(unittest.TestCase):
    """Each new control fails the guard with a message that names the control.

    A case rewrites one text in a temporary tree, runs the same entry point as
    make check-workflows, and requires the named fragment in the output.
    """

    @classmethod
    def setUpClass(cls):
        cls.ci = CI.read_text(encoding="utf-8")
        cls.entitlements = (ROOT / guard.ENTITLEMENTS_FILE).read_text(encoding="utf-8")
        cls.template = (ROOT / guard.CASK_TEMPLATE).read_text(encoding="utf-8")

    def run_guard(self, old, new, extra=None):
        mutated = self.ci
        if old is not None:
            self.assertIn(old, self.ci, "the mutation target is gone")
            mutated = self.ci.replace(old, new, 1)
            self.assertNotEqual(mutated, self.ci)
        stderr = io.StringIO()
        with mutated_tree(mutated, "ci.yml", extra_files=extra) as root:
            with contextlib.redirect_stderr(stderr), contextlib.redirect_stdout(io.StringIO()):
                status = guard.main([root])
        return status, stderr.getvalue()

    def assertRejected(self, old, new, fragment, extra=None):
        status, output = self.run_guard(old, new, extra)
        self.assertEqual(status, 1, output)
        self.assertIn(fragment, output)

    def test_real_tree_passes(self):
        status, output = self.run_guard(None, None)
        self.assertEqual(status, 0, output)

    # build-helper
    def test_build_helper_with_an_environment(self):
        self.assertRejected(
            "    needs: [ci, checks, fuzz-smoke, secrets, release-metadata, reminders-helper]\n    runs-on: macos-15\n    timeout-minutes: 25\n",
            "    needs: [ci, checks, fuzz-smoke, secrets, release-metadata, reminders-helper]\n    runs-on: macos-15\n    environment: release\n    timeout-minutes: 25\n",
            "build-helper must not declare an environment",
        )

    def test_build_helper_that_signs_with_an_identity(self):
        self.assertRejected(
            '          HELPER_VERSION="${VERSION#v}" OUT_DIR="$out" scripts/build-macos-helper.sh\n',
            '          CODESIGN_IDENTITY=x HELPER_VERSION="${VERSION#v}" OUT_DIR="$out" scripts/build-macos-helper.sh\n',
            "build-helper must not sign with a Developer ID identity",
        )

    def test_build_helper_that_drops_a_need(self):
        self.assertRejected(
            "    needs: [ci, checks, fuzz-smoke, secrets, release-metadata, reminders-helper]\n",
            "    needs: [ci, checks, secrets, release-metadata]\n",
            "build-helper must need reminders-helper",
        )

    def test_build_helper_condition_widened(self):
        old = "    name: build the unsigned Reminders helper\n    if: (github.event_name == 'push'"
        self.assertRejected(
            old,
            "    name: build the unsigned Reminders helper\n    if: always() || (github.event_name == 'push'",
            "the build-helper condition must be exactly",
        )

    # signing job
    def test_sign_job_without_the_helper_need(self):
        self.assertRejected(
            "    needs: [release-build, build-helper]\n",
            "    needs: [release-build]\n",
            "sign-macos must need build-helper",
        )

    def test_helper_signature_without_the_entitlements_flag(self):
        self.assertRejected(
            '            --entitlements "$entitlements" \\\n',
            "",
            "the helper signature lacks '--entitlements \"$entitlements\"'",
        )

    def test_inline_entitlements_that_differ_from_the_file(self):
        self.assertRejected(
            None,
            None,
            "the inline helper entitlements differ from",
            extra={guard.ENTITLEMENTS_FILE: self.entitlements.replace("calendars", "contacts")},
        )

    def test_helper_signature_that_uses_deep(self):
        self.assertRejected(
            "          codesign --force --options runtime --timestamp \\\n            --entitlements",
            "          codesign --force --deep --options runtime --timestamp \\\n            --entitlements",
            "the helper signature must not use --deep",
        )

    def test_helper_sign_step_missing(self):
        mutated = self.ci.replace(
            "      - name: Sign the Reminders helper\n", "      - name: Sign the Reminders helper LATER\n", 1
        )
        status, output = self.run_with(mutated)
        self.assertEqual(status, 1, output)
        self.assertIn("sign-macos step 'Sign the Reminders helper' is absent", output)

    def test_helper_signed_after_notarization(self):
        start = self.ci.index("      - name: Sign the Reminders helper\n")
        end = self.ci.index("      - name: Notarize the darwin binary and the helper\n")
        sign = self.ci[start:end]
        without = self.ci[:start] + self.ci[end:]
        staple = without.index("      - name: Staple the helper ticket\n")
        mutated = without[:staple] + sign + without[staple:]
        status, output = self.run_with(mutated)
        self.assertEqual(status, 1, output)
        self.assertIn(
            "sign-macos step 'Sign the Reminders helper' must run before "
            "'Notarize the darwin binary and the helper'",
            output,
        )

    def run_with(self, mutated):
        stderr = io.StringIO()
        with mutated_tree(mutated, "ci.yml") as root:
            with contextlib.redirect_stderr(stderr), contextlib.redirect_stdout(io.StringIO()):
                return guard.main([root]), stderr.getvalue()

    def test_stapling_before_notarization(self):
        block_start = self.ci.index("      - name: Staple the helper ticket\n")
        block_end = self.ci.index("      - name: Verify the signature and the notarization\n")
        staple = self.ci[block_start:block_end]
        without = self.ci[:block_start] + self.ci[block_end:]
        notary = without.index("      - name: Notarize the darwin binary and the helper\n")
        mutated = without[:notary] + staple + without[notary:]
        status, output = self.run_with(mutated)
        self.assertEqual(status, 1, output)
        self.assertIn(
            "step 'Notarize the darwin binary and the helper' must run before 'Staple the helper ticket'",
            output,
        )

    def test_helper_exec_assessment_that_cannot_fail(self):
        self.assertRejected(
            "          grep -q 'source=Notarized Developer ID' <<< \"$helper_assessment\"\n",
            "          grep -q 'source=Notarized Developer ID' <<< \"$helper_assessment\" || true\n",
            "the gate '<<< \"$helper_assessment\"' is not blocking",
        )

    def test_helper_stapler_validate_that_cannot_fail(self):
        self.assertRejected(
            '          xcrun stapler validate "$app"\n          helper_assessment',
            '          xcrun stapler validate "$app" || true\n          helper_assessment',
            "the gate 'xcrun stapler validate' is not blocking",
        )

    def test_helper_entitlement_gate_removed(self):
        self.assertRejected(
            "          codesign -d --entitlements - --xml \"$app\" 2>/dev/null \\\n            | grep -q 'com.apple.security.personal-information.calendars'\n"
            "          codesign -d --entitlements - --xml \"$app\" 2>/dev/null \\\n"
            "            | grep -q 'com.apple.security.personal-information.photos-library'\n          archs=",
            "          archs=",
            "the gate 'codesign -d --entitlements - --xml \"$app\"' is absent",
        )

    def test_helper_hardened_runtime_gate_removed(self):
        old = "            echo 'The hardened runtime flag is absent on the helper.' >&2\n"
        self.assertRejected(
            old,
            "            echo 'no runtime' >&2\n",
            "the gate 'The hardened runtime flag is absent on the helper.' is absent",
        )

    def test_helper_digest_output_dropped(self):
        self.assertRejected(
            "      helper_sha256: ${{ steps.record.outputs.helper_sha256 }}\n",
            "",
            "sign-macos must output the helper digest from steps.record",
        )

    def test_notarization_without_the_helper(self):
        self.assertRejected(
            '          ditto helper-work/IcloudMcpHelper.app "$stage/IcloudMcpHelper.app"\n',
            "",
            "the notarization archive must carry the signed helper",
        )

    def test_unpack_without_the_link_check(self):
        self.assertRejected(
            '          if find "$app" -type l | grep -q .; then\n',
            '          if find "$app" -type f -name nothing | grep -q .; then\n',
            "the helper unpack step lacks 'find \"$app\" -type l'",
        )

    def test_secret_left_in_the_helper_build_job(self):
        self.assertRejected(
            "      - name: Build the helper bundle\n        env:\n          VERSION: ${{ steps.version.outputs.value }}\n",
            "      - name: Build the helper bundle\n        env:\n          VERSION: ${{ steps.version.outputs.value }}\n          LEAK: ${{ secrets.APPLE_CERTIFICATE }}\n",
            "job 'build-helper' step 3 env 'LEAK' references a secret",
        )

    # packaging
    def test_packaging_without_the_helper_digest_binding(self):
        self.assertRejected(
            "          HELPER_SHA256: ${{ needs.sign-macos.outputs.helper_sha256 }}\n",
            "          HELPER_SHA256: ${{ needs.sign-macos.outputs.signed_sha256 }}\n",
            "must bind HELPER_SHA256 to ${{ needs.sign-macos.outputs.helper_sha256 }}",
        )

    def test_packaging_that_does_not_pass_the_helper_to_make(self):
        self.assertRejected(
            "BINARIES=binaries DIST_DIR=dist HELPER=helper\n",
            "BINARIES=binaries DIST_DIR=dist\n",
            "release-candidates lacks 'BINARIES=binaries DIST_DIR=dist HELPER=helper'",
        )

    def test_packaging_that_does_not_require_the_helper_in_the_bundle(self):
        self.assertRejected(
            "helper_flag=(--require-helper)",
            "helper_flag=()",
            "release-candidates lacks '--require-helper)'",
        )

    def test_packaging_without_the_ticket_requirement(self):
        self.assertRejected(
            "helper_bundle.py check --require-ticket helper/IcloudMcpHelper.app",
            "helper_bundle.py check helper/IcloudMcpHelper.app",
            "release-candidates lacks 'helper_bundle.py check --require-ticket",
        )

    def test_packaging_without_the_helper_in_the_packages_check(self):
        self.assertRejected(
            "--server server.json --require-helper darwin/arm64)",
            "--server server.json)",
            "release-candidates lacks '--require-helper darwin/arm64'",
        )

    def test_packaging_condition_without_the_helper_job(self):
        self.assertRejected(
            " && needs.build-helper.result == 'success'",
            "",
            "the release-candidates condition must be exactly",
        )

    def test_helper_digest_set_from_the_artifact(self):
        self.assertRejected(
            '          test -n "$HELPER_SHA256"\n',
            '          HELPER_SHA256=$(cut -d" " -f1 signed/helper.sha256)\n',
            "sets HELPER_SHA256 from the artifact",
        )

    # smoke
    def test_smoke_without_the_helper_step(self):
        self.assertRejected(
            "      - name: Test the helper in the darwin assets\n",
            "      - name: Test the helper elsewhere\n",
            "native-release-smoke lacks the helper check step",
        )

    def test_smoke_helper_step_on_every_leg(self):
        self.assertRejected(
            "        if: matrix.asset_os == 'darwin'\n        shell: bash\n        env:\n          VERSION: ${{ steps.version.outputs.value }}\n          SIGNED_RUN",
            "        shell: bash\n        env:\n          VERSION: ${{ steps.version.outputs.value }}\n          SIGNED_RUN",
            "the helper smoke step must run on the darwin leg only",
        )

    # tap job
    def test_tap_job_without_the_release_environment(self):
        self.assertRejected(
            "    needs: [release]\n    runs-on: ubuntu-latest\n    timeout-minutes: 15\n    environment: release\n",
            "    needs: [release]\n    runs-on: ubuntu-latest\n    timeout-minutes: 15\n",
            "update-homebrew-tap environment must be release",
        )

    def test_tap_key_read_in_another_step(self):
        self.assertRejected(
            "      - name: Render the cask\n        env:\n          SOURCE_TAG: ${{ github.ref_name }}\n",
            "      - name: Render the cask\n        env:\n          SOURCE_TAG: ${{ github.ref_name }}\n          KEY: ${{ secrets.HOMEBREW_TAP_DEPLOY_KEY }}\n",
            "only the step 'Update the tap repository' may read the deploy key",
        )

    def test_tap_key_read_in_the_release_job(self):
        self.assertRejected(
            "      - name: Dispatch Registry publication\n        # A release created with GITHUB_TOKEN does not emit a second workflow\n        # run. Dispatch the publication workflow explicitly after the release\n        # assets exist. The workflow verifies hashes and signatures again.\n        env:\n          GH_TOKEN: ${{ github.token }}\n",
            "      - name: Dispatch Registry publication\n        env:\n          GH_TOKEN: ${{ github.token }}\n          KEY: ${{ secrets.HOMEBREW_TAP_DEPLOY_KEY }}\n",
            "job 'release' reads a secret",
        )

    def test_tap_job_with_another_secret(self):
        self.assertRejected(
            "TAP_DEPLOY_KEY: ${{ secrets.HOMEBREW_TAP_DEPLOY_KEY }}",
            "TAP_DEPLOY_KEY: ${{ secrets.APPLE_CERTIFICATE }}",
            "update-homebrew-tap secrets are ['APPLE_CERTIFICATE']",
        )

    def test_tap_host_key_not_checked(self):
        self.assertRejected(
            "-o StrictHostKeyChecking=yes",
            "-o StrictHostKeyChecking=no",
            "update-homebrew-tap must pin the host key",
        )

    def test_tap_job_that_runs_before_the_release(self):
        self.assertRejected(
            "    needs: [release]\n    runs-on: ubuntu-latest\n    timeout-minutes: 15\n",
            "    needs: [release-candidates]\n    runs-on: ubuntu-latest\n    timeout-minutes: 15\n",
            "update-homebrew-tap must need only the release job",
        )

    def test_tap_job_on_a_branch_run(self):
        old = "    name: update the Homebrew cask\n    if: github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')\n"
        self.assertRejected(
            old,
            "    name: update the Homebrew cask\n    if: github.event_name == 'push'\n",
            "the update-homebrew-tap condition must be exactly",
        )

    def test_tap_cleanup_that_skips_failures(self):
        self.assertRejected(
            "      - name: Remove the deploy key\n        if: always()\n",
            "      - name: Remove the deploy key\n",
            "the last update-homebrew-tap step must remove the key and run always",
        )

    def test_tap_render_without_the_placeholder_check(self):
        self.assertRejected(
            "if grep -q '@[A-Z0-9_]*@' tap-out/Casks/icloud-mcp.rb; then",
            "if false; then",
            "update-homebrew-tap lacks '@[A-Z0-9_]*@'",
        )

    def test_tap_download_without_the_checksum_check(self):
        self.assertRejected(
            "(cd downloaded && sha256sum --check --strict archive.sha256)\n",
            "(cd downloaded && true)\n",
            "update-homebrew-tap lacks 'sha256sum --check --strict'",
        )

    def test_tap_download_without_the_linux_amd64_archive(self):
        self.assertRejected(
            '            --pattern "icloud-mcp-${SOURCE_TAG}-linux-amd64.tar.gz" \\\n',
            "",
            "update-homebrew-tap lacks '-linux-amd64.tar.gz'",
        )

    def test_tap_download_without_the_linux_arm64_archive(self):
        self.assertRejected(
            '            --pattern "icloud-mcp-${SOURCE_TAG}-linux-arm64.tar.gz" \\\n',
            "",
            "update-homebrew-tap lacks '-linux-arm64.tar.gz'",
        )

    def test_tap_download_that_checks_fewer_than_three_archives(self):
        self.assertRejected(
            "test \"$(wc -l < downloaded/archive.sha256)\" = '3'",
            "test \"$(wc -l < downloaded/archive.sha256)\" = '1'",
            "update-homebrew-tap lacks 'test \"$(wc -l < downloaded/archive.sha256)\" = \\'3\\''",
        )

    def test_tap_render_without_the_linux_amd64_checksum(self):
        self.assertRejected(
            '            -e "s/@SHA256_LINUX_AMD64@/$sha_linux_amd64/g" \\\n',
            "",
            "update-homebrew-tap lacks 's/@SHA256_LINUX_AMD64@/'",
        )

    def test_tap_render_without_the_linux_arm64_checksum(self):
        self.assertRejected(
            '            -e "s/@SHA256_LINUX_ARM64@/$sha_linux_arm64/g" \\\n',
            "",
            "update-homebrew-tap lacks 's/@SHA256_LINUX_ARM64@/'",
        )

    def test_tap_checkout_that_keeps_credentials(self):
        self.assertRejected(
            "          persist-credentials: false\n          sparse-checkout: .github/homebrew\n",
            "          sparse-checkout: .github/homebrew\n",
            "the update-homebrew-tap checkout must not persist credentials",
        )

    # action references
    # The repository setting "Require actions to be pinned to a full-length
    # commit SHA" refuses a tag or branch reference at run time (#318). The guard
    # keeps the one reference form that the setting does not cover.
    def test_docker_step_reference_in_ci(self):
        old = "      - name: Checkout the cask template\n        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
        self.assertRejected(
            old,
            "      - name: Checkout the cask template\n        uses: docker://alpine:3.20\n",
            "job 'update-homebrew-tap' step 1 uses docker://alpine:3.20, "
            "which ci.yml must not use",
        )

    def test_tag_reference_is_left_to_the_repository_setting(self):
        old = "      - name: Checkout the cask template\n        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
        mutated = ci_text().replace(
            old,
            "      - name: Checkout the cask template\n        uses: actions/checkout@v7\n",
            1,
        )
        self.assertNotEqual(mutated, ci_text())
        with mutated_tree(mutated, "ci.yml") as root:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(guard.main([root]), 0)

    def test_docker_step_reference_in_mixed_case(self):
        old = "      - name: Checkout the cask template\n        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
        for prefix in ("DOCKER://", "Docker://"):
            with self.subTest(prefix=prefix):
                self.assertRejected(
                    old,
                    f"      - name: Checkout the cask template\n        uses: {prefix}alpine:3.20\n",
                    f"job 'update-homebrew-tap' step 1 uses {prefix}alpine:3.20, "
                    "which ci.yml must not use",
                )

    def test_job_container_image_in_ci(self):
        # No job of ci.yml runs in a container or starts a service container
        # today. Such an image would run outside the pinned runner image.
        old = "    name: update the Homebrew cask\n"
        for key, text in (
            ("container", "    container: alpine:3.20\n"),
            ("container", "    container:\n      image: alpine:3.20\n"),
            ("services", "    services:\n      db:\n        image: postgres:16\n"),
        ):
            with self.subTest(text=text):
                self.assertRejected(
                    old,
                    old + text,
                    f"job 'update-homebrew-tap' sets {key}, which ci.yml must not use",
                )

    def test_docker_step_reference_with_a_quote_a_quoted_key_or_a_flow_step(self):
        # A quote or a flow mapping must not hide the reference (#318).
        old = "      - name: Checkout the cask template\n        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
        cases = (
            ('        uses: "docker://alpine:3.20"\n', "docker://alpine:3.20"),
            ("        uses: 'Docker://alpine:3.20'\n", "Docker://alpine:3.20"),
            ("        uses: '\"DOCKER://alpine:3.20\"'\n", "DOCKER://alpine:3.20"),
            ('        "uses": docker://alpine:3.20\n', "docker://alpine:3.20"),
            ("        'uses': \"docker://alpine:3.20\"\n", "docker://alpine:3.20"),
            ("        'USES': docker://alpine:3.20\n", "docker://alpine:3.20"),
            ("        uses : docker://alpine:3.20\n", "docker://alpine:3.20"),
            ("      - {name: X, uses: docker://alpine:3.20}\n", "docker://alpine:3.20"),
            ("      - {name: X, uses: \"docker://alpine:3.20\"}\n", "docker://alpine:3.20"),
            ("      - {name: X, 'uses': 'Docker://alpine:3.20'}\n", "Docker://alpine:3.20"),
            ("      - {uses: docker://alpine:3.20, name: X}\n", "docker://alpine:3.20"),
            ('      - {"name": "X", "uses": "docker://alpine:3.20"}\n', "docker://alpine:3.20"),
        )
        for text, shown in cases:
            with self.subTest(text=text):
                step = text if text.lstrip().startswith("- ") else (
                    "      - name: Checkout the cask template\n" + text
                )
                self.assertRejected(
                    old,
                    step,
                    f"job 'update-homebrew-tap' step 1 uses {shown}, which ci.yml must not use",
                )

    def test_job_container_or_services_with_a_quoted_key(self):
        old = "    name: update the Homebrew cask\n"
        for key, text in (
            ("container", '    "container": alpine:3.20\n'),
            ("container", "    'container': alpine:3.20\n"),
            ("container", "    'Container':\n      image: alpine:3.20\n"),
            ("services", "    'services':\n      db:\n        image: postgres:16\n"),
            ("services", '    "services": {db: {image: postgres:16}}\n'),
        ):
            with self.subTest(text=text):
                self.assertRejected(
                    old,
                    old + text,
                    f"job 'update-homebrew-tap' sets {key}, which ci.yml must not use",
                )

    def test_a_quoted_action_reference_is_not_a_docker_reference(self):
        old = "      - name: Checkout the cask template\n        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7\n"
        for uses in (
            '"actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"',
            "'actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1'",
        ):
            with self.subTest(uses=uses):
                status, output = self.run_guard(
                    old, f"      - name: Checkout the cask template\n        uses: {uses}\n"
                )
                self.assertEqual(status, 0, output)

    # cask template
    def test_cask_template_without_the_app_stanza(self):
        self.assertRejected(
            None,
            None,
            'the cask lacks \'app "IcloudMcpHelper.app"\'',
            extra={guard.CASK_TEMPLATE: self.template.replace('app "IcloudMcpHelper.app"\n', "")},
        )

    def test_cask_template_without_the_binary_stanza(self):
        self.assertRejected(
            None,
            None,
            'the cask lacks \'binary "icloud-mcp"\'',
            extra={guard.CASK_TEMPLATE: self.template.replace('binary "icloud-mcp"\n', "")},
        )

    def test_cask_template_with_a_quoted_macos_requirement(self):
        self.assertRejected(
            None,
            None,
            "depends_on macos must use a bare symbol",
            extra={guard.CASK_TEMPLATE: self.template.replace("macos: :sonoma", 'macos: ">= :sonoma"')},
        )

    def test_cask_template_without_the_placeholder(self):
        self.assertRejected(
            None,
            None,
            "the cask lacks 'sha256 \"@SHA256_DARWIN_ARM64@\"' for darwin-arm64",
            extra={
                guard.CASK_TEMPLATE: self.template.replace("@SHA256_DARWIN_ARM64@", "0" * 64)
            },
        )

    def test_cask_template_without_the_linux_amd64_checksum(self):
        self.assertRejected(
            None,
            None,
            "the cask lacks 'sha256 \"@SHA256_LINUX_AMD64@\"' for linux-amd64",
            extra={guard.CASK_TEMPLATE: self.template.replace("@SHA256_LINUX_AMD64@", "0" * 64)},
        )

    def test_cask_template_without_the_linux_arm64_checksum(self):
        self.assertRejected(
            None,
            None,
            "the cask lacks 'sha256 \"@SHA256_LINUX_ARM64@\"' for linux-arm64",
            extra={guard.CASK_TEMPLATE: self.template.replace("@SHA256_LINUX_ARM64@", "0" * 64)},
        )

    def test_cask_template_with_the_wrong_linux_archive(self):
        self.assertRejected(
            None,
            None,
            "the cask lacks the linux-arm64 archive URL",
            extra={guard.CASK_TEMPLATE: self.template.replace("-linux-arm64.tar.gz", "-linux-aarch64.tar.gz")},
        )

    def swap(self, first, second):
        """Return the template with two texts exchanged."""
        self.assertIn(first, self.template)
        self.assertIn(second, self.template)
        marker = "\0swap\0"
        return (
            self.template.replace(first, marker).replace(second, first).replace(marker, second)
        )

    def assertPairingRejected(self, template, *messages):
        status, output = self.run_guard(None, None, extra={guard.CASK_TEMPLATE: template})
        self.assertEqual(status, 1, output)
        for message in messages:
            self.assertIn(f"{guard.CASK_TEMPLATE}: {message}", output)

    def test_cask_template_baseline_passes_the_cpu_pairing(self):
        status, output = self.run_guard(None, None, extra={guard.CASK_TEMPLATE: self.template})
        self.assertEqual(status, 0, output)

    def test_cask_template_with_swapped_linux_checksums(self):
        # Each CPU block must hold its own checksum. A swap passes the render
        # step and makes Homebrew refuse every Linux install.
        self.assertPairingRejected(
            self.swap("@SHA256_LINUX_ARM64@", "@SHA256_LINUX_AMD64@"),
            'on_arm must hold exactly one \'sha256 "@SHA256_LINUX_ARM64@"\' for linux-arm64',
            'on_intel must hold exactly one \'sha256 "@SHA256_LINUX_AMD64@"\' for linux-amd64',
        )

    def test_cask_template_with_swapped_linux_urls(self):
        self.assertPairingRejected(
            self.swap(guard.CASK_ARCHIVE_URL % "linux-arm64", guard.CASK_ARCHIVE_URL % "linux-amd64"),
            "on_arm must hold the linux-arm64 archive URL",
            "on_intel must hold the linux-amd64 archive URL",
        )

    def test_cask_template_with_swapped_linux_cpu_labels(self):
        # Checksum and URL agree in each block, so Homebrew installs the
        # archive of the other CPU. Only the label shows the defect.
        self.assertPairingRejected(
            self.swap("    on_arm do\n", "    on_intel do\n"),
            'on_arm must hold exactly one \'sha256 "@SHA256_LINUX_ARM64@"\' for linux-arm64',
            "on_arm must hold the linux-arm64 archive URL",
            'on_intel must hold exactly one \'sha256 "@SHA256_LINUX_AMD64@"\' for linux-amd64',
            "on_intel must hold the linux-amd64 archive URL",
        )

    def test_cask_template_with_both_linux_archives_in_one_cpu_block(self):
        extra = (
            '      url "https://github.com/ThomasCrouzet/icloud-mcp/'
            + guard.CASK_ARCHIVE_URL % "linux-amd64"
            + '"\n'
        )
        template = self.template.replace(
            "    end\n    on_intel do\n", extra + "    end\n    on_intel do\n", 1
        )
        self.assertNotEqual(template, self.template)
        self.assertPairingRejected(
            template, "on_arm must not hold the linux-amd64 checksum or archive URL"
        )

    def test_cask_template_with_blank_lines_and_spaces_in_the_linux_blocks_passes(self):
        # Normal whitespace handling: trailing blanks, extra blank lines, and a
        # different indentation inside a block do not change the lines.
        template = self.template.replace(
            '      sha256 "@SHA256_LINUX_ARM64@"\n',
            '\n\n        sha256 "@SHA256_LINUX_ARM64@"   \n\n',
            1,
        ).replace('      url "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v#{version}/icloud-mcp-v#{version}-linux-amd64', '\turl "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v#{version}/icloud-mcp-v#{version}-linux-amd64', 1)
        self.assertNotEqual(template, self.template)
        status, output = self.run_guard(None, None, extra={guard.CASK_TEMPLATE: template})
        self.assertEqual(status, 0, output)

    def test_cask_template_with_a_stanza_order_swapped_in_a_block_passes(self):
        arm = self.template.index("    on_arm do\n")
        intel = self.template.index("    on_intel do\n")
        block = self.template[arm:intel]
        lines = block.splitlines(keepends=True)
        swapped = lines[0] + lines[3] + lines[2] + lines[1] + lines[4]
        template = self.template[:arm] + swapped + self.template[intel:]
        self.assertNotEqual(template, self.template)
        status, output = self.run_guard(None, None, extra={guard.CASK_TEMPLATE: template})
        self.assertEqual(status, 0, output)

    ARM_SHA = '      sha256 "@SHA256_LINUX_ARM64@"\n'
    ARM_URL = (
        '      url "https://github.com/ThomasCrouzet/icloud-mcp/releases/download/'
        'v#{version}/icloud-mcp-v#{version}-linux-arm64.tar.gz"\n'
    )

    def test_cask_template_with_a_comment_that_hides_the_wrong_archive(self):
        # The reviewer's reproduction (m29): the placeholder and the URL of
        # the right archive stand in comments, the real lines name the macOS
        # archive with a checksum that exists. Homebrew would install a macOS
        # binary on Linux arm64.
        darwin_url = self.ARM_URL.replace("linux-arm64", "darwin-arm64")
        template = self.template.replace(
            self.ARM_SHA + "\n" + self.ARM_URL,
            "      # " + self.ARM_SHA.lstrip()
            + '      sha256 "@SHA256_DARWIN_ARM64@"\n'
            + "      # " + self.ARM_URL.lstrip()
            + darwin_url,
            1,
        )
        self.assertNotEqual(template, self.template)
        self.assertPairingRejected(
            template,
            "on_linux holds a line that the cask must not have: "
            "'# sha256 \"@SHA256_LINUX_ARM64@\"'",
        )

    def test_cask_template_with_other_lines_in_the_linux_blocks(self):
        intel_url = self.ARM_URL.replace("linux-arm64", "linux-amd64")
        cases = {
            "a comment": (self.ARM_URL, self.ARM_URL + "      # note\n", "# note"),
            "a trailing comment": (
                self.ARM_SHA, self.ARM_SHA.rstrip("\n") + " # note\n",
                'sha256 "@SHA256_LINUX_ARM64@" # note',
            ),
            "a comment with the real url": (
                self.ARM_URL, "      # " + self.ARM_URL.lstrip() + self.ARM_URL.replace("linux-arm64", "darwin-arm64"),
                "# url \"https://github.com/ThomasCrouzet/icloud-mcp/releases/download/v#{version}/icloud-mcp-v#{version}-linux-arm64.tar.gz\"",
            ),
            "a foreign host": (
                self.ARM_URL, self.ARM_URL.replace("github.com/ThomasCrouzet/icloud-mcp", "evil.example/x"),
                "evil.example/x",
            ),
            "a suffix after the archive": (
                self.ARM_URL, self.ARM_URL.replace('.tar.gz"', '.tar.gz.evil"'), ".tar.gz.evil",
            ),
            "a zero checksum with the placeholder in a comment": (
                self.ARM_SHA, '      sha256 "' + "0" * 64 + '"\n      # sha256 "@SHA256_LINUX_ARM64@"\n',
                "0" * 64,
            ),
            "an =begin block": (
                self.ARM_URL, "=begin\n" + self.ARM_URL + "=end\n", "=begin",
            ),
            "a binary stanza": (self.ARM_URL, self.ARM_URL + '      binary "other"\n', 'binary "other"'),
            "a second url": (self.ARM_URL, self.ARM_URL + intel_url, "linux-amd64.tar.gz"),
            "a second sha256": (
                self.ARM_SHA, self.ARM_SHA + '      sha256 "@SHA256_LINUX_AMD64@"\n', '"@SHA256_LINUX_AMD64@"'
            ),
            "an artifact stanza (T7)": (
                self.ARM_URL, self.ARM_URL + '      artifact "icloud-mcp", target: "/tmp/x"\n', "artifact"
            ),
            "a postflight stanza (T8)": (
                self.ARM_URL,
                self.ARM_URL + '      postflight do\n        system "true"\n      end\n',
                "postflight",
            ),
        }
        for name, (old, new, fragment) in cases.items():
            with self.subTest(name=name):
                self.assertIn(old, self.template)
                template = self.template.replace(old, new, 1)
                self.assertNotEqual(template, self.template)
                self.assertPairingRejected(template, "on_linux holds a line that the cask must not have: ")
                status, output = self.run_guard(None, None, extra={guard.CASK_TEMPLATE: template})
                self.assertIn(fragment, output)

    def test_cask_template_with_other_lines_in_on_linux_outside_the_blocks(self):
        cases = {
            "a comment before the blocks": ("  on_linux do\n", "  on_linux do\n    # note\n", "# note"),
            "a comment between the blocks": ("    on_intel do\n", "    # note\n    on_intel do\n", "# note"),
            "an =begin block": ("    on_intel do\n", "=begin\n    on_intel do\n", "=begin"),
            "a stanza after the blocks": (
                "    end\n  end\n\n  name", '    end\n    binary "other"\n  end\n\n  name', 'binary "other"'
            ),
            "a postflight after the blocks": (
                "    end\n  end\n\n  name",
                '    end\n    postflight do\n      system "true"\n    end\n  end\n\n  name',
                "postflight",
            ),
            "a stanza before the blocks": ("  on_linux do\n", '  on_linux do\n    sha256 "@SHA256_DARWIN_ARM64@"\n', "@SHA256_DARWIN_ARM64@"),
        }
        for name, (old, new, fragment) in cases.items():
            with self.subTest(name=name):
                self.assertIn(old, self.template)
                template = self.template.replace(old, new, 1)
                self.assertPairingRejected(template, "on_linux holds a line that the cask must not have: ")
                status, output = self.run_guard(None, None, extra={guard.CASK_TEMPLATE: template})
                self.assertIn(fragment, output)

    def test_cask_template_with_a_second_system_block(self):
        evil = (
            "  on_linux do\n"
            '    sha256 "@SHA256_DARWIN_ARM64@"\n'
            '    url "https://example.invalid/x"\n'
            "  end\n"
        )
        start = self.template.index("  on_linux do\n")
        end = self.template.index("\n  end\n", start) + len("\n  end\n")
        clean = self.template[start:end]
        cases = {
            "a second block after the first": self.template[:end] + evil + self.template[end:],
            "a clean decoy inside =begin": (
                self.template[:start] + "=begin\n" + clean + "=end\n" + evil + self.template[end:]
            ),
            "a second block with other spaces": (
                self.template[:end] + evil.replace("on_linux do", "on_linux  do") + self.template[end:]
            ),
            "a second block with braces": (
                self.template[:end] + '  on_linux { url "https://example.invalid/x" }\n' + self.template[end:]
            ),
        }
        for name, template in cases.items():
            with self.subTest(name):
                self.assertPairingRejected(template, "the cask must name on_linux exactly once")

    def test_cask_template_with_a_second_macos_block(self):
        template = self.template.replace(
            "  on_linux do\n", '  on_macos do\n    url "https://example.invalid/x"\n  end\n  on_linux do\n', 1
        )
        self.assertPairingRejected(template, "the cask must name on_macos exactly once")

    def test_cask_template_with_a_foreign_download_outside_on_linux(self):
        checksum = '    sha256 "@SHA256_DARWIN_ARM64@"\n'
        archive = next(
            line + "\n" for line in self.template.splitlines() if line.endswith('-darwin-arm64.tar.gz"')
        )
        evil = 'url "https://example.invalid/x"'
        homepage = '  homepage "https://thomascrouzet.github.io/icloud-mcp/"\n'
        cases = {
            "a second url in on_macos": (archive, archive + f"    {evil}\n"),
            "a second sha256 in on_macos": (checksum, checksum + '    sha256 "0"\n'),
            "a repeated sha256 in on_macos": (checksum, checksum + checksum),
            "a command after the macOS url": (archive, archive.rstrip("\n") + f"; {evil}\n"),
            "a query on the macOS url": (archive, archive.replace('.tar.gz"', '.tar.gz?x=1"')),
            "a url at the top level": (homepage, homepage + f"  {evil}\n"),
            "a url in a condition": (homepage, homepage + f"  if OS.mac?\n    {evil}\n  end\n"),
            "a url after another stanza": (homepage, homepage.rstrip("\n") + f"; {evil}\n"),
        }
        for name, (old, new) in cases.items():
            with self.subTest(name):
                self.assertEqual(self.template.count(old), 1)
                self.assertPairingRejected(
                    self.template.replace(old, new, 1),
                    "the cask must hold each download line exactly once and no other",
                )

    def test_cask_template_with_a_duplicate_on_arm_block(self):
        # The pairing check alone must refuse it (#417, mutation u6).
        block = (
            "    on_arm do\n" + self.ARM_SHA + "\n" + self.ARM_URL + "    end\n"
        )
        self.assertIn(block, self.template)
        self.assertPairingRejected(
            self.template.replace(block, block + block, 1),
            "on_linux must hold exactly one on_arm block",
        )

    def test_cask_template_with_a_duplicate_sha256_line_in_a_cpu_block(self):
        # The pairing check alone must refuse it (#417, mutation u8).
        self.assertPairingRejected(
            self.template.replace(self.ARM_SHA, self.ARM_SHA + self.ARM_SHA, 1),
            'on_arm must hold exactly one \'sha256 "@SHA256_LINUX_ARM64@"\' for linux-arm64',
        )

    def test_cask_template_without_the_linux_block(self):
        start = self.template.index("  on_linux do\n")
        end = self.template.index("  end\n", self.template.index("on_intel do")) + len("  end\n")
        end = self.template.index("  end\n", end) + len("  end\n")
        self.assertRejected(
            None,
            None,
            "the cask has no on_linux block",
            extra={guard.CASK_TEMPLATE: self.template[:start] + self.template[end:]},
        )

    def test_cask_template_that_chooses_linux_without_the_cpu_blocks(self):
        self.assertRejected(
            None,
            None,
            "on_linux must choose the archive with on_arm and on_intel",
            extra={guard.CASK_TEMPLATE: self.template.replace("    on_intel do\n", "    if true\n", 1)},
        )

    def test_cask_template_with_the_helper_app_on_linux(self):
        self.assertRejected(
            None,
            None,
            "on_linux must not hold 'app \"IcloudMcpHelper.app\"'",
            extra={
                guard.CASK_TEMPLATE: self.template.replace(
                    "  on_linux do\n", '  on_linux do\n    app "IcloudMcpHelper.app"\n', 1
                )
            },
        )

    def test_cask_template_with_the_macos_requirement_on_linux(self):
        self.assertRejected(
            None,
            None,
            "on_linux must not hold 'depends_on'",
            extra={
                guard.CASK_TEMPLATE: self.template.replace(
                    "  on_linux do\n", "  on_linux do\n    depends_on macos: :sonoma\n", 1
                )
            },
        )

    def test_cask_template_with_the_helper_app_outside_on_macos(self):
        text = self.template.replace('    app "IcloudMcpHelper.app"\n', "", 1).replace(
            'binary "icloud-mcp"\n', 'app "IcloudMcpHelper.app"\n  binary "icloud-mcp"\n', 1
        )
        self.assertRejected(
            None,
            None,
            "'app \"IcloudMcpHelper.app\"' must stay inside on_macos",
            extra={guard.CASK_TEMPLATE: text},
        )

    def test_cask_template_with_the_binary_inside_on_macos(self):
        text = self.template.replace('\n  binary "icloud-mcp"\n', "\n", 1).replace(
            '    app "IcloudMcpHelper.app"\n', '    app "IcloudMcpHelper.app"\n    binary "icloud-mcp"\n', 1
        )
        self.assertRejected(
            None,
            None,
            "the binary stanza must stand once, outside on_macos",
            extra={guard.CASK_TEMPLATE: text},
        )

    def test_cask_caveats_that_name_reminders_only(self):
        self.assertRejected(
            None,
            None,
            "the caveats must name the bare 'icloud-mcp helper authorize' command",
            extra={
                guard.CASK_TEMPLATE: self.template.replace(
                    "      icloud-mcp helper authorize\n",
                    "      icloud-mcp helper authorize reminders\n",
                )
            },
        )

    def test_cask_caveats_without_the_drive_grant(self):
        self.assertRejected(
            None,
            None,
            "the caveats omit iCloud Drive, which needs a macOS grant",
            extra={
                guard.CASK_TEMPLATE: self.template.replace(
                    "Reminders, iCloud Drive and Photos",
                    "Reminders and Photos",
                )
            },
        )

    def test_cask_caveats_without_the_photos_grant(self):
        self.assertRejected(
            None,
            None,
            "the caveats omit Photos, which needs a macOS grant",
            extra={
                guard.CASK_TEMPLATE: self.template.replace(
                    "Reminders, iCloud Drive and Photos",
                    "Reminders and iCloud Drive",
                )
            },
        )

    def test_cask_caveats_end_at_the_terminator(self):
        # A domain name after the closing EOS is not a caveat: the block the
        # brew user reads must name every helper domain itself.
        self.assertIn("  EOS\n", self.template)
        text = self.template.replace(
            "Reminders, iCloud Drive and Photos", "Reminders and iCloud Drive"
        ).replace("  EOS\n", "  EOS\n  # Photos\n")
        self.assertRejected(
            None,
            None,
            "the caveats omit Photos, which needs a macOS grant",
            extra={guard.CASK_TEMPLATE: text},
        )


class HelperIdentityTests(unittest.TestCase):
    """The helper steps and helper/macos/Info.plist must carry one identity.

    A positive case proves the current tree, and each negative case rewrites one
    line of the helper build, sign, or packaging work to the earlier identifier
    or the earlier app name and requires the guard to fail.
    """

    @classmethod
    def setUpClass(cls):
        cls.ci = CI.read_text(encoding="utf-8")
        cls.plist = (ROOT / guard.HELPER_INFO_PLIST).read_text(encoding="utf-8")

    def run_guard(self, mutated, extra=None):
        stderr = io.StringIO()
        with mutated_tree(mutated, "ci.yml", extra_files=extra) as root:
            with contextlib.redirect_stderr(stderr), contextlib.redirect_stdout(io.StringIO()):
                status = guard.main([root])
        return status, stderr.getvalue()

    def assertRejected(self, old, new, fragment, extra=None):
        self.assertIn(old, self.ci, "the mutation target is gone")
        mutated = self.ci.replace(old, new, 1)
        self.assertNotEqual(mutated, self.ci)
        status, output = self.run_guard(mutated, extra)
        self.assertEqual(status, 1, output)
        self.assertIn(fragment, output)

    def test_plist_declares_the_guard_identifier(self):
        self.assertEqual(guard.info_plist_bundle_id(ROOT), guard.HELPER_BUNDLE_ID)
        errors = []
        guard.check_helper_identity("ci.yml", load_real(), ROOT, errors)
        self.assertEqual(errors, [])

    def test_ad_hoc_check_with_another_identifier(self):
        self.assertRejected(
            "          echo \"$details\" | grep -q '^Identifier=io.github.thomascrouzet.icloud-mcp.helper$'\n",
            "          echo \"$details\" | grep -q '^Identifier=io.github.thomascrouzet.icloud-mcp.hlp'\n",
            "the ad hoc bundle check must require "
            "'^Identifier=io.github.thomascrouzet.icloud-mcp.helper$'",
        )

    def test_ad_hoc_check_with_the_old_identifier(self):
        self.assertRejected(
            "          echo \"$details\" | grep -q '^Identifier=io.github.thomascrouzet.icloud-mcp.helper$'\n",
            "          echo \"$details\" | grep -q '^Identifier=io.github.thomascrouzet.icloud-mcp.reminders$'\n",
            "job 'reminders-helper' still runs a command with "
            "'io.github.thomascrouzet.icloud-mcp.reminders'",
        )

    def test_archive_filter_with_another_app_name(self):
        self.assertRejected(
            "if grep -Ev '^IcloudMcpHelper\\.app/' \"$listing\"; then\n",
            "if grep -Ev '^IcloudMcpHelperX\\.app/' \"$listing\"; then\n",
            "the helper archive filter must be grep -Ev '^IcloudMcpHelper\\.app/'",
        )

    def test_archive_filter_with_the_old_app_name(self):
        self.assertRejected(
            "if grep -Ev '^IcloudMcpHelper\\.app/' \"$listing\"; then\n",
            "if grep -Ev '^IcloudMcpReminders\\.app/' \"$listing\"; then\n",
            "job 'sign-macos' still runs a command with 'IcloudMcpReminders.app'",
        )

    def test_codesign_requirement_with_another_identifier(self):
        self.assertRejected(
            '-R="identifier \\\"io.github.thomascrouzet.icloud-mcp.helper\\\" and anchor apple generic',
            '-R="identifier \\\"io.github.thomascrouzet.icloud-mcp.hlp\\\" and anchor apple generic',
            "the helper codesign requirement must name "
            "'io.github.thomascrouzet.icloud-mcp.helper'",
        )

    def test_signature_check_with_the_old_identifier(self):
        self.assertRejected(
            "          grep -qx 'Identifier=io.github.thomascrouzet.icloud-mcp.helper' \"$helper_signature\"\n",
            "          grep -qx 'Identifier=io.github.thomascrouzet.icloud-mcp.reminders' \"$helper_signature\"\n",
            "the helper signature check must require "
            "'Identifier=io.github.thomascrouzet.icloud-mcp.helper'",
        )

    def test_helper_build_with_the_old_app_name(self):
        self.assertRejected(
            '          ditto -c -k --norsrc --keepParent "$out/IcloudMcpHelper.app" \\\n',
            '          ditto -c -k --norsrc --keepParent "$out/IcloudMcpReminders.app" \\\n',
            "job 'build-helper' still runs a command with 'IcloudMcpReminders.app'",
        )

    def test_packaging_step_with_the_old_app_name(self):
        self.assertRejected(
            "          python3 scripts/helper_bundle.py check --require-ticket helper/IcloudMcpHelper.app\n",
            "          python3 scripts/helper_bundle.py check --require-ticket helper/IcloudMcpReminders.app\n",
            "job 'release-candidates' still runs a command with 'IcloudMcpReminders.app'",
        )

    def test_ad_hoc_step_missing(self):
        self.assertRejected(
            "      - name: Build the ad hoc signed helper bundle\n",
            "      - name: Build the ad hoc signed helper bundle LATER\n",
            "reminders-helper step 'Build the ad hoc signed helper bundle' is absent",
        )

    def test_info_plist_identifier_drift(self):
        status, output = self.run_guard(
            self.ci,
            extra={guard.HELPER_INFO_PLIST: self.plist.replace(
                "io.github.thomascrouzet.icloud-mcp.helper",
                "io.github.thomascrouzet.icloud-mcp.other",
            )},
        )
        self.assertEqual(status, 1, output)
        self.assertIn("CFBundleIdentifier is 'io.github.thomascrouzet.icloud-mcp.other'", output)


class SbomGuardTests(unittest.TestCase):
    """The release SBOM step is guarded like every other release control.

    Each test rewrites ci.yml in a temporary tree and runs the same entry point
    that make check-workflows runs. A removed step, an unpinned tool, a step
    that runs after the checksums are consumed, and a job that holds the
    release environment must all fail.
    """

    def block(self, text, name, next_name):
        start = text.index(f"      - name: {name}\n")
        end = text.index(f"      - name: {next_name}\n", start)
        return start, end

    def remove_step(self, text, name, next_name):
        start, end = self.block(text, name, next_name)
        return text[:start] + text[end:]

    def run_guard(self, mutated):
        self.assertNotEqual(mutated, ci_text(), "the mutation target is gone")
        with mutated_tree(mutated, "ci.yml") as root:
            return guard.main([root])

    def run_guard_with_message(self, mutated, fragment):
        with mutated_tree(mutated, "ci.yml") as root:
            output = io.StringIO()
            with contextlib.redirect_stderr(output):
                status = guard.main([root])
        self.assertEqual(status, 1, output.getvalue())
        self.assertIn(fragment, output.getvalue())
        return output.getvalue()

    def test_the_real_tree_passes(self):
        errors = []
        guard.check_sbom_job("ci.yml", load_real(), errors)
        self.assertEqual(errors, [])

    def test_a_removed_sbom_step_is_rejected(self):
        mutated = self.remove_step(ci_text(), guard.SBOM_STEP, "Upload the SBOM")
        self.run_guard_with_message(
            mutated,
            f"job 'sbom' has no step {guard.SBOM_STEP!r}, so a release ships no SBOM",
        )

    def test_a_missing_sbom_job_is_rejected(self):
        mutated = ci_text().replace("  sbom:\n", "  sbom-disabled:\n", 1)
        self.run_guard_with_message(mutated, f"job {guard.SBOM_JOB!r} is absent")

    def test_an_unpinned_sbom_tool_is_rejected(self):
        mutated = ci_text().replace(
            f"{guard.SBOM_TOOL_MODULE}@{guard.SBOM_TOOL_VERSION}",
            f"{guard.SBOM_TOOL_MODULE}@latest",
        )
        self.run_guard_with_message(
            mutated, f"the SBOM tool must be pinned to {guard.SBOM_TOOL_VERSION}"
        )

    def test_a_sbom_job_with_the_release_environment_is_rejected(self):
        mutated = ci_text().replace(
            "  sbom:\n    name: build the release SBOM\n",
            "  sbom:\n    name: build the release SBOM\n    environment: release\n",
            1,
        )
        self.run_guard_with_message(
            mutated, "the sbom job must not declare an environment"
        )

    def test_a_sbom_step_after_the_candidate_digests_is_rejected(self):
        text = ci_text()
        start, end = self.block(text, guard.SBOM_CHECKSUM_STEP, "Record candidate digests")
        record = text[start:end]
        without = text[:start] + text[end:]
        anchor = "      - name: Upload immutable candidate artifact\n"
        self.assertIn(anchor, without)
        mutated = without.replace(anchor, record + anchor, 1)
        self.run_guard_with_message(
            mutated,
            "the SBOM must enter the release checksums before the candidate "
            "digests are recorded",
        )

    def test_a_removed_sbom_checksum_step_is_rejected(self):
        mutated = self.remove_step(
            ci_text(), guard.SBOM_CHECKSUM_STEP, "Record candidate digests"
        )
        self.run_guard_with_message(
            mutated, f"release-candidates has no step {guard.SBOM_CHECKSUM_STEP!r}"
        )

    def test_a_release_without_the_sbom_asset_is_rejected(self):
        mutated = ci_text().replace(
            '            "dist/icloud-mcp-${tag}-sbom.cdx.json"\n', "", 1
        )
        self.run_guard_with_message(
            mutated, "release does not publish the SBOM asset"
        )


class ReleasePathGuardTests(unittest.TestCase):
    """Every release-path step fails loudly, and every asset is signed.

    The guard proved the new controls by matching command text, so a mutation
    could neutralise a command and stay green. These tests mutate the real
    workflow the way the review did and require the guard to reject it.
    """

    def block(self, text, name, next_name):
        start = text.index(f"      - name: {name}\n")
        end = text.index(f"      - name: {next_name}\n", start)
        return start, end

    def run_guard_with_message(self, mutated, fragment):
        self.assertNotEqual(mutated, ci_text(), "the mutation target is gone")
        with mutated_tree(mutated, "ci.yml") as root:
            output = io.StringIO()
            with contextlib.redirect_stderr(output):
                status = guard.main([root])
        self.assertEqual(status, 1, output.getvalue())
        self.assertIn(fragment, output.getvalue())
        return output.getvalue()

    def test_the_real_release_path_is_clean(self):
        errors = []
        workflow = load_real()
        guard.check_release_path_suppression("ci.yml", workflow, guard.RELEASE_PATH_JOBS, errors)
        self.assertEqual(errors, [])
        guard.check_empty_array_expansion("ci.yml", workflow, errors)
        self.assertEqual(errors, [])

    APPEND = '          assets+=("${signatures[@]}" "${certificates[@]}")\n'
    LOOP = '          for asset in "${assets[@]}"; do\n'

    def test_signatures_appended_before_the_asset_test_are_rejected(self):
        # Order of 26e08cb: the loop then asks for "x.sig.sig" and every tag
        # release fails before it publishes.
        text = ci_text().replace(self.APPEND, "", 1)
        text = text.replace(self.LOOP, self.APPEND + self.LOOP, 1)
        self.run_guard_with_message(text, "must end with the asset signature loop")

    def test_an_asset_test_without_exit_is_rejected(self):
        line = 'missing signature for $asset"; exit 1; }'
        self.run_guard_with_message(
            ci_text().replace(line, 'missing signature for $asset"; }', 1),
            "must end with the asset signature loop",
        )

    def test_a_release_that_publishes_a_glob_is_rejected(self):
        line = '            "${assets[@]}"\n\n      - name: Dispatch Registry publication\n'
        self.assertIn(line, ci_text())
        self.run_guard_with_message(
            ci_text().replace(line, line.replace('"${assets[@]}"', "dist/*"), 1),
            "with the asset list only",
        )

    def test_a_release_without_the_documentation_link_check_is_rejected(self):
        text = ci_text()
        check = (
            '          grep -Fxq "[Documentation for this release]'
            '(https://github.com/ThomasCrouzet/icloud-mcp/tree/${tag}/docs)" \\\n'
            '            "${RUNNER_TEMP}/release-notes.md"\n'
        )
        self.assertIn(check, text)
        self.run_guard_with_message(
            text.replace(check, "", 1), "documentation link check",
        )

    def test_a_suppressed_tool_checksum_assertion_is_rejected(self):
        line = (
            '          go version -m "${RUNNER_TEMP}/bin/cyclonedx-gomod" | '
            'grep -qxF "$expected"\n'
        )
        self.run_guard_with_message(
            ci_text().replace(line, line.rstrip("\n") + " || true\n", 1),
            "job 'sbom' step 'Install the pinned SBOM tool' suppresses an error",
        )

    def test_a_suppressed_packaging_check_is_rejected(self):
        line = '          python3 scripts/check_release.py sbom --dir dist --tag "$tag"\n'
        self.run_guard_with_message(
            ci_text().replace(line, line.rstrip("\n") + " || :\n", 1),
            "job 'release-candidates' step 'Record the SBOM in the release checksums' "
            "suppresses an error",
        )

    def test_a_suppressed_asset_count_is_rejected(self):
        line = '          test "${#certificates[@]}" -eq 8\n'
        self.run_guard_with_message(
            ci_text().replace(line, line.rstrip("\n") + " || exit 0\n", 1),
            "job 'release' step 'Create GitHub Release with checksums and signatures' "
            "suppresses an error",
        )

    def test_a_disabled_error_exit_in_a_release_step_is_rejected(self):
        anchor = (
            "          python3 scripts/verify_release_candidates.py verify \\\n"
            '            --dir dist --tag "$VERSION" --manifest dist/candidate-digests.txt\n'
            "          # The SBOM is a published asset"
        )
        self.run_guard_with_message(
            ci_text().replace(anchor, "          set +e\n" + anchor, 1),
            "suppresses an error with 'set +e'",
        )

    def test_a_resliced_cosign_array_is_rejected(self):
        pair = (
            '          test "${#files[@]}" -eq 8\n'
            '          for f in "${files[@]}"; do\n'
        )
        self.run_guard_with_message(
            ci_text().replace(
                pair,
                '          test "${#files[@]}" -eq 8\n'
                '          files=("${files[@]:0:7}")\n'
                '          for f in "${files[@]}"; do\n',
                1,
            ),
            "the SBOM cosign loop must assign files once, test the count, and "
            "iterate that list",
        )

    def test_a_release_without_the_per_asset_signature_check_is_rejected(self):
        text = ci_text()
        start = text.index('          for asset in "${assets[@]}"; do\n')
        end = text.index("          done\n", start) + len("          done\n")
        self.run_guard_with_message(
            text[:start] + text[end:],
            "release does not test that every published asset has a signature",
        )

    def test_a_record_step_before_the_mcpb_checksums_append_is_rejected(self):
        text = ci_text()
        start, end = self.block(
            text, guard.SBOM_CHECKSUM_STEP, "Record candidate digests"
        )
        record = text[start:end]
        without = text[:start] + text[end:]
        anchor = "      - name: Build and verify MCPB bundles\n"
        self.assertIn(anchor, without)
        self.run_guard_with_message(
            without.replace(anchor, record + anchor, 1),
            "must run after 'Build and verify MCPB bundles', which appends to the "
            "release checksums",
        )

    def test_a_bare_empty_array_expansion_is_rejected(self):
        self.run_guard_with_message(
            ci_text().replace(
                '            "${args[@]+"${args[@]}"}"\n',
                '            "${args[@]}"\n',
                1,
            ),
            "expands the possibly empty array 'args' with the bare form",
        )

    def test_a_bare_empty_array_expansion_of_the_helper_flag_is_rejected(self):
        self.run_guard_with_message(
            ci_text().replace(
                '              --output "$bundle" "${helper_flag[@]+"${helper_flag[@]}"}"\n',
                '              --output "$bundle" "${helper_flag[@]}"\n',
                1,
            ),
            "expands the possibly empty array 'helper_flag' with the bare form",
        )


class ReleaseRerunTests(unittest.TestCase):
    """A second run of the release job reads the release before it creates one.

    The guard tests mutate the real workflow and require a named message. The
    run tests execute the real step text with bash, a fake gh, and a fake dist
    directory, so the logic is proved by its effect and not by its text.
    """

    TAG = fixtures.TAG
    STATE_CALL = (
        "          state=$(python3 scripts/verify_release_candidates.py release-state \\\n"
        '            --repo "$GITHUB_REPOSITORY" --tag "$tag" "${assets[@]}")\n'
    )
    SKIP_BRANCH = (
        '          if [ "$state" = skip ]; then\n'
        '            echo "Release $tag holds the candidate assets. The job skips the create."\n'
        "            exit 0\n"
        "          fi\n"
    )
    GATE = '          test "$state" = create\n'
    CREATE = '          gh release create "$GITHUB_REF_NAME" \\\n'
    TAIL_MESSAGE = "must end with the asset signature loop"

    def run_guard_with_message(self, mutated, fragment):
        self.assertNotEqual(mutated, ci_text(), "the mutation target is gone")
        with mutated_tree(mutated, "ci.yml") as root:
            output = io.StringIO()
            with contextlib.redirect_stderr(output):
                status = guard.main([root])
        self.assertEqual(status, 1, output.getvalue())
        self.assertIn(fragment, output.getvalue())

    def cut(self, piece):
        text = ci_text()
        self.assertIn(piece, text)
        return text.replace(piece, "", 1)

    # guard: the state read and its three branches
    def test_the_unmutated_tree_passes(self):
        with mutated_tree(ci_text(), "ci.yml") as root:
            with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(guard.main([root]), 0)

    def test_a_release_without_the_state_read_is_rejected(self):
        self.run_guard_with_message(self.cut(self.STATE_CALL), self.TAIL_MESSAGE)

    def test_a_state_read_that_turns_an_error_into_a_create_is_rejected(self):
        mutated = ci_text().replace(
            '"${assets[@]}")\n          if [ "$state" = skip ]',
            '"${assets[@]}" || echo create)\n          if [ "$state" = skip ]',
            1,
        )
        self.run_guard_with_message(mutated, self.TAIL_MESSAGE)

    def test_a_state_read_of_a_partial_asset_list_is_rejected(self):
        self.run_guard_with_message(
            ci_text().replace('--tag "$tag" "${assets[@]}")', '--tag "$tag" "${assets[0]}")', 1),
            self.TAIL_MESSAGE,
        )

    def test_a_release_that_never_skips_is_rejected(self):
        self.run_guard_with_message(self.cut(self.SKIP_BRANCH), self.TAIL_MESSAGE)

    def test_a_skip_branch_that_does_not_leave_the_step_is_rejected(self):
        self.run_guard_with_message(
            ci_text().replace("            exit 0\n          fi\n", "            true\n          fi\n", 1),
            self.TAIL_MESSAGE,
        )

    def test_a_create_without_the_create_gate_is_rejected(self):
        self.run_guard_with_message(self.cut(self.GATE), self.TAIL_MESSAGE)

    def test_a_state_read_after_the_create_is_rejected(self):
        block = self.STATE_CALL + self.SKIP_BRANCH + self.GATE
        moved = self.cut(block)
        end = moved.index("\n\n      - name: Dispatch Registry publication")
        self.run_guard_with_message(
            moved[:end] + "\n" + block.rstrip("\n") + moved[end:], self.TAIL_MESSAGE
        )

    # guard: no Go cache in the release jobs
    def drop_cache(self, job_marker):
        text = ci_text()
        start = text.index(job_marker)
        line = "          cache: false\n"
        index = text.index(line, start)
        comment = (
            "          # A release job restores no module or build cache that an earlier\n"
            "          # run wrote. Go verifies each module, and the build starts clean.\n"
        )
        self.assertTrue(text[:index].endswith(comment))
        return text[: index - len(comment)] + text[index + len(line) :]

    def test_the_release_build_with_a_go_cache_is_rejected(self):
        self.run_guard_with_message(
            self.drop_cache("\n  release-build:\n"),
            "job 'release-build' step 'Setup Go' must set cache: false",
        )

    def test_the_sbom_job_with_a_go_cache_is_rejected(self):
        self.run_guard_with_message(
            self.drop_cache("\n  sbom:\n"),
            "job 'sbom' step 'Setup Go' must set cache: false",
        )

    def test_the_release_job_with_a_go_cache_is_rejected(self):
        self.run_guard_with_message(
            self.drop_cache("\n  release:\n"),
            "job 'release' step 'Setup Go for pinned cosign' must set cache: false",
        )

    def test_a_cache_set_to_true_is_rejected(self):
        text = ci_text()
        start = text.index("\n  release:\n")
        line = "          cache: false\n"
        index = text.index(line, start)
        mutated = text[:index] + "          cache: true\n" + text[index + len(line) :]
        self.run_guard_with_message(mutated, "must set cache: false")

    def test_a_new_setup_go_step_without_the_setting_is_rejected(self):
        workflow = load_real()
        workflow["jobs"]["sbom"]["steps"].append(
            {
                "name": "Second Go",
                "uses": "actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5",
                "with": {"go-version": "1.27.5"},
            }
        )
        errors = []
        guard.check_release_go_cache("ci.yml", workflow, errors)
        self.assertTrue(any("step 'Second Go' must set cache: false" in e for e in errors), errors)

    def test_a_release_job_without_any_setup_go_step_is_rejected(self):
        workflow = load_real()
        job = workflow["jobs"]["sbom"]
        job["steps"] = [
            s for s in job["steps"] if not str(s.get("uses", "")).startswith("actions/setup-go")
        ]
        errors = []
        guard.check_release_go_cache("ci.yml", workflow, errors)
        self.assertTrue(any("job 'sbom' has no actions/setup-go step" in e for e in errors), errors)

    def test_the_real_workflow_sets_no_cache_in_the_three_jobs(self):
        errors = []
        guard.check_release_go_cache("ci.yml", load_real(), errors)
        self.assertEqual(errors, [])

    # run: the real step text against a fake gh
    def step_text(self, name):
        step = guard.step_by_name(load_real()["jobs"]["release"], "ci.yml", name)
        return step["run"]

    def run_job(self, fake, create_text=None, mutate_dist=None):
        """Run the create step, then the dispatch step if the create step passes."""
        with tempfile.TemporaryDirectory() as temporary:
            work = Path(temporary)
            (work / "scripts").symlink_to(ROOT / "scripts")
            paths = fixtures.write_dist(work / "dist", self.TAG)
            if mutate_dist:
                mutate_dist(paths)
            runner = work / "runner"
            runner.mkdir()
            (runner / "release-notes.md").write_text(
                "[Documentation for this release]"
                f"(https://github.com/ThomasCrouzet/icloud-mcp/tree/{self.TAG}/docs)\n",
                encoding="utf-8",
            )
            env = fake.env(
                GITHUB_REF_NAME=self.TAG, RUNNER_TEMP=str(runner), GH_TOKEN="fake",
                GITHUB_SHA="0" * 40,
            )
            create = create_text or self.step_text(guard.RELEASE_CREATE_STEP)
            first = subprocess.run(
                ["bash", "-e", "-c", create], cwd=work, env=env,
                capture_output=True, text=True, timeout=120,
            )
            second = None
            if first.returncode == 0:
                second = subprocess.run(
                    ["bash", "-e", "-c", self.step_text("Dispatch Registry publication")],
                    cwd=work, env=env, capture_output=True, text=True, timeout=120,
                )
            return first, second

    def fake(self, **kwargs):
        fake = fixtures.FakeGh(**kwargs)
        self.addCleanup(fake.cleanup)
        return fake

    def creates(self, fake):
        return [call for call in fake.calls() if call[:2] == ["release", "create"]]

    def dispatches(self, fake):
        return [call for call in fake.calls() if call[:2] == ["workflow", "run"]]

    def existing(self, mutate=None, draft=False):
        with tempfile.TemporaryDirectory() as temporary:
            paths = fixtures.write_dist(Path(temporary), self.TAG)
            release = fixtures.release_for(paths, self.TAG, draft=draft)
        if mutate:
            mutate(release)
        return release

    def test_a_first_run_creates_the_release_and_dispatches(self):
        fake = self.fake(releases=[])
        first, second = self.run_job(fake)
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertEqual(second.returncode, 0, second.stderr)
        creates = self.creates(fake)
        self.assertEqual(len(creates), 1)
        self.assertEqual(len([a for a in creates[0] if a.startswith("dist/")]), 24)
        self.assertEqual(len(self.dispatches(fake)), 1)

    def test_a_second_run_with_equal_assets_skips_the_create_and_dispatches(self):
        fake = self.fake(releases=[self.existing()])
        first, second = self.run_job(fake)
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertIn("skips the create", first.stdout)
        self.assertEqual(self.creates(fake), [])
        self.assertIsNotNone(second)
        self.assertEqual(second.returncode, 0, second.stderr)
        self.assertEqual(len(self.dispatches(fake)), 1)

    def test_a_second_run_with_one_different_asset_stops_before_any_upload(self):
        def change(release):
            for asset in release["assets"]:
                if asset["name"].endswith("-linux-arm64.mcpb"):
                    asset["digest"] = "sha256:" + "f" * 64

        fake = self.fake(releases=[self.existing(change)])
        first, second = self.run_job(fake)
        self.assertNotEqual(first.returncode, 0)
        self.assertIn("linux-arm64.mcpb", first.stderr)
        self.assertIn("before any upload", first.stderr)
        self.assertEqual(self.creates(fake), [])
        self.assertIsNone(second)
        self.assertEqual(self.dispatches(fake), [])

    def test_a_draft_left_by_a_failed_upload_stops_the_job(self):
        fake = self.fake(releases=[self.existing(draft=True)])
        first, second = self.run_job(fake)
        self.assertNotEqual(first.returncode, 0)
        self.assertIn("draft", first.stderr)
        self.assertEqual(self.creates(fake), [])
        self.assertIsNone(second)

    def test_an_api_error_stops_the_job_and_never_creates(self):
        fake = self.fake(mode="error")
        first, second = self.run_job(fake)
        self.assertNotEqual(first.returncode, 0)
        self.assertIn("could not read the releases", first.stderr)
        self.assertEqual(self.creates(fake), [])
        self.assertIsNone(second)

    def test_a_changed_candidate_file_stops_the_job(self):
        def change(paths):
            target = [p for p in paths if p.name.endswith("-sbom.cdx.json")][0]
            target.write_bytes(b"another SBOM")

        fake = self.fake(releases=[self.existing()])
        first, _ = self.run_job(fake, mutate_dist=change)
        self.assertNotEqual(first.returncode, 0)
        self.assertIn("sbom.cdx.json", first.stderr)
        self.assertEqual(self.creates(fake), [])

    def test_a_step_that_swallows_the_error_would_create_on_an_api_error(self):
        # The guard rejects this text. The run shows what the rejected text
        # does: the job creates a release after a failed read.
        text = self.step_text(guard.RELEASE_CREATE_STEP)
        swallowed = text.replace(
            '"${assets[@]}")\nif [ "$state" = skip ]', '"${assets[@]}" || echo create)\nif [ "$state" = skip ]', 1
        )
        self.assertNotEqual(swallowed, text)
        fake = self.fake(mode="error")
        first, _ = self.run_job(fake, create_text=swallowed)
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertEqual(len(self.creates(fake)), 1)


class TapRenderTests(unittest.TestCase):
    """Run the real tap steps with bash against fake downloaded files."""

    TAG = "v9.9.9"
    SUMS = {
        "darwin-arm64": "a" * 64,
        "linux-amd64": "b" * 64,
        "linux-arm64": "c" * 64,
    }

    def step(self, name):
        job = load_real()["jobs"][guard.TAP_JOB]
        return guard.step_by_name(job, "ci.yml", name)["run"]

    def render(self, sums=None, checksum_lines=None):
        sums = self.SUMS if sums is None else sums
        with tempfile.TemporaryDirectory() as temporary:
            work = Path(temporary)
            (work / ".github" / "homebrew").mkdir(parents=True)
            shutil.copy(ROOT / guard.CASK_TEMPLATE, work / guard.CASK_TEMPLATE)
            (work / "downloaded").mkdir()
            lines = checksum_lines
            if lines is None:
                lines = [f"{sha}  icloud-mcp-{self.TAG}-{target}.tar.gz" for target, sha in sums.items()]
            (work / "downloaded" / "archive.sha256").write_text("\n".join(lines) + "\n", encoding="utf-8")
            result = subprocess.run(
                ["bash", "-c", self.step("Render the cask")],
                cwd=work, capture_output=True, text=True, timeout=60,
                env={**os.environ, "SOURCE_TAG": self.TAG},
            )
            cask = work / "tap-out" / "Casks" / "icloud-mcp.rb"
            return result, cask.read_text(encoding="utf-8") if cask.exists() else None

    def test_the_render_fills_the_three_archives(self):
        result, cask = self.render()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('version "9.9.9"', cask)
        for target, sha in self.SUMS.items():
            self.assertEqual(cask.count(f'sha256 "{sha}"'), 1, target)
        self.assertNotRegex(cask, r"@[A-Z0-9_]+@")

    def test_the_render_stops_when_one_checksum_is_missing(self):
        sums = dict(self.SUMS)
        del sums["linux-arm64"]
        result, _ = self.render(sums=sums)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Invalid checksum for linux-arm64", result.stderr)

    def test_the_render_stops_on_a_short_checksum(self):
        result, _ = self.render(sums={**self.SUMS, "linux-amd64": "b" * 63})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("linux-amd64", result.stderr)

    def test_the_render_does_not_mix_up_the_archives(self):
        # One checksum for two archives would give a cask that fails on one CPU.
        result, cask = self.render(sums={**self.SUMS, "linux-arm64": "b" * 64})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(cask.count('sha256 "' + "b" * 64 + '"'), 2)

    def test_the_download_step_stops_when_the_checksums_file_misses_an_archive(self):
        with tempfile.TemporaryDirectory() as temporary:
            work = Path(temporary)
            bin_dir = work / "bin"
            bin_dir.mkdir()
            gh = bin_dir / "gh"
            gh.write_text(
                "#!/bin/bash\nset -e\nmkdir -p downloaded\n"
                f"printf '%s\\n' '{'a' * 64}  icloud-mcp-{self.TAG}-darwin-arm64.tar.gz' "
                f"'{'b' * 64}  icloud-mcp-{self.TAG}-linux-amd64.tar.gz' "
                f"> downloaded/icloud-mcp-{self.TAG}-checksums.txt\n",
                encoding="utf-8",
            )
            gh.chmod(0o755)
            result = subprocess.run(
                ["bash", "-c", self.step("Download the published archives and the checksums")],
                cwd=work, capture_output=True, text=True, timeout=60,
                env={**os.environ, "PATH": f"{bin_dir}:{os.environ['PATH']}", "SOURCE_TAG": self.TAG,
                     "GH_TOKEN": "fake", "GH_REPO": "o/r"},
            )
        self.assertNotEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
