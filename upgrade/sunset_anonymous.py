#!/usr/bin/env python3
"""One-shot sunset tool for anonymous boards (BRD_ANONYMOUS / FILE_ANONYMOUS).

Dry-run by default; pass --apply (with the BBS stopped) to modify data:
  1. Clears BRD_ANONYMOUS from all records in .BRD.
  2. Clears FILE_ANONYMOUS and the author reference (person_id -> 0) for
     every FILE_ANONYMOUS entry in board .DIR files and nest.db.
"""

import argparse
import os
import sqlite3
import struct
import sys

BRD_REC_SIZE = 256
BRD_NAME_LEN = 13
BRD_DESC_OFF = 20
BRD_DESC_LEN = 42
BRD_ATTR_OFF = 104
BRD_ANONYMOUS = 0x00000040

FH_REC_SIZE = 128
FH_OWNER_OFF = 34
FH_OWNER_LEN = 14  # IDLEN + 2: userid + '.' + NUL
FH_MULTI_OFF = 120
FH_FILEMODE_OFF = 124
FILE_ANONYMOUS = 0x0080


def is_valid_userid(raw: bytes) -> bool:
    """Matches BBS is_validuserid(): 2..12 ASCII chars, letter first."""
    if not (2 <= len(raw) <= 12):
        return False
    c0 = raw[0]
    if not (65 <= c0 <= 90 or 97 <= c0 <= 122):
        return False
    return all(48 <= b <= 57 or 65 <= b <= 90 or 97 <= b <= 122 for b in raw[1:])


def decode_big5(raw: bytes) -> str:
    raw = raw.split(b"\x00", 1)[0]
    return raw.decode("big5", "replace").strip()


def scan_and_clear_brd(bbshome: str, apply: bool):
    brd_path = os.path.join(bbshome, ".BRD")
    if not os.path.isfile(brd_path):
        print(f"ERROR: missing {brd_path}", file=sys.stderr)
        return 0
    raw = bytearray(open(brd_path, "rb").read())
    n = len(raw) // BRD_REC_SIZE
    found = []
    for i in range(n):
        off = i * BRD_REC_SIZE
        name_b = bytes(raw[off : off + BRD_NAME_LEN]).split(b"\x00", 1)[0]
        if not name_b:
            continue
        attr = struct.unpack_from("<I", raw, off + BRD_ATTR_OFF)[0]
        if attr & BRD_ANONYMOUS:
            name = name_b.decode("ascii", "replace")
            title = decode_big5(
                bytes(raw[off + BRD_DESC_OFF : off + BRD_DESC_OFF + BRD_DESC_LEN])
            )
            found.append((name, title))
            if apply:
                struct.pack_into("<I", raw, off + BRD_ATTR_OFF, attr & ~BRD_ANONYMOUS)
    print(f"[.BRD] scanned={n} anonymous_boards={len(found)}")
    for name, title in found:
        print(f"  - {name}: {title}")
    if apply and found:
        tmp = brd_path + ".tmp"
        with open(tmp, "wb") as f:
            f.write(raw)
        os.replace(tmp, brd_path)
        print(f"[.BRD] cleared BRD_ANONYMOUS from {len(found)} board(s).")
    return len(found)


def scan_and_rewrite_dirs(bbshome: str, apply: bool):
    boards_root = os.path.join(bbshome, "boards")
    if not os.path.isdir(boards_root):
        return 0, 0
    scanned_dirs = 0
    changed_entries = 0
    for bucket in sorted(os.listdir(boards_root)):
        bdir = os.path.join(boards_root, bucket)
        if not os.path.isdir(bdir):
            continue
        for board in sorted(os.listdir(bdir)):
            dir_path = os.path.join(bdir, board, ".DIR")
            if not os.path.isfile(dir_path):
                continue
            scanned_dirs += 1
            data = bytearray(open(dir_path, "rb").read())
            n = len(data) // FH_REC_SIZE
            dirty = 0
            for i in range(n):
                off = i * FH_REC_SIZE
                fm = struct.unpack_from("<H", data, off + FH_FILEMODE_OFF)[0]
                if fm & FILE_ANONYMOUS:
                    dirty += 1
                    if apply:
                        struct.pack_into("<I", data, off + FH_MULTI_OFF, 0)
                        struct.pack_into("<H", data, off + FH_FILEMODE_OFF, fm & ~FILE_ANONYMOUS)
                        owner = bytes(data[off + FH_OWNER_OFF : off + FH_OWNER_OFF + FH_OWNER_LEN]).split(b"\x00", 1)[0]
                        new_owner = b"Anonymous." if not owner else (owner + b"." if is_valid_userid(owner) else None)
                        if new_owner is not None:
                            data[off + FH_OWNER_OFF : off + FH_OWNER_OFF + FH_OWNER_LEN] = new_owner.ljust(FH_OWNER_LEN, b"\x00")
            if dirty:
                changed_entries += dirty
                if apply:
                    tmp = dir_path + ".tmp"
                    with open(tmp, "wb") as f:
                        f.write(data)
                    os.replace(tmp, dir_path)
    print(f"[.DIR] scanned_boards={scanned_dirs} file_anonymous_to_rewrite={changed_entries}")
    return scanned_dirs, changed_entries


def scan_and_rewrite_nest(bbshome: str, apply: bool):
    db_path = os.path.join(bbshome, "db", "nest.db", "meta.sqlite3")
    if not os.path.isfile(db_path):
        print(f"[nest.db] skipped (not found: {db_path})")
        return 0
    uri = f"file:{db_path}" if apply else f"file:{db_path}?mode=ro"
    con = sqlite3.connect(uri, uri=True)
    try:
        (cnt,) = con.execute(
            "SELECT COUNT(*) FROM posts WHERE (filemode & ?) != 0",
            (FILE_ANONYMOUS,),
        ).fetchone()
        (empty_name,) = con.execute(
            "SELECT COUNT(*) FROM posts WHERE (filemode & ?) != 0 AND creator_name = ''",
            (FILE_ANONYMOUS,),
        ).fetchone()
        valid_id_sql = (
            "LENGTH(creator_name) BETWEEN 2 AND 12"
            " AND creator_name GLOB '[A-Za-z]*'"
            " AND creator_name NOT GLOB '*[^A-Za-z0-9]*'"
        )
        (dotted,) = con.execute(
            f"SELECT COUNT(*) FROM posts WHERE (filemode & ?) != 0 AND {valid_id_sql}",
            (FILE_ANONYMOUS,),
        ).fetchone()
        print(
            f"[nest.db] file_anonymous_to_rewrite={cnt}"
            f" empty_creator_name={empty_name}"
            f" valid_id_to_dot={dotted}"
        )
        if apply and cnt > 0:
            with con:
                con.execute(
                    "UPDATE posts SET creator_name = 'Anonymous.'"
                    " WHERE (filemode & ?) != 0 AND creator_name = ''",
                    (FILE_ANONYMOUS,),
                )
                con.execute(
                    f"UPDATE posts SET creator_name = creator_name || '.'"
                    f" WHERE (filemode & ?) != 0 AND {valid_id_sql}",
                    (FILE_ANONYMOUS,),
                )
                con.execute(
                    "UPDATE posts SET creator_id = 0, filemode = filemode & ~?"
                    " WHERE (filemode & ?) != 0",
                    (FILE_ANONYMOUS, FILE_ANONYMOUS),
                )
            print(f"[nest.db] updated {cnt} row(s) (creator_id=0, cleared FILE_ANONYMOUS).")
        return cnt
    finally:
        con.close()


def main():
    ap = argparse.ArgumentParser(
        description="Sunset BRD_ANONYMOUS and clear FILE_ANONYMOUS author refs to 0."
    )
    ap.add_argument("--bbshome", default=os.environ.get("BBSHOME", "/home/bbs"))
    ap.add_argument("--apply", action="store_true", help="Write changes (default is dry-run).")
    args = ap.parse_args()

    mode = "APPLY" if args.apply else "DRY-RUN"
    print(f"=== sunset_anonymous ({mode}) bbshome={args.bbshome} ===")

    scan_and_clear_brd(args.bbshome, args.apply)
    scan_and_rewrite_dirs(args.bbshome, args.apply)
    scan_and_rewrite_nest(args.bbshome, args.apply)


if __name__ == "__main__":
    main()
