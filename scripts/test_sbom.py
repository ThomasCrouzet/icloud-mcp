#!/usr/bin/env python3
"""Tests for scripts/sbom.py. Run from the repository root:

    python3 -m unittest scripts/test_sbom.py

The tests use a stub tool that answers `version` and writes a fixed CycloneDX
document. They never download the real tool and never use the network.
"""

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import sbom  # noqa: E402
import check_release_workflow as guard  # noqa: E402

ROOT = Path(__file__).resolve().parents[1]

GO_MOD = """module example.com/sample

go 1.26.0

require (
\texample.com/alpha v1.2.3
\texample.com/beta v0.4.0
)

require (
\texample.com/indirect v2.0.0 // indirect
)
"""

STUB = """#!/usr/bin/env bash
set -eu
printf '%s\\n' "$*" >> "{calls}"
case "${{1:-}}" in
  version)
    printf 'Version:\\t{version}\\n'
    printf 'ModuleSum:\\t{module_sum}\\n'
    printf 'GoVersion:\\tgo1.27.5\\n'
    ;;
  mod)
    shift
    out=
    while [ "$#" -gt 0 ]; do
      case "$1" in
        -output)
          out="$2"
          shift 2
          ;;
        *)
          shift
          ;;
      esac
    done
    test -n "$out"
    cp "{fixture}" "$out"
    ;;
  *)
    exit 64
    ;;
esac
"""


def document(requirements, version=None, bom_format="CycloneDX", module="example.com/sample"):
    components = [
        {
            "type": "library",
            "bom-ref": f"pkg:golang/{name}@{release}?type=module",
            "name": name,
            "version": release,
            "scope": "required",
            "purl": f"pkg:golang/{name}@{release}",
        }
        for name, release in requirements.items()
    ]
    component = {"type": "application", "name": module, "purl": f"pkg:golang/{module}"}
    component["bom-ref"] = f"pkg:golang/{module}?type=module"
    if version is not None:
        component["version"] = version
    return {
        "bomFormat": bom_format,
        "specVersion": "1.6",
        "version": 1,
        "metadata": {
            "tools": [{"vendor": "CycloneDX", "name": "cyclonedx-gomod", "version": "v1.12.0"}],
            "component": component,
        },
        "components": components,
        "dependencies": [
            {
                "ref": component["bom-ref"],
                "dependsOn": [entry["bom-ref"] for entry in components],
            }
        ],
    }


class SbomTestCase(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        (self.root / "go.mod").write_text(GO_MOD, encoding="utf-8")
        self.module, self.requirements = sbom.read_go_mod(self.root)
        self.calls = self.root / "calls.txt"
        self.fixture = self.root / "fixture.json"
        self.output = self.root / "out" / "sbom.json"
        self.output.parent.mkdir()

    def stub(self, payload=None, version=None, module_sum=None):
        payload = payload if payload is not None else document(self.requirements)
        self.fixture.write_text(json.dumps(payload, indent=2) + "\n", encoding="utf-8")
        script = self.root / "cyclonedx-gomod"
        script.write_text(
            STUB.format(
                calls=self.calls,
                fixture=self.fixture,
                version=version if version is not None else sbom.PINNED_TOOL_VERSION,
                module_sum=module_sum if module_sum is not None else sbom.PINNED_TOOL_MODULE_SUM,
            ),
            encoding="utf-8",
        )
        script.chmod(0o755)
        return script


class ReadGoModTests(SbomTestCase):
    def test_reads_the_module_and_the_direct_requirements(self):
        self.assertEqual(self.module, "example.com/sample")
        self.assertEqual(
            self.requirements, {"example.com/alpha": "v1.2.3", "example.com/beta": "v0.4.0"}
        )

    def test_ignores_indirect_requirements(self):
        self.assertNotIn("example.com/indirect", self.requirements)

    def test_the_real_module_has_thirteen_direct_requirements(self):
        module, requirements = sbom.read_go_mod(ROOT)
        self.assertEqual(module, "github.com/ThomasCrouzet/icloud-mcp")
        self.assertEqual(len(requirements), 13)

    def test_a_tree_without_go_mod_is_rejected(self):
        with self.assertRaises(sbom.SbomError):
            sbom.read_go_mod(self.root / "absent")


class BuildTests(SbomTestCase):
    def test_build_stamps_the_release_version_and_validates(self):
        tool = self.stub()
        sbom.build(tool, "v9.9.9", self.output, self.root)
        payload = json.loads(self.output.read_text(encoding="utf-8"))
        self.assertEqual(payload["metadata"]["component"]["version"], "9.9.9")
        self.assertEqual(payload["bomFormat"], "CycloneDX")
        names = {component["name"] for component in payload["components"]}
        self.assertEqual(names, set(self.requirements))
        arguments = self.calls.read_text(encoding="utf-8")
        self.assertIn("mod -json", arguments)
        for flag in ("-noserial", "-notimestamp", "-short-purls"):
            self.assertIn(flag, arguments)

    def test_build_refuses_an_existing_output(self):
        tool = self.stub()
        self.output.write_text("{}\n", encoding="utf-8")
        with self.assertRaises(sbom.SbomError):
            sbom.build(tool, "v9.9.9", self.output, self.root)
        self.assertEqual(self.output.read_text(encoding="utf-8"), "{}\n")

    def test_a_tool_with_another_version_is_rejected(self):
        tool = self.stub(version="v1.11.0")
        with self.assertRaises(sbom.SbomError) as caught:
            sbom.build(tool, "v9.9.9", self.output, self.root)
        self.assertIn(sbom.PINNED_TOOL_VERSION, str(caught.exception))
        self.assertFalse(self.output.exists())

    def test_a_tool_with_another_module_checksum_is_rejected(self):
        tool = self.stub(module_sum="h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
        with self.assertRaises(sbom.SbomError) as caught:
            sbom.build(tool, "v9.9.9", self.output, self.root)
        self.assertIn("checksum", str(caught.exception))
        self.assertFalse(self.output.exists())

    def test_a_document_without_a_direct_requirement_is_rejected(self):
        payload = document(self.requirements)
        payload["components"] = [
            component
            for component in payload["components"]
            if component["name"] != "example.com/alpha"
        ]
        tool = self.stub(payload=payload)
        with self.assertRaises(sbom.SbomError) as caught:
            sbom.build(tool, "v9.9.9", self.output, self.root)
        self.assertIn("example.com/alpha", str(caught.exception))

    def test_a_document_that_is_not_cyclonedx_is_rejected(self):
        tool = self.stub(payload=document(self.requirements, bom_format="SPDX"))
        with self.assertRaises(sbom.SbomError) as caught:
            sbom.build(tool, "v9.9.9", self.output, self.root)
        self.assertIn("CycloneDX", str(caught.exception))

    def test_a_document_for_another_module_is_rejected(self):
        tool = self.stub(payload=document(self.requirements, module="example.com/other"))
        with self.assertRaises(sbom.SbomError) as caught:
            sbom.build(tool, "v9.9.9", self.output, self.root)
        self.assertIn("example.com/sample", str(caught.exception))

    def test_the_tool_flags_keep_the_document_reproducible(self):
        self.assertEqual(
            sbom.TOOL_FLAGS,
            ("mod", "-json", "-noserial", "-notimestamp", "-short-purls"),
        )

    def test_the_command_line_builds_a_valid_document(self):
        tool = self.stub()
        completed = subprocess.run(
            [
                sys.executable,
                str(ROOT / "scripts" / "sbom.py"),
                "build",
                "--tool",
                str(tool),
                "--version",
                "v9.9.9",
                "--output",
                str(self.output),
                "--root",
                str(self.root),
            ],
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("9.9.9", completed.stdout)
        self.assertTrue(self.output.is_file())


class PinTests(unittest.TestCase):
    """The SBOM tool pin exists in four places and must not drift.

    scripts/sbom.py refuses a wrong binary at run time, so a drift between the
    workflow and the builder fails the release loudly. A drift between the
    guard and the builder was invisible, because nothing compared them.
    """

    def test_the_guard_shares_the_tool_identity_with_the_builder(self):
        self.assertEqual(guard.SBOM_TOOL_MODULE, sbom.SBOM_TOOL_MODULE)
        self.assertEqual(guard.SBOM_TOOL_VERSION, sbom.PINNED_TOOL_VERSION)
        self.assertEqual(guard.SBOM_TOOL_MODULE_SUM, sbom.PINNED_TOOL_MODULE_SUM)

    def test_the_workflow_install_and_module_checksum_carry_the_same_pin(self):
        text = (ROOT / ".github" / "workflows" / "ci.yml").read_text(encoding="utf-8")
        install = f"go install {sbom.SBOM_TOOL_MODULE}@{sbom.PINNED_TOOL_VERSION}\n"
        self.assertIn(install, text)
        module = sbom.SBOM_TOOL_MODULE.split("/cmd/", 1)[0]
        expected = (
            "\\tmod\\t"
            + module
            + "\\t"
            + sbom.PINNED_TOOL_VERSION
            + "\\t"
            + sbom.PINNED_TOOL_MODULE_SUM
        )
        self.assertIn(expected, text)


if __name__ == "__main__":
    unittest.main()
