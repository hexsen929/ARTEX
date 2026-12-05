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
        self.mcp_rules = {}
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
            if path.startswith("/api/visibility/mcp/"):
                server_id = int(path.rsplit("/", 1)[1])
                return {"agents": list({agent_id for (mid, agent_id, _), enabled
                                        in self.mcp_rules.items() if mid == server_id and enabled})}
            raise AssertionError(path)
        self.writes.append((path, copy.deepcopy(body)))
        if path == "/api/mcp":
            value = {**body, "id": len(self.servers) + 1}
            self.servers.append(value)
            return {"id": value["id"]}
        if path == "/api/visibility/skill/toggle":
            self.visible.add(body["agent_id"])
            return {"ok": True}
        if path.startswith("/api/mcp/") and path.endswith("/fofa-bindings"):
            server_id = int(path.split("/")[3])
            exists = any(mid == server_id and agent_id == body["agent_id"]
                         for mid, agent_id, _ in self.mcp_rules)
            if not exists:
                self.mcp_rules[(server_id, body["agent_id"], body["mcp_tool_name"])] = True
            return {"ok": True, "inserted": not exists}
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

    def test_shipped_fofa_is_created_disabled_without_exposing_environment(self):
        _, profile = bundle.load_bundle()
        fofa = next(row for row in profile["servers"] if row["name"] == "fofa")
        self.profile = {"servers": [fofa]}
        self.env = {"OPENAI_REPO_DIR": "/synthetic/bundle root",
                    "FOFA_EMAIL": "synthetic-account", "FOFA_KEY": "synthetic-fofa-secret"}
        result = self.run_import(apply=True)
        self.assertEqual(result["mcp"], [{"name": "fofa", "status": "created_disabled"}])
        self.assertEqual(len(self.api.writes), 1)
        path, body = self.api.writes[0]
        self.assertEqual(path, "/api/mcp")
        self.assertEqual(body["command"], "python3")
        self.assertEqual(body["args"], ["/synthetic/bundle root/packaging/local-capabilities/fofa/fofa_mcp.py"])
        self.assertFalse(body["enabled"])
        self.assertNotIn("synthetic-fofa-secret", json.dumps(result))
        self.assertNotIn("synthetic-account", json.dumps(result))
        self.run_import(apply=True)
        self.assertEqual(len(self.api.writes), 1)

    def test_shipped_fofa_without_credentials_is_disabled_and_existing_wins(self):
        _, profile = bundle.load_bundle()
        self.profile = {"servers": [next(row for row in profile["servers"] if row["name"] == "fofa")]}
        self.env = {}
        result = self.run_import(apply=True)
        self.assertEqual(result["mcp"][0]["status"], "created_disabled")
        self.assertFalse(self.api.writes[0][1]["enabled"])
        self.assertEqual(self.api.writes[0][1]["env"], {"FOFA_EMAIL": "", "FOFA_KEY": ""})
        self.assertEqual(self.api.writes[0][1]["args"],
                         [str(bundle.ROOT / "packaging/local-capabilities/fofa/fofa_mcp.py")])
        before = copy.deepcopy(self.api.writes)
        self.api.servers[-1]["name"] = "FOFA"
        self.api.servers[-1]["enabled"] = True
        self.api.servers[-1]["env"] = {"FOFA_KEY": "retained-secret"}
        result = self.run_import(apply=True)
        self.assertEqual(result["mcp"][0]["status"], "keep_existing")
        self.assertEqual(self.api.writes, before)
        self.assertEqual(self.api.servers[-1]["env"], {"FOFA_KEY": "retained-secret"})
        self.assertTrue(self.api.servers[-1]["enabled"])

    def fofa_defaults(self):
        _, profile = bundle.load_bundle()
        self.profile = {"servers": [next(row for row in profile["servers"] if row["name"] == "fofa")],
                        "bindings": []}
        self.env = {}
        keys = ("planner", "worker", "pentest", "mainagent", "verifier", "kb_curator")
        self.api.agents = [{"key": key, "id": str(100 + i)} for i, key in enumerate(keys)]
        self.profile["bindings"] = [
            {"agent_key": key, "server_name": "fofa", "mcp_tool_name": "", "enabled": True}
            for key in keys]
        return keys

    def test_shipped_fofa_defaults_are_exactly_six_named_agent_bindings(self):
        _, profile = bundle.load_bundle()
        rows = [row for row in profile["bindings"] if row["server_name"] == "fofa"]
        self.assertEqual({row["agent_key"] for row in rows},
                         {"planner", "worker", "pentest", "mainagent", "verifier", "kb_curator"})
        self.assertEqual(len(rows), 6)
        self.assertTrue(all(row["enabled"] is True and row["mcp_tool_name"] == "" for row in rows))

    def test_fofa_defaults_only_fill_missing_for_six_existing_agents(self):
        keys = self.fofa_defaults()
        self.api.servers.append({"name": "FOFA", "id": 99, "enabled": False,
                                 "env": {"FOFA_KEY": "retained-secret"}})
        self.api.mcp_rules[(99, "100", "")] = True
        self.api.mcp_rules[(99, "101", "")] = False
        self.api.mcp_rules[(99, "102", "other-tool")] = False
        self.api.mcp_rules[(1, "103", "")] = True
        before = copy.deepcopy(self.api.servers)
        preview = self.run_import()
        self.assertEqual(self.api.writes, [])
        self.assertEqual(preview["mcp_bindings"][0]["status"], "keep_visible")
        self.assertEqual(preview["mcp_bindings"][1]["status"], "ensure_missing")
        result = self.run_import(apply=True)
        self.assertEqual(self.api.servers, before)
        self.assertEqual(len(result["mcp_bindings"]), len(keys))
        self.assertFalse(self.api.mcp_rules[(99, "101", "")])
        self.assertFalse(self.api.mcp_rules[(99, "102", "other-tool")])
        self.assertNotIn((99, "102", ""), self.api.mcp_rules)
        self.assertEqual([row["status"] for row in result["mcp_bindings"]],
                         ["keep_visible", "keep_existing", "keep_existing", "bound", "bound", "bound"])
        self.assertTrue(all(path.endswith("/fofa-bindings") for path, _ in self.api.writes))
        before_rules = dict(self.api.mcp_rules)
        again = self.run_import(apply=True)
        self.assertEqual(self.api.mcp_rules, before_rules)
        self.assertNotIn("bound", [row["status"] for row in again["mcp_bindings"]])
        self.assertNotIn("retained-secret", json.dumps(result))

    def test_fofa_defaults_missing_agents_are_reported_not_created(self):
        self.fofa_defaults()
        self.api.agents = self.api.agents[:1]
        result = self.run_import(apply=True)
        self.assertEqual(len(self.api.agents), 1)
        self.assertEqual([row["status"] for row in result["mcp_bindings"]],
                         ["bound"] + ["missing_agent"] * 5)
        self.assertEqual(len(self.api.mcp_rules), 1)

    def test_fofa_placeholders_become_empty_credentials(self):
        self.fofa_defaults()
        self.env = {"FOFA_EMAIL": "${FOFA_EMAIL}", "FOFA_KEY": "${FOFA_KEY}"}
        self.run_import(apply=True)
        self.assertEqual(self.api.writes[0][1]["env"], {"FOFA_EMAIL": "", "FOFA_KEY": ""})

    def test_only_fofa_ignores_other_mcp_and_skill_defaults(self):
        self.fofa_defaults()
        self.profile["servers"].append({"name": "other", "command": "must-not-register"})
        self.profile["bindings"].append({"agent_key": "planner", "server_name": "browser",
                                         "mcp_tool_name": "", "enabled": True})
        result = self.run_import(apply=True, only_fofa=True)
        self.assertEqual([row["name"] for row in result["mcp"]], ["fofa"])
        self.assertEqual(result["skills"], [])
        self.assertEqual(len(self.api.servers), 3)
        self.assertEqual(len(self.api.mcp_rules), 6)
        with self.assertRaisesRegex(bundle.ImportError, "only_fofa_cannot_bind_skills"):
            self.run_import(apply=True, bind=True, only_fofa=True)

    def test_fofa_binding_schema_does_not_broaden_named_tools(self):
        self.fofa_defaults()
        self.profile["bindings"][0]["mcp_tool_name"] = "fofa_search"
        self.profile["bindings"][1]["enabled"] = False
        result = self.run_import(apply=True)
        self.assertEqual(result["mcp_bindings"][0]["status"], "unsupported_binding")
        self.assertEqual(len(self.api.mcp_rules), 4)

    def test_fofa_binding_unconfirmed_write_stops_without_retry(self):
        self.fofa_defaults()
        original = self.api.call

        def fail(method, path, body=None):
            if path.endswith("/fofa-bindings"):
                self.api.writes.append((path, copy.deepcopy(body)))
                return {"ok": True}
            return original(method, path, body)

        self.api.call = fail
        with self.assertRaisesRegex(bundle.ImportError, "fofa_binding_unconfirmed"):
            self.run_import(apply=True)
        self.assertEqual(len(self.api.writes), 2)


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
            binary = root / "openai"
            binary.write_text("synthetic packaging fixture, not an executable")
            dist = root / "dist"
            dist.mkdir()
            environment = {**os.environ, "OPENAI_PACKAGE_DIR": str(dist),
                           "OPENAI_BUILD_VERSION": "fixture"}
            for target in ("linux", "windows"):
                subprocess.run(["bash", "-e", "-c", harness, "package-test", str(binary), target],
                               cwd=bundle.ROOT, env=environment, check=True,
                               capture_output=True, text=True, timeout=45)
                prefix = f"openai-fixture-{target}-amd64/"
                with zipfile.ZipFile(dist / (prefix.rstrip("/") + ".zip")) as archive:
                    names = set(archive.namelist())
                    for relative in ("scripts/import_capabilities.py",
                                     "scripts/import_offline_resources.py",
                                     "packaging/local-capabilities/skill-manifest.json",
                                     "packaging/local-capabilities/mcp-profile.json",
                                     "packaging/local-capabilities/jshook-guard.mjs",
                                     "packaging/local-capabilities/fofa/fofa_mcp.py",
                                     "skills/unauth-exploit/SKILL.md",
                                     "skills/edr-bypass-re/SKILL.md",
                                     "start.bat" if target == "windows" else "start.sh"):
                        self.assertIn(prefix + relative, names)
                    entries = [name for name in names if name.startswith(prefix + "skills/")
                               and name.endswith("/SKILL.md")]
                    self.assertEqual(len(entries), 68)
                    for skill in ("pentest-execution", "pentest-redteam", "cdn-origin-tracing"):
                        self.assertIn(prefix + "skills/" + skill + "/SKILL.md", entries)


if __name__ == "__main__":
    unittest.main()
