import copy
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest
import zipfile
from contextlib import redirect_stdout

import import_capabilities as bundle


class FakeAPI:
    def __init__(self):
        self.servers = [{"name": "Browser", "id": 1, "enabled": True},
                        {"name": "ScopeSentry", "id": 2, "enabled": False}]
        self.skills = [{"name": "imported"}]
        self.agents = [{"key": "worker", "id": "7"}]
        self.visible = set()
        self.writes = []

    def call(self, method, path, body=None):
        if method == "GET":
            if path == "/api/mcp":
                return {"servers": copy.deepcopy(self.servers)}
            if path == "/api/skills":
                return {"skills": self.skills}
            if path == "/api/agents":
                return {"agents": self.agents}
            if path == "/api/visibility/skill/imported":
                return {"agents": list(self.visible)}
            raise AssertionError(path)
        self.writes.append((path, copy.deepcopy(body)))
        if path == "/api/mcp":
            value = {**body, "id": len(self.servers) + 1}
            self.servers.append(value)
            return {"id": value["id"]}
        if path == "/api/visibility/skill/toggle":
            self.visible.add(body["agent_id"])
            return {"ok": True}
        raise AssertionError(path)


class BundleImportTests(unittest.TestCase):
    def setUp(self):
        self.api = FakeAPI()
        self.manifest = {
            "skills": [{"name": "imported", "status": "imported_source",
                        "suggested_agents": ["worker"]},
                       {"name": "base", "status": "keep_existing_adaptation",
                        "suggested_agents": []}],
            "external_mcp_without_shipped_definition": ["memshell"],
        }
        self.profile = {"servers": [
            {"name": "browser", "command": "must-not-replace-base", "enabled": True},
            {"name": "scopesentry", "url": "${UNSET}", "enabled": True},
            {"name": "extra", "command": "${NODE_EXECUTABLE}",
             "env": {"KEY": "${TEST_CREDENTIAL}"}, "enabled": True},
        ]}
        self.env = {"NODE_EXECUTABLE": "/synthetic/node", "TEST_CREDENTIAL": "synthetic-secret"}

    def run_import(self, **kwargs):
        return bundle.import_bundle(self.api, self.manifest, self.profile, self.env, **kwargs)

    def test_plan_never_writes_and_never_exposes_expanded_values(self):
        result = self.run_import(bind=True)
        self.assertEqual(self.api.writes, [])
        self.assertNotIn("synthetic-secret", json.dumps(result))
        self.assertNotIn("/synthetic/node", json.dumps(result))
        self.assertEqual(result["mcp"][0]["status"], "keep_existing")
        self.assertEqual(result["mcp"][1]["status"], "keep_existing")
        self.assertEqual(result["skills"][0]["status"], "bind")

    def test_apply_creates_disabled_and_is_idempotent(self):
        result = self.run_import(apply=True, bind=True)
        self.assertEqual(len(self.api.writes), 2)
        self.assertFalse(self.api.writes[0][1]["enabled"])
        self.assertEqual(result["skills"][0]["status"], "bound")
        before = list(self.api.writes)
        self.run_import(apply=True, bind=True)
        self.assertEqual(self.api.writes, before)
        self.assertEqual(self.api.servers[0]["name"], "Browser")
        self.assertTrue(self.api.servers[0]["enabled"])

    def test_no_implicit_skill_binding(self):
        result = self.run_import(apply=True)
        self.assertEqual(result["skills"], [])
        self.assertEqual([path for path, _ in self.api.writes], ["/api/mcp"])

    def test_missing_placeholder_is_visible_and_not_created(self):
        self.env = {}
        result = self.run_import(apply=True)
        self.assertEqual(self.api.writes, [])
        self.assertEqual(result["mcp"][-1]["status"], "blocked")
        self.assertEqual(result["mcp"][-1]["reason"], "missing_placeholder:NODE_EXECUTABLE")

    def test_missing_skill_files_are_not_bound(self):
        self.api.skills = []
        result = self.run_import(bind=True, apply=True)
        self.assertEqual(result["skills"][0]["status"], "missing_server_files")
        self.assertFalse(any(path.endswith("/toggle") for path, _ in self.api.writes))

    def test_missing_agent_does_not_create_a_replacement(self):
        self.api.agents = []
        result = self.run_import(bind=True)
        self.assertEqual(result["skills"][0]["status"], "missing_agent")
        self.assertEqual(self.api.writes, [])

    def test_uncertain_write_is_not_retried(self):
        original = self.api.call

        def fail(method, path, body=None):
            if method == "POST":
                self.api.writes.append((path, body))
                raise bundle.ImportError("api_request_failed")
            return original(method, path, body)

        self.api.call = fail
        with self.assertRaisesRegex(bundle.ImportError, "api_request_failed"):
            self.run_import(apply=True, bind=True)
        self.assertEqual(len(self.api.writes), 1)

    def test_unconfirmed_write_stops_before_bindings(self):
        original = self.api.call
        self.api.call = lambda method, path, body=None: (
            {} if method == "POST" else original(method, path, body))
        with self.assertRaisesRegex(bundle.ImportError, "mcp_write_unconfirmed"):
            self.run_import(apply=True, bind=True)

    def test_invalid_urls_and_credentials_rejected_without_requests(self):
        for url in ("file:///tmp/x", "https://user:password@example.test", "https://example.test?key=x",
                    "https://example.test#x", "https://example.test:bad", "http://example.test:0"):
            with self.assertRaises(bundle.ImportError):
                bundle.API(url, "synthetic-token")
        for token in ("", "x\r\ny"):
            with self.assertRaises(bundle.ImportError):
                bundle.API("http://127.0.0.1:8080", token)

    def test_offline_inventory_reads_bundle_without_api(self):
        with redirect_stdout(io.StringIO()) as out:
            status = bundle.main([])
        self.assertEqual(status, 0)
        data = json.loads(out.getvalue())
        self.assertEqual(data["mode"], "offline_source_inventory")
        self.assertEqual(len(data["skills"]), 54)
        self.assertNotIn("browser", data["optional_mcp"])

    @unittest.skipUnless(shutil.which("bash") and shutil.which("zip"), "package tools unavailable")
    def test_native_packages_include_importer_and_bundle(self):
        source = (bundle.ROOT / "build.sh").read_text()
        function = re.search(r"(?ms)^package_binary\(\) \{\n.*?^\}", source)
        self.assertIsNotNone(function)
        harness = ('die() { printf "%s\\n" "$*" >&2; exit 1; }\n'
                   'ok() { :; }\n' + function.group(0) + '\npackage_binary "$1" "$2" amd64\n')
        with tempfile.TemporaryDirectory(prefix="capability package ") as directory:
            root = Path(directory)
            binary = root / "artex"
            binary.write_text("synthetic packaging fixture, not an executable")
            dist = root / "dist"
            dist.mkdir()
            environment = {**os.environ, "ARTEX_PACKAGE_DIR": str(dist),
                           "ARTEX_BUILD_VERSION": "fixture"}
            for target in ("linux", "windows"):
                subprocess.run(["bash", "-e", "-c", harness, "package-test", str(binary), target],
                               cwd=bundle.ROOT, env=environment, check=True,
                               capture_output=True, text=True, timeout=45)
                prefix = f"artex-fixture-{target}-amd64/"
                with zipfile.ZipFile(dist / (prefix.rstrip("/") + ".zip")) as archive:
                    names = set(archive.namelist())
                    for relative in ("scripts/import_capabilities.py",
                                     "packaging/local-capabilities/skill-manifest.json",
                                     "packaging/local-capabilities/mcp-profile.json",
                                     "packaging/local-capabilities/jshook-guard.mjs",
                                     "skills/unauth-exploit/SKILL.md",
                                     "skills/edr-bypass-re/SKILL.md",
                                     "start.bat" if target == "windows" else "start.sh"):
                        self.assertIn(prefix + relative, names)
                    entries = [name for name in names if name.startswith(prefix + "skills/")
                               and name.endswith("/SKILL.md")]
                    self.assertEqual(len(entries), 65)


if __name__ == "__main__":
    unittest.main()
