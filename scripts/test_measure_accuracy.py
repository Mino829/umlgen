"""Offline baseline checks for measure-accuracy.py."""

import contextlib
import io
import json
from pathlib import Path
import runpy
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch


MAIN = runpy.run_path(str(Path(__file__).with_name("measure-accuracy.py")))["main"]
BASELINE = {
    "crashed": False,
    "files_dropped": 1,
    "project_name_misses": 2,
    "package_ambiguous": 3,
    "relations": 100,
}


def measurement(name, **changes):
    return {
        "name": name,
        "language": "go",
        "class_exit": 0,
        "package_exit": 0,
        "parse_failures": {"one.go": "syntax error"},
        "types": 20,
        "relations": 100,
        "unresolved_references": 2,
        "project_name_misses": 2,
        "type_alias_references": 0,
        "package": {"unresolved": 0, "ambiguous": 3},
        "class_seconds": 0,
        "package_seconds": 0,
        **changes,
    }


class AccuracyBaseline(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.baseline = self.root / "baseline.json"
        self.initial = {"one": BASELINE.copy(), "two": BASELINE.copy()}
        self.baseline.write_text(json.dumps(self.initial), encoding="utf-8")
        self.corpus = self.root / "corpus.json"
        projects = [{"name": name, "language": "go"} for name in self.initial]
        self.corpus.write_text(json.dumps({"projects": projects}), encoding="utf-8")
        self.results = {name: measurement(name) for name in self.initial}
        self.stdout = io.StringIO()

    def invoke(self, *options):
        argv = ["measure-accuracy.py", "--binary", str(self.root / "umlgen"),
                "--corpus", str(self.corpus), "--baseline", str(self.baseline),
                "--work-dir", str(self.root), *options]
        with patch.dict(MAIN.__globals__, fetch=lambda *args: self.root,
                        measure=lambda binary, project, checkout, output: self.results[project["name"]]), patch(
            "sys.argv", argv
        ), contextlib.redirect_stdout(self.stdout), contextlib.redirect_stderr(io.StringIO()):
            MAIN()

    def summary(self):
        return (self.root / "results" / "summary.md").read_text(encoding="utf-8")

    def test_reports_all_regressions(self):
        self.results["one"] = measurement(
            "one", class_exit=-9, relations=94, parse_failures={"one.go": "", "two.go": ""},
            project_name_misses=3, package={"ambiguous": 4},
        )
        self.results["two"] = measurement("two", package_exit=2)
        with self.assertRaises(SystemExit) as result:
            self.invoke("--check-baseline")
        self.assertEqual(result.exception.code, 1)
        report = self.summary()
        self.assertEqual(report, self.stdout.getvalue())
        for row in (
            "| one | Abnormal exit | False | True |",
            "| one | Files dropped | 1 | 2 |",
            "| one | Naming project declarations | 2 | 3 |",
            "| one | Package ambiguous | 3 | 4 |",
            "| one | Relations | 100 | 94 |",
            "| two | Abnormal exit | False | True |",
        ):
            self.assertIn(row, report)
        self.assertEqual(json.loads(self.baseline.read_text(encoding="utf-8")), self.initial)

    def test_accepts_exactly_five_percent_drop_and_improvements(self):
        self.results["one"] = measurement("one", class_exit=3, package_exit=3, relations=95)
        self.results["two"] = measurement(
            "two", relations=101, parse_failures={}, project_name_misses=0, package={"ambiguous": 0},
        )
        self.invoke("--check-baseline")
        self.assertIn("## Baseline comparison\n\nNo regressions.", self.summary())

    def test_subset_check_ignores_unselected_measurements(self):
        del self.results["two"]
        self.invoke("--check-baseline", "--project", "one")
        self.assertIn("No regressions.", self.summary())

    def test_update_replaces_only_selected_projects(self):
        self.results["one"] = measurement("one", relations=110, project_name_misses=0)
        self.results["two"] = measurement("two", relations=200, project_name_misses=1)
        self.invoke("--update-baseline", "--project", "one")
        after_one = BASELINE.copy()
        after_one.update(relations=110, project_name_misses=0)
        self.assertEqual(json.loads(self.baseline.read_text(encoding="utf-8")), {"one": after_one, "two": BASELINE})
        self.invoke("--update-baseline")
        after_two = BASELINE.copy()
        after_two.update(relations=200, project_name_misses=1)
        self.assertEqual(json.loads(self.baseline.read_text(encoding="utf-8")), {"one": after_one, "two": after_two})

    def test_update_does_not_record_failed_run(self):
        self.results["one"] = measurement("one", relations=110)
        self.results["two"] = measurement("two", package_exit=2)
        with self.assertRaisesRegex(SystemExit, "umlgen failed on: two"):
            self.invoke("--update-baseline")
        self.assertEqual(json.loads(self.baseline.read_text(encoding="utf-8")), self.initial)

    def test_missing_package_diagnostics_fail_check_and_update(self):
        self.results["one"] = measurement("one", package=None)
        with self.assertRaises(SystemExit) as result:
            self.invoke("--check-baseline")
        self.assertEqual(result.exception.code, 1)
        self.assertIn("| one | Package ambiguous | 3 | unavailable |", self.summary())
        with self.assertRaisesRegex(SystemExit, "Package ambiguous unavailable for: one"):
            self.invoke("--update-baseline")
        self.assertEqual(json.loads(self.baseline.read_text(encoding="utf-8")), self.initial)

    def test_measure_does_not_read_stale_package_diagnostics(self):
        (self.root / "one-package.puml").write_text(
            "Selected-scope diagnostics: unresolved=0; ambiguous=3; syntax failures=0; read failures=0; unsupported=0",
            encoding="utf-8",
        )
        globals_ = MAIN.__globals__
        command_result = SimpleNamespace(returncode=0, stdout="", stderr="")
        project = {"name": "one", "language": "go", "source": ".", "commit": "pinned"}
        with patch.dict(globals_, run=lambda *args: (command_result, 0)):
            result = globals_["measure"](self.root / "umlgen", project, self.root, self.root)
        self.assertIsNone(result["package"])

    def test_project_mismatches_fail_before_measuring(self):
        mismatched = {"one": BASELINE, "stale": BASELINE}
        self.baseline.write_text(json.dumps(mismatched), encoding="utf-8")
        self.results.clear()
        for option in ("--check-baseline", "--update-baseline"):
            with self.subTest(option=option), self.assertRaisesRegex(
                SystemExit, "Missing from baseline: two\nMissing from corpus: stale",
            ):
                self.invoke(option, "--project", "one")
        self.assertEqual(json.loads(self.baseline.read_text(encoding="utf-8")), mismatched)

    def test_unknown_selected_project_is_an_error(self):
        with self.assertRaisesRegex(SystemExit, "Missing from corpus: typo"):
            self.invoke("--check-baseline", "--project", "one", "--project", "typo")

    def test_invalid_baseline_metric_is_an_error(self):
        invalid = {"one": dict(BASELINE, relations=True), "two": BASELINE}
        self.baseline.write_text(json.dumps(invalid), encoding="utf-8")
        with self.assertRaisesRegex(SystemExit, "one: relations must be a non-negative integer"):
            self.invoke("--check-baseline")


if __name__ == "__main__":
    unittest.main()
