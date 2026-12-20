#!/usr/bin/env python3
"""Classify the changed paths of a CI run, so a documentation-only pull
request can skip the heavy steps.

Usage, from the repository root:

    python3 scripts/ci_paths.py --event EVENT [--base SHA --head SHA] [--output FILE]

The command writes two lines in the GITHUB_OUTPUT format to FILE, or to
standard output:

    heavy=true|false   run lint, race tests, protocol evidence, vulnerability
                       check, and builds
    helper=true|false  run the macOS helper job

Rules:

- Only a pull_request event can skip a step. A push, a tag, a manual dispatch,
  and every other event run everything.
- A path is documentation only under docs/ or site/, or as a Markdown file at
  the repository root. Any other path runs everything. A workflow, a script,
  a Go file, go.mod, go.sum, the Makefile, and the Dockerfile are never
  documentation.
- A documentation path that a Go file names runs everything, because a Go
  test reads it. The command finds these names in the string literals of the
  tracked Go files: a file name with an extension (for example "setup.md")
  and a filepath.Join(..., "<dir>", "*.md") glob. A Markdown glob in another
  form, or a literal that names the docs or site directory, makes every
  documentation path run everything.
- The helper job runs when a path under helper/, internal/reminders/,
  internal/machelper/, internal/helperclient/, or .github/ changed, or when a
  helper script under scripts/ changed.
- When the command cannot list the changed paths, or the list is empty, both
  values are true. When in doubt, the heavy steps run.

The command uses no network and no third-party module.
"""

import argparse
import posixpath
import re
import subprocess
import sys

TRUE = "true"
FALSE = "false"
DOC_DIRS = ("docs/", "site/")
DOC_DIR_NAMES = ("docs", "site")
# Paths that are never documentation, also under docs/ or site/.
CODE_SUFFIXES = (".go", ".py", ".sh", ".mod", ".sum")
CODE_NAMES = ("Makefile", "Dockerfile", "go.mod", "go.sum")
HELPER_PREFIXES = (
    "helper/",
    "internal/reminders/",
    "internal/machelper/",
    "internal/helperclient/",
    ".github/",
)
HELPER_SCRIPT = re.compile(r"^scripts/[^/]*helper[^/]*$")
GO_STRING = re.compile(r'"((?:[^"\\\n]|\\.)*)"|`([^`]*)`')
JOIN_GLOB = re.compile(r'filepath\.Join\(([^()]*?)"([^"/]+)"\s*,\s*"\*\.md"\s*\)')


def go_references(sources):
    """Return the file names and glob directories that Go sources name.

    ``sources`` is an iterable of Go source texts. The result is a tuple
    (names, glob_dirs, any_glob). ``names`` holds each base name with an
    extension that a string literal names. ``glob_dirs`` holds each directory
    name of a filepath.Join(..., "<dir>", "*.md") call. ``any_glob`` is true
    when another literal holds a Markdown glob or names a documentation
    directory, because the command cannot tell which files that code reads.
    """
    names = set()
    glob_dirs = set()
    any_glob = False
    for text in sources:
        glob_dirs.update(match.group(2) for match in JOIN_GLOB.finditer(text))
        for match in GO_STRING.finditer(JOIN_GLOB.sub("", text)):
            literal = match.group(1) if match.group(1) is not None else match.group(2)
            literal = literal.strip()
            if "*" in literal and ".md" in literal:
                any_glob = True
                continue
            base = posixpath.basename(literal.rstrip("/"))
            if base in DOC_DIR_NAMES:
                any_glob = True
            elif "." in base.strip(".") and " " not in base:
                names.add(base)
    return names, glob_dirs, any_glob


def is_documentation(path, references):
    names, glob_dirs, any_glob = references
    base = posixpath.basename(path)
    if base in CODE_NAMES or path.endswith(CODE_SUFFIXES):
        return False
    if path.startswith(DOC_DIRS):
        pass
    elif "/" in path or not path.endswith(".md"):
        return False
    if base in names:
        return False
    if path.endswith(".md"):
        if any_glob:
            return False
        if posixpath.basename(posixpath.dirname(path)) in glob_dirs:
            return False
    return True


def touches_helper(path):
    return path.startswith(HELPER_PREFIXES) or bool(HELPER_SCRIPT.match(path))


def classify(event, paths, references):
    """Return {"heavy": "true"|"false", "helper": "true"|"false"}."""
    if event != "pull_request" or paths is None or not paths:
        return {"heavy": TRUE, "helper": TRUE}
    heavy = any(not is_documentation(path, references) for path in paths)
    helper = any(touches_helper(path) for path in paths)
    return {"heavy": TRUE if heavy else FALSE, "helper": TRUE if helper else FALSE}


def git(*arguments):
    completed = subprocess.run(
        ["git", *arguments], capture_output=True, check=False, timeout=120
    )
    if completed.returncode != 0:
        return None
    return completed.stdout.decode("utf-8", "surrogateescape")


def changed_paths(base, head):
    """Return the paths that differ between the merge base and head, or None."""
    if not base or not head:
        return None
    output = git("diff", "--no-renames", "--name-only", "-z", f"{base}...{head}", "--")
    if output is None:
        return None
    return [path for path in output.split("\0") if path]


def tracked_go_sources():
    """Return the texts of the tracked Go files, or None."""
    output = git("ls-files", "-z", "--", "*.go")
    if output is None:
        return None
    texts = []
    for path in output.split("\0"):
        if not path:
            continue
        try:
            with open(path, encoding="utf-8", errors="surrogateescape") as handle:
                texts.append(handle.read())
        except OSError:
            return None
    return texts


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--event", required=True)
    parser.add_argument("--base", default="")
    parser.add_argument("--head", default="")
    parser.add_argument("--output", default="")
    arguments = parser.parse_args(argv)

    paths = None
    references = (set(), set(), True)
    if arguments.event == "pull_request":
        paths = changed_paths(arguments.base, arguments.head)
        sources = tracked_go_sources()
        if sources is None:
            paths = None
        else:
            references = go_references(sources)
    result = classify(arguments.event, paths, references)

    if paths is None:
        print(f"ci_paths: event {arguments.event!r}: run everything", file=sys.stderr)
    else:
        for path in paths:
            kind = "documentation" if is_documentation(path, references) else "full run"
            print(f"ci_paths: {kind}: {path}", file=sys.stderr)
    lines = "".join(f"{key}={value}\n" for key, value in sorted(result.items()))
    if arguments.output:
        with open(arguments.output, "a", encoding="utf-8") as handle:
            handle.write(lines)
    else:
        sys.stdout.write(lines)
    return 0


if __name__ == "__main__":
    sys.exit(main())
