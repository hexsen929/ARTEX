#!/usr/bin/env python3
"""Compare local Skill and names-only MCP catalogs without reading skill bodies.

This is an offline metadata report. It never imports, installs, binds or runs a
capability. MCP input must be a JSON list of names, or {"servers": [{"name": ...}]}.
Extra MCP fields are rejected so an actual service configuration is not accepted.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import stat
import sys
from contextlib import contextmanager
from typing import Iterable

MAX_DIRECTORY_ENTRIES = 4096
MAX_MCP_BYTES = 65536
MAX_MCP_NAMES = 512
MAX_INPUT_PATH = 4096
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,119}\Z")
FIXTURES = frozenset({"zz-probe"})


class AuditError(ValueError):
    """A fixed, non-sensitive diagnostic safe to return in CLI output."""


def _checked_path(path: str) -> str:
    value = os.fspath(path)
    if not isinstance(value, str) or not value or "\x00" in value or len(value) > MAX_INPUT_PATH:
        raise AuditError("invalid_input_path")
    return os.path.abspath(value)


@contextmanager
def _directory_fd(path: str):
    """Open every path component without following symlinks (POSIX only)."""
    if not hasattr(os, "O_NOFOLLOW") or not hasattr(os, "O_DIRECTORY"):
        raise AuditError("no_follow_unavailable")
    flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
    fd = None
    try:
        # abspath is lexical; unlike realpath/resolve it does not follow links.
        components = _checked_path(path).split(os.sep)
        fd = os.open(os.sep, flags)
        for component in components:
            if not component:
                continue
            child = os.open(component, flags, dir_fd=fd)
            os.close(fd)
            fd = child
        yield fd
    except OSError:
        raise AuditError("directory_unavailable_or_symlink") from None
    finally:
        if fd is not None:
            os.close(fd)


def _names(values: Iterable[str]) -> dict[str, str]:
    out: dict[str, str] = {}
    for value in values:
        if not isinstance(value, str) or NAME.fullmatch(value) is None:
            raise AuditError("invalid_catalog_name")
        normalized = value.casefold()
        if normalized in out:
            raise AuditError("ambiguous_catalog_name")
        out[normalized] = value
    return out


def skill_names(path: str) -> tuple[dict[str, str], int]:
    """Only enumerate skills/*/SKILL.md metadata; never open the Markdown."""
    found = []
    ignored = 0
    with _directory_fd(path) as root_fd:
        with os.scandir(root_fd) as entries:
            for count, entry in enumerate(entries, 1):
                if count > MAX_DIRECTORY_ENTRIES:
                    raise AuditError("directory_entry_limit")
                if entry.is_symlink() or not entry.is_dir(follow_symlinks=False):
                    ignored += 1
                    continue
                if NAME.fullmatch(entry.name) is None:
                    ignored += 1
                    continue
                child_fd = None
                try:
                    child_fd = os.open(
                        entry.name,
                        os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW,
                        dir_fd=root_fd,
                    )
                    info = os.stat("SKILL.md", dir_fd=child_fd, follow_symlinks=False)
                    if stat.S_ISREG(info.st_mode):
                        found.append(entry.name)
                    else:
                        ignored += 1
                except FileNotFoundError:
                    ignored += 1
                except OSError:
                    # Fail closed on races/access failures, without a path leak.
                    raise AuditError("skill_metadata_unavailable") from None
                finally:
                    if child_fd is not None:
                        os.close(child_fd)
    return _names(found), ignored


def mcp_names(path: str | None) -> dict[str, str]:
    """Read a bounded names-only JSON file; reject commands, URLs and env."""
    if path is None:
        return {}
    parent, basename = os.path.split(_checked_path(path))
    try:
        with _directory_fd(parent) as parent_fd:
            fd = os.open(
                basename, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent_fd
            )
            with os.fdopen(fd, "rb") as stream:
                info = os.fstat(stream.fileno())
                if not stat.S_ISREG(info.st_mode):
                    raise AuditError("mcp_file_not_regular")
                if info.st_size > MAX_MCP_BYTES:
                    raise AuditError("mcp_file_limit")
                raw = stream.read(MAX_MCP_BYTES + 1)
                if len(raw) > MAX_MCP_BYTES:
                    raise AuditError("mcp_file_limit")
        data = json.loads(raw)
    except (OSError, UnicodeError, json.JSONDecodeError, RecursionError):
        raise AuditError("mcp_file_unavailable_or_invalid") from None
    if isinstance(data, dict):
        if set(data) != {"servers"}:
            raise AuditError("mcp_names_only_required")
        data = data["servers"]
    if not isinstance(data, list):
        raise AuditError("mcp_names_only_required")
    if len(data) > MAX_MCP_NAMES:
        raise AuditError("mcp_name_limit")
    values = []
    for item in data:
        if isinstance(item, str):
            values.append(item)
        elif isinstance(item, dict) and set(item) == {"name"}:
            values.append(item["name"])
        else:
            raise AuditError("mcp_names_only_required")
    return _names(values)


def compare(base: dict[str, str], user: dict[str, str], *, skills: bool) -> dict:
    rows = []
    for key in sorted(base.keys() | user.keys()):
        if skills and key in FIXTURES:
            decision = "skip_fixture"
        elif key in base:
            decision = "keep_base"
        else:
            decision = "user_metadata_only"
        row = {"name": base.get(key, user.get(key)), "decision": decision}
        if key in base and key in user:
            row["conflict"] = True
            row["user_name"] = user[key]
        rows.append(row)
    return {
        "base_count": len(base),
        "user_count": len(user),
        "name_conflicts": len(base.keys() & user.keys()),
        "fixture_count": sum(row["decision"] == "skip_fixture" for row in rows),
        "entries": rows,
    }


def audit(base_skills: str, user_skills: str, base_mcp=None, user_mcp=None) -> dict:
    base, base_ignored = skill_names(base_skills)
    user, user_ignored = skill_names(user_skills)
    return {
        "version": 1,
        "mode": "offline_metadata_only",
        "conflict_policy": "BaaRai_base_wins_case_insensitively",
        "skills": compare(base, user, skills=True),
        "mcp": compare(mcp_names(base_mcp), mcp_names(user_mcp), skills=False),
        "ignored_skill_entries": {"base": base_ignored, "user": user_ignored},
        "limits": {
            "directory_entries": MAX_DIRECTORY_ENTRIES,
            "mcp_bytes": MAX_MCP_BYTES,
            "mcp_names": MAX_MCP_NAMES,
        },
    }


class _Parser(argparse.ArgumentParser):
    def error(self, message):
        # argparse's original message can echo a private argument or path.
        raise AuditError("invalid_arguments")


def main(argv=None) -> int:
    parser = _Parser(description=__doc__)
    parser.add_argument("--base-skills", required=True)
    parser.add_argument("--user-skills", required=True)
    parser.add_argument("--base-mcp", help="Optional names-only JSON catalog")
    parser.add_argument("--user-mcp", help="Optional names-only JSON catalog")
    try:
        args = parser.parse_args(argv)
        result = audit(args.base_skills, args.user_skills, args.base_mcp, args.user_mcp)
    except AuditError as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
