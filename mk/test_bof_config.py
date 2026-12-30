#!/usr/bin/env python3
"""Unit tests of the check of bof_config.py."""

import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from bof_config import not_ascii, without_comments


def big5(s: str) -> bytes:
    return s.encode("big5")


class TestNotAscii(unittest.TestCase):
    def test_comments_may_be_anything(self):
        for enc in ("big5", "utf-8"):
            code = '#define A 1 // 中文\n/* 功\n 能 */ #define B "x" /* 許 */\n'
            self.assertEqual(not_ascii(code.encode(enc)), [])

    def test_values(self):
        for enc in ("big5", "utf-8"):
            self.assertEqual(not_ascii('\n#define A "中"\n#define B 1\n'.encode(enc)), [(2, b"A")])

    def test_one_error_for_a_long_macro(self):
        self.assertEqual(not_ascii(big5('#define A \\\n "中" \\\n "文"\n#define B "也"\n')), [(1, b"A"), (4, b"B")])

    def test_urls_are_no_comments(self):
        self.assertEqual(not_ascii(big5('#define A "http://x" "中"\n')), [(1, b"A")])
        self.assertEqual(without_comments(b'#define A "http://x" // y\nz'), b'#define A "http://x"  \nz')

    def test_big5_name_of_the_site(self):
        self.assertEqual(not_ascii(big5('#define BBSNAME "批踢踢"\n')), [])

    def test_not_a_macro(self):
        self.assertEqual(not_ascii(big5("中\n")), [(1, b"")])


if __name__ == "__main__":
    unittest.main()
