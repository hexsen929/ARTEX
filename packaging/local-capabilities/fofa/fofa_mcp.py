#!/usr/bin/env python3
"""Small stdlib-only FOFA MCP adapter. Credentials are read only from its env."""

import base64
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

MAX = 1 << 20
PROTOCOLS = ("2024-11-05", "2025-03-26", "2025-06-18")


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


# FOFA credentials occur in its documented query parameters. Refuse redirects
# and inherited process-wide proxies, and never log request URLs or exceptions.
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())


def reply(value):
    data = json.dumps(value, separators=(",", ":")).encode() + b"\n"
    sys.stdout.buffer.write(data)
    sys.stdout.buffer.flush()


def error(request_id, code, message):
    reply({"jsonrpc": "2.0", "id": request_id,
           "error": {"code": code, "message": message}})


def search(args):
    if not isinstance(args, dict):
        return {"ok": False, "error": "tool arguments must be an object"}
    email = os.environ.get("FOFA_EMAIL", "").strip()
    key = os.environ.get("FOFA_KEY", "").strip()
    if (not email or not key or "${" in email or "${" in key
            or len(email) > 320 or len(key) > 4096
            or any(c in email + key for c in "\r\n\0")):
        return {"ok": False, "error": "FOFA_EMAIL and FOFA_KEY must be configured in this MCP's encrypted environment"}
    query = args.get("query")
    if not isinstance(query, str) or not query.strip() or len(query) > 2048:
        return {"ok": False, "error": "query must contain 1–2048 characters"}
    query = query.strip()
    limit = args.get("limit", 20)
    if isinstance(limit, bool) or not isinstance(limit, int):
        return {"ok": False, "error": "limit must be an integer"}
    limit = max(1, min(limit, 20))
    params = urllib.parse.urlencode({
        "email": email, "key": key,
        "qbase64": base64.b64encode(query.encode()).decode(),
        "fields": "host,title,ip,port,protocol,server", "size": limit,
    })
    req = urllib.request.Request(
        "https://fofa.info/api/v1/search/all?" + params,
        headers={"Accept": "application/json", "User-Agent": "OpenAI-FOFA-MCP/1"})
    try:
        with opener.open(req, timeout=15) as response:
            raw = response.read(MAX + 1)
        if len(raw) > MAX:
            return {"ok": False, "error": "response exceeded 1 MiB"}
        obj = json.loads(raw)
        if not isinstance(obj, dict) or obj.get("error"):
            return {"ok": False, "error": "FOFA service rejected the query; verify service account and credits"}
        results = obj.get("results")
        if not isinstance(results, list) or any(not isinstance(row, list) for row in results):
            return {"ok": False, "error": "FOFA response format was invalid"}
        return {"ok": True, "query": query, "size": len(results[:limit]),
                "results": results[:limit]}
    except (urllib.error.URLError, TimeoutError, OSError, ValueError, RecursionError):
        # HTTPError/URLError include credential-bearing URLs. Never echo them.
        return {"ok": False, "error": "FOFA request failed (credentials and service may be unavailable)"}


def dispatch(msg):
    if not isinstance(msg, dict):
        error(None, -32600, "request object required")
        return
    request_id = msg.get("id")
    has_id = "id" in msg
    if (msg.get("jsonrpc") != "2.0" or not isinstance(msg.get("method"), str)
            or (has_id and (isinstance(request_id, bool)
                            or not isinstance(request_id, (str, int, type(None)))))):
        error(None, -32600, "invalid JSON-RPC request")
        return
    # Notifications cannot invoke a tool or spend FOFA credits.
    if not has_id:
        return
    method = msg["method"]
    params = msg.get("params", {})
    if not isinstance(params, dict):
        error(request_id, -32602, "params object required")
        return
    if method == "initialize":
        protocol = params.get("protocolVersion")
        result = {"protocolVersion": protocol if protocol in PROTOCOLS else PROTOCOLS[-1],
                  "capabilities": {"tools": {}},
                  "serverInfo": {"name": "openai-fofa", "version": "1.1.0"}}
    elif method == "ping":
        result = {}
    elif method == "tools/list":
        result = {"tools": [{
            "name": "fofa_search",
            "description": "Query FOFA for assets in the operator-approved engagement scope. Returned records are leads, not proof of vulnerability or authorization.",
            "inputSchema": {"type": "object", "properties": {
                "query": {"type": "string", "description": "FOFA query syntax", "maxLength": 2048},
                "limit": {"type": "integer", "minimum": 1, "maximum": 20}},
                "required": ["query"], "additionalProperties": False},
            "annotations": {"readOnlyHint": True, "openWorldHint": True},
        }]}
    elif method == "tools/call":
        if params.get("name") != "fofa_search":
            error(request_id, -32602, "unknown tool")
            return
        value = search(params.get("arguments", {}))
        result = {"content": [{"type": "text", "text": json.dumps(value, ensure_ascii=False)}],
                  "isError": not value.get("ok")}
    else:
        error(request_id, -32601, "method not supported")
        return
    reply({"jsonrpc": "2.0", "id": request_id, "result": result})


def main():
    # Bound allocation before parsing, then drain an oversized line in chunks
    # so the rejected tail cannot be interpreted as another JSON-RPC request.
    while True:
        line = sys.stdin.buffer.readline(MAX + 1)
        if not line:
            break
        if len(line) > MAX:
            while line and not line.endswith(b"\n"):
                line = sys.stdin.buffer.readline(MAX + 1)
            error(None, -32600, "request exceeds 1 MiB")
            continue
        try:
            msg = json.loads(line)
        except (ValueError, RecursionError):
            error(None, -32700, "invalid JSON")
            continue
        dispatch(msg)


if __name__ == "__main__":
    main()
