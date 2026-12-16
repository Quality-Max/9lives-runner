"""Run with python3 -m unittest discover -s skills/9lives-benchmark/scripts."""
import io
import unittest
from pathlib import Path

from summarize import summarize


RESEARCH = Path(__file__).resolve().parents[3] / "website" / "public" / "research"
PAIRED_FIELDS = {"wins", "ties", "median_paired_time_saved_s", "in_app_block_sums",
                 "first_median_time_saved_pct"}
HEADER = "block,tool,slot,scenario,outcome,flow_s,suite_ok,suite_s,position,matched,http_ok"
ROWS = [
    "1,a,1,A,pass,3,1,15,1,1,1",
    "1,a,2,B,pass,1,1,15,1,1,1",
    "1,b,1,A,pass,3,1,19,2,1,1",
    "1,b,2,B,pass,5,1,19,2,1,1",
    "2,b,1,B,pass,20,1,46,1,0,1",
    "2,b,2,A,pass,21,1,46,1,0,1",
    "2,a,1,B,incomplete,,0,4,2,0,0",
    "2,a,2,A,not_run,,0,4,2,0,0",
]


def run(rows, blocks=2):
    return summarize(io.StringIO("\n".join([HEADER, *rows])), ["a", "b"], blocks, 2)


class ScheduleTest(unittest.TestCase):
    def test_completion_and_time_have_different_denominators(self):
        result = run(ROWS[::-1])
        self.assertEqual(result["timed_slots_per_tool"], 2)
        self.assertEqual(result["wins"], {"a": 1, "b": 0})
        self.assertEqual(result["ties"], 1)
        self.assertEqual(result["median_paired_time_saved_s"], 2)
        self.assertEqual(result["in_app_block_sums"], {
            "wins": {"a": 1, "b": 0}, "ties": 0, "median_paired_time_saved_s": 4,
        })
        self.assertEqual(result["first_median_time_saved_pct"], 50)
        first, second = result["tools"].values()
        self.assertEqual([first[k] for k in ("scheduled", "started", "verified", "incomplete", "not_run")],
                         [4, 3, 2, 1, 1])
        self.assertEqual(second["verified"], 4)
        self.assertEqual(second["flow"], {"median_s": 4, "p90_s": 5})
        self.assertEqual(second["suite"]["median_s"], 19)
        self.assertEqual(first["first"]["median_s"], 3)
        self.assertEqual(first["later"]["median_s"], 1)

    def test_equal_decimal_sums_are_tied_even_when_slots_differ(self):
        result = run([
            "1,a,1,A,pass,0.1,1,1,1,1,1",
            "1,a,2,B,pass,0.2,1,1,1,1,1",
            "1,b,1,A,pass,0.15,1,2,2,1,1",
            "1,b,2,B,pass,0.15,1,2,2,1,1",
        ], blocks=1)
        self.assertEqual(result["wins"], {"a": 1, "b": 1})
        self.assertEqual(result["median_paired_time_saved_s"], 0)
        self.assertEqual(result["in_app_block_sums"], {
            "wins": {"a": 0, "b": 0}, "ties": 1, "median_paired_time_saved_s": 0,
        })

    def test_negative_savings_when_first_tool_wins_suite_but_loses_in_app(self):
        result = run([
            "1,a,1,A,pass,5,1,10,1,1,1",
            "1,a,2,B,pass,4,1,10,1,1,1",
            "1,b,1,A,pass,1,1,30,2,1,1",
            "1,b,2,B,pass,2,1,30,2,1,1",
        ], blocks=1)
        self.assertEqual(result["tools"]["a"]["suite"]["median_s"], 10)
        self.assertEqual(result["tools"]["b"]["suite"]["median_s"], 30)
        self.assertEqual(result["wins"], {"a": 0, "b": 2})
        self.assertEqual(result["median_paired_time_saved_s"], -3)
        self.assertEqual(result["in_app_block_sums"], {
            "wins": {"a": 0, "b": 1}, "ties": 0, "median_paired_time_saved_s": -6,
        })

    def test_empty_comparison_has_no_winner(self):
        result = run(["1" + r[1:] for r in ROWS[4:]], blocks=1)
        self.assertEqual(result["timed_blocks"], 0)
        self.assertIsNone(result["tools"]["b"]["flow"])
        self.assertTrue(PAIRED_FIELDS.isdisjoint(result))

    def test_solo(self):
        text = "block,tool,slot,scenario,outcome,flow_s,suite_ok\n1,a,1,A,pass,2,1"
        result = summarize(io.StringIO(text), ["a"], 1, 1)
        self.assertIsNone(result["tools"]["a"]["later"])
        self.assertEqual(result["tools"]["a"]["flow"]["p90_s"], 2)
        self.assertTrue(PAIRED_FIELDS.isdisjoint(result))

    def test_rejects_missing_block_duplicate_slot_or_missing_row(self):
        for rows in (ROWS[:4], ROWS + [ROWS[1]], ROWS[:-1], [ROWS[1]] + ROWS[1:]):
            with self.assertRaises(ValueError):
                run(rows)

    def test_rejects_bad_time_identity_evidence_and_metadata(self):
        for col, value in [(0, "0"), (1, "other"), (2, "3"), (3, "B"), (4, "retry"),
                           (5, "-1"), (5, "nan"), (5, "inf"), (5, ""), (6, "0"),
                           (7, "9"), (8, "2"), (9, "0"), (10, "0")]:
            with self.subTest(col=col, value=value):
                row = ROWS[0].split(",")
                row[col] = value
                with self.assertRaises(ValueError):
                    run([",".join(row)] + ROWS[1:])

    def test_rejects_time_for_unstarted_slot(self):
        with self.assertRaises(ValueError):
            run(ROWS[:-1] + [ROWS[-1].replace("not_run,,", "not_run,1,")])


class AndroidResearchTest(unittest.TestCase):
    def test_paired_study(self):
        with (RESEARCH / "android-stability-paired.csv").open(encoding="utf-8-sig", newline="") as source:
            result = summarize(source, ["sdk", "wdio"], 25, 4)
        sdk, wdio = result["tools"]["sdk"], result["tools"]["wdio"]
        self.assertEqual((sdk["verified"], sdk["scheduled"]), (97, 100))
        self.assertEqual((sdk["incomplete"], sdk["not_run"]), (1, 2))
        self.assertEqual((wdio["verified"], wdio["scheduled"]), (100, 100))
        self.assertEqual(result["timed_slots_per_tool"], 96)
        self.assertEqual(result["wins"], {"sdk": 93, "wdio": 3})
        self.assertEqual(result["ties"], 0)
        self.assertEqual(result["median_paired_time_saved_s"], 4.94795)
        self.assertEqual(result["timed_blocks"], 24)
        self.assertEqual(result["in_app_block_sums"], {
            "wins": {"sdk": 24, "wdio": 0}, "ties": 0, "median_paired_time_saved_s": 19.9514,
        })
        self.assertAlmostEqual(sdk["suite"]["median_s"], 60.7705)
        self.assertAlmostEqual(wdio["suite"]["median_s"], 92.5925)

    def test_separate_solo_confirmation(self):
        with (RESEARCH / "android-stability-confirmation.csv").open(encoding="utf-8-sig", newline="") as source:
            result = summarize(source, ["sdk"], 25, 4)
        sdk = result["tools"]["sdk"]
        self.assertEqual((sdk["verified"], sdk["scheduled"]), (100, 100))
        self.assertEqual(result["timed_blocks"], 25)
        self.assertEqual(result["timed_slots_per_tool"], 100)
        self.assertAlmostEqual(sdk["flow"]["median_s"], 6.6434)
        self.assertTrue(PAIRED_FIELDS.isdisjoint(result))
