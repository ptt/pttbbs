#!/usr/bin/env python3
# Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
# SPDX-License-Identifier: MIT
"""Checks the names of commands that clients ask services for.

They are constants in service/<name>/protocol/commands.go. Clients in Go
must use these, so the compiler checks them; the strings of clients in C are
compared with them here. A command that its service does not take is an error
as well. Usage: check_commands.py [top of a tree that has more clients in C]
"""

import re
import sys
from pathlib import Path

BOF = Path(__file__).resolve().parent
COMMON = {"PING", "STATUS"}  # of every service, by svcrpc
WORDS = {"OK", "ERR"}  # of replies

# The service that a client in C asks, by its path under bof/ or the tree.
CLIENTS = {
    "client/bofsvc.c": "bof",
    "client/friend.c": "friend",
    "client/gem.c": "gem",
    "client/mailbox.c": "mailbox",
    "client/person.c": "person",
    "client/pollsvc.c": "poll",
    "client/register_svc.c": "register",
    "client/stashsvc.c": "stash",
    "backend/nest.c": "nest",
    "readmarks.c": "readmark",
    "common/bbs/stat.c": "stat",
}
NOT_CLIENTS = {
    "client/svcmsg.c", "client/svcjson.c",
    "common/bbs/content.c",  # of a service of the site: site/content
}

CONST = re.compile(r'^\s*(Cmd\w+)\s*= "([A-Z][A-Z0-9_]*)"', re.M)
STRING = re.compile(r'"([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*)"')
C_CALL = re.compile(r"\bsvcmsg_(?:call|ask)\w*\(")
GO_CALL = re.compile(
    r"(?:\b\w*(?:[cC]all|[aA]sk|Send|Get|Stream|List|one|list|search)"
    r"(?:\[[^\]]*\])?\([^;{}\n]*?|\bAction(?: =|:) *|\bEncode\()"
    r'"([A-Z][A-Z0-9_]+)"')


def code_of(path):
    text = path.read_text(encoding="latin-1")
    return re.sub(r"/\*.*?\*/|(?<![:\"])//[^\n]*",
                  lambda m: "\n" * m[0].count("\n"), text, flags=re.S)


def line_of(text, pos):
    return text.count("\n", 0, pos) + 1


def main():
    errors = []
    known = {}
    for path in sorted(BOF.glob("service/*/protocol/commands.go")):
        name = path.parts[-3]
        consts = dict(CONST.findall(path.read_text()))
        known[name] = set(consts.values())
        served = "".join(
            code_of(p) for p in (BOF / "service" / name).rglob("*.go")
            if p.parent.name in ("daemon", "rpc") and
            not p.name.endswith("_test.go"))
        for const, cmd in consts.items():
            if not re.search(r"\b%s\b" % const, served):
                errors.append(f"{path}: {name}.svc does not take {cmd}")
    if not known:
        errors.append("no service/*/protocol/commands.go")

    trees = [Path(a).resolve() for a in sys.argv[1:]]
    roots = [BOF] + [t / d for t in trees for d in ("common", "site", "service")]
    seen = set()
    for root in roots:
        base = root if root == BOF else root.parent
        for path in sorted(root.rglob("*.c")):
            rel = str(path.relative_to(base))
            if path.name.startswith("test_") or rel in NOT_CLIENTS:
                continue
            text = code_of(path)
            service = CLIENTS.get(rel)
            if not service:
                if C_CALL.search(text):
                    errors.append(f"{path}: not in CLIENTS of {__file__}")
                continue
            seen.add(rel)
            for m in STRING.finditer(text):
                if m[1] not in known[service] | COMMON | WORDS:
                    errors.append(f"{path}:{line_of(text, m.start())}: "
                                  f"{service}.svc has no {m[1]}")
    for rel in sorted(CLIENTS.keys() - seen):
        if len(sys.argv) > 1 or not rel.startswith("common/"):
            errors.append(f"{rel}: gone, but in CLIENTS of {__file__}")

    every = set().union(*known.values())
    for path in sorted(p for r in roots for p in r.rglob("*.go")):
        if path.name.endswith("_test.go") or path.parent.name == "protocol":
            continue
        text = code_of(path)
        for m in GO_CALL.finditer(text):
            if m[1] in every:
                errors.append(f"{path}:{line_of(text, m.start())}: "
                              f'use the constant of "{m[1]}"')

    for e in errors:
        print(e, file=sys.stderr)
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
