#!/usr/bin/env python3
"""Reject tight upper bounds on elapsed wall time in Go tests.

A race run on a shared CI runner slows a test path by 2 to 10 times. A test
that fails when some step takes longer than a short wall-clock bound is then
flaky. This check finds each upper bound on elapsed time in a `_test.go` file
and fails when the bound is below 2 seconds. Use an ordering check (a channel
or a counter) or an injected clock instead, or a bound of at least 10 times the
nominal duration. Lower bounds ("took at least X") are not checked.

An elapsed value is `time.Since(...)`, `time.Now().Sub(...)`, or a variable
assigned from one of them or from `t.Sub(...)` where `t` holds `time.Now()`.

Run from the repository root:

    python3 scripts/check_test_timing.py .
"""

import re
import sys
from pathlib import Path

MIN_BOUND_NS = 2_000_000_000
UNITS = {
    "Nanosecond": 1,
    "Microsecond": 1_000,
    "Millisecond": 1_000_000,
    "Second": 1_000_000_000,
    "Minute": 60_000_000_000,
    "Hour": 3_600_000_000_000,
}
DURATION = (
    r"(?:(\d+(?:\.\d+)?)\s*\*\s*)?time\.(Nanosecond|Microsecond|Millisecond|Second|Minute|Hour)\b"
    r"(?:\s*\*\s*(\d+(?:\.\d+)?))?"
)
NOW_VAR = re.compile(r"\b(\w+)\s*:?=\s*time\.Now\(\)\s*$")
ELAPSED_VAR = re.compile(r"\b(\w+)\s*:?=\s*(?:time\.Since\(|time\.Now\(\)\.Sub\(|(\w+)\.Sub\()")
SINCE_CALL = r"time\.Since\([^()]*(?:\([^()]*\))?[^()]*\)"


def duration_ns(count, unit, trailing=None):
    return int(float(count or "1") * float(trailing or "1") * UNITS[unit])


def elapsed_names(text):
    """Return the variables that hold an elapsed wall time in one file."""
    now_vars = set()
    for line in text.splitlines():
        match = NOW_VAR.search(line.strip())
        if match:
            now_vars.add(match.group(1))
    names = set()
    for match in ELAPSED_VAR.finditer(text):
        receiver = match.group(2)
        if receiver is None or receiver in now_vars:
            names.add(match.group(1))
    return names


def upper_bounds(text):
    """Yield (line number, bound in ns, line) for each upper bound on elapsed time."""
    names = elapsed_names(text)
    operand = SINCE_CALL
    if names:
        operand += "|" + "|".join(re.escape(name) for name in sorted(names))
    # elapsed > d, elapsed >= d, d < elapsed, d <= elapsed
    forward = re.compile(rf"(?:{operand})\s*>=?\s*{DURATION}")
    reverse = re.compile(rf"{DURATION}\s*<=?\s*(?:{operand})(?!\w)")
    for number, line in enumerate(text.splitlines(), 1):
        code = line.split("//", 1)[0]
        for pattern in (forward, reverse):
            for match in pattern.finditer(code):
                start = match.start()
                if pattern is forward and start > 0 and (code[start - 1].isalnum() or code[start - 1] == "_"):
                    continue
                yield number, duration_ns(match.group(1), match.group(2), match.group(3)), line.strip()


def violations(root):
    found = []
    for path in sorted(Path(root).rglob("*_test.go")):
        if any(part.startswith(".") for part in path.relative_to(root).parts):
            continue
        text = path.read_text(encoding="utf-8")
        for number, bound, line in upper_bounds(text):
            if bound < MIN_BOUND_NS:
                found.append(f"{path.relative_to(root).as_posix()}:{number}: {line}")
    return found


def main(argv):
    root = Path(argv[1] if len(argv) > 1 else ".")
    found = violations(root)
    if found:
        print("Upper bounds on elapsed time below 2 s in tests:", file=sys.stderr)
        for item in found:
            print(f"  {item}", file=sys.stderr)
        print(
            "Use an ordering check or an injected clock, or a bound of at least"
            " 10 times the nominal duration (see docs/testing.md).",
            file=sys.stderr,
        )
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
