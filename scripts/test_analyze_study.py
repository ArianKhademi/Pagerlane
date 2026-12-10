"""Tests for analyze_study.py. The rows below are made-up test fixtures for
checking the arithmetic; they are not study results.

    python3 -m unittest scripts/test_analyze_study.py
"""

import csv
import io
import os
import sys
import tempfile
import unittest
from contextlib import redirect_stdout

sys.path.insert(0, os.path.dirname(__file__))
import analyze_study as a  # noqa: E402

HEADER = "participant,task_position,scenario,tool,started_at,submitted_at,time_to_diagnosis_s,answer,correct"
FIXTURE = [
    "P1,1,S1,pagerlane,,,100,x,1",
    "P1,2,S2,grafana,,,200,x,1",
    "P1,3,S3,pagerlane,,,300,x,0",
    "P2,1,S3,grafana,,,400,x,1",
    "P2,2,S2,pagerlane,,,100,x,1",
    "P2,3,S1,grafana,,,,x,",
]


def write(rows):
    f = tempfile.NamedTemporaryFile("w", suffix=".csv", delete=False)
    f.write("\n".join([HEADER, *rows]) + "\n")
    f.close()
    return f.name


class AnalyzeTest(unittest.TestCase):
    def setUp(self):
        self.path = write(FIXTURE)
        self.rep = a.analyse(a.parse(self.path))

    def tearDown(self):
        os.unlink(self.path)

    def test_per_participant(self):
        p1, p2 = self.rep.participants
        self.assertEqual(p1["pagerlane_median_s"], 200)  # median(100, 300)
        self.assertEqual(p1["grafana_median_s"], 200)
        self.assertEqual(p1["pct_change"], 0)
        self.assertEqual(p2["pagerlane_median_s"], 100)
        self.assertEqual(p2["grafana_median_s"], 400)  # the incomplete task is excluded
        self.assertEqual(p2["pct_change"], -75)

    def test_overall(self):
        o = self.rep.overall
        self.assertEqual(o["pagerlane_median_s"], 100)  # median(100, 300, 100)
        self.assertEqual(o["grafana_median_s"], 300)  # median(200, 400)
        self.assertAlmostEqual(o["pct_change_of_medians"], -66.666, places=2)
        self.assertEqual(o["median_of_participant_pct_change"], -37.5)
        self.assertEqual(o["pagerlane_accuracy"], {"correct": 2, "graded": 3, "pct": 2 / 3 * 100})
        self.assertEqual(o["grafana_accuracy"]["graded"], 2)
        self.assertEqual(o["pagerlane_median_s_correct_only"], 100)

    def test_incomplete_and_ungraded_listed(self):
        self.assertEqual(self.rep.incomplete, ["P2 task 3 (S1, grafana)"])
        self.assertEqual(self.rep.ungraded, [])

    def test_rearmed_task_is_superseded_not_incomplete(self):
        path = write(["P1,2,S2,grafana,,,,,", "P1,2,S2,grafana,,,12,x,1", "P1,1,S1,pagerlane,,,21,x,1"])
        try:
            rep = a.analyse(a.parse(path))
        finally:
            os.unlink(path)
        self.assertEqual(rep.incomplete, [])
        self.assertEqual(rep.superseded, ["P1 task 2 (S2, grafana)"])
        self.assertEqual(rep.overall["grafana_median_s"], 12)

    def test_rejects_two_submitted_attempts(self):
        path = write(["P1,2,S2,grafana,,,12,x,1", "P1,2,S2,grafana,,,15,x,1"])
        try:
            with self.assertRaises(SystemExit):
                a.analyse(a.parse(path))
        finally:
            os.unlink(path)

    def test_markdown_has_no_numbers_when_empty(self):
        path = write([])
        try:
            md = a.markdown(a.analyse(a.parse(path)))
        finally:
            os.unlink(path)
        self.assertIn("n/a", md)

    def test_rejects_bad_tool(self):
        path = write(["P1,1,S1,kibana,,,10,x,1"])
        try:
            with self.assertRaises(SystemExit):
                a.parse(path)
        finally:
            os.unlink(path)

    def test_cli_markdown(self):
        buf = io.StringIO()
        with redirect_stdout(buf):
            a.main([self.path])
        self.assertIn("| P2 | 100 s (n=1) | 400 s (n=1) | -75.0% |", buf.getvalue())

    def test_header_matches_results_template(self):
        # The Go side checks the same template against study.CSVHeader.
        here = os.path.dirname(__file__)
        with open(os.path.join(here, "..", "docs", "study", "results-template.csv"), encoding="utf-8") as f:
            self.assertEqual(f.readline().strip(), HEADER)

if __name__ == "__main__":
    unittest.main()
