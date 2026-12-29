/*
 * text.c - characters of more than one byte, and control sequences.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <string.h>

#include "bof_charset.h"
#include "bof_util.h"

#include "ansi.h"

// The bytes of the character at s in UTF-8 (1 for a bad byte), 0 at the end.
int
utf8_bytes(const char *s)
{
    const unsigned char *p = (const unsigned char *)s;
    if (!p || !p[0])
        return 0;
    utf8_ctx ctx;
    utf8_init(&ctx);
    for (int i = 0; p[i]; i++) {
        if (utf8_add_byte(&ctx, p[i]))
            return ctx.len;
        if (!utf8_pending(&ctx))
            break;
    }
    return 1;
}

static int
big5_bytes(const char *s)
{
    const unsigned char *p = (const unsigned char *)s;
    if (!p || !p[0])
        return 0;
    big5_ctx ctx;
    big5_init(&ctx);
    for (int i = 0; p[i]; i++) {
        if (big5_add_byte(&ctx, p[i]))
            return ctx.len;
        if (!big5_pending(&ctx))
            break;
    }
    return 1;
}

int
mb_bytes(const char *s)
{
    return MB_IS_UTF8 ? utf8_bytes(s) : big5_bytes(s);
}

// The columns of the character at s in UTF-8.
int
utf8_width(const char *s)
{
    const unsigned char *p = (const unsigned char *)s;
    if (!p || !p[0])
        return 0;
    if (p[0] < 0x80)
        return (p[0] >= 0x20 && p[0] != 0x7F) ? 1 : 0;
    if ((p[1] & 0xC0) == 0x80 && (p[2] & 0xC0) == 0x80) {
        // Fast path: CJK Unified Ideographs (U+4000..U+9FFF), Hangul, and PUA
        if ((p[0] >= 0xE4 && p[0] <= 0xE9) ||
            p[0] == 0xEB || p[0] == 0xEC || p[0] == 0xEE)
            return 2;
        // Fast path: Hiragana, Katakana, Bopomofo, CJK Ext-A (U+3040..U+3FFF)
        if (p[0] == 0xE3 && p[1] != 0x80 && p[1] != 0x82)
            return 2;
        // Fast path: PUA, CJK Compat Ideographs (U+F000..U+FAFF) & Fullwidth ASCII (U+FF00..U+FF3F)
        if (p[0] == 0xEF && (p[1] <= 0xAB || p[1] == 0xBC))
            return 2;
    }
    utf8_ctx ctx;
    utf8_init(&ctx);
    for (int i = 0; p[i]; i++) {
        if (utf8_add_byte(&ctx, p[i])) {
            int ch = utf8_get_ucs(&ctx);
            return ch < 0 ? 0 : ucs_width(ch);
        }
        if (!utf8_pending(&ctx))
            break;
    }
    return 1;
}

static int
big5_width(const char *s)
{
    const unsigned char *p = (const unsigned char *)s;
    if (!p || !p[0])
        return 0;
    big5_ctx ctx;
    big5_init(&ctx);
    for (int i = 0; p[i]; i++) {
        if (big5_add_byte(&ctx, p[i])) {
            int ch = big5_get_char(&ctx);
            return ch < 0 ? 0 : (ch >= 0x0100) ? 2 :
                (ch >= 0x20 && ch != 0x7F ? 1 : 0);
        }
        if (!big5_pending(&ctx))
            break;
    }
    return 1;
}

int
mb_width(const char *s)
{
    return MB_IS_UTF8 ? utf8_width(s) : big5_width(s);
}

static int
big5_next_status(char c, int prev_status)
{
    if (prev_status == MB_LEADING)
        return MB_TRAILING;
    if ((unsigned char)c >= 0x80)
        return MB_LEADING;
    return MB_ASCII;
}

static int
utf8_status(const char *s, int pos)
{
    unsigned char c = (unsigned char)s[pos];
    if (c < 0x80)
        return MB_ASCII;
    if ((c & 0xC0) == 0x80)
        return MB_TRAILING;
    return MB_LEADING;
}

int
mbs_status(const char *s, int pos)
{
    if (MB_IS_UTF8)
        return utf8_status(s, pos);

    int sts = MB_ASCII;
    char c;

    while (pos-- >= 0) {
        c = *s++;
        sts = big5_next_status(c, sts);
        if (c == 0)
            break;
    }
    return sts;
}

// Drops a UTF-8 character cut at the end of s.
void
utf8_safe_trim(char *s)
{
    int len = strlen(s);
    int i = len - 1;

    while (i >= 0 && utf8_status(s, i) == MB_TRAILING)
        i--;
    if (i >= 0 && utf8_status(s, i) == MB_LEADING) {
        utf8_ctx ctx;
        utf8_init(&ctx);
        for (int j = i; j < len; j++)
            utf8_add_byte(&ctx, (unsigned char)s[j]);
        if (!utf8_is_ready(&ctx))
            s[i] = '\0';
    }
}

void
mbs_safe_trim(char *s)
{
    int len = strlen(s);
    if (len < 1)
        return;
    if (MB_IS_UTF8)
        utf8_safe_trim(s);
    else if (mbs_status(s, len - 1) == MB_LEADING)
        s[len - 1] = '\0';
}

char *
mbs_strstr(const char *pool, const char *ptr)
{
    if (MB_IS_UTF8)
        return (char *)strstr(pool, ptr);

    if (!*ptr)
        return (char *)pool;

    const char *scan = pool;
    const char *match;
    while ((match = strstr(scan, ptr)) != NULL) {
        while (scan < match) {
            if (IS_DBCSLEAD(*scan) && scan[1])
                scan += 2;
            else
                scan += 1;
        }
        if (scan == match)
            return (char *)match;
    }
    return NULL;
}

/*
 * Fast skipper for ECMA-48 (also known as ANSI) control sequences, started by
 * the Escape character (*src == ESC_CHR).
 * Returns pointer to the first character AFTER the control sequence.
 */
const char *
skip_control_sequence(const char *src)
{
    const char *p = src + 1;
    unsigned char c = *p;
    if (c == '\0')
        return p;

    if (c == '[') {
        // CSI: ESC [ [0x20..0x3F]* [0x40..0x7E]
        p++;
        while ((unsigned char)(*p - 0x20) < 0x20)
            p++;
        if ((unsigned char)(*p - 0x40) <= 0x3E)
            p++;
        return p;
    }

    if (c == ']') {
        // OSC: ESC ] ... (BEL | ESC \)
        p++;
        while (*p && *p != '\x07' && !(*p == ESC_CHR && *(p + 1) == '\\'))
            p++;
        if (*p == '\x07')
            return p + 1;
        if (*p == ESC_CHR && *(p + 1) == '\\')
            return p + 2;
        return p;
    }

    // 3-byte sequences: ESC [()*+-./#] <char>
    if (c == '(' || c == ')' || c == '*' || c == '+' ||
        c == '-' || c == '.' || c == '/' || c == '#')
        return (p[1] != '\0') ? (p + 2) : (p + 1);

    // 2-byte sequence: ESC <char>
    return p + 1;
}

int
strip_control_sequence(char *dst, const char *src)
{
    int count = 0;

    while (*src) {
        const char *p = strchrnul(src, ESC_CHR);
        int chunk = p - src;
        if (dst && chunk > 0) {
            memmove(dst, src, chunk);
            dst += chunk;
        }
        count += chunk;
        if (*p == '\0')
            break;
        src = skip_control_sequence(p);
    }
    if (dst)
        *dst = '\0';
    return count;
}
