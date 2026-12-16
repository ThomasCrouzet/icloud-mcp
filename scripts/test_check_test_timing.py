#!/usr/bin/env python3
"""Tests for scripts/check_test_timing.py. Run from the repository root:

    python3 -m unittest scripts/test_check_test_timing.py

Fixtures are temporary and local. The tests use no network.
"""

import io
import sys
import tempfile
import unittest
from contextlib import redirect_stderr
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_test_timing  # noqa: E402

TIGHT = """package fixture

func TestTight(t *testing.T) {
	start := time.Now()
	run()
	elapsed := time.Since(start)
	if elapsed > 250*time.Millisecond {
		t.Fatalf("took %v", elapsed)
	}
}
"""


def bounds(text):
    return [bound for _, bound, _ in check_test_timing.upper_bounds(text)]


class UpperBoundTests(unittest.TestCase):
    def test_bound_below_300_ms_is_found(self):
        self.assertEqual(bounds(TIGHT), [250_000_000])

    def test_inline_since_and_reverse_forms_are_found(self):
        text = """
	if time.Since(started) >= time.Second {
	if 100*time.Millisecond < time.Since(started) {
	if d := time.Since(started); d > 1.5*time.Second {
"""
        self.assertEqual(bounds(text), [1_000_000_000, 100_000_000, 1_500_000_000])

    def test_count_after_the_unit_is_read(self):
        text = """
	if time.Since(started) > time.Second*5 {
	if time.Millisecond*1500 < time.Since(started) {
"""
        self.assertEqual(bounds(text), [5_000_000_000, 1_500_000_000])

    def test_sub_of_a_now_variable_is_found(self):
        text = """
	began := time.Now()
	after := time.Now().Sub(began)
	took := stopped.Sub(began)
	stopped := time.Now()
	if after > 900*time.Millisecond {
	if took > 50*time.Millisecond {
"""
        self.assertEqual(bounds(text), [900_000_000, 50_000_000])

    def test_lower_bounds_and_other_durations_are_ignored(self):
        text = """
	elapsed := time.Since(start)
	if elapsed < 850*time.Millisecond {
	if timeout > time.Millisecond {
	span := end.Sub(start)
	if span > time.Minute {
	// if elapsed > 10*time.Millisecond {
"""
        self.assertEqual(bounds(text), [])


class TreeTests(unittest.TestCase):
    def write(self, root, relative, text):
        path = root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")

    def run_check(self, root):
        stderr = io.StringIO()
        with redirect_stderr(stderr):
            code = check_test_timing.main(["check_test_timing.py", str(root)])
        return code, stderr.getvalue()

    def test_tight_bound_in_a_test_file_fails(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self.write(root, "internal/fixture/fixture_test.go", TIGHT)
            code, message = self.run_check(root)
        self.assertEqual(code, 1)
        self.assertIn("internal/fixture/fixture_test.go:7:", message)

    def test_wide_bound_and_production_code_pass(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self.write(root, "internal/fixture/fixture_test.go", TIGHT.replace("250*time.Millisecond", "2*time.Second"))
            self.write(root, "internal/fixture/fixture.go", TIGHT)
            code, message = self.run_check(root)
        self.assertEqual(code, 0, message)

    def test_repository_has_no_tight_bound(self):
        root = Path(__file__).resolve().parent.parent
        self.assertEqual(check_test_timing.violations(root), [])


if __name__ == "__main__":
    unittest.main()
