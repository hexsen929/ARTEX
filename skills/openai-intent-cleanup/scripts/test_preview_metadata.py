"""Synthetic metadata fixtures only; no real task data or filesystem mutations."""

import contextlib
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import preview_metadata as preview


class MetadataPreviewTests(unittest.TestCase):
    def setUp(self):
        if not hasattr(os, "O_NOFOLLOW"):
            self.skipTest("No-follow API required")
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        self.run = self.root / "run"
        self.run.mkdir()

    def scratch(self):
        path = self.run / preview.SCRATCH
        path.mkdir()
        return path

    def test_existing_files_are_real_metadata_and_stay_unchanged(self):
        evidence = self.run / "evidence.bin"
        evidence.write_bytes(b"original-evidence")
        scratch = self.scratch()
        part = scratch / "scratch.txt"
        part.write_bytes(b"temporary")
        before = {p: (p.stat().st_size, p.stat().st_mtime_ns, p.read_bytes()) for p in (evidence, part)}
        output = preview.preview(str(self.run))
        rows = {row["relative_path"]: row for row in output["top_level"]["entries"]}
        self.assertEqual(rows["evidence.bin"]["logical_bytes"], 17)
        self.assertEqual(rows["evidence.bin"]["policy"], "protected_keep")
        self.assertEqual(output["scratch"]["entries"][0]["logical_bytes"], 9)
        self.assertEqual(output["scratch"]["entries"][0]["policy"], "temporary_metadata_review_only")
        self.assertFalse(output["changes_performed"])
        self.assertFalse(output["reference_checks_performed"])
        self.assertNotIn(str(self.root), json.dumps(output))
        self.assertNotIn("original-evidence", json.dumps(output))
        self.assertEqual(before, {p: (p.stat().st_size, p.stat().st_mtime_ns, p.read_bytes()) for p in before})

    def test_no_scratch_initialization(self):
        output = preview.preview(str(self.run))
        self.assertEqual(output["scratch"]["status"], "absent")
        self.assertEqual(list(self.run.iterdir()), [])

    def test_does_not_open_file_content_or_recurse(self):
        scratch = self.scratch()
        nested = scratch / "nested"
        nested.mkdir()
        (nested / "private.txt").write_text("not for preview")
        (scratch / "visible.txt").write_text("also not read")
        with mock.patch("os.open", wraps=os.open) as opened:
            output = preview.preview(str(self.run))
        self.assertTrue(all(call.args[1] & os.O_DIRECTORY for call in opened.call_args_list))
        text = json.dumps(output)
        self.assertNotIn("private.txt", text)
        self.assertNotIn("also not read", text)

    def test_scratch_and_file_symlinks_are_not_followed(self):
        target = self.root / "outside"
        target.mkdir()
        (target / "secret.txt").write_text("keep private")
        (self.run / preview.SCRATCH).symlink_to(target, target_is_directory=True)
        (self.run / "linked").symlink_to(target / "secret.txt")
        output = preview.preview(str(self.run))
        self.assertEqual(output["scratch"]["status"], "symlink_not_followed")
        self.assertNotIn("secret.txt", json.dumps(output))
        linked = next(row for row in output["top_level"]["entries"] if row["relative_path"] == "linked")
        self.assertEqual(linked["kind"], "symlink")
        self.assertEqual(linked["policy"], "protected_keep")

    def test_hardlink_in_scratch_is_protected(self):
        evidence = self.run / "evidence.bin"
        evidence.write_bytes(b"retained")
        scratch = self.scratch()
        os.link(evidence, scratch / "linked.bin")
        output = preview.preview(str(self.run))
        self.assertEqual(output["scratch"]["entries"][0]["policy"], "protected_keep")
        self.assertEqual(output["scratch"]["entries"][0]["link_count"], 2)

    def test_limit_reports_partial_without_full_size_claim(self):
        scratch = self.scratch()
        (scratch / "one").write_bytes(b"1")
        (scratch / "two").write_bytes(b"22")
        output = preview.preview(str(self.run), limit=1)
        self.assertTrue(output["partial"])
        self.assertEqual(len(output["scratch"]["entries"]), 1)
        self.assertIn(output["scratch"]["regular_file_bytes_seen"], (1, 2))

    def test_root_or_ancestor_symlink_rejected(self):
        alias = self.root / "alias"
        alias.symlink_to(self.run, target_is_directory=True)
        with self.assertRaises(preview.PreviewError):
            preview.preview(str(alias))
        nested = self.run / "nested"
        nested.mkdir()
        with self.assertRaises(preview.PreviewError):
            preview.preview(str(alias / "nested"))

    def test_missing_directory_and_bad_limit_are_sanitized(self):
        for directory, limit, error in (
            (str(self.root / "missing"), 200, "directory_unavailable_or_symlink"),
            (str(self.run), 0, "invalid_limit"),
            (str(self.run), 1001, "invalid_limit"),
        ):
            with self.assertRaisesRegex(preview.PreviewError, error):
                preview.preview(directory, limit)

    def test_cli_does_not_accept_initialization_or_deletion_flags(self):
        for flag in ("--init", "--delete", "--apply-plan"):
            stderr = io.StringIO()
            with contextlib.redirect_stderr(stderr):
                code = preview.main([str(self.run), flag])
            self.assertEqual(code, 2)
            self.assertEqual(json.loads(stderr.getvalue()), {"error": "invalid_arguments"})
            self.assertNotIn(str(self.root), stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
