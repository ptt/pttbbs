/*
 * bof_charset.h - the encodings of text: of the program (MB, multibyte.h),
 * of the records on disk (STORAGE), and of the services (UTF-8).
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_BOF_CHARSET_H
#define INCLUDE_BOF_CHARSET_H

#include <assert.h>
#include <stddef.h>
#include <string.h>

#include "bof_util.h"
#include "multibyte.h"

/* On-disk storage encoding (STORAGE_IS_BIG5 / STORAGE_IS_UTF8 = 0 or 1) */
#if !defined(STORAGE_IS_BIG5) && !defined(STORAGE_IS_UTF8)
#  define STORAGE_IS_BIG5 1
#  define STORAGE_IS_UTF8 0
#elif defined(STORAGE_IS_UTF8) && !defined(STORAGE_IS_BIG5)
#  define STORAGE_IS_BIG5 (!(STORAGE_IS_UTF8))
#elif defined(STORAGE_IS_BIG5) && !defined(STORAGE_IS_UTF8)
#  define STORAGE_IS_UTF8 (!(STORAGE_IS_BIG5))
#endif
#if (STORAGE_IS_BIG5 && STORAGE_IS_UTF8) || (!STORAGE_IS_BIG5 && !STORAGE_IS_UTF8)
#  error "Exactly one of STORAGE_IS_BIG5 or STORAGE_IS_UTF8 must be 1"
#endif

#define NEED_STORAGE_CONV (MB_IS_UTF8 != STORAGE_IS_UTF8)
#if MB_IS_UTF8
#  define SZ_COLS(n) ((((n) - 1) * 3 + 1) / 2 + 1)
#  define MB_CONVERT_SIZE(x) (((x) * 3 + 1) / 2 + 1)
#else
#  define SZ_COLS(n) (n)
#  define MB_CONVERT_SIZE(x) (x)
#endif
static inline char *conv_same_storage(const char *src, char *dst, size_t sz) {
    if ((const void *)src != (const void *)dst) {
        strlcpy(dst, src, sz);
    }
    mbs_safe_trim(dst);
    return dst;
}
#if MB_IS_UTF8 && STORAGE_IS_BIG5
#  define storage_to_mb(src, dst, sz) big5_to_utf8((src), (dst), (sz))
#  define mb_to_storage(src, dst, sz) utf8_to_big5((src), (dst), (sz))
#  define storage_to_mb_n(src, slen, dst, dlen) big5_to_utf8_n((src), (slen), (dst), (dlen))
#elif MB_IS_BIG5 && STORAGE_IS_UTF8
#  define storage_to_mb(src, dst, sz) utf8_to_big5((src), (dst), (sz))
#  define mb_to_storage(src, dst, sz) big5_to_utf8((src), (dst), (sz))
#  define storage_to_mb_n(src, slen, dst, dlen) utf8_to_big5_n((src), (slen), (dst), (dlen))
#else
#  define storage_to_mb(src, dst, sz) conv_same_storage((src), (dst), (sz))
#  define mb_to_storage(src, dst, sz) conv_same_storage((src), (dst), (sz))
#  define storage_to_mb_n(src, slen, dst, dlen) conv_same_storage((src), (dst), (dlen))
#endif

/* Strings exchanged with services (nest.svc, etc) are always UTF-8. Bytes
 * that are not Big5-UAO are kept as escapes (big5_to_service_n), which the
 * services log; dual-color characters are sent as SGR 66. The UTF-8 can
 * take 4 times the bytes of the Big5. */
#if MB_IS_BIG5
#  define MB_TO_SERVICE(src, dst, sz) big5_to_service_n((src), (size_t)-1, (dst), (sz), NULL)
#  define SERVICE_TO_MB(src, dst, sz) service_to_big5_n((src), (size_t)-1, (dst), (sz))
#else
#  define MB_TO_SERVICE(src, dst, sz) conv_same_storage((src), (dst), (sz))
#  define SERVICE_TO_MB(src, dst, sz) conv_same_storage((src), (dst), (sz))
#endif
#if STORAGE_IS_BIG5
#  define STORAGE_TO_SERVICE_N(src, slen, dst, dlen) big5_to_service_n((src), (slen), (dst), (dlen), NULL)
#else
#  define STORAGE_TO_SERVICE_N(src, slen, dst, dlen) conv_same_storage((src), (dst), (dlen))
#endif
#if STORAGE_IS_BIG5
#  define SERVICE_TO_STORAGE_N(src, slen, dst, dlen) service_to_big5_n((src), (slen), (dst), (dlen))
#else
#  define SERVICE_TO_STORAGE_N(src, slen, dst, dlen) conv_same_storage((src), (dst), (dlen))
#endif

/* UTF-8, the texts of bof and the services, and the encoding of the files,
 * whatever the program's is: as for the services, losing nothing. */
static inline char *conv_same_utf8(const char *src, char *dst, size_t sz) {
    if ((const void *)src != (const void *)dst) {
        strlcpy(dst, src, sz);
    }
    utf8_safe_trim(dst);
    return dst;
}
#if STORAGE_IS_BIG5
#  define STORAGE_TO_UTF8(src, dst, sz) big5_to_service_n((src), (size_t)-1, (dst), (sz), NULL)
#  define UTF8_TO_STORAGE(src, dst, sz) service_to_big5_n((src), (size_t)-1, (dst), (sz))
#else
#  define STORAGE_TO_UTF8(src, dst, sz) conv_same_utf8((src), (dst), (sz))
#  define UTF8_TO_STORAGE(src, dst, sz) conv_same_utf8((src), (dst), (sz))
#endif
/* For a text of at most n bytes, until the end of the statement. */
#define TEMP_UTF8_TO_STORAGE_SZ(n, s) UTF8_TO_STORAGE((s), (char[(n) * 4 + 1]){0}, (n) * 4 + 1)
#define TEMP_STORAGE_TO_UTF8_SZ(n, s) STORAGE_TO_UTF8((s), (char[(n) * 4 + 1]){0}, (n) * 4 + 1)

/* The program's texts (MB) and UTF-8, for what calls bof. */
#define MB_TO_UTF8(src, dst, sz) MB_TO_SERVICE(src, dst, sz)
#define UTF8_TO_MB(src, dst, sz) SERVICE_TO_MB(src, dst, sz)

#if NEED_STORAGE_CONV
#  define TEMP_STORAGE_TO_MB_SZ(n, s) storage_to_mb((s), (char[MB_CONVERT_SIZE(n)]){0}, MB_CONVERT_SIZE(n))
#  define TEMP_MB_TO_STORAGE_SZ(n, s) mb_to_storage((s), (char[MB_CONVERT_SIZE(n)]){0}, MB_CONVERT_SIZE(n))
#else
#  define TEMP_STORAGE_TO_MB_SZ(n, s) ((char *)(s))
#  define TEMP_MB_TO_STORAGE_SZ(n, s) ((char *)(s))
#endif
#define TEMP_STORAGE_TO_MB(s) (assert(strlen(s) < BOF_LINE_SIZE), TEMP_STORAGE_TO_MB_SZ(BOF_LINE_SIZE, (s)))
#define TEMP_MB_TO_STORAGE(s) (assert(strlen(s) < BOF_LINE_SIZE), TEMP_MB_TO_STORAGE_SZ(BOF_LINE_SIZE, (s)))

#endif
