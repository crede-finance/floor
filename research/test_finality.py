import unittest

from finality import replay


def tick(second, height, timestamp, finalized, gap=False):
    return dict(
        sampled_at=f"2026-12-11T00:00:{second:02d}Z",
        status="ok",
        latest_block=height,
        latest_time=1796947200 + timestamp,
        finalized_block=finalized,
        gap_detected=str(gap).lower(),
    )


class FinalityReplay(unittest.TestCase):
    def test_conflicting_rpc_views_cannot_finish_a_pending_height(self):
        # Older samplers could tag these rows as ok. Wait for a consistent pair.
        for conflict in ({"latest_hash": "B", "finalized_hash": "A"},
                         {"finalized_time": 1796947201}):
            with self.subTest(conflict=conflict):
                rows = [tick(0, 3, 0, 1) | {"latest_hash": "A"},
                        tick(5, 3, 0, 3) | conflict,
                        tick(10, 4, 0, 3) | {"finalized_hash": "A", "latest_hash": "C"}]
                report = replay(rows, [75], budget=67)
                self.assertEqual(report["failed_samples"], 1)
                self.assertEqual(report["completed_heights"], 1)
                self.assertEqual(report["max_wait_seconds"], 10)
                self.assertEqual(report["fit_by_timeout_seconds"], {75: 0})

    def test_gap_on_conflicting_sample_still_drops_pending(self):
        rows = [tick(0, 3, 0, 1),
                tick(30, 4, 30, 4, True) | {"latest_hash": "B", "finalized_hash": "A"},
                tick(35, 5, 35, 4)]
        report = replay(rows, [120], budget=67)
        self.assertEqual(report["gaps"], 1)
        self.assertEqual(report["gap_seconds"], 35)
        self.assertEqual(report["dropped_heights"], 1)
        self.assertEqual(report["completed_heights"], 0)

    def test_gap_at_end_drops_pending_without_inventing_a_duration(self):
        conflict = {"latest_hash": "B", "finalized_hash": "A"}
        rows = [tick(0, 3, 0, 1), tick(5, 4, 5, 1),
                tick(35, 5, 35, 5, True) | conflict,
                tick(40, 6, 40, 6, True) | conflict]
        report = replay(rows, [120], budget=67)
        self.assertEqual(report["failed_samples"], 2)
        self.assertEqual(report["gaps"], 1)
        self.assertEqual(report["gap_seconds"], 0)
        self.assertEqual(report["longest_unfinished_seconds"], 5)
        self.assertEqual(report["dropped_heights"], 2)
        self.assertEqual(report["unfinished_heights"], 0)
        self.assertEqual(report["completed_heights"], 0)
        self.assertEqual(report["fit_by_timeout_seconds"], {120: 0})

    def test_batch_and_boundary(self):
        rows = [tick(0, 3, 0, 1), tick(5, 4, 5, 2), tick(10, 5, 10, 4)]
        report = replay(rows, [77, 78], budget=67)
        self.assertEqual(report["completed_heights"], 2)
        self.assertEqual(report["fit_by_timeout_seconds"], {77: 1, 78: 2})
        self.assertEqual(report["unfinished_heights"], 1)

    def test_chain_clock_can_exhaust_budget_before_host(self):
        rows = [tick(0, 3, 0, 1), tick(5, 4, 55, 3)]
        report = replay(rows, [120, 180], budget=67)
        self.assertEqual(report["max_wait_seconds"], 5)
        self.assertEqual(report["fit_by_timeout_seconds"], {120: 0, 180: 1})

    def test_gap_counts_only_observed_wait(self):
        rows = [tick(0, 3, 0, 1), tick(5, 4, 5, 1), {"status": "rpc_error"},
                tick(35, 6, 35, 5, True), tick(40, 7, 40, 6)]
        report = replay(rows, [120], budget=67)
        self.assertEqual(report["completed_heights"], 1)
        self.assertEqual(report["dropped_heights"], 2)
        self.assertEqual(report["longest_unfinished_seconds"], 5)
        self.assertEqual(report["gap_seconds"], 30)

    def test_known_replacement_and_already_final_head(self):
        rows = [tick(0, 3, 0, 1) | {"latest_hash": "A"},
                tick(5, 3, 4, 3) | {"finalized_hash": "B", "latest_hash": "B"},
                tick(10, 4, 8, 4)]
        report = replay(rows, [120], budget=67)
        self.assertEqual(report["completed_heights"], 1)
        self.assertEqual(report["dropped_heights"], 1)
        self.assertEqual(report["max_wait_seconds"], 2)
