#!/usr/bin/env python3
"""Read-only, bounded directory metadata preview. No deletion functionality."""

from __future__ import annotations

import argparse
import json
import os
import stat
import sys
from contextlib import contextmanager

SCRATCH = ".openai-disposable"
DEFAULT_LIMIT = 200
MAX_LIMIT = 1000
MAX_PATH = 4096


class PreviewError(ValueError):
    """A fixed diagnostic that does not reveal an input path or file content."""


@contextmanager
def directory_fd(path: str):
    if not hasattr(os, "O_NOFOLLOW") or not hasattr(os, "O_DIRECTORY"):
        raise PreviewError("no_follow_unavailable")
    path = os.fspath(path)
    if not isinstance(path, str) or not path or "\x00" in path or len(path) > MAX_PATH:
        raise PreviewError("invalid_directory")
    flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
    fd = None
    try:
        fd = os.open(os.sep, flags)
        for part in os.path.abspath(path).split(os.sep):
            if part:
                next_fd = os.open(part, flags, dir_fd=fd)
                os.close(fd)
                fd = next_fd
        yield fd
    except OSError:
        raise PreviewError("directory_unavailable_or_symlink") from None
    finally:
        if fd is not None:
            os.close(fd)


def entry_metadata(name: str, info: os.stat_result, prefix: str, temporary: bool) -> dict:
    mode = info.st_mode
    kind = (
        "file" if stat.S_ISREG(mode) else
        "directory" if stat.S_ISDIR(mode) else
        "symlink" if stat.S_ISLNK(mode) else
        "other"
    )
    review = temporary and kind == "file" and info.st_nlink == 1
    row = {
        "relative_path": f"{prefix}/{name}" if prefix else name,
        "kind": kind,
        "policy": "temporary_metadata_review_only" if review else "protected_keep",
        "link_count": info.st_nlink,
        "modified_ns": info.st_mtime_ns,
    }
    if kind == "file":
        row["logical_bytes"] = info.st_size
    return row


def scan_directory(fd: int, limit: int, prefix="", temporary=False) -> dict:
    rows = []
    partial = False
    unavailable = 0
    seen = 0
    try:
        with os.scandir(fd) as entries:
            for item in entries:
                if seen == limit:
                    partial = True
                    break
                seen += 1
                try:
                    info = item.stat(follow_symlinks=False)
                except OSError:
                    unavailable += 1
                    partial = True
                    continue
                rows.append(entry_metadata(item.name, info, prefix, temporary))
    except OSError:
        raise PreviewError("directory_metadata_unavailable") from None
    rows.sort(key=lambda row: row["relative_path"])
    return {
        "entries": rows,
        "entries_seen": seen,
        "unavailable_entries": unavailable,
        "partial": partial,
        "regular_file_bytes_seen": sum(row.get("logical_bytes", 0) for row in rows),
    }


def preview(path: str, limit=DEFAULT_LIMIT) -> dict:
    if isinstance(limit, bool) or not isinstance(limit, int) or not 1 <= limit <= MAX_LIMIT:
        raise PreviewError("invalid_limit")
    with directory_fd(path) as root_fd:
        top = scan_directory(root_fd, limit)
        scratch = {"status": "absent"}
        try:
            info = os.stat(SCRATCH, dir_fd=root_fd, follow_symlinks=False)
        except FileNotFoundError:
            info = None
        except OSError:
            raise PreviewError("scratch_metadata_unavailable") from None
        if info is not None:
            if stat.S_ISLNK(info.st_mode):
                scratch = {"status": "symlink_not_followed"}
            elif not stat.S_ISDIR(info.st_mode):
                scratch = {"status": "not_directory"}
            else:
                scratch_fd = None
                try:
                    scratch_fd = os.open(
                        SCRATCH,
                        os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW,
                        dir_fd=root_fd,
                    )
                    current = os.fstat(scratch_fd)
                    if (current.st_dev, current.st_ino) != (info.st_dev, info.st_ino):
                        raise PreviewError("scratch_changed_during_preview")
                    scratch = {
                        "status": "previewed",
                        **scan_directory(scratch_fd, limit, SCRATCH, temporary=True),
                    }
                except OSError:
                    raise PreviewError("scratch_unavailable_or_changed") from None
                finally:
                    if scratch_fd is not None:
                        os.close(scratch_fd)
    return {
        "version": 1,
        "mode": "metadata_preview_only",
        "changes_performed": False,
        "limit_per_directory": limit,
        "partial": top["partial"] or scratch.get("partial", False),
        "top_level": top,
        "scratch": scratch,
        "reference_checks_performed": False,
        "open_file_checks_performed": False,
    }


class Parser(argparse.ArgumentParser):
    def error(self, message):
        raise PreviewError("invalid_arguments")


def main(argv=None) -> int:
    parser = Parser(description=__doc__)
    parser.add_argument("directory")
    parser.add_argument("--limit", type=int, default=DEFAULT_LIMIT)
    try:
        args = parser.parse_args(argv)
        result = preview(args.directory, args.limit)
    except PreviewError as exc:
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 2
    # Escape control characters in untrusted file names, never render as commands.
    print(json.dumps(result, ensure_ascii=True, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
