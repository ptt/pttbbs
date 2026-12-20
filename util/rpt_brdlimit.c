/* $Id: reaper.c 4115 2008-04-09 11:00:41Z wens $ */
#define _UTIL_C_
#include "bbs.h"

#define WHEREAMI_LEVEL (16)

int print_whereami(int bid) {
    boardheader_t *bh = getbcache(bid), *p[WHEREAMI_LEVEL];
    int i, total = num_boards();
    int is_root = 1;
    char buf[STRLEN];

    p[0] = bh;
    for (i = 0; i + 1 < WHEREAMI_LEVEL && p[i]->gid > 1 &&
	    p[i]->gid <= total; i++) {
	p[i + 1] = getbcache(p[i]->gid);
    }

    // trace back
    for (; i >= 0; i--) {
	if (i != 0 && is_root) {
	    snprintf(buf, sizeof(buf), "%s", p[i]->desc);
	    if (strchr(buf, ' '))
		*strchr(buf, ' ') = 0;
	    printf("%s > ", buf);
	    is_root = 0;
	} else {
	    printf("%s%s ", p[i]->brdname, i ? " >" : "");
	}
    }
    return 0;
}

int check(void *data GCC_UNUSED, int bid, boardheader_t *bh)
{
    if (!bh->brdname[0])
        return 0;
    if (!bh->post_limit_logins && !bh->post_limit_badpost)
	return 0;
    printf("%d 人氣, ", getbrt(bid)->nuser);
    print_whereami(bid);
    printf("- ");
    if (bh->post_limit_logins) {
	printf("登入:%d", bh->post_limit_logins * 10);
	if (bh->post_limit_badpost)
	    printf(", ");
    }
    if (bh->post_limit_badpost)
	printf("退文:%d", 255 - bh->post_limit_badpost);
    printf("\n");
    return 0;
}

int main(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    int i = 0;

    now = time(NULL);
    chdir(BBSHOME);
    attach_SHM();

    for (i = 0; i < MAX_BOARD; i++)
    {
        check(NULL, i+1, &SHM->bcache[i]);
    }

    return 0;
}
