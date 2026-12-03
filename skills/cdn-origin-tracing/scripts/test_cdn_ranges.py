"""Synthetic, offline regression fixtures for static candidate classification."""
import importlib.util
from pathlib import Path
import unittest


spec = importlib.util.spec_from_file_location("cdn_ranges", Path(__file__).with_name("cdn_ranges.py"))
ranges = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ranges)


class CDNRangesTests(unittest.TestCase):
    def test_known_static_match_and_unknown_are_distinct(self):
        self.assertEqual(ranges.get_vendor("104.16.1.1"), "Cloudflare")
        self.assertIsNone(ranges.get_vendor("192.0.2.10"))
        self.assertIsNone(ranges.get_vendor("not-an-ip"))

    def test_filter_rejects_malformed_input_and_deduplicates(self):
        self.assertEqual(ranges.filter_candidates(["104.16.1.1", "192.0.2.10", "invalid", "192.0.2.10", ""]), ["192.0.2.10"])


if __name__ == "__main__":
    unittest.main()
