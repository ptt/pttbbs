#!/usr/bin/env python3
# Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
# SPDX-License-Identifier: MIT
"""Checks that bof knows nothing of the BBS that it is built into.

What it still knows is in boundary.txt, as "<rule> <file> <count>". Counts may
only go down: --update writes the lower ones, and refuses higher ones. A file
that moves within bof has its lines renamed by hand.

Rules:
  name     identifiers of the BBS: its records, bits, sizes and file names
  include  headers that are not of bof
  file     calls on files in C, but for the helpers of util/
  path     strings with the paths of the BBS
  big5     its encoding
  cgo      Go that needs C
  site     imports of the Go code of the site (bof-site)
Tests are only checked for cgo and site, which decide whether bof builds
alone.
"""

import re
import sys
from collections import Counter
from pathlib import Path

BOF = Path(__file__).resolve().parent
BASELINE = BOF / "boundary.txt"

FILE_BITS = ("LOCAL READ MARKED DIGEST REPLIED BOTTOM MULTI SOLVED HIDE BM "
             "PETITION SUSPICIOUS LEGACY_ANONYMOUS").split()
C_NAME = re.compile(
    r"\b(?:(?:BRD|PERM|FN|DIR|BN)_[A-Z0-9_]+|FILE_(?:%s)|NUMPERMS"
    r"|IDLEN|BRDNAME_SIZE|IPV4LEN|EMAILSZ|PW_PLAIN_(?:LEN|MIN|SIZE)"
    r"|BTLEN|TTLEN|FNSIZE|FNLEN|STRLEN|ANSILINELEN|INVALIDMONEY_MODES"
    r"|time4_t|(?:fileheader|boardheader|userec|userinfo)_t|SHM_t)\b"
    % "|".join(FILE_BITS))
GO_NAME = re.compile(
    r"\b(?:Brd[A-Z]\w*|Perm[A-Z]\w*|File(?:%s)|fhdr\.\w+)\b"
    % "|".join(b.title().replace("_", "").replace("Bm", "BM")
               for b in FILE_BITS))
C_FILE = re.compile(
    r"(?<![\w.>])(?:fopen|open|opendir|l?stat|unlink|remove|rename|mkdir"
    r"|link|symlink|truncate|access)\(")
PATH = re.compile(
    r"\.(?:DIR|BRD|PASSWDS)\b|(?:^|/)(?:boards|home|man|etc)/"
    r"|^(?:boards|home|man)$")
# Of bof itself: the settings of its services, and the default of BBSHOME.
OWN_PATH = re.compile(r"etc/\w+\.svc\.(?:conf|key)\b|/home/bbs\b")
BIG5 = re.compile(r"big5", re.I)
INCLUDE = re.compile(r'^[ \t]*#[ \t]*include[ \t]+"([^"]+)"', re.M)
IMPORT_C = re.compile(r'^import "C"', re.M)
IMPORT_SITE = re.compile(r'^(?:import)?\s*(?:[\w.]+\s+)?"(?:bof-site|pttbbs)/', re.M)

# Comments are matched with strings, so that neither is taken for the other.
TOKEN = re.compile(
    r'(?P<comment>/\*.*?\*/|//[^\n]*)'
    r'|(?P<string>"(?:\\.|[^"\\\n])*")|(?P<char>\'(?:\\.|[^\'\\\n])+\')', re.S)
GO_TOKEN = re.compile(TOKEN.pattern + r"|(?P<raw>`[^`]*`)", re.S)
CGO_PREAMBLE = re.compile(r'/\*((?:(?!\*/).)*)\*/\s*\nimport "C"', re.S)


def split(text, token):
    """The code without comments and strings, and the strings."""
    strings = []

    def take(m):
        if m.lastgroup in ("string", "raw"):
            strings.append(m[0][1:-1])
        return " "

    return token.sub(take, text), strings


def count_paths(strings):
    return sum(1 for s in strings if PATH.search(OWN_PATH.sub("", s)))


def is_test(rel):
    return (rel.name.endswith("_test.go") or
            not {"test", "tests"}.isdisjoint(rel.parts))


def check_c(text, rel, headers, found):
    code, strings = split(text, TOKEN)
    found["name"] += len(C_NAME.findall(code))
    found["big5"] += len(BIG5.findall(code))
    found["path"] += count_paths(strings)
    if rel.parts[0] != "util":
        found["file"] += len(C_FILE.findall(code))
    for name in INCLUDE.findall(text):
        if Path(name).name not in headers:
            found["include"] += 1


def check_go(text, rel, headers, found):
    found["cgo"] += len(IMPORT_C.findall(text))
    found["site"] += len(IMPORT_SITE.findall(text))
    if is_test(rel):
        return
    for m in CGO_PREAMBLE.finditer(text):
        check_c(m[1], rel, headers, found)
    code, strings = split(text, GO_TOKEN)
    found["name"] += len(GO_NAME.findall(code)) + len(C_NAME.findall(code))
    found["big5"] += len(BIG5.findall(code))
    found["path"] += count_paths(strings)


def scan():
    # Names that begin with "." are of a build going on (.clang_src.*).
    files = [p for p in sorted(BOF.rglob("[!.]*"))
             if p.suffix in (".c", ".h", ".go")]
    headers = {p.name for p in files if p.suffix == ".h"}
    counts = {}
    for path in files:
        rel = path.relative_to(BOF)
        found = Counter()
        text = path.read_text(encoding="latin-1")
        if path.suffix == ".go":
            check_go(text, rel, headers, found)
        elif not is_test(rel):
            check_c(text, rel, headers, found)
        for rule, n in found.items():
            if n:
                counts[rule, str(rel)] = n
    return counts


def read_baseline():
    counts = {}
    for line in BASELINE.read_text().splitlines():
        rule, path, n = line.split()
        counts[rule, path] = int(n)
    return counts


def main():
    if sys.argv[1:] not in ([], ["--update"]):
        sys.exit(__doc__)
    now = scan()
    old = read_baseline()
    higher = [k for k in sorted(now) if now[k] > old.get(k, 0)]
    for rule, path in higher:
        print(f"bof/{path}: {rule}: {now[rule, path]}, "
              f"at most {old.get((rule, path), 0)} (see check_boundary.py)",
              file=sys.stderr)
    if higher:
        return 1
    if now == old:
        return 0
    if sys.argv[1:]:
        BASELINE.write_text(
            "".join(f"{r} {p} {n}\n" for (r, p), n in sorted(now.items())))
        return 0
    print("bof knows less of the BBS than boundary.txt says: "
          "run bof/check_boundary.py --update", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
