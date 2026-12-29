/*
 * secrets.c - the secret and the backup codes of two-step verification.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

#include "bof_util.h"

static
int base32_encode(const uint8_t *data, size_t length, char *output, size_t max_out_len) {
    static const char alphabet[] = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
    if (!data || !output) return -1;
    size_t out_len = 0;
    int buffer = 0;
    int bits_left = 0;

    for (size_t i = 0; i < length; i++) {
        buffer = (buffer << 8) | data[i];
        bits_left += 8;
        while (bits_left >= 5) {
            if (out_len + 1 >= max_out_len) return -1;
            output[out_len++] = alphabet[(buffer >> (bits_left - 5)) & 31];
            bits_left -= 5;
        }
    }
    if (bits_left > 0) {
        if (out_len + 1 >= max_out_len) return -1;
        output[out_len++] = alphabet[(buffer << (5 - bits_left)) & 31];
    }
    if (out_len < max_out_len) {
        output[out_len] = '\0';
    }
    return (int)out_len;
}

void generate_2fa_secret(char secret_base32[17]) {
    uint8_t random_bytes[10];
    arc4random_buf(random_bytes, sizeof(random_bytes));
    base32_encode(random_bytes, sizeof(random_bytes), secret_base32, 17);
}

void generate_backup_code(char code_out[9]) {
    uint32_t val = arc4random_uniform(100000000);
    snprintf(code_out, 9, "%08u", val);
}
