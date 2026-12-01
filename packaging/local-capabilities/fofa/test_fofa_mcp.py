"""Offline contract tests; fake transport prevents credential-bearing requests."""

import importlib.util
import io
import json
import os
from pathlib import Path
import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

SPEC = importlib.util.spec_from_file_location("fofa_mcp", Path(__file__).with_name("fofa_mcp.py"))
m = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(m)
CREDENTIALS = {"FOFA_EMAIL": "fixture-mail", "FOFA_KEY": "fixture-key"}


class Reply:
    def __init__(self, value):
        self.raw = json.dumps(value).encode()

    def __enter__(self):
        return self

    def __exit__(self, *args):
        pass

    def read(self, count):
        return self.raw[:count]


class FofaMCPTests(unittest.TestCase):
    def test_requires_local_credentials_before_any_request(self):
        for values in ({}, {"FOFA_EMAIL": "${FOFA_EMAIL}", "FOFA_KEY": "${FOFA_KEY}"}):
            with patch.dict(os.environ, values, clear=True), patch.object(m.opener, "open") as send:
                self.assertFalse(m.search({"query": 'title="fixture"'})["ok"])
            send.assert_not_called()

    def test_search_is_bounded(self):
        fake = Reply({"error": False, "size": 40, "results": [["fixture"]] * 40})
        with patch.dict(os.environ, CREDENTIALS, clear=True), patch.object(m.opener, "open", return_value=fake) as send:
            result = m.search({"query": 'domain="example.test"', "limit": 500})
        self.assertTrue(result["ok"])
        self.assertEqual(result["size"], 20)
        self.assertEqual(len(result["results"]), 20)
        req = send.call_args.args[0]
        parsed = urlsplit(req.full_url)
        self.assertEqual(req.get_method(), "GET")
        self.assertEqual((parsed.scheme, parsed.netloc, parsed.path),
                         ("https", "fofa.info", "/api/v1/search/all"))
        self.assertEqual(parse_qs(parsed.query)["size"], ["20"])

    def test_remote_errors_do_not_echo_credential(self):
        with patch.dict(os.environ, CREDENTIALS, clear=True), patch.object(m.opener, "open", side_effect=OSError("fixture-key")):
            result = json.dumps(m.search({"query": 'title="fixture"'}))
        self.assertNotIn("fixture-key", result)

    def test_invalid_arguments_never_send(self):
        for args in ([], {"query": {}}, {"query": "fixture", "limit": True},
                     {"query": "fixture", "limit": "2"}):
            with patch.dict(os.environ, CREDENTIALS, clear=True), patch.object(m.opener, "open") as send:
                self.assertFalse(m.search(args)["ok"])
            send.assert_not_called()

    def test_malformed_upstream_is_a_tool_error(self):
        for body in ([], None, {"results": {}}, {"results": [None]}, {"error": True, "errmsg": "fixture-key"}):
            with patch.dict(os.environ, CREDENTIALS, clear=True), patch.object(m.opener, "open", return_value=Reply(body)):
                result = m.search({"query": "fixture"})
            self.assertFalse(result["ok"])
            self.assertNotIn("fixture-key", json.dumps(result))

    def test_tool_list_and_notifications(self):
        got = []
        with patch.object(m, "reply", side_effect=got.append):
            m.dispatch({"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
        self.assertEqual(got[0]["result"]["tools"][0]["name"], "fofa_search")
        with patch.object(m, "reply", side_effect=AssertionError("notification produced a response")), patch.object(m, "search") as search:
            m.dispatch({"jsonrpc": "2.0", "method": "notifications/initialized"})
            m.dispatch({"jsonrpc": "2.0", "method": "tools/call", "params": {"name": "fofa_search"}})
        search.assert_not_called()

    def test_invalid_requests_do_not_crash_the_protocol_loop(self):
        got = []
        with patch.object(m, "reply", side_effect=got.append):
            for body in ([], 1, None, {"jsonrpc": "2.0", "id": {}, "method": "ping"}):
                m.dispatch(body)
            m.dispatch({"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": []})
            m.dispatch({"jsonrpc": "2.0", "id": 2, "method": "ping"})
        self.assertEqual([row["error"]["code"] for row in got[:4]], [-32600] * 4)
        self.assertEqual(got[4]["error"]["code"], -32602)
        self.assertEqual(got[-1]["result"], {})

    def test_protocol_version_is_negotiated(self):
        got = []
        with patch.object(m, "reply", side_effect=got.append):
            for version in ("2025-03-26", "unsupported"):
                m.dispatch({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": version}})
        self.assertEqual(got[0]["result"]["protocolVersion"], "2025-03-26")
        self.assertIn(got[1]["result"]["protocolVersion"], m.PROTOCOLS)

    def test_oversized_lines_are_drained_and_next_request_works(self):
        payload = b"x" * (m.MAX + 40) + b"\nnot-json\n" + json.dumps({"jsonrpc": "2.0", "id": 4, "method": "ping"}).encode() + b"\n"
        got = []
        with patch.object(m.sys, "stdin", type("Input", (), {"buffer": io.BytesIO(payload)})()), patch.object(m, "reply", side_effect=got.append):
            m.main()
        self.assertEqual(got[0]["error"]["code"], -32600)
        self.assertEqual(got[1]["error"]["code"], -32700)
        self.assertEqual(got[2], {"jsonrpc": "2.0", "id": 4, "result": {}})


if __name__ == "__main__":
    unittest.main()
