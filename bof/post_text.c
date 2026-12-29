/*
 * post_text.c - bof (Birds Of Feather): what posts and comments look like as
 * text in a BBS: the header and the last lines of a post, and the line of a
 * comment (its type, who said what, from where and when).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof_int.h"
#include "bof_storage.h"

void
bof_format_comment_line(char *buf, size_t szbuf, int type, const char *author,
                         int width, const char *content, const char *tail)
{
    static const char *const kinds[] = {
        bof_str_comment_push, bof_str_comment_boo, bof_str_comment_arrow,
    };
    // Slightly different from the colors of the marks in the list.
    static const char *const attrs[] = {
        ANSI_COLOR(1;37), ANSI_COLOR(1;31), ANSI_COLOR(1;31),
    };
    _Static_assert(ARRAY_SIZE(kinds) == RECTYPE_SIZE,
                   "kinds must have one entry per comment type");
    _Static_assert(ARRAY_SIZE(attrs) == RECTYPE_SIZE,
                   "attrs must have one entry per comment type");

    if (type < 0 || type >= RECTYPE_SIZE)
        type = RECTYPE_ARROW;
    snprintf(buf, szbuf,
             "%s%s " ANSI_COLOR(33) "%s" ANSI_RESET ANSI_COLOR(33)
             ": %-*s" ANSI_RESET "%s\n",
             attrs[type], kinds[type], author, width, content, tail);
}

int
bof_bbs_comment_width(const char *author_shown, int show_from)
{
    int width = 78 - 3 /* mark */ - 6 /* date */ - 1 - 6 /* time */;

    if (show_from)
        width -= 15;
    width -= strlen(author_shown ? author_shown : "");
    width--;    // the space after the colon
    return width > 0 ? width : 0;
}

void
bof_bbs_format_comment(char *buf, size_t sz, int vote,
                       const char *author_shown, const char *text,
                       const char *from, int64_t when)
{
    char said[BOF_TEXT_SIZE], tail[BOF_TEXT_SIZE], tbuf[16];
    time_t t = (time_t)when;
    struct tm tm;
    int width = bof_bbs_comment_width(author_shown, from != NULL);
    int i, n = 0;
    char big5[BOF_TEXT_SIZE * 2], shown[BOF_TEXT_SIZE * 2];

    // Laid out in Big5, where bytes are columns.
    if (text)
        text = utf8_to_big5(text, big5, sizeof(big5));

    if (width >= (int)sizeof(said))
        width = sizeof(said) - 1;
    // One line, cut to the room without splitting a double-byte character.
    for (i = 0; text && text[i] && n < width; i++) {
        unsigned char c = text[i];
        if (c & 0x80) {
            if (!text[i + 1] || n + 2 > width)
                break;
            said[n++] = text[i++];
            said[n++] = text[i];
            continue;
        }
        said[n++] = c < ' ' || c == 0x7f ? ' ' : c;
    }
    said[n] = 0;
    const char *content = big5_to_utf8(said, shown, sizeof(shown));
    width += (int)strlen(shown) - n;
    if (localtime_r(&t, &tm))
        snprintf(tbuf, sizeof(tbuf), "%02d/%02d %02d:%02d",
                 tm.tm_mon + 1, tm.tm_mday, tm.tm_hour, tm.tm_min);
    else
        strlcpy(tbuf, "00/00 00:00", sizeof(tbuf));
    if (from)
        snprintf(tail, sizeof(tail), "%15s %s", from, tbuf);
    else
        snprintf(tail, sizeof(tail), " %s", tbuf);
    bof_format_comment_line(buf, sz, vote > 0 ? RECTYPE_GOOD :
                             vote < 0 ? RECTYPE_BAD : RECTYPE_ARROW,
                             author_shown ? author_shown : "", width, content,
                             tail);
}

int
bof_bbs_format_post_header(char *buf, size_t sz, const char *author,
                           const char *nickname, const char *community,
                           const char *title, int64_t when)
{
    // Each line as the editor writes it, within its margin.
    char line[WRAPMARGIN], tbuf[32];
    time_t t = (time_t)when;
    size_t len = 0;

    if (!buf || !sz)
        return -1;
    buf[0] = '\0';
    if (community)
        snprintf(line, sizeof(line), "%s %s (%s) %s %s", bof_str_post_author,
                 author ? author : "", nickname ? nickname : "", bof_str_post_board,
                 community);
    else
        snprintf(line, sizeof(line), "%s %s (%s)", bof_str_post_author,
                 author ? author : "", nickname ? nickname : "");
    utf8_safe_trim(line);
    len += snprintf(buf + len, sz > len ? sz - len : 0, "%s\n", line);
    snprintf(line, sizeof(line), "%s %s", bof_str_post_title,
             title ? title : "");
    utf8_safe_trim(line);
    len += snprintf(buf + len, sz > len ? sz - len : 0, "%s\n", line);
    if (!ctime_r(&t, tbuf))
        tbuf[0] = '\0';
    else {
        size_t tl = strlen(tbuf);
        if (tl > 0 && tbuf[tl - 1] == '\n')
            tbuf[tl - 1] = '\0';
    }
    snprintf(line, sizeof(line), "%s %s", bof_str_post_time, tbuf);
    len += snprintf(buf + len, sz > len ? sz - len : 0, "%s\n", line);
    return len < sz ? (int)len : -1;
}

int
bof_bbs_format_post_origin(char *buf, size_t sz, const char *from)
{
    size_t len;

    if (!buf || !sz)
        return -1;
    len = snprintf(buf, sz, "%s%s %s(" MYHOSTNAME "), %s %s", bof_str_post_mark,
                   bof_str_post_origin, bof_str_site_name, bof_str_post_from,
                   from ? from : "");
    return len < sz ? (int)len : -1;
}

int
bof_bbs_format_site_sig(char *buf, size_t sz, const char *from,
                        const char *url)
{
    char origin[WRAPMARGIN];
    size_t len = 0;

    if (!buf || !sz)
        return -1;
    buf[0] = '\0';
    if (from) {
        if (bof_bbs_format_post_origin(origin, sizeof(origin), from) < 0)
            return -1;
        len += snprintf(buf, sz, "%s\n", origin);
    }
    if (url && len < sz)
        len += snprintf(buf + len, sz - len, "%s%s: %s\n", bof_str_post_mark,
                        bof_str_post_url, url);
    return len < sz ? (int)len : -1;
}

char *
bof_format_post_text(const char *author, const char *nickname,
                     const char *community, const char *title, int64_t when,
                     const char *body, const char *from)
{
    char head[WRAPMARGIN * 3 + 4], origin[WRAPMARGIN];
    size_t blen, sz;
    char *text, *p;

    if (!body)
        body = "";
    if (bof_bbs_format_post_header(head, sizeof(head), author, nickname,
                                   community, title, when) < 0 ||
        bof_bbs_format_post_origin(origin, sizeof(origin), from) < 0)
        return NULL;
    blen = strlen(body);
    sz = strlen(head) + blen + strlen(origin) + 16;
    if (!(text = malloc(sz)))
        return NULL;
    // The header, a blank line, the body and the origin after "--". A
    // client may not make comment lines: COMMENT_LINE_MARK is dropped.
    p = text + snprintf(text, sz, "%s\n", head);
    for (const char *s = body; *s; s++)
        if (*s != COMMENT_LINE_MARK)
            *p++ = *s;
    if (blen && body[blen - 1] != '\n')
        *p++ = '\n';
    snprintf(p, sz - (size_t)(p - text), "\n--\n%s\n", origin);
    return text;
}
