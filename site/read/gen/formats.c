/*
 * formats.c - reads what package read reads too, by the functions of C, for
 * its test to compare.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include <stdio.h>
#include "bbs.h"
#include "bof.h"
#include "bof_gateway.h"

/* formats banip FILE: for each address of stdin, 1 if FILE bans it.
 * formats muted: until when "abc" is muted in each board of stdin, by the
 * home in the current directory.
 * formats boards: for each user of stdin ("": a guest), the boards that the
 * running BBS lets the person read, as TestBoardsLive has them.
 * formats users: for each line of stdin, "<userid>\t<note>", or "-". */
static void
print_boards(const char *user)
{
    bof_person_t p = { .show_nsfw = 1 };

    if (*user && bof_get_person(user, &p) != BOF_OK) {
        puts("");
        return;
    }
    for (int bid = 1; bid <= num_boards(); bid++) {
        const unsigned group = BRD_GROUPBOARD | BRD_SYMBOLIC | BRD_ANONYMOUS;
        bof_bbs_rule_t rule = BOF_BBS_RULE_NONE;
        const boardheader_t *bh = getbcache(bid);
        char bclass[32];
        bof_community_t c;

        if (bof_bbs_get_community_at(bid, &c) != BOF_OK || !c.name[0] ||
            (c.bbs_attr & group) ||
            bof_bbs_can_read(&p, &c, &rule) != BOF_OK ||
            rule != BOF_BBS_RULE_NONE)
            continue;
        STORAGE_TO_UTF8(bh->bclass, bclass, sizeof(bclass));
        printf("%d %d %s [%s] [%s] %x %d %d %d %d", bid, bh->gid, c.name,
               bclass, c.title, c.bbs_attr, bof_bbs_may_moderate(&p, &c),
               bh->npolls, bh->bnote != 0, bh->post_limit_logins);
        for (int i = 0; i < c.nmoderators; i++) {
            char id[IDLEN + 1];
            if (c.moderators[i] &&
                person_userid(c.moderators[i], id, sizeof(id)) == 0 && id[0])
                printf(" %s", id);
        }
        putchar('\x01');
    }
    putchar('\n');
}

int
main(int argc, char **argv)
{
    char line[1024], id[IDLEN + 1];
    const char *note;
    uint32_t firstlogin;
    BanIpList *list = argc > 2 ? load_banip_list(argv[2], NULL) : NULL;

    if (argc > 1 && strcmp(argv[1], "boards") == 0 &&
        bof_gateway_open() != BOF_OK)
        return 1;
    while (fgets(line, sizeof(line), stdin)) {
        line[strcspn(line, "\n")] = 0;
        if (argc > 1 && strcmp(argv[1], "boards") == 0) {
            print_boards(line);
        } else if (argc > 1 && strcmp(argv[1], "muted") == 0) {
            bof_person_t p = { .name = "abc" };
            bof_community_t c = { 0 };
            strlcpy(c.name, line, sizeof(c.name));
            printf("%lld\n", (long long)bof_bbs_muted_until(&p, &c));
        } else if (argc > 2)
            printf("%d\n", list && in_banip_list(list, line) != NULL);
        else if (userlist_parse(line, id, sizeof(id), &firstlogin, &note))
            printf("%s\t%s\n", id, note);
        else
            puts("-");
    }
    return 0;
}
