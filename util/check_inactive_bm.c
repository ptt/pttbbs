#define _UTIL_C_
#include "bbs.h"
#define OUTFILE  BBSHOME "/etc/inactive_bm"
#define FIREFILE BBSHOME "/etc/removed_bm"
extern boardheader_t *bcache;

#ifndef INACTIVE_BM_LIMIT_DAYS  
#define INACTIVE_BM_LIMIT_DAYS  (90)
#endif

#ifndef INACTIVE_BM_MIN_ALERT_DAYS
#define INACTIVE_BM_MIN_ALERT_DAYS  (8)
#endif

enum {
    ALERT_MIN = 1,
    ALERT_INFO,
    ALERT_WARN,
    ALERT_CRITICAL,
};

boardheader_t allbrd[MAX_BOARD];
typedef struct lostbm {
    char  bmname[IDLEN + 1];
    char *title;
    char *ctitle;
    int lostdays;
} lostbm;
lostbm lostbms[MAX_BOARD];

typedef struct BMarray{
    char bmname[IDLEN + 1];
    int  flag;
}  BMArray;
BMArray bms[MAX_BMs];

int need_alert(int days) {
    // alerts will be sent at:
    // INACTIVE_BM_MIN_ALERT_DAYS(8),
    // INACTIVE_BM_LIMIT_DAYS/2 (45),
    // INACTIVE_BM_LIMIT_DAYS*2/3 (60),
    // INACTIVE_BM_LIMIT_DAYS*5/6 (75),
    // INACTIVE_BM_LIMIT_DAYS
    if (days == INACTIVE_BM_MIN_ALERT_DAYS)
        return ALERT_MIN;
    if (days == INACTIVE_BM_LIMIT_DAYS/2 ||
        days == INACTIVE_BM_LIMIT_DAYS*2/3 ||
        days == INACTIVE_BM_LIMIT_DAYS*5/6)
        return ALERT_INFO;
    if (days >= INACTIVE_BM_LIMIT_DAYS)
        return ALERT_CRITICAL;
    if (days >= INACTIVE_BM_LIMIT_DAYS - 2)
        return ALERT_WARN;
    return 0;
}

int bmlostdays_cmp(const void *va, const void *vb)
{
    lostbm *a=(lostbm *)va, *b=(lostbm *)vb;
    int r;

    if (a->lostdays != b->lostdays)
       return (a->lostdays > b->lostdays) ? -1 : 1;
    // same lost days, let's sort by category -> board -> userid
    r = strcmp(a->ctitle, b->ctitle);
    if (r != 0)
        return r;
    r = strcmp(a->title, b->title);
    if (r != 0)
        return r;
    return strcmp(a->bmname, b->bmname);
}

int main(void)
{
    int bmid, i, j=0;
    FILE *inf, *firef;
    int numboards;

    time4_t now=time(NULL); 
    // BoF works in BBSHOME, as the BBS does.
    if (chdir(BBSHOME) != 0)
	exit(1);
    attach_SHM();
    require_person_svc();
    numboards = num_boards();


    memcpy(allbrd,bcache,numboards*sizeof(boardheader_t));

    /* write out the target file */
    inf   = fopen(OUTFILE, "w+");
    if (inf == NULL) {
	printf("open file error : %s\n", OUTFILE);
	exit(1);
    }

    firef = fopen(FIREFILE, "w+");
    if (firef == NULL) {
	printf("open file error : %s\n", FIREFILE);
	exit(1);
    }

    fprintf(inf, "警告: 板主若超過(不包含) %d天未上站,將予於免職\n",
            INACTIVE_BM_LIMIT_DAYS);
    fprintf(inf,
	    "看板名稱                                           "
	    "    板主        幾天沒來啦\n"
	    "---------------------------------------------------"
	    "--------------------------\n");

    fprintf(firef, "免職板主\n");
    fprintf(firef,
	    "看板名稱                                           "
	    "    板主        幾天沒來啦\n"
	    "---------------------------------------------------"
	    "--------------------------\n"); 


    j = 0;
    for (i = 0; i < numboards; i++) {
	int   index = 0, flag = 0, k;
	userec_t xuser;

	if (allbrd[i].brdname[0] == '\0' ||
		!isalpha(allbrd[i].brdname[0])
	   ) continue;

	for (int m = 0; m < MAX_BMs; m++) {
	    uint32_t person = user_person(&allbrd[i].moderators[m]);
	    int uid = (int)person;
	    if (uid <= 0)
		continue;
	    if (passwd_query(uid, &xuser) != 0)
		continue;

	    const char *mid = xuser.userid[0] ? xuser.userid : getuserid(uid);
	    if (!mid || !mid[0])
		continue;

	    bmid = uid;
	    STRLCPY(bms[index].bmname, mid);
	    bms[index].flag = 0;

	    int diff = time4_diff(now, xuser.lastlogin);
	    if (diff < 0)
		diff = 0;

	    if (need_alert(time4_days_elapsed(now, xuser.lastlogin)) && 
                !(xuser.userlevel & PERM_SYSOPHIDE) &&
                !(xuser.userlevel & PERM_SYSOP))
            {
		strlcpy(lostbms[j].bmname, mid, sizeof(bms[index].bmname));
		lostbms[j].title = allbrd[i].brdname;
		lostbms[j].ctitle = allbrd[i].bclass;
		lostbms[j].lostdays = time4_days_elapsed(now, xuser.lastlogin);

		//超過 INACTIVE_BM_LIMIT_DAYS 天 免職
		if (lostbms[j].lostdays > INACTIVE_BM_LIMIT_DAYS) {
		    xuser.userlevel &= ~PERM_BM;
		    bms[index].flag = 1;
		    flag = 1;
                    // NOTE: 好像不改也無所謂，目前拔 BM 是自動的。
		    bof_bbs_set_perms_t req = {
			.person.bbs_local_user = bof_bbs_local_user(bmid, xuser.firstlogin),
			.clear = PERM_BM, .reason = "check_inactive_bm" };
		    bof_bbs_set_perms(NULL, &req, NULL);
		}
		j++;
	    }
	    index++;
	}

	if (flag == 1) {
            boardheader_t *bp = getbcache(i+1);

            // 確認我們沒搞錯 cache. 如果 cache 炸了就別用了
            if (strcmp(bp->brdname, allbrd[i].brdname) != 0) {
                printf("ERROR: unmatched cache!!! (%s - %s)\n",
                        bp->brdname, allbrd[i].brdname);
                bp = NULL;
                exit(1);
                // sync to latest
                memcpy(&allbrd[i], bp, sizeof(boardheader_t));
            }

	    char old_bm[BOARD_MODERATORS_FORMAT_SIZE];
	    board_format_moderators(bp, old_bm, sizeof(old_bm));

	    // Remove inactive BMs from moderators array
	    int mod_idx = 0;
	    for (int m = 0; m < MAX_BMs; m++) {
		// Entries by person ID have PERSON_TAG (unum < 0).
		if (allbrd[i].moderators[m].unum != 0) {
		    const char *uname = getuserid(user_person(&allbrd[i].moderators[m]));
		    int removed = 0;
		    for (k = 0; k < index; k++) {
			if (bms[k].flag && uname && strcasecmp(uname, bms[k].bmname) == 0) {
			    removed = 1;
			    break;
			}
		    }
		    if (!removed) {
			if (mod_idx != m)
			    allbrd[i].moderators[mod_idx] = allbrd[i].moderators[m];
			mod_idx++;
		    }
		}
	    }
	    for (; mod_idx < MAX_BMs; mod_idx++) {
		memset(&allbrd[i].moderators[mod_idx], 0, sizeof(user_t));
	    }

	    char new_bm[BOARD_MODERATORS_FORMAT_SIZE];
	    board_format_moderators(&allbrd[i], new_bm, sizeof(new_bm));
            printf("board %s: %s -> %s\n",
                    allbrd[i].brdname, old_bm, new_bm);

            // Through BoF: .BRD, the board cache, and the backend.
            bof_edit_community_t ed = {
                .bbs_board_id = i + 1, .bbs_header = &allbrd[i] };
	    if (bof_edit_community(NULL, &ed) != BOF_OK) {
		printf("Update Board Failed: %s\n", allbrd[i].brdname);
	    }
	}
    }
    qsort(lostbms, j, sizeof(lostbm), bmlostdays_cmp);

    // write to etc/inactive_bm
    for (i = 0; i < j; i++) {
	if (lostbms[i].lostdays > INACTIVE_BM_LIMIT_DAYS) {
	    fprintf(firef, "%-*.*s%-*.*s%-*.*s%3d天沒上站\n",
		    IDLEN, IDLEN, lostbms[i].title, BTLEN-10,
		    BTLEN-10, lostbms[i].ctitle, IDLEN,IDLEN,
		    lostbms[i].bmname,lostbms[i].lostdays);
	} else {
	    fprintf(inf, "%-*.*s%-*.*s%-*.*s%3d天沒上站\n",
		    IDLEN, IDLEN, lostbms[i].title, BTLEN-10,
		    BTLEN-10, lostbms[i].ctitle, IDLEN,IDLEN,
		    lostbms[i].bmname,lostbms[i].lostdays);
	}
    }
    fclose(inf);
    fclose(firef);

    //printf("Total %d boards.\n", count);

    //mail to the users
    for (i=0; i<j; i++) {
	char	title[TTLEN + 1];
	int	lostdays;

	lostdays = lostbms[i].lostdays;

        if (need_alert(lostdays) < ALERT_WARN)
            continue;

	if (lostdays <= INACTIVE_BM_LIMIT_DAYS)
	    SNPRINTF(title,
		    ANSI_COLOR(32) "版主通知" ANSI_RESET " %s版版主%s",
		    lostbms[i].title, lostbms[i].bmname);
	else
	    SNPRINTF(title,
		    ANSI_COLOR(32) "版主自動免職通知" ANSI_RESET " %s 版主 %s",
		    lostbms[i].title, lostbms[i].bmname);

	bof_actor_t sys = { .name = "[" BBSMNAME "警察局]" };
	bof_create_private_message_t req = {
	    .recipient = lostbms[i].bmname, .bbs_title = title,
	    .bbs_owner = sys.name, .bbs_creator = "",
	    .bbs_file = lostdays <= INACTIVE_BM_LIMIT_DAYS ? OUTFILE : FIREFILE,
	};
	if (bof_create_private_message(&sys, &req, NULL) != BOF_OK)
	    fprintf(stderr, "cannot mail %s\n", lostbms[i].bmname);
    }
    return 0;
}
