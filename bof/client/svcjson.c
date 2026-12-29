/*
 * svcjson.c - reading JSON of the services. See bof/include/svcjson.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "svcjson.h"

static const char *
skip_space(const char *p)
{
    return p + strspn(p, " \t\r\n");
}

// p is at the opening quote; returns what is after the closing one.
static const char *
skip_string(const char *p)
{
    for (p++; *p && *p != '"'; p++)
        if (*p == '\\' && !*++p)
            return NULL;
    return *p ? p + 1 : NULL;
}

static const char *
skip_value(const char *p)
{
    int depth = 0;

    do {
        p = skip_space(p);
        switch (*p) {
        case '\0':
            return NULL;
        case '"':
            if (!(p = skip_string(p)))
                return NULL;
            break;
        case '{':
        case '[':
            depth++;
            p++;
            break;
        case '}':
        case ']':
            if (depth-- == 0)
                return NULL;
            p++;
            break;
        case ',':
        case ':':
            if (depth == 0)
                return NULL;
            p++;
            break;
        default:
            p += strcspn(p, " \t\r\n,:{}[]\"");
        }
    } while (depth > 0);
    return p;
}

const char *
svcjson_get(const char *object, const char *key)
{
    size_t n = strlen(key);
    const char *p, *end;

    if (!object || *object != '{')
        return NULL;
    for (p = skip_space(object + 1); *p == '"'; p = skip_space(p + 1)) {
        if (!(end = skip_string(p)))
            return NULL;
        int found = (size_t)(end - p) == n + 2 && memcmp(p + 1, key, n) == 0;
        p = skip_space(end);
        if (*p != ':')
            return NULL;
        p = skip_space(p + 1);
        if (!(end = skip_value(p)))
            return NULL;
        if (found)
            return p;
        p = skip_space(end);
        if (*p != ',')
            return NULL;
    }
    return NULL;
}

// The item at p, if it is one.
static const char *
item_at(const char *p)
{
    p = skip_space(p);
    return *p != ']' && skip_value(p) ? p : NULL;
}

const char *
svcjson_first(const char *array)
{
    return array && *array == '[' ? item_at(array + 1) : NULL;
}

const char *
svcjson_next(const char *item)
{
    const char *p = item ? skip_value(item) : NULL;

    if (!p)
        return NULL;
    p = skip_space(p);
    return *p == ',' ? item_at(p + 1) : NULL;
}

int64_t
svcjson_int(const char *value)
{
    if (!value)
        return 0;
    return strncmp(value, "true", 4) == 0 ? 1 : strtoll(value, NULL, 10);
}

uint64_t
svcjson_uint(const char *value)
{
    return value && isdigit((unsigned char)*value) ? strtoull(value, NULL, 10)
                                                   : 0;
}

// The four hex digits at p, or -1.
static int
hex4(const char *p)
{
    int v = 0;

    for (int i = 0; i < 4; i++) {
        int c = tolower((unsigned char)p[i]);
        if (!isxdigit(c))
            return -1;
        v = v * 16 + (c <= '9' ? c - '0' : c - 'a' + 10);
    }
    return v;
}

static char *
put_utf8(char *o, uint32_t u)
{
    if (u < 0x80) {
        *o++ = u ? u : '?';
    } else if (u < 0x800) {
        *o++ = 0xc0 | u >> 6;
        *o++ = 0x80 | (u & 0x3f);
    } else if (u < 0x10000) {
        *o++ = 0xe0 | u >> 12;
        *o++ = 0x80 | (u >> 6 & 0x3f);
        *o++ = 0x80 | (u & 0x3f);
    } else {
        *o++ = 0xf0 | u >> 18;
        *o++ = 0x80 | (u >> 12 & 0x3f);
        *o++ = 0x80 | (u >> 6 & 0x3f);
        *o++ = 0x80 | (u & 0x3f);
    }
    return o;
}

char *
svcjson_str(const char *value, size_t *len)
{
    const char *p = value && *value == '"' ? value + 1 : "";
    const char *end = *p ? skip_string(value) : NULL;
    // An escape is never shorter than what it stands for.
    char *out = malloc(end ? end - p : 1), *o = out;

    if (!out)
        return NULL;
    while (end && p < end - 1) {
        if (*p != '\\') {
            *o++ = *p++;
            continue;
        }
        p++;
        switch (*p) {
        case 'b': *o++ = '\b'; break;
        case 'f': *o++ = '\f'; break;
        case 'n': *o++ = '\n'; break;
        case 'r': *o++ = '\r'; break;
        case 't': *o++ = '\t'; break;
        case 'u': {
            int u = hex4(p + 1), low;
            if (u < 0) {
                *o++ = '?';
                break;
            }
            p += 4;
            if (u >= 0xd800 && u < 0xdc00 && p[1] == '\\' && p[2] == 'u' &&
                (low = hex4(p + 3)) >= 0xdc00 && low < 0xe000) {
                p += 6;
                u = 0x10000 + ((u - 0xd800) << 10) + (low - 0xdc00);
            }
            // A half of a pair alone is no character.
            o = put_utf8(o, u >= 0xd800 && u < 0xe000 ? '?' : u);
            break;
        }
        default:
            *o++ = *p;
        }
        p++;
    }
    *o = '\0';
    if (len)
        *len = o - out;
    return out;
}
