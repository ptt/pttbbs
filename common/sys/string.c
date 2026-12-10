#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include <assert.h>
#include <sys/random.h>

#include "fnv_hash.h"
#include "ansi.h"
#include "vtkbd.h"
#include "cmsys.h"

#define CHAR_LOWER(c)  ((c >= 'A' && c <= 'Z') ? c|32 : c)
/* ----------------------------------------------------- */
/* 字串轉換檢查函數                                      */
/* ----------------------------------------------------- */
/**
 * 將字串 s 轉為小寫存回 t
 * @param t allocated char array
 * @param s
 */
void
str_lower(char *t, const char *s)
{
    register unsigned char ch;

    do {
	ch = *s++;
	*t++ = CHAR_LOWER(ch);
    } while (ch);
}

int
str_starts_with(const char *str, const char *prefix) {
    while (*prefix) {
        if (*prefix++ != *str++)
            return 0;
    }
    return 1;
}

int
str_case_starts_with(const char *str, const char *prefix) {
    while (*prefix) {
        if (tolower(*prefix++) != tolower(*str++))
            return 0;
    }
    return 1;
}

int
str_ends_with(const char *str, const char *suffix) {
    if (!str || !suffix)
        return 0;
    size_t len_str = strlen(str);
    size_t len_suffix = strlen(suffix);
    if (len_str < len_suffix)
        return 0;
    return strcmp(str + len_str - len_suffix, suffix) == 0;
}

int
str_case_ends_with(const char *str, const char *suffix) {
    if (!str || !suffix)
        return 0;
    size_t len_str = strlen(str);
    size_t len_suffix = strlen(suffix);
    if (len_str < len_suffix)
        return 0;
    return strcasecmp(str + len_str - len_suffix, suffix) == 0;
}

const char *
path_basename(const char *path) {
    if (!path)
        return "";
    const char *p = strrchr(path, '/');
    return p ? p + 1 : path;
}

/**
 * 移除字串 buf 後端多餘的空白。
 * @param buf
 */
void
trim(char *buf)
{				/* remove trailing space */
    char           *p = buf;

    while (*p)
	p++;
    while (--p >= buf) {
	if (*p == ' ')
	    *p = '\0';
	else
	    break;
    }
}

/**
 * 移除 src 的 '\n' 並改成 '\0'
 * @param src
 */
void chomp(char *src)
{
    while(*src){
	if (*src == '\n')
	    *src = 0;
	else
	    src++;
    }
}

/* ----------------------------------------------------- */
/* ANSI 處理函數                                         */
/* ----------------------------------------------------- */
int
strip_blank(char *cbuf, const char *buf)
{
    for (; *buf; buf++)
	if (*buf != ' ')
	    *cbuf++ = *buf;
    *cbuf = 0;
    return 0;
}

int
reduce_blank(char *cbuf, const char *buf) {
    char *obuf = cbuf;
    int need_remove;
    for (need_remove = 1; *buf; buf++) {
        if (isascii(*buf) && isblank(*buf)) {
            if (need_remove)
                continue;
            need_remove = 1;
        } else {
            need_remove = 0;
        }
        *cbuf++ = *buf;
    }
    // in the end, remove trailing spaces.
    if (cbuf > obuf && *(cbuf-1) == ' ')
        cbuf --;
    *cbuf = 0;
    return 0;
}

/*
 * Scans an ECMA-48 (also known as ANSI) control sequence, started by the
 * Escape character (*src == ESC_CHR).
 * Returns the pointer to the last byte of the escape sequence (e.g. the final char),
 * or returns src if it is a truncated/lone ESC at the end of the string.
 * Also sets *is_color to 1 if it is an SGR color sequence (ESC [ ... m).
 * Sets *is_safe_cmd to 1 if it is a safe command in NO_RELOAD mode.
 */
static const char *
scan_control_sequence(const char *src, int *is_color, int *is_safe_cmd)
{
    if (is_color)
        *is_color = 0;
    if (is_safe_cmd)
        *is_safe_cmd = 0;

    const char *p = src + 1;
    if (*p == '\0')
        return src;

    if (*p == '[') {
        // CSI: ESC [ [P...P] [I...I] F
        p++;
        int has_private = (*p >= 0x3C && *p <= 0x3F); // '<', '=', '>', '?'
        while (*p >= 0x30 && *p <= 0x3F)
            p++;
        while (*p >= 0x20 && *p <= 0x2F)
            p++;
        if (*p >= 0x40 && *p <= 0x7E) {
            // Valid final character reached
            if (!has_private) {
                if (*p == 'm') {
                    if (is_color)
                        *is_color = 1;
                    if (is_safe_cmd)
                        *is_safe_cmd = 1;
                } else if (is_safe_cmd) {
                    const uint64_t safe_mask =
                        (1ULL << ('A' - 0x40)) | (1ULL << ('B' - 0x40)) |
                        (1ULL << ('C' - 0x40)) | (1ULL << ('D' - 0x40)) |
                        (1ULL << ('H' - 0x40)) | (1ULL << ('I' - 0x40)) |
                        (1ULL << ('J' - 0x40)) | (1ULL << ('K' - 0x40)) |
                        (1ULL << ('f' - 0x40)) | (1ULL << ('h' - 0x40)) |
                        (1ULL << ('l' - 0x40)) | (1ULL << ('m' - 0x40)) |
                        (1ULL << ('s' - 0x40)) | (1ULL << ('u' - 0x40));
                    if ((safe_mask >> (*p - 0x40)) & 1)
                        *is_safe_cmd = 1;
                }
            }
            return p;
        }
        // Incomplete / malformed CSI: consume up to p - 1 if advanced
        return (p > src + 2) ? (p - 1) : (src + 1);
    }

    if (*p == ']') {
        // OSC: ESC ] ... (BEL | ESC \)
        p++;
        while (*p && *p != '\x07' && !(*p == ESC_CHR && *(p + 1) == '\\'))
            p++;
        if (*p == '\x07')
            return p;
        if (*p == ESC_CHR && *(p + 1) == '\\')
            return p + 1;
        return (*p) ? p : (p - 1);
    }

    // Standard 3-byte escape sequences: ESC [()*+-./#] <char>
    if (*p == '(' || *p == ')' || *p == '*' || *p == '+' ||
        *p == '-' || *p == '.' || *p == '/' || *p == '#') {
        if (*(p + 1) != '\0')
            return p + 1;
        return p;
    }

    // 2-byte escape sequences (e.g. ESC M, ESC E, ESC =, ESC >)
    return p;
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

/*
 * Check if character is valid in a URL body or continuation.
 */
static inline bool
is_url_char(char c)
{
    unsigned char ch = (unsigned char)c;
    if (ch <= ' ' || ch >= 0x7f || ch == ESC_CHR)
        return false;
    if (ch == '"' || ch == '<' || ch == '>' || ch == '`' ||
        ch == '{' || ch == '}' || ch == '|' || ch == '\\' ||
        ch == '^' || ch == '[' || ch == ']')
        return false;
    return true;
}

/*
 * Match URL continuation characters on the next line after a broken URL.
 * Returns the number of continuation characters (0 if none).
 */
int
match_url_continuation(const char *str, int max_len)
{
    if (!str || max_len <= 0)
        return 0;

    // A continuation line of a URL cannot start a new URL scheme.
    if (match_url(str, max_len, NULL) ||
        (max_len >= 7 && strncasecmp(str, "http://", 7) == 0) ||
        (max_len >= 8 && strncasecmp(str, "https://", 8) == 0))
        return 0;

    int p = 0;
    while (p < max_len && is_url_char(str[p]))
        p++;

    // Reject if continuation runs directly into non-ASCII or invalid URL chars
    // without whitespace (allow closing delimiters like ']', '>', '"').
    if (p < max_len)
    {
        unsigned char next = (unsigned char)str[p];
        if (next >= 0x7f ||
            (next > ' ' && next != '"' && next != '>' && next != ']'))
            return 0;
    }

    // Trim trailing punctuation commonly used in sentences
    int len = p;
    while (len > 0)
    {
        char last = str[len - 1];
        if (last == '.' || last == ',' || last == ';' || last == ':' ||
            last == '?' || last == '!' || last == '\'' || last == '\"')
        {
            len--;
            continue;
        }
        if (last == ')')
        {
            int open_parens = 0, close_parens = 0;
            for (int k = 0; k < len; k++)
            {
                if (str[k] == '(') open_parens++;
                else if (str[k] == ')') close_parens++;
            }
            if (close_parens > open_parens)
            {
                len--;
                continue;
            }
        }
        break;
    }

    return len;
}

/*
 * Match plain URL starting with http:// or https://.
 * If matched, returns true and fills in out_url_len.
 */
bool
match_url(const char *str, int max_len, int *out_url_len)
{
    if (!str || max_len < 8)
        return false;

    int scheme_len = 0;
    if (max_len >= 7 && strncasecmp(str, "http://", 7) == 0)
        scheme_len = 7;
    else if (max_len >= 8 && strncasecmp(str, "https://", 8) == 0)
        scheme_len = 8;
    else
        return false;

    int p = scheme_len;
    while (p < max_len && is_url_char(str[p]))
        p++;

    // Trim trailing punctuation commonly used in sentences
    int url_len = p;
    while (url_len > scheme_len)
    {
        char last = str[url_len - 1];
        if (last == '.' || last == ',' || last == ';' || last == ':' ||
            last == '?' || last == '!' || last == '\'' || last == '\"')
        {
            url_len--;
            continue;
        }
        if (last == ')')
        {
            int open_parens = 0, close_parens = 0;
            for (int k = scheme_len; k < url_len; k++)
            {
                if (str[k] == '(') open_parens++;
                else if (str[k] == ')') close_parens++;
            }
            if (close_parens > open_parens)
            {
                url_len--;
                continue;
            }
        }
        break;
    }

    if (url_len <= scheme_len)
        return false;

    if (out_url_len)
        *out_url_len = url_len;

    return true;
}

/*
 * Check if a URL segment ends with a well-known file extension.
 */
static bool
url_ends_with_known_ext(const char *p, int len)
{
    static const char * const exts[] = {
        ".html", ".htm", ".php", ".asp", ".aspx", ".jsp",
        ".jpg", ".jpeg", ".png", ".gif", ".webp", ".svg", ".bmp", ".ico", ".avif",
        ".mp4", ".mp3", ".webm", ".mov", ".avi", ".mkv", ".wav", ".m4a",
        ".pdf", ".txt", ".xml", ".json", ".md",
        ".zip", ".tar", ".gz", ".7z", ".rar", ".apk", ".exe", ".dmg",
    };
    for (size_t i = 0; i < sizeof(exts) / sizeof(exts[0]); i++)
    {
        int elen = (int)strlen(exts[i]);
        if (len > elen && strncasecmp(p + len - elen, exts[i], elen) == 0)
            return true;
    }
    return false;
}

/*
 * Initialize a url_tracker_t starting at a matched URL at `p` of length `first_len`.
 * Scans forward across line breaks to stitch multi-line URL continuations into `st->url`.
 */
bool
url_tracker_init(url_tracker_t *st, const char *p, int first_len,
                 const char *buf_end, int col)
{
    if (!st || !p || first_len <= 0)
        return false;

    memset(st, 0, sizeof(*st));
    st->in_url = true;
    st->cur_line_bytes_left = first_len;

    int total_len = first_len;
    if (total_len >= (int)sizeof(st->url))
        total_len = sizeof(st->url) - 1;
    memcpy(st->url, p, total_len);
    st->url[total_len] = '\0';

    const char *cur_p = p;
    int cur_len = first_len;
    int cur_col = col;

    while (cur_p + cur_len < buf_end)
    {
        // Only stitch across hard line-breaks if the current line ended at the
        // terminal wrap boundary (74-80 columns).
        // 1. < 74: line was broken early by the author (not wrapped by terminal width).
        // 2. > 80: line is already a long line in the buffer (handled by soft-wrap).
        int line_end_col = cur_col + cur_len;
        if (line_end_col < 74 || line_end_col > 80)
            break;

        const char *chk = cur_p + cur_len;
        if (chk >= buf_end || (*chk != '\r' && *chk != '\n'))
            break;
        if (*chk == '\r') chk++;
        if (chk < buf_end && *chk == '\n') chk++;

        const char *cptr = chk;
        if (cptr + 2 <= buf_end && (*cptr == ':' || *cptr == '>') && *(cptr + 1) == ' ')
            cptr += 2;

        if (cptr >= buf_end)
            break;

        if (url_ends_with_known_ext(cur_p, cur_len) &&
            *cptr != '?' && *cptr != '#')
            break;

        int clen = match_url_continuation(cptr, (int)(buf_end - cptr));
        if (clen <= 0)
            break;

        if (total_len + clen < (int)sizeof(st->url))
        {
            memcpy(st->url + total_len, cptr, clen);
            total_len += clen;
            st->url[total_len] = '\0';
        }

        st->cont_next_line = true;

        cur_p = cptr;
        cur_len = clen;
        cur_col = (int)(cptr - chk);
    }

    return true;
}

/*
 * When moving to a new line in the text buffer, update `st` if the URL continues.
 * Returns true if continuing on this line, false otherwise.
 */
bool
url_tracker_next_line(url_tracker_t *st, const char *line_start,
                      const char *buf_end)
{
    if (!st || !st->in_url || !st->cont_next_line || !line_start || line_start >= buf_end)
    {
        if (st)
            memset(st, 0, sizeof(*st));
        return false;
    }

    const char *cptr = line_start;
    if (cptr + 2 <= buf_end && (*cptr == ':' || *cptr == '>') && *(cptr + 1) == ' ')
        cptr += 2;

    int clen = match_url_continuation(cptr, (int)(buf_end - cptr));
    if (clen > 0)
    {
        st->cur_line_bytes_left = clen;
        st->cont_ptr = cptr;
        const char *ue = cptr + clen;
        st->cont_next_line = (ue < buf_end && (*ue == '\r' || *ue == '\n'));
        return true;
    }

    memset(st, 0, sizeof(*st));
    return false;
}

/*
 * Scan backward from `curr_line` to see if a previous line had a URL
 * that continued into `curr_line`.
 */
bool
url_tracker_init_from_prev_line(url_tracker_t *st, const char *curr_line,
                                const char *buf_start, const char *buf_end)
{
    if (!st || !curr_line || curr_line <= buf_start || curr_line >= buf_end)
        return false;

    memset(st, 0, sizeof(*st));

    const char *p = curr_line;
    for (int step = 0; step < 5; step++)
    {
        if (p <= buf_start)
            break;
        const char *prev = p - 1;
        if (prev > buf_start && *prev == '\n') prev--;
        if (prev > buf_start && *prev == '\r') prev--;
        while (prev > buf_start && *(prev - 1) != '\n') prev--;

        const char *line_end = strchrnul(prev, '\n');
        const char *scan = prev;
        while (scan < line_end)
        {
            int ulen = 0;
            if ((*scan == 'h' || *scan == 'H') &&
                match_url(scan, (int)(line_end - scan), &ulen))
            {
                url_tracker_init(st, scan, ulen, buf_end, (int)(scan - prev));
                if (st->cont_next_line)
                {
                    const char *next_l = line_end;
                    if (*next_l == '\r') next_l++;
                    if (next_l < buf_end && *next_l == '\n') next_l++;

                    while (next_l < curr_line && st->cont_next_line)
                    {
                        url_tracker_next_line(st, next_l, buf_end);
                        const char *nl = strchrnul(next_l, '\n');
                        if (*nl == '\r') nl++;
                        if (nl < buf_end && *nl == '\n') nl++;
                        next_l = nl;
                    }

                    if (next_l == curr_line && st->cont_next_line)
                    {
                        return url_tracker_next_line(st, curr_line, buf_end);
                    }
                }
                memset(st, 0, sizeof(*st));
                return false;
            }
            scan++;
        }
        p = prev;
    }

    return false;
}

/**
 * Strip ECMA-48 (also known as ANSI) control sequences, started by the
 * Escape character, from src according to mode.
 * @param dst
 * @param src (if NULL then only return length)
 * @param mode enum {STRIP_ALL = 0, ONLY_COLOR, NO_RELOAD};
 *             STRIP_ALL:  strip all
 *             ONLY_COLOR: keep only color commands (ESC[*m)
 *             NO_RELOAD:  keep safe commands (cursor move + color)
 * @return stripped length
 */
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

int
strip_control_sequence_ex(char *dst, const char *src, enum STRIP_FLAG mode)
{
    if (mode == STRIP_ALL)
        return strip_control_sequence(dst, src);

    int count = 0;
    for (; *src; ++src) {
        if (*src != ESC_CHR) {
            if (dst)
                *dst++ = *src;
            ++count;
        } else {
            int is_color = 0, is_safe_cmd = 0;
            const char *end = scan_control_sequence(src, &is_color, &is_safe_cmd);

            if ((mode == NO_RELOAD && is_safe_cmd) ||
                (mode == ONLY_COLOR && is_color)) {
                int len = end - src + 1;
                if (dst) {
                    memmove(dst, src, len);
                    dst += len;
                }
                count += len;
            }

            src = end;
            if (*src == '\0')
                break;
        }
    }
    if (dst)
        *dst = '\0';
    return count;
}

/**
 * Query the byte offset in stream s corresponding to at most count terminal display columns
 * without splitting a multibyte character in half (skipping ECMA-48 / ANSI control sequences).
 *
 * @param count      maximum display columns
 * @param s          input string (may contain ANSI escape sequences and multibyte characters)
 * @param real_cols  if non-NULL, populated with the actual visual columns of the substring [0, offset)
 * @return           byte offset in s (>= 0)
 */
int
stream_col_offset(int count, const char *s, int *real_cols)
{
    const char *os = s;
    int cols = 0;

    if (!s || count <= 0) {
        if (real_cols)
            *real_cols = 0;
        return 0;
    }

    while (*s) {
        if (*s == ESC_CHR) {
            s = skip_control_sequence(s);
            continue;
        }
        if ((unsigned char)*s >= 0x20 && (unsigned char)*s < 0x7F) {
            if (cols + 1 > count)
                break;
            cols++;
            s++;
            continue;
        }
        if (MB_IS_BIG5 && big5_is_valid_lead((unsigned char)*s)) {
            const char *p = s + 1;
            while (*p == ESC_CHR) {
                p = skip_control_sequence(p);
            }
            if (*p && big5_is_valid_trail((unsigned char)*p)) {
                if (cols + 2 > count)
                    break;
                cols += 2;
                s = p + 1;
                continue;
            }
        }
        int w = mb_width(s);
        if (w < 0)
            w = 1;
        if (cols + w > count)
            break;
        cols += w;
        s += mb_bytes(s);
    }
    if (real_cols)
        *real_cols = cols;
    return (int)(s - os);
}

int
mb_bytes(const char *s)
{
    const unsigned char *p = (const unsigned char *)s;
    if (!p || !p[0])
        return 0;
    mb_ctx ctx;
    mb_init(&ctx);
    for (int i = 0; p[i]; i++) {
        if (mb_add_byte(&ctx, p[i]))
            return ctx.len;
        if (!mb_pending(&ctx))
            break;
    }
    return 1;
}

int
ucs_width(int ucs)
{
    int w = mk_wcwidth_cjk(ucs);
    return (w < 0) ? 0 : w;
}

int
mb_width(const char *s)
{
    const unsigned char *p = (const unsigned char *)s;
    if (!p || !p[0])
        return 0;
    if (MB_IS_UTF8) {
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
    }
    mb_ctx ctx;
    mb_init(&ctx);
    for (int i = 0; p[i]; i++) {
        if (mb_add_byte(&ctx, p[i]))
            return mb_char_width(mb_get_char(&ctx));
        if (!mb_pending(&ctx))
            break;
    }
    return 1;
}

int
mb_from_vkey(int key, char *buf)
{
    if (key <= 0 || IS_SPECIAL_KEY(key)) {
        buf[0] = '\0';
        return 0;
    }
    mb_ctx ctx;
    if (!mb_from_char(&ctx, key)) {
        buf[0] = '\0';
        return 0;
    }
    return mb_to_str(&ctx, buf);
}

int
stream_width_n(const char *s, int len)
{
    if (!s || len <= 0)
        return 0;

    int width = 0;
    const char *end = s + len;
    while (s < end && *s) {
        if (*s == ESC_CHR) {
            const char *next = skip_control_sequence(s);
            s = (next > s) ? next : (s + 1);
            if (s > end)
                s = end;
            continue;
        }
        if (MB_IS_BIG5) {
            width++;
            s++;
        } else {
            int b = mb_bytes(s);
            if (s + b > end)
                break;
            width += mb_width(s);
            s += b;
        }
    }
    return width;
}

int
stream_width(const char *s)
{
    if (!s || !*s)
        return 0;
    return stream_width_n(s, (int)strlen(s));
}

/*
 * Returns the bytes of the first row of s[0, len), a line of plain text, in
 * width columns; at least a character. Like a terminal (and pmore), a row
 * breaks anywhere, in an English word too; only a double width character is
 * kept whole. vtextarea wraps with it, and nest.svc the same
 * (model.WrapComment) for comments.
 */
int
mbs_wrap_row(const char *s, int len, int width)
{
    int i = 0, w = 0;
    while (i < len) {
        int cw = mb_width(s + i), cb = mb_bytes(s + i);
        if (cb < 1)
            cb = 1;
        if (cb > len - i)
            cb = len - i;
        if (w + cw > width)
            return i ? i : cb;
        w += cw;
        i += cb;
    }
    return i;
}

/* ----------------------------------------------------- */
/* DBCS 處理函數                                         */
/* ----------------------------------------------------- */

void
mbs_sanitize(char *str, int maxlen)
{
    if (!str || maxlen <= 0)
        return;

    int len = 0;
    mb_ctx ctx;
    mb_init(&ctx);

    for (int i = 0; i < maxlen && str[i]; i++) {
        unsigned char c = (unsigned char)str[i];
        if (mb_pending(&ctx)) {
            if (mb_add_byte(&ctx, c)) {
                memcpy(str + len, ctx.buf, ctx.len);
                len += ctx.len;
                mb_reset(&ctx);
            } else if (!mb_pending(&ctx)) {
                mb_reset(&ctx);
                if (32 <= c && c < 127) {
                    str[len++] = (char)c;
                } else if (c >= 0x80) {
                    if (mb_add_byte(&ctx, c)) {
                        memcpy(str + len, ctx.buf, ctx.len);
                        len += ctx.len;
                        mb_reset(&ctx);
                    }
                }
            }
        } else if (32 <= c && c < 127) {
            str[len++] = (char)c;
        } else if (c >= 0x80) {
            if (mb_add_byte(&ctx, c)) {
                memcpy(str + len, ctx.buf, ctx.len);
                len += ctx.len;
                mb_reset(&ctx);
            } else if (mb_is_error(&ctx)) {
                mb_reset(&ctx);
                if (mb_add_byte(&ctx, c)) {
                    memcpy(str + len, ctx.buf, ctx.len);
                    len += ctx.len;
                    mb_reset(&ctx);
                }
            }
        } else {
            mb_reset(&ctx);
        }
    }
    if (len < maxlen)
        str[len] = '\0';
}

/**
 * mbs_remove_intr_escape(buf, len): 去除 DBCS 一字雙色字。
 * (deprecated)
 */
int mbs_remove_intr_escape(unsigned char *buf, int *len)
{
    int l = len ? *len : (int)strlen((const char *)buf);
    if (!memchr(buf, ESC_CHR, l))
        return 0;

    int oldl = l;
    int isInDBCS = 0;

    for (int i = 0; i < l; i++) {
        if (buf[i] == ESC_CHR) {
            const char *next = skip_control_sequence((const char *)(buf + i));
            int inext = (int)((const unsigned char *)next - buf);
            if (inext > l)
                inext = l;
            if (isInDBCS && inext < l) {
                int sz = inext - i;
                memmove(buf + i, buf + inext, l - inext);
                l -= sz;
                i--; // for the ++ in loop
            } else {
                i = inext - 1;
            }
        } else if (isInDBCS) {
            isInDBCS = 0;
        } else if (IS_DBCSLEAD(buf[i])) {
            isInDBCS = 1;
        }
    }

    if (len)
        *len = l;
    return (oldl != l) ? 1 : 0;
}

/**
 * big5_next_status(c, prev_status): 取得 c 的 DBCS 狀態
 */
static int
big5_next_status(char c, int prev_status)
{
    if (prev_status == MB_LEADING)
        return MB_TRAILING;
    if ((unsigned char)c >= 0x80)
        return MB_LEADING;
    return MB_ASCII;
}

int
mbs_status(const char *s, int pos)
{
    if (MB_IS_UTF8) {
        unsigned char c = (unsigned char)s[pos];
        if (c < 0x80)
            return MB_ASCII;
        if ((c & 0xC0) == 0x80)
            return MB_TRAILING;
        return MB_LEADING;
    }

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

void
mbs_safe_trim(char *s)
{
    int len = strlen(s);
    if (len < 1)
        return;
    if (MB_IS_UTF8) {
        int i = len - 1;
        while (i >= 0 && mbs_status(s, i) == MB_TRAILING)
            i--;
        if (i >= 0 && mbs_status(s, i) == MB_LEADING) {
            utf8_ctx ctx;
            utf8_init(&ctx);
            for (int j = i; j < len; j++)
                utf8_add_byte(&ctx, (unsigned char)s[j]);
            if (!utf8_is_ready(&ctx))
                s[i] = '\0';
        }
    } else {
        if (mbs_status(s, len - 1) == MB_LEADING)
            s[len - 1] = '\0';
    }
}

const char *
mbs_nth(const char *s, int nth)
{
    int w;
    while (nth-- > 0 && (w = mb_bytes(s)) > 0)
        s += w;
    return (*s) ? s : NULL;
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

char *
mbs_strcasestr(const char *pool, const char *ptr)
{
    if (MB_IS_UTF8)
        return (char *)strcasestr(pool, ptr);

    int i = 0, i2 = 0, found = 0,
        szpool = strlen(pool),
        szptr  = strlen(ptr);

    for (i = 0; i <= szpool - szptr; i++)
    {
        found = 1;

        for (i2 = 0; i2 < szptr; i2++)
        {
            if (IS_DBCSLEAD(pool[i + i2]))
            {
                if (ptr[i2]   != pool[i + i2] ||
                    ptr[i2 + 1] != pool[i + i2 + 1])
                {
                    found = 0;
                    break;
                }
                i2++;
            } else {
                if (IS_DBCSLEAD(ptr[i2]) ||
                    tolower(ptr[i2]) != tolower(pool[i + i2]))
                {
                    found = 0;
                    break;
                }
            }
        }

        if (found)
            return (char *)pool + i;

        if (IS_DBCSLEAD(pool[i]))
            i++;
    }
    return NULL;
}

int
mbs_strncasecmp(const char *s1, const char *s2, size_t len)
{
    if (MB_IS_UTF8)
        return strncasecmp(s1, s2, len);

    int r = strncasecmp(s1, s2, len);
    int sts1 = MB_ASCII, sts2 = MB_ASCII;
    if (r != 0)
        return r;

    while (len-- > 0) {
        char c1 = *s1++, c2 = *s2++;
        sts1 = big5_next_status(c1, sts1);
        sts2 = big5_next_status(c2, sts2);
        if (sts1 != MB_ASCII && c1 != c2)
            return (unsigned char)c1 - (unsigned char)c2;
    }
    return 0;
}

unsigned
mbs_strcasehash(const char *s)
{
    if (MB_IS_UTF8)
        return fnv1a_32_strcase(s, FNV1_32_INIT);
    return fnv1a_32_dbcs_strcase(s, FNV1_32_INIT);
}

/* ----------------------------------------------------- */
/* 字串檢查函數：英文、數字、檔名、E-mail address        */
/* ----------------------------------------------------- */

int
invalid_pname(const char *str)
{
    const char           *p1, *p2, *p3;

    p1 = str;
    while (*p1) {
	if (!(p2 = strchr(p1, '/')))
	    p2 = str + strlen(str);
	if (p1 + 1 > p2 || p1 + strspn(p1, ".") == p2) /* 不允許用 / 開頭, 或是 // 之間只有 . */
	    return 1;
	for (p3 = p1; p3 < p2; p3++)
	    if (!isalnum(*p3) && !strchr("@[]-._", *p3)) /* 只允許 alnum 或這些符號 */
		return 1;
	p1 = p2 + (*p2 ? 1 : 0);
    }
    return 0;
}

/*
 * return	1	if /^[0-9]+$/
 * 		0	else, 含空字串
 */
int is_number(const char *p)
{
    if (*p == '\0')
	return 0;

    for(; *p; p++) {
	if (*p < '0' || '9' < *p)
	    return 0;
    }
    return 1;
}

unsigned
StringHash(const char *s)
{
    return fnv1a_32_strcase(s, FNV1_32_INIT);
}

/* qp_encode() modified from mutt-1.5.7/rfc2047.c q_encoder() */
const char MimeSpecials[] = "@.,;:<>[]\\\"()?/= \t";
char * qp_encode (char *s, size_t slen, const char *d, const char *tocode)
{
    char hex[] = "0123456789ABCDEF";
    char *s0 = s;

    memcpy(s, "=?", 2), s += 2;
    memcpy(s, tocode, strlen (tocode)), s += strlen (tocode);
    memcpy(s, "?Q?", 3), s += 3;
    assert(s - s0 + 3 < (int)slen);

    while (*d != '\0' && (s - s0 + 6 < (int)slen))
    {
	unsigned char c = *d++;
	if (c == ' ')
	    *s++ = '_';
	else if (c >= 0x7f || c < 0x20 || c == '_' ||  strchr (MimeSpecials, c))
	{
	    *s++ = '=';
	    *s++ = hex[(c & 0xf0) >> 4];
	    *s++ = hex[c & 0x0f];
	}
	else
	    *s++ = c;
    }
    memcpy (s, "?=", 2), s += 2;
    *s='\0';
    return s0;
}

// following code is moved from innbbsd/str_decode.c
/*-------------------------------------------------------*/
/* lib/str_decode.c    ( NTHU CS MapleBBS Ver 3.00 )    */
/*-------------------------------------------------------*/
/* target : included C for QP/BASE64 decoding           */
/* create : 95/03/29                                    */
/* update : 97/03/29                                    */
/*-------------------------------------------------------*/
#include <errno.h>
#include <iconv.h>


/* ----------------------------------------------------- */
/* QP code : "0123456789ABCDEF"                                 */
/* ----------------------------------------------------- */

static int
qp_code(int x)
{
    if (x >= '0' && x <= '9')
	return x - '0';
    if (x >= 'a' && x <= 'f')
	return x - 'a' + 10;
    if (x >= 'A' && x <= 'F')
	return x - 'A' + 10;
    return -1;
}


/* ------------------------------------------------------------------ */
/* BASE64 :							      */
/* "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/" */
/* ------------------------------------------------------------------ */

static int
base64_code(int x)
{
    if (x >= 'A' && x <= 'Z')
	return x - 'A';
    if (x >= 'a' && x <= 'z')
	return x - 'a' + 26;
    if (x >= '0' && x <= '9')
	return x - '0' + 52;
    if (x == '+')
	return 62;
    if (x == '/')
	return 63;
    return -1;
}


/* ----------------------------------------------------- */
/* judge & decode QP / BASE64				 */
/* ----------------------------------------------------- */

static inline int
isreturn(unsigned char c)
{
    return c == '\r' || c == '\n';
}

static inline
int
mmdecode(unsigned char *src, unsigned char encode, unsigned char *dst, size_t dstlen)
{
    /* Thor.980901: src和dst可相同, 但src 一定有?或\0結束 */
    /* Thor.980901: 注意, decode出的結果不會自己加上 \0 */
    /* dstlen is the size of dst; decoding stops silently once it is full. */
    unsigned char  *t = dst;
    unsigned int    pattern = 0;
    int             bits = 0;
    encode |= 0x20;		/* Thor: to lower */
    switch (encode) {
    case 'q':			/* Thor: quoted-printable */
	while (*src && *src != '?') {	/* Thor: delimiter *//* Thor.980901:
					 * 0 算是 delimiter */
	    if ((size_t)(t - dst) >= dstlen)
		break;
	    if (*src == '=') {
		int             x = *++src, y = x ? *++src : 0;
		if (isreturn(x))
		    continue;
		if ((x = qp_code(x)) < 0 || (y = qp_code(y)) < 0)
		    return -1;
		*t++ = (x << 4) + y, src++;
	    } else if (*src == '_')
		*t++ = ' ', src++;
#if 0
	    else if (!*src)	/* Thor: no delimiter is not successful */
		return -1;
#endif
	    else		/* Thor: *src != '=' '_' */
		*t++ = *src++;
	}
	return t - dst;
    case 'b':			/* Thor: base 64 */
	while (*src && *src != '?') {	/* Thor: delimiter */
	    /*
	     * Thor.980901: 0也算 *//* Thor: pattern & bits are cleared
	     * outside
	     */
	    int             x;
#if 0
	    if (!*src)
		return -1;	/* Thor: no delimiter is not successful */
#endif
	    if ((size_t)(t - dst) >= dstlen)
		break;
	    x = base64_code(*src++);
	    if (x < 0)
		continue;	/* Thor: ignore everything not in the
				 * base64,=,.. */
	    pattern = (pattern << 6) | x;
	    bits += 6;		/* Thor: 1 code gains 6 bits */
	    if (bits >= 8) {	/* Thor: enough to form a byte */
		bits -= 8;
		*t++ = (pattern >> bits) & 0xff;
	    }
	}
	return t - dst;
    }
    return -1;
}

size_t
str_iconv(
	  const char *fromcode,	/* charset of source string */
	  const char *tocode,	/* charset of destination string */
	  char *src,		/* source string */
	  size_t srclen,	/* source string length */
	  char *dst,		/* destination string */
	  size_t dstlen)
{				/* destination string length */
    /*
     * 這個函式會將一個字串 (src) 從 charset=fromcode 轉成 charset=tocode,
     * srclen 是 src 的長度, dst 是輸出的buffer, dstlen 則指定了 dst 的大小,
     * 最後會補 '\0', 所以要留一個byte給'\0'. 如果遇到 src 中有非字集的字,
     * 或是 src 中有未完整的 byte, 都會砍掉.
     */
    iconv_t         iconv_descriptor;
    size_t          iconv_ret, dstlen_old;

    if (dstlen == 0)		/* no room even for the '\0' */
	return 0;
    dstlen--;			/* keep space for '\0' */

    dstlen_old = dstlen;

    /* Open a descriptor for iconv */
    iconv_descriptor = iconv_open(tocode, fromcode);

    if (iconv_descriptor == ((iconv_t) (-1))) {	/* if open fail */
	size_t          n = (srclen < dstlen) ? srclen : dstlen;
	memcpy(dst, src, n);
	dst[n] = '\0';
	return n;
    }
    /* Start translation */
    while (srclen > 0 && dstlen > 0) {
	iconv_ret = iconv(iconv_descriptor, &src, &srclen,
			  &dst, &dstlen);
	if (iconv_ret == (size_t) -1) {
	    switch (errno) {
	    case EILSEQ:	/* invalid multibyte happened */
	    case EINVAL:	/* incomplete multibyte happened */
		/*
		 * Forward that byte (maybe wrong). If the output is already full,
		 * stop: one more byte here would take dstlen below zero and, being
		 * unsigned, remove the output bound on the next iconv() call.
		 */
		if (dstlen == 0) {
		    srclen = 0;
		    break;
		}
		*dst = *src;
		src++;
		srclen--;
		dst++;
		dstlen--;
		break;
	    case E2BIG:		/* dst no rooms */
	    default:		/* unexpected error: stop rather than spin */
		srclen = 0;
		break;
	    }
	}
    }
    *dst = '\0';
    /* close descriptor of iconv */
    iconv_close(iconv_descriptor);

    return (dstlen_old - dstlen);
}


/*
 * Map the charset of a MIME encoded word to the name str_decode_M3 passes
 * to iconv, or NULL if it is not one we convert. The name comes from the
 * mail sender, so only these fixed names reach iconv_open(), never an
 * arbitrary (and possibly buggy) iconv module.
 *
 * Case, '-' and '_' are ignored and an RFC 2231 language tag is dropped,
 * so "UTF8" and "utf_8*en" both give "UTF-8". The name built for
 * iso-8859-N is written to out (outlen bytes).
 */
static const char *
mime_charset_name(const char *cs, char *out, size_t outlen)
{
    static const struct {
	const char     *key;	/* lower case, without '-' and '_' */
	const char     *name;
    } known[] = {
	{"usascii", "US-ASCII"}, {"ascii", "US-ASCII"},
	{"utf8", "UTF-8"},
	{"big5", "BIG5"}, {"big5hkscs", "BIG5-HKSCS"}, {"cp950", "CP950"},
	{"gb2312", "GB2312"}, {"gbk", "GBK"}, {"gb18030", "GB18030"},
	{"euctw", "EUC-TW"},
	{"windows1252", "CP1252"}, {"cp1252", "CP1252"},
	{"latin1", "ISO-8859-1"},
    };
    char            key[32];
    size_t          n = 0, i;

    for (; *cs && *cs != '*'; cs++) {
	if (*cs == '-' || *cs == '_')
	    continue;
	if (n + 1 >= sizeof(key))
	    return NULL;
	key[n++] = tolower((unsigned char)*cs);
    }
    key[n] = '\0';

    for (i = 0; i < sizeof(known) / sizeof(known[0]); i++)
	if (strcmp(key, known[i].key) == 0)
	    return known[i].name;

    /* iso-8859-1 .. iso-8859-16 */
    if (strncmp(key, "iso8859", 7) == 0) {
	const char     *d = key + 7;
	int             v = 0;

	if (!*d || strlen(d) > 2)
	    return NULL;
	for (; *d; d++) {
	    if (!isdigit((unsigned char)*d))
		return NULL;
	    v = v * 10 + (*d - '0');
	}
	if (v < 1 || v > 16)
	    return NULL;
	snprintf(out, outlen, "ISO-8859-%d", v);
	return out;
    }
    return NULL;
}

/**
 * inplace decode mime header string (rfc2047) to big5 encoding
 *
 * @param str	[in,out] NUL-terminated string, decoded in place.
 * @param size	size of the buffer str points to. The decoded text can be
 *		longer than the input (e.g. latin1 -> big5), so it is
 *		truncated to min(size, 512) - 1 bytes plus the NUL, without
 *		leaving half of a Big5 character at the end.
 *
 * Only charsets known to mime_charset_name() are converted with iconv;
 * words in other charsets are decoded but their bytes are kept as they
 * are. Control characters in decoded words become spaces.
 */
void
str_decode_M3(char *str, size_t size)
{
    int             adj;
    int             i;
    int             cap;
    unsigned char  *src, *dst;
    unsigned char  *ws = NULL;	/* space skipped after an encoded word */
    unsigned char  *lastlead = NULL;	/* a lone Big5 lead byte just copied */
    unsigned char   buf[512];
    unsigned char   charset[512], dst1[512];
    char            csname[16];

    if (size == 0)
	return;
    /* never produce more than buf, or the caller's buffer, can hold */
    cap = (int)(size < sizeof(buf) ? size : sizeof(buf));

    src = (unsigned char*)str;
    dst = buf;
    adj = 0;

    while (*src && (dst - buf) < cap - 1) {
	if (*src != '=') {	/* Thor: not coded */
	    unsigned char  *tmp = src;
	    while (adj && *tmp && isspace(*tmp))
		tmp++;
	    if (adj && *tmp == '=') {	/* Thor: jump over space */
		adj = 0;
		ws = src;
		src = tmp;
	    } else if (big5_is_valid_lead(*src) &&
		       big5_is_valid_trail((unsigned char)src[1])) {
		/* a Big5 lead byte and its trail move together */
		if ((dst - buf) + 2 > cap - 1)
		    break;	/* no room for the whole character */
		*dst++ = *src++;
		*dst++ = *src++;
		lastlead = NULL;
	    } else {
		*dst++ = *src++;
		lastlead = big5_is_valid_lead(dst[-1]) ? dst : NULL;
	    }
	    /* continue; *//* Thor: take out */
	} else {		/* Thor: *src == '=' */
	    unsigned char  *tmp = src + 1;
	    if (*tmp == '?') {	/* Thor: =? coded */
		/* "=?%s?Q?" for QP, "=?%s?B?" for BASE64 */
		charset[0] = '\0';
		tmp++;
		i = 0;
		while (*tmp && *tmp != '?') {
		    if (i + 1 < (int)sizeof(charset)) {
			charset[i] = *tmp;
			charset[i + 1] = '\0';
			i++;
		    }
		    tmp++;
		}
		if (*tmp && tmp[1] && tmp[2] == '?') {	/* Thor: *tmp == '?' */
		    int             n = mmdecode(tmp + 3, tmp[1], dst1, sizeof(dst1));
		    if (n >= 0) {
			const char     *cs = mime_charset_name((char*)charset,
							   csname, sizeof(csname));
			size_t          room = (size_t)(cap - (dst - buf));
			int             k;

			if (cs)
			    n = (int)str_iconv(cs, "big5", (char*)dst1, n,
					       (char*)dst, room);
			else {	/* not a charset we convert: keep the bytes */
			    if ((size_t)n > room - 1)
				n = (int)(room - 1);
			    memcpy(dst, dst1, n);
			}
			/* a decoded word must not bring in NUL, CR, ESC, ... */
			for (k = 0; k < n; k++)
			    if (dst[k] < 0x20 || dst[k] == 0x7f)
				dst[k] = ' ';
			tmp += 3;	/* Thor: decode's src */
#if 0
			while (*tmp++ != '?');	/* Thor: no ? end, mmdecode
						 * -1 */
#endif
			while (*tmp && *tmp++ != '?');	/* Thor: no ? end,
							 * mmdecode -1 */
			/* Thor.980901: 0 也算 decode 結束 */
			if (*tmp == '=')
			    tmp++;
			src = tmp;	/* Thor: decode over */
			dst += n;
			lastlead = NULL;
			adj = 1;/* Thor: adjcent */
		    }
		}
	    }
	    if (src != tmp && ws)	/* no encoded word here after all: */
		src = ws;	/* keep the space skipped before it */
	    ws = NULL;
	    /*
	     * Copy a run that is not an encoded word. A Big5 lead byte and
	     * its trail move together, so stopping at the size limit lands
	     * on a character boundary instead of splitting a character.
	     */
	    while (src != tmp && (dst - buf) < cap - 1) {	/* Thor: not coded */
		if (big5_is_valid_lead(*src) && src + 1 != tmp &&
		    big5_is_valid_trail((unsigned char)src[1])) {
		    if ((dst - buf) + 2 > cap - 1)
			break;
		    *dst++ = *src++;
		    *dst++ = *src++;
		    lastlead = NULL;
		} else {
		    *dst++ = *src++;
		    lastlead = big5_is_valid_lead(dst[-1]) ? dst : NULL;
		}
	    }
	}
    }
    /*
     * The decoded text is whole Big5 characters, except that copying a
     * run can end on a lone lead byte (input truncated mid-character).
     * Drop that dangling lead so it cannot swallow the next character.
     */
    if (lastlead == dst)
	dst--;
    *dst = 0;
    /* dst - buf <= cap - 1 and cap <= size, so this fits in str */
    memcpy(str, buf, (size_t)(dst - buf) + 1);
}

/**
 * Obtain random bytes from /dev/urandom.
 */
void
must_getrandom(void *buf, size_t len)
{
    while (1) {
	ssize_t r = getrandom(buf, len, 0);
	if (r == (ssize_t)len)
	    return;
	if (r < 0 && errno == EINTR)
	    continue;
	assert(!"getrandom failed");
	exit(1);
    }
}


/**
 * Generate a random ascii text code.
 */
void
random_text_code(char *buf, size_t len)
{
    // prevent ambigious characters: oOlI
    static const char chars[] = "qwertyuipasdfghjkzxcvbnmoQWERTYUPASDFGHJKLZXCVBNM";
    static const size_t charslen = sizeof(chars) - 1;

    must_getrandom(buf, sizeof(*buf) * len);

    // read rand values as unsigned
    const unsigned char *rnd = (const unsigned char *)buf;
    for (size_t i = 0; i < len; i++)
	buf[i] = chars[rnd[i] % charslen];
    buf[len] = '\0';
}
