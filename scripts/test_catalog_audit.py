"""Synthetic filesystem and names-only fixtures; no database or capabilities."""

import contextlib
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import catalog_audit as audit


class CatalogAuditTests(unittest.TestCase):
    def setUp(self):
        if not hasattr(os, "O_NOFOLLOW"):
            self.skipTest("No-follow directory API required")
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        # macOS /var can itself be a symlink; resolve only this test-owned root.
        self.root = Path(self.temp.name).resolve()
        self.base = self.root / "base"
        self.user = self.root / "user"
        self.base.mkdir()
        self.user.mkdir()

    def skill(self, parent, name):
        directory = parent / name
        directory.mkdir()
        (directory / "SKILL.md").write_text("private body must never be read")

    def catalog(self, name, data):
        path = self.root / name
        path.write_text(json.dumps(data))
        return str(path)

    def test_base_wins_conflicts_and_fixture_is_excluded(self):
        self.skill(self.base, "api-recon")
        self.skill(self.user, "api-recon")
        self.skill(self.user, "cloud-review")
        self.skill(self.user, "zz-probe")
        result = audit.audit(str(self.base), str(self.user))
        entries = {item["name"]: item for item in result["skills"]["entries"]}
        self.assertEqual(entries["api-recon"]["decision"], "keep_base")
        self.assertTrue(entries["api-recon"]["conflict"])
        self.assertEqual(entries["cloud-review"]["decision"], "user_metadata_only")
        self.assertEqual(entries["zz-probe"]["decision"], "skip_fixture")
        self.assertEqual(result["skills"]["name_conflicts"], 1)
        rendered = json.dumps(result)
        self.assertNotIn(str(self.root), rendered)
        self.assertNotIn("private body", rendered)

    def test_skill_content_is_not_opened(self):
        self.skill(self.base, "kept")
        with mock.patch("os.open", wraps=os.open) as opened:
            names, _ = audit.skill_names(str(self.base))
        self.assertTrue(all(call.args[1] & os.O_DIRECTORY for call in opened.call_args_list))
        self.assertEqual(names, {"kept": "kept"})

    def test_symlink_skill_and_entrypoint_are_not_followed(self):
        self.skill(self.base, "real")
        (self.user / "linked").symlink_to(self.base / "real", target_is_directory=True)
        fake = self.user / "fake"
        fake.mkdir()
        (fake / "SKILL.md").symlink_to(self.base / "real" / "SKILL.md")
        names, ignored = audit.skill_names(str(self.user))
        self.assertEqual(names, {})
        self.assertEqual(ignored, 2)

    def test_symlink_in_root_or_ancestor_is_rejected(self):
        link = self.root / "linked-root"
        link.symlink_to(self.base, target_is_directory=True)
        with self.assertRaises(audit.AuditError):
            audit.skill_names(str(link))
        nested = self.base / "nested"
        nested.mkdir()
        with self.assertRaises(audit.AuditError):
            audit.skill_names(str(link / "nested"))

    def test_directory_enumeration_has_hard_limit(self):
        self.skill(self.user, "one")
        self.skill(self.user, "two")
        with mock.patch.object(audit, "MAX_DIRECTORY_ENTRIES", 1):
            with self.assertRaisesRegex(audit.AuditError, "directory_entry_limit"):
                audit.skill_names(str(self.user))

    def test_mcp_case_insensitive_conflict_keeps_base(self):
        base = self.catalog("base.json", {"servers": [{"name": "ScopeSentry"}]})
        user = self.catalog("user.json", ["scopesentry", "jshook"])
        result = audit.audit(str(self.base), str(self.user), base, user)["mcp"]
        rows = {item["name"]: item for item in result["entries"]}
        self.assertEqual(rows["ScopeSentry"]["decision"], "keep_base")
        self.assertEqual(rows["ScopeSentry"]["user_name"], "scopesentry")
        self.assertEqual(rows["jshook"]["decision"], "user_metadata_only")

    def test_service_configuration_is_rejected_without_echoing_value(self):
        secret = "synthetic-do-not-echo-value"
        path = self.catalog("private.json", {"servers": [{"name": "demo", "env": {"K": secret}}]})
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            code = audit.main(["--base-skills", str(self.base), "--user-skills", str(self.user), "--user-mcp", path])
        self.assertEqual(code, 2)
        self.assertEqual(json.loads(stderr.getvalue()), {"error": "mcp_names_only_required"})
        self.assertNotIn(secret, stderr.getvalue())
        self.assertNotIn(str(self.root), stderr.getvalue())

    def test_mcp_duplicate_names_are_ambiguous(self):
        path = self.catalog("duplicate.json", ["Browser", "browser"])
        with self.assertRaisesRegex(audit.AuditError, "ambiguous_catalog_name"):
            audit.mcp_names(path)

    def test_mcp_bytes_names_and_symlinks_are_bounded(self):
        path = self.catalog("names.json", ["one", "two"])
        with mock.patch.object(audit, "MAX_MCP_NAMES", 1):
            with self.assertRaisesRegex(audit.AuditError, "mcp_name_limit"):
                audit.mcp_names(path)
        with mock.patch.object(audit, "MAX_MCP_BYTES", 4):
            with self.assertRaisesRegex(audit.AuditError, "mcp_file_limit"):
                audit.mcp_names(path)
        link = self.root / "linked.json"
        link.symlink_to(path)
        with self.assertRaises(audit.AuditError):
            audit.mcp_names(str(link))

    def test_cli_missing_path_and_invalid_arguments_do_not_leak(self):
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            self.assertEqual(audit.main(["--base-skills", str(self.root / "missing"), "--user-skills", str(self.user)]), 2)
            self.assertEqual(audit.main(["--private-value", str(self.root)]), 2)
        self.assertNotIn(str(self.root), stderr.getvalue())

    def test_nul_in_path_is_a_sanitized_error(self):
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            code = audit.main(["--base-skills", "private\x00path", "--user-skills", str(self.user)])
        self.assertEqual(code, 2)
        self.assertEqual(json.loads(stderr.getvalue()), {"error": "invalid_input_path"})


if __name__ == "__main__":
    unittest.main()
