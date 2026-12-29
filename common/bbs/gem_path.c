/*
 * gem_path.c - the paths of man/ that name gem areas on this BBS.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "gem_svc.h"

// Whether s starts with the path p (followed by '/' or the end); the rest
// in *rest (without the '/').
static int
path_prefix(const char *s, const char *p, const char **rest)
{
    size_t n = strlen(p);
    if (strncmp(s, p, n) != 0 || (s[n] && s[n] != '/'))
        return 0;
    *rest = s[n] ? s + n + 1 : s + n;
    return 1;
}

// Copies the next component of *s (up to '/') into out; advances *s.
static int
next_name(const char **s, char *out, size_t sz)
{
    const char *p = *s, *e = strchr(p, '/');
    size_t n = e ? (size_t)(e - p) : strlen(p);
    if (n == 0 || n >= sz)
        return 0;
    memcpy(out, p, n);
    out[n] = '\0';
    *s = e ? e + 1 : p + n;
    return 1;
}

int
gem_path_parse(const char *path, char *root, size_t rootsz,
               char *sub, size_t subsz)
{
    char name[BOF_PERSON_NAME_SIZE], letter[4];
    const char *rest;

    if (!path)
        return 0;
    if (path_prefix(path, BBSHOME, &rest))
        path = rest;

    if (path_prefix(path, "trash", &rest)) {
        // trash/<root>[/sub]: the trash of root.
        char area[GEM_ROOT_SIZE];
        if (!next_name(&rest, area, sizeof(area)) ||
            !(strcmp(area, "site") == 0 || strncmp(area, "board:", 6) == 0 ||
              strncmp(area, "user:", 5) == 0))
            return 0;
        snprintf(root, rootsz, GEM_TRASH_PREFIX "%s", area);
    } else if (path_prefix(path, "man/boards", &rest)) {
        // man/boards/<c>/<board>[/sub]
        if (!next_name(&rest, letter, sizeof(letter)) ||
            !next_name(&rest, name, sizeof(name)))
            return 0;
        snprintf(root, rootsz, "board:%s", name);
    } else if (path_prefix(path, "man", &rest)) {
        strlcpy(root, "site", rootsz);
    } else if (path_prefix(path, "home", &rest)) {
        // home/<c>/<id>/man[/sub]
        if (!next_name(&rest, letter, sizeof(letter)) ||
            !next_name(&rest, name, sizeof(name)) ||
            !path_prefix(rest, "man", &rest))
            return 0;
        snprintf(root, rootsz, "user:%s", name);
    } else {
        return 0;
    }
    strlcpy(sub, rest, subsz);
    // No trailing slash.
    size_t n = strlen(sub);
    while (n > 0 && sub[n - 1] == '/')
        sub[--n] = '\0';
    return 1;
}
