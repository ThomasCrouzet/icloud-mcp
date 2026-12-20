#!/usr/bin/env python3
"""Tests for scripts/ci_paths.py. Run from the repository root:

    python3 -m unittest scripts/test_ci_paths.py

The tests classify sample path lists, read the real Go sources, and run the
command in a temporary Git repository. They use no network.
"""

import os
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ci_paths  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "ci_paths.py"
NO_REFERENCES = (set(), set(), False)
ALL_TRUE = {"heavy": "true", "helper": "true"}


def classify(paths, event="pull_request", references=NO_REFERENCES):
    return ci_paths.classify(event, paths, references)


class EventTests(unittest.TestCase):
    def test_only_a_pull_request_can_skip(self):
        for event in ("push", "workflow_dispatch", "schedule", "merge_group", ""):
            with self.subTest(event=event):
                self.assertEqual(classify(["docs/testing.md"], event=event), ALL_TRUE)

    def test_an_unknown_or_empty_path_list_runs_everything(self):
        self.assertEqual(classify(None), ALL_TRUE)
        self.assertEqual(classify([]), ALL_TRUE)


class DocumentationTests(unittest.TestCase):
    def test_documentation_only_skips_the_heavy_steps(self):
        paths = [
            "docs/testing.md",
            "docs/adr/0001-example.md",
            "docs/images/flow.png",
            "site/src/content/docs/index.mdx",
            "site/astro.config.mjs",
            "site/package.json",
            "site/package-lock.json",
            "CONTRIBUTING.md",
            "SECURITY.md",
        ]
        self.assertEqual(classify(paths), {"heavy": "false", "helper": "false"})

    def test_code_is_never_documentation(self):
        for path in (
            ".github/workflows/ci.yml",
            ".github/dependabot.yml",
            "scripts/check_docs.py",
            "scripts/ci_paths.py",
            "scripts/README.md",
            "internal/icloud/client.go",
            "cmd/icloud-mcp/main.go",
            "go.mod",
            "go.sum",
            "Makefile",
            "Dockerfile",
            "docs/example.go",
            "docs/tool.py",
            "docs/run.sh",
            "internal/mcptools/README.md",
            "skills/icloud-mcp/SKILL.md",
            "server.json",
            ".env.example",
            "LICENSE",
        ):
            with self.subTest(path=path):
                result = classify(["docs/testing.md", path])
                self.assertEqual(result["heavy"], "true")

    def test_a_document_that_go_names_is_not_documentation_only(self):
        references = ci_paths.go_references(
            ['data, err := os.ReadFile("../../docs/setup.md")\n']
        )
        self.assertEqual(classify(["docs/setup.md"], references=references)["heavy"], "true")
        self.assertEqual(classify(["docs/testing.md"], references=references)["heavy"], "false")

    def test_a_joined_markdown_glob_covers_its_directory(self):
        source = 'filepath.Glob(filepath.Join("..", "..", "docs", "quickstart", "*.md"))\n'
        references = ci_paths.go_references([source])
        self.assertEqual(references[1], {"quickstart"})
        self.assertFalse(references[2])
        self.assertEqual(
            classify(["docs/quickstart/host.md"], references=references)["heavy"], "true"
        )
        self.assertEqual(classify(["docs/testing.md"], references=references)["heavy"], "false")

    def test_another_markdown_glob_runs_everything(self):
        references = ci_paths.go_references(['matches, _ := filepath.Glob("docs/*.md")\n'])
        self.assertTrue(references[2])
        self.assertEqual(classify(["docs/testing.md"], references=references)["heavy"], "true")

    def test_a_go_literal_that_names_a_documentation_directory_runs_everything(self):
        for literal in ('"docs"', '"../../docs/"', "`site`"):
            with self.subTest(literal=literal):
                references = ci_paths.go_references([f"os.ReadDir({literal})\n"])
                self.assertTrue(references[2])
                self.assertEqual(
                    classify(["docs/testing.md"], references=references)["heavy"], "true"
                )

    def test_other_star_literals_do_not_disable_the_filter(self):
        source = 'req.Header.Set("If-None-Match", "*")\nallow := "*"\n'
        self.assertFalse(ci_paths.go_references([source])[2])

    def test_real_go_sources_keep_the_documents_they_read_heavy(self):
        # The oracle is independent of the literal parser: a document whose
        # base name occurs in the code of a tracked Go file, outside a line
        # comment, must run everything.
        sources = ci_paths_sources()
        references = ci_paths.go_references(sources)
        joined = re.sub(r"(?m)(^|\s)//.*$", "", "\n".join(sources))
        tracked = git_lines("ls-files", "--", "docs", "site", "*.md")
        checked = 0
        for path in tracked:
            if not path.endswith(".md"):
                continue
            if Path(path).name in joined:
                checked += 1
                with self.subTest(path=path):
                    self.assertFalse(ci_paths.is_documentation(path, references))
        self.assertGreater(checked, 0)
        for path in ("docs/setup.md", "docs/architecture.md", "README.md"):
            with self.subTest(path=path):
                self.assertFalse(ci_paths.is_documentation(path, references))
        quickstart = [path for path in tracked if path.startswith("docs/quickstart/")]
        self.assertTrue(quickstart)
        for path in quickstart:
            with self.subTest(path=path):
                self.assertFalse(ci_paths.is_documentation(path, references))
        # No Go source names docs/testing.md. A literal Markdown glob, for
        # example "../../docs/quickstart/*.md" in
        # internal/mcptools/setup_doc_counts_test.go, sets any_glob: the
        # command cannot tell which files it reads, so every Markdown file
        # under docs/ runs everything.
        names, glob_dirs, any_glob = references
        self.assertNotIn("testing.md", names)
        self.assertEqual(
            ci_paths.is_documentation("docs/testing.md", references), not any_glob
        )
        self.assertTrue(
            ci_paths.is_documentation("docs/testing.md", (names, glob_dirs, False))
        )


class HelperTests(unittest.TestCase):
    def test_helper_paths_run_the_macos_job(self):
        for path in (
            "internal/reminders/client.go",
            "internal/machelper/launcher_darwin.go",
            "internal/helperclient/protocol.go",
            "helper/macos/Sources/Helper/main.swift",
            "scripts/build-macos-helper.sh",
            "scripts/helper_bundle.py",
            ".github/workflows/ci.yml",
        ):
            with self.subTest(path=path):
                self.assertEqual(classify([path])["helper"], "true")

    def test_other_paths_skip_the_macos_job(self):
        for path in ("internal/icloud/client.go", "docs/testing.md", "go.mod", "scripts/check_docs.py"):
            with self.subTest(path=path):
                self.assertEqual(classify([path])["helper"], "false")


def git_lines(*arguments, cwd=ROOT):
    output = subprocess.run(
        ["git", *arguments], cwd=cwd, capture_output=True, text=True, check=True, timeout=60
    ).stdout
    return [line for line in output.splitlines() if line]


def ci_paths_sources():
    return [
        (ROOT / path).read_text(encoding="utf-8", errors="surrogateescape")
        for path in git_lines("ls-files", "--", "*.go")
    ]


class CommandTests(unittest.TestCase):
    """Run the command against a temporary Git repository."""

    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.repo = Path(self.temporary.name)
        self.environment = {
            "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
            "HOME": self.temporary.name,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_AUTHOR_NAME": "Test",
            "GIT_AUTHOR_EMAIL": "test@example.invalid",
            "GIT_COMMITTER_NAME": "Test",
            "GIT_COMMITTER_EMAIL": "test@example.invalid",
        }
        self.git("init", "-q", "-b", "main")
        self.write("internal/x/x_test.go", 'package x\nconst page = "../../docs/setup.md"\n')
        self.write("docs/setup.md", "setup\n")
        self.write("docs/testing.md", "testing\n")
        self.git("add", ".")
        self.git("commit", "-q", "-m", "base")
        self.base = self.git("rev-parse", "HEAD")

    def tearDown(self):
        self.temporary.cleanup()

    def git(self, *arguments):
        return subprocess.run(
            ["git", *arguments],
            cwd=self.repo,
            env=self.environment,
            capture_output=True,
            text=True,
            check=True,
            timeout=60,
        ).stdout.strip()

    def write(self, relative, text):
        path = self.repo / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")

    def commit(self, relative, text):
        self.write(relative, text)
        self.git("add", ".")
        self.git("commit", "-q", "-m", "change")
        return self.git("rev-parse", "HEAD")

    def run_command(self, *arguments):
        output = self.repo / "github_output"
        output.write_text("previous=kept\n", encoding="utf-8")
        completed = subprocess.run(
            [sys.executable, "-I", str(SCRIPT), *arguments, "--output", str(output)],
            cwd=self.repo,
            env=self.environment,
            capture_output=True,
            text=True,
            check=False,
            timeout=60,
        )
        self.assertEqual(completed.returncode, 0, completed.stderr)
        lines = output.read_text(encoding="utf-8").splitlines()
        self.assertEqual(lines[0], "previous=kept")
        return dict(line.split("=", 1) for line in lines[1:])

    def pull_request(self, head):
        return self.run_command("--event", "pull_request", "--base", self.base, "--head", head)

    def test_a_documentation_pull_request_skips(self):
        head = self.commit("docs/testing.md", "changed\n")
        self.assertEqual(self.pull_request(head), {"heavy": "false", "helper": "false"})

    def test_a_document_that_a_go_test_reads_runs_everything(self):
        head = self.commit("docs/setup.md", "changed\n")
        self.assertEqual(self.pull_request(head)["heavy"], "true")

    def test_a_go_change_runs_everything(self):
        head = self.commit("internal/x/x.go", "package x\n")
        self.assertEqual(self.pull_request(head)["heavy"], "true")

    def test_a_deleted_document_that_go_reads_runs_everything(self):
        (self.repo / "docs/setup.md").unlink()
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "delete")
        head = self.git("rev-parse", "HEAD")
        self.assertEqual(self.pull_request(head)["heavy"], "true")

    def test_a_rename_lists_both_paths(self):
        self.git("mv", "docs/setup.md", "docs/moved.md")
        self.git("commit", "-q", "-m", "rename")
        head = self.git("rev-parse", "HEAD")
        self.assertEqual(self.pull_request(head)["heavy"], "true")

    def test_an_unknown_commit_runs_everything(self):
        self.assertEqual(self.pull_request("0" * 40), ALL_TRUE)

    def test_missing_shas_run_everything(self):
        self.assertEqual(self.run_command("--event", "pull_request"), ALL_TRUE)

    def test_a_push_runs_everything(self):
        self.commit("docs/testing.md", "changed\n")
        self.assertEqual(self.run_command("--event", "push"), ALL_TRUE)


class HygieneTests(unittest.TestCase):
    def test_the_documented_rules_name_the_code_files(self):
        doc = ci_paths.__doc__
        for name in ("Makefile", "Dockerfile", "go.mod", "go.sum", "workflow", "script"):
            self.assertIn(name, doc)
        self.assertTrue(re.search(r"Only a pull_request event can skip", doc))


if __name__ == "__main__":
    unittest.main()
