#!/usr/bin/env python3
"""Run configured report commands and post their output via bin/post.

Config format (default: etc/report.conf, raw bytes / Big5-safe):
  [name]
  cmd = <shell command>
  board = <board>
  title = <title>        # expanded via strftime when it contains '%'
  owner = <owner>

For commands that write output files directly (repeatable; skips empty files):
  post = <board> | <title> | <owner> | <file>

Single-output sections capture stdout to a temp file and skip empty output.
Fields in `post` are split on " | " (with surrounding spaces) so Big5 trail
byte 0x7C ('|') is preserved verbatim.
"""

import argparse
from dataclasses import dataclass, field
from datetime import datetime
import os
import re
import subprocess
import sys
import tempfile

_STRFTIME_RE = re.compile(rb"%[%aAbBcdDeFgGhHIjklmMnNpPrRsStTuUVwWxXyYzZ]")


@dataclass
class PostSpec:
    board: bytes
    title: bytes
    owner: bytes
    path: bytes


@dataclass
class Report:
    cmd: bytes = b""
    board: bytes = b""
    title: bytes = b""
    owner: bytes = b""
    posts: list[PostSpec] = field(default_factory=list)


def parse_config(conf_path: str) -> dict[str, Report]:
    reports: dict[str, Report] = {}
    current: Report | None = None

    with open(conf_path, "rb") as f:
        for lineno, raw in enumerate(f, 1):
            line = raw.strip()
            if not line or line[:1] in (b"#", b";"):
                continue
            if line.startswith(b"[") and line.endswith(b"]"):
                name = line[1:-1].strip().decode("ascii", errors="replace")
                if not name:
                    raise ValueError(f"{conf_path}:{lineno}: empty section name")
                current = reports.setdefault(name, Report())
                continue
            if current is None:
                raise ValueError(f"{conf_path}:{lineno}: key outside section")
            if b"=" not in line:
                raise ValueError(f"{conf_path}:{lineno}: invalid line")
            key_b, val = line.split(b"=", 1)
            key = key_b.strip().decode("ascii", errors="replace")
            val = val.strip()
            if key == "cmd":
                current.cmd = val
            elif key == "board":
                current.board = val
            elif key == "title":
                current.title = val
            elif key == "owner":
                current.owner = val
            elif key == "post":
                parts = [p.strip() for p in val.split(b" | ")]
                if len(parts) != 4 or not all(parts):
                    raise ValueError(
                        f"{conf_path}:{lineno}: invalid post "
                        "(expected: board | title | owner | file)"
                    )
                current.posts.append(PostSpec(*parts))
            else:
                raise ValueError(f"{conf_path}:{lineno}: unknown key: {key}")
    return reports


def expand_title(title: bytes, now: datetime) -> bytes:
    if b"%" not in title:
        return title
    # 0x25 ('%') never occurs as a Big5 lead or trail byte.
    return _STRFTIME_RE.sub(
        lambda m: now.strftime(m.group(0).decode("ascii")).encode("ascii"),
        title,
    )


def do_post(
    board: bytes,
    title: bytes,
    owner: bytes,
    path: bytes,
    now: datetime,
    dry_run: bool,
) -> int:
    expanded = expand_title(title, now)
    if dry_run:
        sys.stdout.buffer.write(
            b"[dry-run] bin/post "
            + b" | ".join([board, expanded, owner, path])
            + b"\n"
        )
        return 0
    if not os.path.isfile(path) or os.path.getsize(path) == 0:
        return 0
    return subprocess.run([b"bin/post", board, expanded, owner, path]).returncode


def run_report(name: str, rpt: Report, dry_run: bool) -> int:
    if not rpt.cmd:
        print(f"postreport: [{name}]: missing cmd", file=sys.stderr)
        return 1
    if rpt.board and (not rpt.title or not rpt.owner):
        print(
            f"postreport: [{name}]: board requires title and owner",
            file=sys.stderr,
        )
        return 1
    if not rpt.board and not rpt.posts:
        print(
            f"postreport: [{name}]: no board or post configured",
            file=sys.stderr,
        )
        return 1

    now = datetime.now()
    rc = 0

    if dry_run:
        sys.stdout.buffer.write(b"[dry-run] " + rpt.cmd + b"\n")
        if rpt.board:
            do_post(rpt.board, rpt.title, rpt.owner, b"<stdout>", now, True)
    elif rpt.board:
        with tempfile.NamedTemporaryFile(prefix="postreport.") as tf:
            res = subprocess.run(rpt.cmd, shell=True, stdout=tf)
            if res.returncode != 0:
                print(
                    f"postreport: [{name}]: command failed (exit {res.returncode})",
                    file=sys.stderr,
                )
                return 1
            tf.flush()
            if do_post(
                rpt.board, rpt.title, rpt.owner, os.fsencode(tf.name), now, False
            ) != 0:
                rc = 1
    else:
        res = subprocess.run(rpt.cmd, shell=True)
        if res.returncode != 0:
            print(
                f"postreport: [{name}]: command failed (exit {res.returncode})",
                file=sys.stderr,
            )
            return 1

    for spec in rpt.posts:
        if do_post(spec.board, spec.title, spec.owner, spec.path, now, dry_run) != 0:
            rc = 1
    return rc


def main() -> int:
    # Run from BBSHOME (parent of bin/), preserving symlinks like dirname "$0".
    os.chdir(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

    parser = argparse.ArgumentParser(
        description="Run configured report commands and post via bin/post."
    )
    parser.add_argument(
        "-c", "--config", default="etc/report.conf", help="config file path"
    )
    parser.add_argument(
        "-l", "--list", action="store_true", help="list configured reports"
    )
    parser.add_argument(
        "-n", "--dry-run", action="store_true", help="print actions without running"
    )
    parser.add_argument("names", nargs="*", metavar="name", help="report name(s)")
    args = parser.parse_args()

    if not os.path.isfile(args.config):
        print(f"postreport: config not found: {args.config}", file=sys.stderr)
        return 1

    try:
        reports = parse_config(args.config)
    except ValueError as e:
        print(f"postreport: {e}", file=sys.stderr)
        return 1

    if args.list:
        for name in reports:
            print(name)
        return 0

    if not args.names:
        parser.print_usage(sys.stderr)
        return 2

    status = 0
    for name in args.names:
        rpt = reports.get(name)
        if rpt is None:
            print(f"postreport: report not found: {name}", file=sys.stderr)
            status = 1
            continue
        if run_report(name, rpt, args.dry_run) != 0:
            status = 1
    return status


if __name__ == "__main__":
    raise SystemExit(main())
