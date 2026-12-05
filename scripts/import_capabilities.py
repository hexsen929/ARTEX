#!/usr/bin/env python3
"""Import shipped extensions through the BaaRai management API.

With no --url this prints an offline source inventory. --url inspects a target;
--apply creates missing MCP definitions disabled. FOFA can be registered without
credentials; its explicit profile bindings only fill absent visibility rows.
--only-fofa limits the operation to that optional service. --bind-skills explicitly
adds suggested bindings for imported skills. Existing MCP definitions and base
skill bindings are never replaced. This command never launches a tool or task.
"""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import re
import sys
from urllib import error, parse, request

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "packaging" / "local-capabilities"
PLACEHOLDER = re.compile(r"\$\{([A-Z][A-Z0-9_]*)\}")
MAX_RESPONSE = 4 << 20


class ImportError(ValueError):
    """Only fixed diagnostics, never credentials or server response bodies."""


class NoRedirect(request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class API:
    def __init__(self, url, token):
        try:
            parsed = parse.urlsplit(url)
            valid = (parsed.scheme in ("http", "https") and parsed.hostname
                     and parsed.port != 0 and not parsed.username
                     and not parsed.password and not parsed.query and not parsed.fragment)
        except ValueError:
            valid = False
        if not valid:
            raise ImportError("invalid_api_url")
        if not token or any(c in token for c in "\r\n"):
            raise ImportError("missing_or_invalid_api_token")
        self.url = url.rstrip("/")
        self.token = token
        self.opener = request.build_opener(NoRedirect())

    def call(self, method, path, body=None):
        data = None if body is None else json.dumps(body).encode()
        req = request.Request(self.url + path, data=data, method=method,
                              headers={"Authorization": "Bearer " + self.token,
                                       "Content-Type": "application/json"})
        try:
            with self.opener.open(req, timeout=30) as response:
                raw = response.read(MAX_RESPONSE + 1)
            if len(raw) > MAX_RESPONSE:
                raise ImportError("api_response_limit")
            return json.loads(raw)
        except error.HTTPError as exc:
            raise ImportError("api_http_" + str(exc.code)) from None
        except ImportError:
            raise
        except (OSError, ValueError, error.URLError):
            raise ImportError("api_request_failed") from None


def expand(value, environment):
    if isinstance(value, str):
        def replace(match):
            name = match.group(1)
            result = environment.get(name, "")
            if not result or PLACEHOLDER.search(result):
                raise ImportError("missing_placeholder:" + name)
            return result
        return PLACEHOLDER.sub(replace, value)
    if isinstance(value, list):
        return [expand(item, environment) for item in value]
    if isinstance(value, dict):
        return {key: expand(item, environment) for key, item in value.items()}
    return value


def load_bundle(package=PACKAGE):
    try:
        manifest = json.loads((package / "skill-manifest.json").read_text())
        profile = json.loads((package / "mcp-profile.json").read_text())
    except (OSError, ValueError):
        raise ImportError("bundle_unavailable") from None
    if manifest.get("version") != 1 or profile.get("version") != 1:
        raise ImportError("unsupported_bundle_version")
    for kind, rows in (("skill", manifest["skills"]), ("mcp", profile["servers"])):
        names = [row["name"].casefold() for row in rows]
        if len(names) != len(set(names)):
            raise ImportError("duplicate_bundle_" + kind)
    return manifest, profile


def expand_fofa(template, environment):
    """FOFA may be registered disabled before credentials have been supplied."""
    environment = dict(environment)
    if not environment.get("OPENAI_REPO_DIR"):
        environment["OPENAI_REPO_DIR"] = str(ROOT)
    template = {**template, "env": dict(template.get("env", {}))}
    for name in ("FOFA_EMAIL", "FOFA_KEY"):
        value = environment.get(name, "")
        # Never persist an unexpanded placeholder as a real credential. The
        # adapter itself also refuses missing or placeholder credential values.
        if not value or PLACEHOLDER.search(value):
            value = ""
        template["env"][name] = value
    return expand(template, environment)


def import_bundle(api, manifest, profile, environment, *, apply=False, bind=False,
                  only_fofa=False):
    """Plan all operations before writes; never expose configuration values."""
    if only_fofa and bind:
        raise ImportError("only_fofa_cannot_bind_skills")
    result = {"mode": "apply" if apply else "plan", "mcp": [], "skills": [],
              "mcp_bindings": [],
              "external_mcp_without_shipped_definition":
              manifest["external_mcp_without_shipped_definition"]}
    servers = api.call("GET", "/api/mcp")["servers"]
    existing = {server["name"].casefold(): server for server in servers}
    additions = []
    templates = [row for row in profile["servers"]
                 if not only_fofa or row["name"].casefold() == "fofa"]
    for template in templates:
        name = template["name"]
        if name.casefold() in existing:
            result["mcp"].append({"name": name, "status": "keep_existing"})
            continue
        try:
            body = (expand_fofa(template, environment) if name.casefold() == "fofa"
                    else expand(template, environment))
        except ImportError as exc:
            result["mcp"].append({"name": name, "status": "blocked", "reason": str(exc)})
            continue
        body["enabled"] = False
        body.pop("id", None)
        additions.append(body)
        result["mcp"].append({"name": name, "status": "create_disabled"})

    # Only the dedicated FOFA rows are defaults. Other optional MCP profile
    # bindings retain the old behavior and never acquire implicit permissions.
    fofa_rows = [row for row in profile.get("bindings", [])
                 if row.get("server_name", "").casefold() == "fofa"
                 and row.get("enabled") is True]
    agents = {}
    if bind or fofa_rows:
        agents = {row["key"]: str(row["id"])
                  for row in api.call("GET", "/api/agents")["agents"]}

    bindings = []
    if bind:
        available = {row["name"] for row in api.call("GET", "/api/skills")["skills"]}
        for row in manifest["skills"]:
            if row["status"] != "imported_source":
                continue
            name = row["name"]
            if name not in available:
                result["skills"].append({"name": name, "status": "missing_server_files"})
                continue
            path = "/api/visibility/skill/" + parse.quote(name, safe="")
            visible = {str(value) for value in api.call("GET", path)["agents"]}
            for agent_key in row["suggested_agents"]:
                agent_id = agents.get(agent_key)
                status = ("missing_agent" if agent_id is None else
                          "keep_visible" if agent_id in visible else "bind")
                result["skills"].append({"name": name, "agent": agent_key, "status": status})
                if status == "bind":
                    bindings.append({"agent_id": agent_id, "skill_name": name, "visible": True})

    fofa = existing.get("fofa")
    fofa_available = bool(fofa) or any(row["name"].casefold() == "fofa" for row in additions)
    visible_fofa = set()
    if fofa_rows and fofa:
        path = "/api/visibility/mcp/" + parse.quote(str(fofa["id"]), safe="")
        visible_fofa = {str(value) for value in api.call("GET", path)["agents"]}
    fofa_bindings = []
    seen = set()
    for row in fofa_rows:
        agent_key = row.get("agent_key", "")
        tool_name = row.get("mcp_tool_name", "")
        if (agent_key, tool_name) in seen:
            continue
        seen.add((agent_key, tool_name))
        agent_id = agents.get(agent_key)
        status = ("unsupported_binding" if tool_name else
                  "missing_agent" if agent_id is None else
                  "missing_server" if not fofa_available else
                  "keep_visible" if agent_id in visible_fofa else "ensure_missing")
        result["mcp_bindings"].append({"name": "fofa", "agent": agent_key, "status": status})
        if status == "ensure_missing":
            fofa_bindings.append({"agent_id": agent_id, "agent_key": agent_key,
                                  "mcp_tool_name": tool_name})

    # API writes are intentionally sequential and not retried: a timeout may mean
    # a write already succeeded. A later run first re-reads the authoritative state.
    if apply:
        for body in additions:
            reply = api.call("POST", "/api/mcp", body)
            if not reply.get("id"):
                raise ImportError("mcp_write_unconfirmed")
            existing[body["name"].casefold()] = {"id": reply["id"]}
            for row in result["mcp"]:
                if row["name"] == body["name"]:
                    row["status"] = "created_disabled"
        for body in bindings:
            reply = api.call("POST", "/api/visibility/skill/toggle", body)
            if reply.get("ok") is not True:
                raise ImportError("skill_binding_unconfirmed")
            for row in result["skills"]:
                if row["name"] == body["skill_name"] and row.get("status") == "bind":
                    if agents.get(row["agent"]) == body["agent_id"]:
                        row["status"] = "bound"
        for body in fofa_bindings:
            server_id = existing["fofa"]["id"]
            path = "/api/mcp/" + parse.quote(str(server_id), safe="") + "/fofa-bindings"
            # A separate missing-only endpoint is essential: the legacy toggle
            # upserts enabled=true and cannot distinguish disabled from absent.
            reply = api.call("POST", path, {"agent_id": body["agent_id"],
                                           "mcp_tool_name": body["mcp_tool_name"]})
            if reply.get("ok") is not True or not isinstance(reply.get("inserted"), bool):
                raise ImportError("fofa_binding_unconfirmed")
            for row in result["mcp_bindings"]:
                if row["agent"] == body["agent_key"]:
                    row["status"] = "bound" if reply["inserted"] else "keep_existing"
    return result


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", help="Explicit target API origin (no login credentials in URL)")
    parser.add_argument("--token-env", default="OPENAI_TOKEN")
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--only-fofa", action="store_true",
                        help="Only register FOFA disabled and fill its absent profile bindings")
    parser.add_argument("--bind-skills", action="store_true",
                        help="Explicitly enable suggested roles for imported skills only")
    args = parser.parse_args(argv)
    try:
        manifest, profile = load_bundle()
        if not args.url:
            if args.apply or args.bind_skills or args.only_fofa:
                raise ImportError("api_url_required")
            result = {"mode": "offline_source_inventory",
                      "skills": [{"name": row["name"], "status": row["status"]}
                                 for row in manifest["skills"]],
                      "optional_mcp": [row["name"] for row in profile["servers"]],
                      "external_mcp_without_shipped_definition":
                      manifest["external_mcp_without_shipped_definition"]}
        else:
            result = import_bundle(API(args.url, os.environ.get(args.token_env, "")),
                                   manifest, profile, os.environ,
                                   apply=args.apply, bind=args.bind_skills,
                                   only_fofa=args.only_fofa)
        print(json.dumps(result, ensure_ascii=False, indent=2))
        incomplete = {"blocked", "missing_server_files", "missing_agent",
                      "missing_server", "unsupported_binding"}
        return 3 if any(row.get("status") in incomplete
                        for kind in ("mcp", "skills", "mcp_bindings")
                        for row in result.get(kind, [])) else 0
    except ImportError as exc:
        print(json.dumps({"error": str(exc),
                          "next_step": "re-read target state before retrying an uncertain write"}),
              file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
