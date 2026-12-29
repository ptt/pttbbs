#include "bbs.h"
#include "bof_svc.h"
#include "poll_svc.h"

#define PETITION_BOARD "NewBoard"

// Petition files are split into sections by lines that start with this.
#define PETITION_DIVIDER "----------"

char *CheckPetitionRestrictionBoard(int bid, size_t sz_msg, char *msg)
{
    boardheader_t *bh = getbcache(bid);
    if (CBRD_IS_BM() || HasUserPerm(PERM_SYSOP))
	return NULL;

    return get_restriction_reason(
        cuser.numlogindays, cuser.badpost,
        bh->petition_limit_logins,
        bh->petition_limit_badpost,
        sz_msg, msg);
}

static int
is_petition_divider(const char *line)
{
    return strncmp(line, PETITION_DIVIDER, strlen(PETITION_DIVIDER)) == 0;
}

static char *
find_petition_entry_userid(char *s) {
    // format: [SPACE*]NUM.USERID REASON 來源:IP
    while (*s == ' ')
        s++;
    while (isascii(*s) && isdigit(*s))
        s++;
    if (*s == '.')
        return s + 1;
    else
        return NULL;
}

// Writes to fpath the petition in srcpath signed by the current user: for
// (op 'y') or against ('n') it, for reason. Returns 0, or -1.
static int
petition_sign(const char *srcpath, const char *fpath, unsigned long endtime,
              char op, const char *reason)
{
    char genbuf[256], *uid;
    FILE *fi, *fo;
    int yes, no, len;

    if (!(fi = fopen(srcpath, "r")))
        return -1;
    if (!(fo = fopen(fpath, "w"))) {
        fclose(fi);
        return -1;
    }

    while (fgets(genbuf, sizeof(genbuf), fi)) {
        if (is_petition_divider(genbuf))
	    break;
	fputs(genbuf, fo);
    }
    if (!endtime) {
	time4_t end4 = time4_add(now, 14 * DAY_SECONDS);
	fprintf(fo, "連署結束時間: (%u)%s\n\n", (uint32_t)end4, Cdate4(&end4));
    }
    fputs(genbuf, fo);
    len = strlen(cuser.userid);
    for(yes=0; fgets(genbuf, sizeof(genbuf), fi);) {
	if (is_petition_divider(genbuf))
	    break;
	if (strlen(genbuf)<30)
            continue;
        uid = find_petition_entry_userid(genbuf);
        if (!uid || (uid[len] == ' ' && strncasecmp(uid, cuser.userid, len) == 0))
            continue;
	fprintf(fo, "%3d.%s", ++yes, uid);
      }
    if (op == 'y')
	fprintf(fo, "%3d.%-15s%-34s 來源:%s\n", ++yes, cuser.userid, reason, cuser.lasthost);
    fputs(genbuf, fo);

    for(no=0; fgets(genbuf, sizeof(genbuf), fi);) {
	if (is_petition_divider(genbuf))
	    break;
	if (strlen(genbuf)<30)
            continue;
        uid = find_petition_entry_userid(genbuf);
        if (!uid || (uid[len] == ' ' && strncasecmp(uid, cuser.userid, len) == 0))
            continue;
	fprintf(fo, "%3d.%s", ++no, uid);
    }
    if (op == 'n')
	fprintf(fo, "%3d.%-15s%-34s 來源:%s\n", ++no, cuser.userid, reason, cuser.lasthost);
    fprintf(fo, PETITION_DIVIDER "總計" PETITION_DIVIDER "\n");
    fprintf(fo, "支持人數:%-9d反對人數:%-9d\n", yes, no);
    fprintf(fo, "\n--\n" STR_POST_MARK "發信站: " BBSNAME "(" MYHOSTNAME
                ") \n◆ From: 連署文章\n");

    fclose(fi);
    return fclose(fo) == 0 ? 0 : -1;
}

static void
petition_failed(const char *what)
{
    if (strcmp(bofsvc_last_error(), BOFSVC_ERR_UNAVAILABLE) == 0 ||
        strcmp(bofsvc_last_error(), "bbs_poll_unavailable") == 0)
        vmsg("連署服務暫時無法使用，請稍後再試。");
    else if (strcmp(bofsvc_last_error(), "poll_closed") == 0)
        vmsg("連署時間已過");
    else if (*bofsvc_last_message())
        vmsgf("%s: %s", what, bofsvc_last_message());
    else
        vmsgf("%s (%s)", what, bofsvc_last_error());
}

void
do_petition_reply(const fileheader_t * fhdr)
{
    char            genbuf[256];
    char            reason[36]="";
    char            fpath[PATHLEN];
    char            oldfpath[PATHLEN];
    char            opnion[10];
    char           *ptr, *uid;
    FILE           *fi;
    int             yes=0;
    unsigned long   endtime=0;


    clear();
    if (!CheckPostPerm()||HasUserPerm(PERM_NOCITIZEN)) {
	vmsg("對不起，您目前無法在此發表文章！");
	return;
    }

    if (currmode & MODE_SELECT) {
	vmsg("請先退出搜尋模式後再進行連署。");
	return;
    }

    if (CheckPetitionRestrictionBoard(currbid, sizeof(genbuf), genbuf))
    {
	vmsgf("未達投票資格限制: %s", genbuf);
	return;
    }
    // The signed petition is written aside, and saved through bof.
    scratch_path(fpath, sizeof(fpath), "petition");

    // The petition in bof, read and signed through it.
    fileheader_t cur = *fhdr;
    char direct[PATHLEN], srcpath[PATHLEN];
    setbfile(direct, currboard, FN_DIR);
    bof_post_ref_t ref = {
        .community = currboard, .bbs_dir = direct,
        .bbs_index = search_dir_by_filename(direct, cur.filename, NULL),
        .bbs_header = BOF_POST(&cur),
    };
    bof_post_id_t post_id = 0;
    pollsvc_poll_t pet;
    int in_svc = -1;
    if (bof_bbs_get_post_id(&ref, &post_id) == BOF_OK && post_id > 0) {
        in_svc = pollsvc_get_by_post(post_id,
                                     usernum > 0 ? (uint64_t)usernum : 0, &pet);
        // It may be a petition there: signed in the text, it is lost.
        if (in_svc < 0 && !pollsvc_last_error_is(POLLSVC_ERR_NOT_FOUND)) {
            vmsg("連署服務暫時無法使用，請稍後再試。");
            return;
        }
        if (in_svc == 0 && strcmp(pet.kind, "petition") != 0) {
            pollsvc_poll_free(&pet);
            in_svc = -1;
        }
    }
    if (in_svc == 0) {
        if (pet.closed_status || pet.b.close_at <= (int64_t)time(NULL)) {
            pollsvc_poll_free(&pet);
            vmsg("連署時間已過");
            return;
        }
        int sup = pet.noptions >= 1 ? pet.options[0].votes : 0;
        int opp = pet.noptions >= 2 ? pet.options[1].votes : 0;
        prints("目前連署：支持 %d 人 / 反對 %d 人\n", sup, opp);
        if (pet.b.voted) {
            getdata(17, 0, "您已經連署過本篇了，要修改您之前的連署嗎？(Y/N) [N]", opnion, 3, LCECHO);
            if (*opnion != 'y') {
                pollsvc_poll_free(&pet);
                return;
            }
        }
        move(16, 0); clrtobot();
        do {
            if (!getdata(19, 0, "請問您 (Y)支持 (N)反對 這個議題：", opnion, 3, LCECHO)) {
                pollsvc_poll_free(&pet);
                return;
            }
        } while (opnion[0] != 'y' && opnion[0] != 'n');
        if (!getdata(20, 0, TEMPFORMAT(STRLEN, "請問您與這個議題的關係或%s理由為何：",
                     opnion[0] == 'y' ? "支持" : "反對"), reason, 35, DOECHO)) {
            pollsvc_poll_free(&pet);
            return;
        }
        int listed = 0;
        if (bofsvc_sign_petition(cuser.userid, fromhost, post_id,
                                 opnion[0] == 'y', reason, &listed) != 0)
            petition_failed("連署失敗");
        else if (!listed)
            vmsg("連署已登記，但文章名單尚未更新，下次有人連署時會補上。");
        else
            vmsg("連署完成！");
        pollsvc_poll_free(&pet);
        return;
    }

    snprintf(srcpath, sizeof(srcpath), "%s.src", fpath);

    if (bof_bbs_get_post_file(&ref, oldfpath, sizeof(oldfpath)) != BOF_OK ||
        !(fi = fopen(oldfpath, "r"))) {
        vmsg("此檔已損毀，無法連署。");
        return;
    }

    while (fgets(genbuf, sizeof(genbuf), fi)) {
	char *space;

        if (yes>=0)
           {
            if (is_petition_divider(genbuf))
               {yes=-1; continue;}
            else
                yes++;
           }
        // The petition, above the prompts from line 16.
        if (yes>3) {
            int y = vgety();
            if (y < 15)
                outs(genbuf);
            else if (y == 15) {
                outs("...\n");
            }
        }

	if (!strncmp(genbuf, "連署結束時間", 12)) {
	    ptr = strchr(genbuf, '(');
	    // Petition reason lines are author-controlled; a line that starts
	    // with the end-time prefix but has no '(' must be skipped, not
	    // asserted on (abort) or sscanf'd through a NULL pointer.
	    if (!ptr) continue;
	    sscanf(ptr + 1, "%lu", &endtime);
	    // older posts have it with %d: keep the low 32 bits
	    if (time4_lt(time_to_time4(endtime), now)) {
		vmsg("連署時間已過");
		fclose(fi);
		return;
	    }
	}
        if(yes>=0) continue;

        uid = find_petition_entry_userid(genbuf);
        if (!uid)
            continue;

	space = strpbrk(uid, " \n");
	if(space) *space='\0';
	if (!strncasecmp(uid, cuser.userid, IDLEN)) {
	    move(16, 0); clrtobot();
	    getdata(17, 0, "您已經連署過本篇了，要修改您之前的連署嗎？(Y/N) [N]", opnion, 3, LCECHO);
            if (*opnion == 'y')
                break;
            fclose(fi);
            return;
	}
    }
    fclose(fi);
    move(16, 0); clrtobot();
    do {
	if (!getdata(19, 0, "請問您 (Y)支持 (N)反對 這個議題：", opnion, 3, LCECHO)) {
	    return;
	}
    } while (opnion[0] != 'y' && opnion[0] != 'n');
    if (!getdata(20, 0, TEMPFORMAT(STRLEN, "請問您與這個議題的關係或%s理由為何：",
		 opnion[0] == 'y' ? "支持" : "反對"), reason, 35, DOECHO)) {
	return;
    }
    // Signed from the content as it is now, and saved over it from that
    // version; again if it changed meanwhile (someone else signed).
    bof_error_t err = BOF_ERR_COULDNT_UPDATE_POST;
    bof_post_t updated;
    bof_post_response_t res = { .bbs_header = &updated };
    for (int tries = 0; tries < 3 && err == BOF_ERR_COULDNT_UPDATE_POST &&
                        !res.bbs_body_saved; tries++) {
        bof_post_version_t ver;
        if (ref.bbs_index <= 0 ||
            bof_bbs_get_post_body(&ref, srcpath, &ver) != BOF_OK ||
            petition_sign(srcpath, fpath, endtime, opnion[0], reason) != 0) {
            unlink(srcpath);
            err = BOF_ERR_UNKNOWN;
            break;
        }
        unlink(srcpath);
        // A signature is not a revision of the petition, nor a change that
        // makes it unread: the record keeps its time.
        bof_actor_t me = mbbsd_user_actor();
        bof_edit_post_t req = {
            .post = ref, .bbs_body_path = fpath, .bbs_body_version = &ver,
            .bbs_modified = time4_to_time(cur.modified), .bbs_no_revision = 1,
        };
        err = bbs_edit_post(&me, &req, &res);
    }
    if (err == BOF_OK) {
        bof_post_export(&cur, &updated);
        post_record_changed(direct, ref.bbs_index, &cur);
    } else if (!res.bbs_body_saved) {
        unlink(fpath);
        vmsg(bof_fail_msg(err == BOF_ERR_COULDNT_UPDATE_POST ?
             "連署失敗：文章剛被修改，請再試一次。" : "連署失敗，請稍後再試。"));
    }
}

// Asks for a board there is, with completion; 0 if none was given.
static int
ask_petition_board(char *board, size_t sz)
{
    move(1,0); clrtobot();
    generalnamecomplete("請輸入看板英文名稱：",
                        board, sz,
                        SHM->Bnumber,
                        &completeboard_compar,
                        &completeboard_permission,
                        &completeboard_getname);
    if (getbnum(board))
        return 1;
    vmsg("無此看版。");
    return 0;
}

static int
is_moderator_of(const char *board, const char *userid)
{
    int unum = searchuser(userid, NULL), bid = getbnum(board);
    if (unum <= 0 || bid <= 0)
        return 0;
    const boardheader_t *bp = getbcache(bid);
    for (int m = 0; m < MAX_BMs; m++)
        if (user_person(&bp->moderators[m]) == (uint32_t)unum)
            return 1;
    return 0;
}

// The form of a petition; bof.svc posts it and opens its signing.
int
do_petition(void)
{
    static const char * const types[] = {
        NULL, "activity", "referendum", "new_board", "remove_board",
        "add_bm", "remove_bm", "add_group_lead", "remove_group_lead",
        "new_group"
    };
    char            topic[31] = "", board[IDLEN + 1] = "";
    char            btitle[BTLEN + 1] = "", bclass[20] = "";
    char            mods[IDLEN * 3 + 3] = "", target[IDLEN + 1] = "";
    char            line[60], desc[5 * (sizeof(line) + 1) + 1] = "";
    char            buf[STRLEN];
    char            file[FNLEN + 1], direct[PATHLEN];
    fileheader_t    fhdr;
    int             type, row;
    const char     *ask = NULL;

    if (!CheckPostPerm()) {
	vmsg("對不起，您目前無法在此發表文章！");
	return FULLUPDATE;
    }
    if (CheckPetitionRestrictionBoard(currbid, sizeof(buf), buf))
    {
	vmsgf("未達投票資格限制: %s", buf);
	return FULLUPDATE;
    }
    vs_hdr(BBSNAME "連署系統");
    outs("您正在使用" BBSNAME "的連署系統，請小心回答下列問題才能開始連署\n");
    outs("任意提出連署案者，將被列入不受歡迎使用者喔\n\n");
    outs("(1)活動連署 (2)記名公投 ");
    outs("(3)申請新板 (4)廢除舊板 (5)連署板主 \n(6)罷免板主 (7)連署小組長 (8)罷免小組長 (9)申請新群組\n");

    do {
	getdata(6, 0, "請輸入連署類別 [0:取消]：", buf, 3, DOECHO);
	type = atoi(buf);
    } while (type < 0 || type > 9);
    switch (type) {
    case 0:
	return FULLUPDATE;
    case 1:
	ask = "請輸入活動主題：";
	break;
    case 2:
	ask = "請輸入公投主題：";
	break;
    case 3:
	for (;;) {
	    if (!getdata(7, 0, "請輸入看板英文名稱：", board, sizeof(board), DOECHO))
		return FULLUPDATE;
	    else if (!is_valid_brdname(board))
		vmsg("不是正確的看板名稱");
	    else if (getbnum(board) > 0)
		vmsg("本名稱已經存在");
	    else if (getbnum_by_community_name(board) > 0)
		vmsg("與現有看板名稱衝突 (不分大小寫, - 視同 _)");
	    else
		break;
	}
	if (!getdata(8, 0, "請輸入看板中文名稱：", btitle, sizeof(btitle), DOECHO) ||
	    !getdata(9, 0, "請輸入看板類別：", bclass, sizeof(bclass), DOECHO))
	    return FULLUPDATE;
	getdata(10, 0, "請輸入板主名單：", mods, sizeof(mods), DOECHO);
	break;
    case 4:
    case 5:
	if (!ask_petition_board(board, sizeof(board)))
	    return FULLUPDATE;
	break;
    case 6:
	if (!ask_petition_board(board, sizeof(board)))
	    return FULLUPDATE;
	for (;;) {
	    if (!getdata(7, 0, "請輸入板主ID：", target, sizeof(target), DOECHO))
		return FULLUPDATE;
	    if (is_moderator_of(board, target))
		break;
	    vmsg("此 ID 不是該看板的板主");
	}
	break;
    case 7:
    case 8:
	ask = "請輸入小組中英文名稱：";
	break;
    case 9:
	ask = "請輸入群組中英文名稱：";
	break;
    }
    if (ask && !getdata(7, 0, ask, topic, 30, DOECHO))
	return FULLUPDATE;
    if (type == 8 &&
	!getdata(8, 0, "請輸入小組長ID：", target, sizeof(target), DOECHO))
	return FULLUPDATE;

    move(11, 0); clrtobot();
    outs("請輸入簡介或政見(至多五行)，要清楚填寫");
    for (row = 12; row < 17; row++) {
	if (!getdata(row, 0, "：", line, sizeof(line), DOECHO))
	    break;
	strlcat(desc, line, sizeof(desc));
	strlcat(desc, "\n", sizeof(desc));
    }
    if (row == 12) {
	vmsg("未填寫簡介，取消連署");
	return FULLUPDATE;
    }
    // Petitions are public and abusing them is punished.
    getdata(b_lines - 1, 0, "確定要發起此連署嗎？(y/N) [N] ", buf, 3, LCECHO);
    if (buf[0] != 'y') {
	vmsg("取消連署");
	return FULLUPDATE;
    }

    bofsvc_petition_t pet = {
        .community = currboard, .type = types[type],
        .topic = topic, .board_name = board,
        .board_title = btitle, .board_class = bclass, .moderators = mods,
        .target_user = target, .description = desc,
    };
    if (bofsvc_create_petition(cuser.userid, fromhost, &pet,
                               file, sizeof(file)) < 0) {
        petition_failed("無法發起連署");
        return FULLUPDATE;
    }
    setbtotal(currbid);
    setbfile(direct, currboard, FN_DIR);
    if (search_dir_by_filename(direct, file, &fhdr) > 0)
        do_petition_reply(&fhdr);
    return FULLUPDATE;
}
