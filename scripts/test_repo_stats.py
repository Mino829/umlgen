"""Offline CLI tests for repo-stats.py."""

import contextlib
import io
import json
from pathlib import Path
import runpy
import subprocess
import tempfile
import unittest
from unittest.mock import patch


MAIN = runpy.run_path(str(Path(__file__).with_name("repo-stats.py")))["main"]
REPO = "Mino829/umlgen"


def traffic(kind, *days):
    return {
        "count": sum(count for _, count, _ in days),
        "uniques": max((unique for _, _, unique in days), default=0),
        kind: [{"timestamp": f"{date}T00:00:00Z", "count": count, "uniques": unique}
               for date, count, unique in days],
    }


class RepoStats(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.history = self.root / "mino829" / "umlgen"
        self.counts = {"stargazerCount": 12, "forkCount": 8,
                       "watchers": {"totalCount": 3}, "issues": {"totalCount": 4}}
        self.asset = {"id": 101, "name": "umlgen-macos.zip", "download_count": 10}
        self.responses = {
            "graphql": {"data": {"repository": self.counts}},
            f"repos/{REPO}/releases": [
                [{"id": 11, "tag_name": "v2", "assets": [self.asset]}],
                [{"id": 10, "tag_name": "v1", "assets": [
                    {"id": 100, "name": "umlgen-linux.zip", "download_count": 5},
                ]}],
            ],
            f"repos/{REPO}/traffic/views?per=day": traffic("views", ("2026-01-01", 6, 5), ("2026-01-14", 7, 4)),
            f"repos/{REPO}/traffic/clones?per=day": traffic("clones", ("2026-01-14", 3, 2)),
            f"repos/{REPO}/traffic/popular/referrers": [{"referrer": "github.com", "count": 4, "uniques": 3}],
            f"repos/{REPO}/traffic/popular/paths": [{"path": "/Mino829/umlgen", "count": 5, "uniques": 2}],
        }
        self.failed_endpoint = None

    def mock_gh(self, command, **kwargs):
        self.assertEqual(command[:4], ["gh", "api", "--hostname", "github.com"])
        endpoint = command[4]
        if endpoint.endswith("/releases"):
            self.assertIn("--paginate", command[5:])
            self.assertIn("--slurp", command[5:])
        if endpoint == "graphql":
            self.assertTrue(any("issues(states: OPEN)" in arg for arg in command[5:]))
        if endpoint == self.failed_endpoint:
            return subprocess.CompletedProcess(command, 1, "", "gh: Requires push access (HTTP 403)")
        return subprocess.CompletedProcess(command, 0, json.dumps(self.responses[endpoint]), "")

    def invoke(self, *args):
        out = io.StringIO()
        with patch("subprocess.run", side_effect=self.mock_gh), patch(
            "sys.argv", ["repo-stats.py", "--repo", REPO, *args],
        ), contextlib.redirect_stdout(out):
            MAIN()
        return out.getvalue()

    def test_json_reports_counts_both_release_pages_and_traffic(self):
        report = json.loads(self.invoke("--format", "json"))
        self.assertEqual(report["counts"], {"stars": 12, "forks": 8, "watchers": 3, "open_issues": 4})
        self.assertEqual(report["downloads"], {
            "total": 15,
            "releases": [
                {"id": 11, "tag": "v2", "downloads": 10, "assets": [
                    {"id": 101, "name": "umlgen-macos.zip", "downloads": 10},
                ]},
                {"id": 10, "tag": "v1", "downloads": 5, "assets": [
                    {"id": 100, "name": "umlgen-linux.zip", "downloads": 5},
                ]},
            ],
        })
        self.assertEqual(report["traffic"]["views"]["views"][1],
                         {"timestamp": "2026-01-14T00:00:00Z", "count": 7, "uniques": 4})
        self.assertEqual(report["traffic"]["clones"]["count"], 3)
        self.assertEqual(report["traffic"]["referrers"][0]["referrer"], "github.com")
        self.assertEqual(report["traffic"]["paths"][0]["path"], "/Mino829/umlgen")

    def test_history_keeps_old_days_refreshes_overlap_and_compares_previous_snapshot(self):
        args = ("--history", str(self.root))
        first = self.invoke(*args)
        self.assertIn("No previous snapshot.", first)
        self.assertIn("| 2026-01-01 | 6 | 5 | — | — |", first)
        self.assertIn("| github.com | 4 | 3 |", first)
        self.assertIn("| /Mino829/umlgen | 5 | 2 |", first)

        self.counts["stargazerCount"] += 2
        self.counts["issues"]["totalCount"] -= 1
        self.asset["download_count"] += 5
        self.responses[f"repos/{REPO}/traffic/views?per=day"] = traffic(
            "views", ("2026-01-14", 9, 6), ("2026-01-27", 2, 1),
        )
        self.responses[f"repos/{REPO}/traffic/clones?per=day"] = traffic("clones", ("2026-01-27", 1, 1))

        second = self.invoke(*args)
        self.assertIn("Compared with:", second)
        self.assertIn("| Stars | 14 | +2 |", second)
        self.assertIn("| Open issues | 3 | -1 |", second)
        self.assertIn("| Total | — | 20 | +5 |", second)
        self.assertIn("| v2 | — | 15 | +5 |", second)
        self.assertIn("| v2 | umlgen-macos.zip | 15 | +5 |", second)
        self.assertIn("| Views | 11 | -2 | 6 | +1 |", second)
        self.assertNotIn("2026-01-01", second)  # The report is for the current window, not the archive.
        self.assertIn("| Stars | 14 | +0 |", self.invoke(*args))

        archive = (self.history / "traffic.jsonl").read_text(encoding="utf-8").splitlines()
        self.assertEqual([json.loads(line) for line in archive], [
            {"date": "2026-01-01", "views": {"count": 6, "uniques": 5}},
            {"date": "2026-01-14", "views": {"count": 9, "uniques": 6}, "clones": {"count": 3, "uniques": 2}},
            {"date": "2026-01-27", "views": {"count": 2, "uniques": 1}, "clones": {"count": 1, "uniques": 1}},
        ])
        latest = json.loads((self.history / "latest.json").read_text(encoding="utf-8"))
        self.assertEqual(latest["counts"]["stars"], 14)
        self.assertEqual(latest["downloads"]["total"], 20)

    def test_empty_releases_and_traffic_have_zero_totals_and_no_history_rows(self):
        self.responses[f"repos/{REPO}/releases"] = [[]]
        for kind in ("views", "clones"):
            self.responses[f"repos/{REPO}/traffic/{kind}?per=day"] = traffic(kind)
        report = json.loads(self.invoke("--format", "json", "--history", str(self.root)))
        self.assertEqual(report["downloads"], {"total": 0, "releases": []})
        self.assertEqual(report["traffic"]["clones"]["uniques"], 0)
        self.assertEqual((self.history / "traffic.jsonl").read_text(encoding="utf-8"), "")

    def test_failed_traffic_request_does_not_change_history(self):
        args = ("--history", str(self.root))
        self.invoke(*args)
        files = [self.history / "latest.json", self.history / "traffic.jsonl"]
        before = [path.read_bytes() for path in files]
        self.counts["stargazerCount"] += 1
        self.responses[f"repos/{REPO}/traffic/views?per=day"] = traffic("views", ("2026-01-15", 2, 1))
        self.failed_endpoint = f"repos/{REPO}/traffic/popular/paths"
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr), self.assertRaises(SystemExit) as result:
            self.invoke(*args)
        self.assertEqual(result.exception.code, 1)
        self.assertIn(f"{self.failed_endpoint}: gh: Requires push access", stderr.getvalue())
        self.assertEqual([path.read_bytes() for path in files], before)
