/*
 * Tests of bof.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <stdio.h>
#include <string.h>

#include "bof_test.h"
#include "cmsys.h"

int bof_test_failures;

static void
test_error_names(void)
{
    EXPECT_STR(bof_error_name(BOF_OK), "ok");
    EXPECT_STR(bof_error_name(BOF_ERR_COULDNT_FIND_POST), "couldnt_find_post");
    EXPECT_STR(bof_error_name(BOF_ERR_NOT_A_MODERATOR), "not_a_moderator");
    EXPECT_STR(bof_error_name(BOF_ERR_NOT_AN_ADMIN), "not_an_admin");
    EXPECT_STR(bof_error_name(BOF_ERR_COULDNT_UPDATE_USER),
               "couldnt_update_user");
    EXPECT_STR(bof_error_name(BOF_ERR_MAX), "unknown");
    EXPECT_STR(bof_error_name((bof_error_t)-1), "unknown");
    for (int e = 0; e < BOF_ERR_MAX; e++)
        EXPECT(strcmp(bof_error_name((bof_error_t)e), "unknown") != 0 ||
               e == BOF_ERR_UNKNOWN);
}

// Bytes that are not Big5-UAO go to services as escapes and come back.
static void
test_service_escapes(void)
{
    char u[64], b[64];
    int bad = 0;

    big5_to_service_n("ab\xa4", 3, u, sizeof(u), &bad);
    EXPECT_STR(u, "ab\xf3\xb0\x82\xa4");
    EXPECT_INT(bad, 1);
    service_to_big5_n(u, strlen(u), b, sizeof(b));
    EXPECT_STR(b, "ab\xa4");

    bad = 0;
    big5_to_service_n("\xa4\x20x\xff", 4, u, sizeof(u), &bad);
    EXPECT_INT(bad, 2);
    service_to_big5_n(u, strlen(u), b, sizeof(b));
    EXPECT_STR(b, "\xa4\x20x\xff");

    // Valid text and dual-color characters are as big5_sgr66_to_utf8_n.
    const char *ok = "x\xa4\xa4\x1b[1;31m\xa4\x1b[m\xa4y";
    char want[64];
    bad = 0;
    big5_to_service_n(ok, strlen(ok), u, sizeof(u), &bad);
    big5_sgr66_to_utf8_n(ok, strlen(ok), want, sizeof(want));
    EXPECT_STR(u, want);
    EXPECT_INT(bad, 0);

    // What Big5-UAO lacks is '?' (not the 0xFFFD of the table); variation
    // selectors and joiners go.
    service_to_big5_n("a\xe2\x9c\x8f\xef\xb8\x8f" "b\xc2\xa0" "c\xe2\x80\x8d" "d",
                      (size_t)-1, b, sizeof(b));
    EXPECT_STR(b, "a?b?cd");
    utf8_to_big5("\xe2\x9c\x8f", b, sizeof(b));
    EXPECT_STR(b, "?");

    // UTF-8 consumers that do not know escapes lose only those bytes.
    utf8_to_big5_n("a\xf3\xb0\x82\xa4" "b", 6, b, sizeof(b));
    EXPECT(strchr(b, '\xa4') == NULL);
}

int
main(void)
{
    RUN(test_error_names);
    RUN(test_service_escapes);
    return bof_test_report();
}
