#!/usr/bin/env python3
"""Tests for scripts/check_release_workflow.py. Run from the repository root:

    python3 -m unittest scripts/test_check_release_workflow.py

The tests read the real workflows and mutate them in memory, so a check cannot
pass by accident on a synthetic copy. One test writes an injected secret to a
temporary workflow directory and requires the guard to fail.
"""

import contextlib
import re
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_release_workflow as guard  # noqa: E402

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
def mutated_tree(mutated, name, makefile=None, dependabot_config=None):
    """Write every workflow plus the Makefile into a temporary tree.

    ``mutated`` replaces the workflow called ``name``. With ``name`` None the
    workflows stay as they are and ``makefile`` replaces the real Makefile.
    ``dependabot_config`` replaces the real .github/dependabot.yml.
    """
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
        job["steps"] = [step for step in job["steps"] if step.get("name") != "Notarize the darwin binary"]
        errors = self.check(workflow)
        self.assertTrue(any("notarytool" in error for error in errors), errors)

    def test_stapling_is_rejected(self):
        workflow = load_real()
        job = signing_job(workflow)
        job["steps"].insert(-1, {"name": "Staple", "run": "xcrun stapler staple icloud-mcp-darwin-arm64"})
        errors = self.check(workflow)
        self.assertTrue(any("stapled" in error for error in errors), errors)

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

    def test_m1_continue_on_error_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "ci.yml",
                "      - name: Notarize the darwin binary\n",
                "      - name: Notarize the darwin binary\n        continue-on-error: true\n",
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

    def test_n4b_makefile_registry_check_without_the_signed_rule_is_rejected(self):
        self.assertEqual(
            self.run_mutation(
                "Makefile",
                "\tpython3 scripts/check_release.py registry --signed-platform darwin/arm64 \\\n",
                "\tpython3 scripts/check_release.py registry \\\n",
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
        self.assertEqual(text.count(needle), 3)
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


if __name__ == "__main__":
    unittest.main()

