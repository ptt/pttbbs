/*
 * modlog.c - bof (Birds Of Feather), the files backend: the modlog of
 * boards in their files.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * The records (made by modlog.c) are appended to two files in the board
 * directory: FN_MODLOG, public, which moderators may edit, and
 * FN_MODLOG_AUDIT, the audit record, which the BBS only appends to.
 */

#include "../bof_int.h"
#include "bof_fs.h"

void
bof_fs_append_modlog(const char *community, const char *msg,
                     const char *amsg)
{
    char path[PATHLEN];

    if (msg && *msg) {
        setbfile(path, community, FN_MODLOG);
        file_append(path, msg);
    }
    setbfile(path, community, FN_MODLOG_AUDIT);
    file_append(path, amsg);
}

int
bof_fs_write_modlog(void *ctx GCC_UNUSED, const char *community,
                    const bof_actor_t *actor, const char *reason,
                    int reason_audit_only, const bof_modlog_t *m)
{
    char *msg, *amsg;

    if (!community || !*community || !actor || !m)
        return -1;
    if (bof_modlog_format(actor, reason, reason_audit_only, m, &msg,
                          &amsg) < 0)
        return -1;
    bof_fs_append_modlog(community, msg, amsg);
    free(msg);
    free(amsg);
    return 0;
}

char *
bof_fs_modlog_edit_record(const bof_actor_t *actor)
{
    char *s = NULL;
    time4_t now = time4(NULL);

    if (asprintf(&s, "%s %s " STR_MODLOG_EDITED "\n"
                 MODLOG_INDENT STR_MODLOG_BY ": %s (%s)\n",
                 CdateHM(&now), actor->bbs_role ? actor->bbs_role : "",
                 actor->name ? actor->name : "",
                 actor->from ? actor->from : "") < 0)
        return NULL;
    return s;
}

int
bof_fs_note_modlog_edit(void *ctx GCC_UNUSED, const char *community,
                        const bof_actor_t *actor)
{
    char path[PATHLEN], *s;
    int r;

    if (!community || !*community || !actor ||
        !(s = bof_fs_modlog_edit_record(actor)))
        return -1;
    setbfile(path, community, FN_MODLOG_AUDIT);
    r = file_append(path, s);
    free(s);
    return r;
}

void
bof_get_modlog_path(const char *community, int audit, char *path,
                    size_t sz)
{
    char buf[PATHLEN];

    setbfile(buf, community, audit ? FN_MODLOG_AUDIT : FN_MODLOG);
    strlcpy(path, buf, sz);
}
