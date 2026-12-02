/* addadmin: makes a user a site admin, or no longer one with -r.
 *
 * Follows Lemmy's AddAdmin (person_id, added): a new site registers an
 * account as usual and then runs `bin/addadmin <userid>`, instead of
 * relying on the magic SYSOP account. Takes effect on the next login. */
#include "bbs.h"

/* What -r takes away: the admin powers, not what every user has. */
#define PERM_ADMIN_ONLY (PERM_SITE_ADMIN & ~(PERM_DEFAULT | PERM_POST |     \
                                             PERM_LOGINOK | PERM_MAILLIMIT | \
                                             PERM_BM))

int main(int argc, char *argv[])
{
    userec_t usr;
    int unum, added = 1;
    const char *userid;

    if (argc == 3 && strcmp(argv[1], "-r") == 0) {
        added = 0;
        userid = argv[2];
    } else if (argc == 2 && argv[1][0] != '-') {
        userid = argv[1];
    } else {
        fprintf(stderr, "usage: %s [-r] userid\n", argv[0]);
        return 1;
    }

    chdir(BBSHOME);
    attach_SHM();

    if ((unum = passwd_load_user(userid, &usr)) < 1) {
        fprintf(stderr, "no such user: %s\n", userid);
        return 1;
    }
    if (added)
        usr.userlevel |= PERM_SITE_ADMIN;
    else
        usr.userlevel &= ~PERM_ADMIN_ONLY;
    if (passwd_update(unum, &usr) < 0) {
        fprintf(stderr, "cannot update %s\n", usr.userid);
        return 1;
    }
    printf("%s is %s a site admin (on the next login)\n", usr.userid,
           added ? "now" : "no longer");
    return 0;
}
