/*
 * svcjson.h - reading what the services give in JSON (the field "json" of a
 * reply, see svcmsg.h), in place.
 *
 * A value is a pointer to where it starts in a text that ends with a NUL, or
 * NULL for none, which every call takes. A look for a key goes through what
 * is before it.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef _SVCJSON_H_
#define _SVCJSON_H_

#include <stddef.h>
#include <stdint.h>

/* The value of a key of an object; keys with escapes are not found. */
const char *svcjson_get(const char *object, const char *key);
/* The first item of an array, and the one after an item. */
const char *svcjson_first(const char *array);
const char *svcjson_next(const char *item);

/* A number, or 1 for true; 0 for anything else. */
int64_t svcjson_int(const char *value);
uint64_t svcjson_uint(const char *value);
/* A string in UTF-8 (to free) and, if not NULL, its length; it is empty if
 * the value is not one. A NUL in it becomes '?'. NULL if out of memory. */
char *svcjson_str(const char *value, size_t *len);

#endif
