#!/usr/bin/env python3
# Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
# SPDX-License-Identifier: MIT
"""Checks that programs leave who may do what to the rules in site/policy.

    check_rules.py [--update] <list> <file>...

What still looks at permission bits by itself is in the list, as
"<file> <count> <why>", with files relative to that of the list. Counts may
only go down: --update writes the lower ones, and refuses higher ones. One
that has to be there is added by hand, with the reason.
"""

import re
import sys
from pathlib import Path

# The abilities (PERM_CAN) are the way to ask, for tables with permissions.
USE = re.compile(
    rb"\b(?:PERM_(?!CAN\b|IS_CAN\b|CAN_WHAT\b)[A-Z0-9_]+"
    rb"|ROLE_[A-Z0-9_]+|[A-Z_]+_PERMS)\b"
    rb"|(?i:perms?|userlevel)\s*&\s*~?\s*[0-9]")
# With Big5, whose second byte may be a backslash.
CHAR = rb"(?:\\.|[\x81-\xfe][\x40-\x7e\x80-\xfe]|[^%b\\\n])"
SKIP = re.compile(
    rb"/\*.*?\*/|//[^\n]*"
    rb"|\"" + CHAR % b'"' + rb"*\"|'" + CHAR % b"'" + rb"+'|`[^`]*`", re.S)


def main(argv):
    update = argv[:1] == ["--update"]
    if len(argv) < 2 + update:
        sys.exit(__doc__)
    path = Path(argv[update])
    allowed = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if line and not line.startswith("#"):
            name, count, why = line.split(None, 2)
            allowed[name] = (int(count), why)

    now = {}
    for f in map(Path, argv[update + 1:]):
        name = str(f.resolve().relative_to(path.resolve().parent))
        n = len(USE.findall(SKIP.sub(b" ", f.read_bytes())))
        if n:
            now[name] = n

    more = False
    for name, n in sorted(now.items()):
        most = allowed.get(name, (0,))[0]
        if n > most:
            more = True
            print(f"{path.parent / name}: {n} uses of permission bits, "
                  f"at most {most}; ask for an ability (site/policy)")
    fewer = [name for name, (n, _) in allowed.items() if now.get(name, 0) < n]
    if more:
        return 1
    if fewer and not update:
        print(f"{path}: fewer in {' '.join(fewer)}; "
              f"run {Path(__file__).name} --update")
        return 1
    if update:
        head = [s for s in path.read_text(encoding="utf-8").splitlines()
                if not s or s.startswith("#")]
        path.write_text("\n".join(
            head + [f"{name} {now[name]} {why}"
                    for name, (_, why) in sorted(allowed.items())
                    if name in now]) + "\n", encoding="utf-8")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
