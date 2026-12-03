/* User lists: friends, rejects, aloha, the special lists, and the visible
 * members and poll voters of boards. One entry a line:
 *
 *	<userid>#<firstlogin> [description]
 *
 * firstlogin tells the account an entry was made for from a later account
 * of the same userid (registered again after it expired), which the entry
 * must not grant anything to. It is attached to the userid, which no older
 * line has (a description is after spaces, and may well start with '#').
 * Lines from before have no firstlogin and are trusted until
 * upgrade/stamp_user_lists stamps or drops them. */
#include "cmbbs.h"
#include <ctype.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

int
userlist_parse(const char *line, char *userid, size_t sz, uint32_t *firstlogin,
               const char **desc)
{
    const char *p = line, *e;
    size_t n;

    *firstlogin = 0;
    userid[0] = '\0';
    while (*p == ' ' || *p == '\t')
        p++;
    for (e = p; *e && *e != '#' && !isspace((unsigned char)*e); e++)
        ;
    n = (size_t)(e - p);
    if (n == 0 || n >= sz)
        return 0;
    memcpy(userid, p, n);
    userid[n] = '\0';

    p = e;
    if (*p == '#') {
        char *end;
        unsigned long v = strtoul(p + 1, &end, 10);
        if (!isdigit((unsigned char)p[1]) ||
            (*end && !isspace((unsigned char)*end)))
            return 0;
        *firstlogin = (uint32_t)v;
        p = end;
    }
    while (*p == ' ' || *p == '\t')
        p++;
    if (desc)
        *desc = p;
    return 1;
}

int
userlist_valid(const char *userid, uint32_t firstlogin)
{
    uint32_t cur;

    if (get_user_firstlogin(userid, &cur) < 1)
        return 0;
    return firstlogin == 0 || firstlogin == cur;
}

void
userlist_format(char *buf, size_t sz, const char *userid, uint32_t firstlogin,
                const char *desc)
{
    size_t n;

    char id[IDLEN + 16];

    if (firstlogin)
        snprintf(id, sizeof(id), "%s#%u", userid, (unsigned)firstlogin);
    else
        snprintf(id, sizeof(id), "%s", userid);
    snprintf(buf, sz, "%-13s %s", id, desc ? desc : "");
    for (n = strlen(buf); n > 0 && isspace((unsigned char)buf[n - 1]); n--)
        buf[n - 1] = '\0';
}

int
userlist_listed(const char *fpath, const char *userid)
{
    char line[STRLEN], id[IDLEN + 1];
    uint32_t fl;
    int found = 0;
    FILE *fp = fopen(fpath, "r");

    if (!fp)
        return 0;
    while (!found && fgets(line, sizeof(line), fp))
        found = userlist_parse(line, id, sizeof(id), &fl, NULL) &&
                strcasecmp(id, userid) == 0;
    fclose(fp);
    return found;
}

int
userlist_has(const char *fpath, const char *userid)
{
    char line[STRLEN], id[IDLEN + 1];
    uint32_t fl;
    int found = 0;
    FILE *fp = fopen(fpath, "r");

    if (!fp)
        return 0;
    while (fgets(line, sizeof(line), fp)) {
        if (userlist_parse(line, id, sizeof(id), &fl, NULL) &&
            strcasecmp(id, userid) == 0) {
            found = userlist_valid(id, fl);
            break;
        }
    }
    fclose(fp);
    return found;
}
