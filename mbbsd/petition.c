#include "bbs.h"
#include "pollsvc.h"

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

static void
petition_entry(FILE *fo, int n, const char *userid, const char *reason,
               const char *ip)
{
    fprintf(fo, "%3d.%-15s%-34s 來源:%s\n", n, userid, reason, ip);
}

static void
petition_tail(FILE *fo, int yes, int no)
{
    fprintf(fo, PETITION_DIVIDER "總計" PETITION_DIVIDER "\n");
    fprintf(fo, "支持人數:%-9d反對人數:%-9d\n", yes, no);
    fprintf(fo, "\n--\n" STR_POST_MARK "發信站: " BBSNAME "(" MYHOSTNAME
                ") \n◆ From: 連署文章\n");
}

// Writes to fpath the petition in srcpath with the signatures that poll.svc
// has for petition id, in place of those listed. Returns 0, or -1.
static int
petition_render(const char *srcpath, const char *fpath, int64_t id)
{
    static const char * const heads[2] = {
        PETITION_DIVIDER "支持" PETITION_DIVIDER "\n",
        PETITION_DIVIDER "反對" PETITION_DIVIDER "\n",
    };
    char genbuf[256], userid[IDLEN + 1];
    int count[2] = {0};
    pollsvc_poll_t p;
    FILE *fi, *fo;

    if (pollsvc_results(id, &p) < 0)
        return -1;
    if (p.noptions < 2 || !(fi = fopen(srcpath, "r"))) {
        pollsvc_poll_free(&p);
        return -1;
    }
    if (!(fo = fopen(fpath, "w"))) {
        fclose(fi);
        pollsvc_poll_free(&p);
        return -1;
    }
    while (fgets(genbuf, sizeof(genbuf), fi) && !is_petition_divider(genbuf))
        fputs(genbuf, fo);
    fclose(fi);

    for (int op = 0; op < 2; op++) {
        fputs(heads[op], fo);
        // Comments are in the order of the voters, who may have none.
        for (int i = 0, c = 0; i < p.nlogged; i++) {
            const pollsvc_voter_t *v = &p.logged[i];
            const char *reason = "";
            if (c < p.ncomments && p.comments[c].person == v->person)
                reason = p.comments[c++].text;
            if (v->nchoices < 1 || v->choices[0] != p.options[op].id)
                continue;
            if (v->person > INT32_MAX ||
                person_userid((uint32_t)v->person, userid, sizeof(userid)) != 0)
                STRLCPY(userid, "?");
            petition_entry(fo, ++count[op], userid, reason, v->ip);
        }
    }
    petition_tail(fo, count[0], count[1]);
    pollsvc_poll_free(&p);
    return fclose(fo) == 0 ? 0 : -1;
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
	petition_entry(fo, ++yes, cuser.userid, reason, cuser.lasthost);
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
	petition_entry(fo, ++no, cuser.userid, reason, cuser.lasthost);
    petition_tail(fo, yes, no);

    fclose(fi);
    return fclose(fo) == 0 ? 0 : -1;
}

// Saves the petition with its new signature over the post: listed from
// poll.svc if it is petition poll_id there, else (0) signed in the text by
// the current user. fpath is a scratch file.
static bof_error_t
petition_save(bof_post_ref_t *ref, const char *fpath, int64_t poll_id,
              unsigned long endtime, char op, const char *reason)
{
    char srcpath[PATHLEN];
    // Written from the content as it is now, and saved over it from that
    // version; again if it changed meanwhile (someone else signed).
    bof_error_t err = BOF_ERR_COULDNT_UPDATE_POST;
    fileheader_t updated;
    bof_post_response_t res = { .bbs_header = &updated };

    snprintf(srcpath, sizeof(srcpath), "%s.src", fpath);
    for (int tries = 0; tries < 3 && err == BOF_ERR_COULDNT_UPDATE_POST &&
                        !res.bbs_body_saved; tries++) {
        bof_post_version_t ver;
        if (ref->bbs_index <= 0 ||
            bof_bbs_get_post_body(ref, srcpath, &ver) != BOF_OK ||
            (poll_id > 0 ? petition_render(srcpath, fpath, poll_id) :
             petition_sign(srcpath, fpath, endtime, op, reason)) != 0) {
            unlink(srcpath);
            err = BOF_ERR_UNKNOWN;
            break;
        }
        unlink(srcpath);
        // A signature is not a revision of the petition, nor a change that
        // makes it unread: the record keeps its time.
        bof_actor_t me = mbbsd_user_actor();
        bof_edit_post_t req = {
            .post = *ref, .bbs_body_path = fpath, .bbs_body_version = &ver,
            .bbs_modified = ref->bbs_header->modified, .bbs_no_revision = 1,
        };
        err = bof_edit_post(&me, &req, &res);
    }
    if (err == BOF_OK)
        post_record_changed(ref->bbs_dir, ref->bbs_index, &updated);
    else if (res.bbs_body_saved)
        err = BOF_OK;
    else
        unlink(fpath);
    return err;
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
    char direct[PATHLEN];
    setbfile(direct, currboard, FN_DIR);
    bof_post_ref_t ref = {
        .community = currboard, .bbs_dir = direct,
        .bbs_index = search_dir_by_filename(direct, cur.filename, NULL),
        .bbs_header = &cur,
    };
    bof_post_id_t post_id = 0;
    pollsvc_poll_t pet;
    int in_svc = 0;
    if (bof_bbs_get_post_id(&ref, &post_id) == BOF_OK && post_id > 0) {
        if (pollsvc_get_by_post(post_id, usernum > 0 ? (uint64_t)usernum : 0, &pet) == 0) {
            in_svc = strcmp(pet.kind, "petition") == 0;
            if (!in_svc)
                pollsvc_poll_free(&pet);
        } else if (!pollsvc_last_error_is(POLLSVC_ERR_NOT_FOUND)) {
            // It may be a petition there: signed in the text, it is lost.
            vmsg("連署系統暫時無法使用，請稍後再試。");
            return;
        }
    }
    if (in_svc) {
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
        if (pet.noptions >= 2) {
            int64_t ch = opnion[0] == 'y' ? pet.options[0].id : pet.options[1].id;
            if (pollsvc_vote(pet.b.id, usernum > 0 ? (uint64_t)usernum : 0,
                             &ch, 1, cuser.lasthost, reason) != 0)
                vmsg("連署失敗，請稍後再試。");
            else if (petition_save(&ref, fpath, pet.b.id, 0, 0, NULL) != BOF_OK)
                vmsg("連署已登記，但文章名單尚未更新，下次有人連署時會補上。");
            else
                vmsg("連署完成！");
        }
        pollsvc_poll_free(&pet);
        return;
    }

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
    bof_error_t err = petition_save(&ref, fpath, 0, endtime, opnion[0], reason);
    if (err != BOF_OK)
        vmsg(bof_fail_msg(err == BOF_ERR_COULDNT_UPDATE_POST ?
             "連署失敗：文章剛被修改，請再試一次。" : "連署失敗，請稍後再試。"));
}

int
do_petition(void)
{
    fileheader_t    petitionfile;
    char            topic[100];
    char            title[STRLEN];
    char            genbuf[2048];
    char            fpath[PATHLEN];
    FILE           *fp;
    int             temp, type;

    if (!CheckPostPerm()) {
	vmsg("對不起，您目前無法在此發表文章！");
	return FULLUPDATE;
    }
    if (CheckPetitionRestrictionBoard(currbid, sizeof(genbuf), genbuf))
    {
	vmsgf("未達投票資格限制: %s", genbuf);
	return FULLUPDATE;
    }
    vs_hdr(BBSNAME "連署系統");
    outs("您正在使用" BBSNAME "的連署系統，請小心回答下列問題才能開始連署\n");
    outs("任意提出連署案者，將被列入不受歡迎使用者喔\n\n");
    outs("(1)活動連署 (2)記名公投 ");
    outs("(3)申請新板 (4)廢除舊板 (5)連署板主 \n(6)罷免板主 (7)連署小組長 (8)罷免小組長 (9)申請新群組\n");

    do {
	getdata(6, 0, "請輸入連署類別 [0:取消]：", topic, 3, DOECHO);
	temp = atoi(topic);
    } while (temp < 0 || temp > 9);
    type = temp;
    switch (temp) {
    case 0:
         return FULLUPDATE;
    case 1:
	if (!getdata(7, 0, "請輸入活動主題：", topic, 30, DOECHO))
	    return FULLUPDATE;
	SNPRINTF(title, "%s %s", "[活動連署]", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n", "活動連署", "活動主題: ", topic);
	strcat(genbuf, "\n活動內容: \n");
	break;
    case 2:
	if (!getdata(7, 0, "請輸入公投主題：", topic, 30, DOECHO))
	    return FULLUPDATE;
	SNPRINTF(title, "%s %s", "[記名公投]", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n", "記名公投", "公投主題: ", topic);
	strcat(genbuf, "\n公投原因: \n");
	break;
    case 3:
	do {
	    if (!getdata(7, 0, "請輸入看板英文名稱：", topic, IDLEN + 1, DOECHO))
		return FULLUPDATE;
	    else if (!is_valid_brdname(topic))
		vmsg("不是正確的看板名稱");
	    else if (getbnum(topic) > 0)
		vmsg("本名稱已經存在");
	    else if (getbnum_by_community_name(topic) > 0)
		vmsg("與現有看板名稱衝突 (不分大小寫, - 視同 _)");
	    else
		break;
	} while (temp > 0);
	SNPRINTF(title, "[申請新板] %s", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n%s", "申請新板", "英文名稱: ", topic, "中文名稱: ");

	if (!getdata(8, 0, "請輸入看板中文名稱：", topic, BTLEN + 1, DOECHO))
	    return FULLUPDATE;
	strcat(genbuf, topic);
	strcat(genbuf, "\n看板類別: ");
	if (!getdata(9, 0, "請輸入看板類別：", topic, 20, DOECHO))
	    return FULLUPDATE;
	strcat(genbuf, topic);
	strcat(genbuf, "\n板主名單: ");
	getdata(10, 0, "請輸入板主名單：", topic, IDLEN * 3 + 3, DOECHO);
	strcat(genbuf, topic);
	strcat(genbuf, "\n申請原因: \n");
	break;
    case 4:
        move(1,0); clrtobot();
        generalnamecomplete("請輸入看板英文名稱：",
                            topic, IDLEN+1,
                            SHM->Bnumber,
                            &completeboard_compar,
                            &completeboard_permission,
                            &completeboard_getname);
	if (!getbnum(topic))
	{
	    vmsg("無此看版。");
	    return FULLUPDATE;
	}
	SNPRINTF(title, "[廢除舊板] %s", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n", "廢除舊板", "英文名稱: ", topic);
	strcat(genbuf, "\n廢除原因: \n");
	break;
    case 5:
        move(1,0); clrtobot();
        generalnamecomplete("請輸入看板英文名稱：",
                            topic, IDLEN+1,
                            SHM->Bnumber,
                            &completeboard_compar,
                            &completeboard_permission,
                            &completeboard_getname);
	if (!getbnum(topic))
	{
	    vmsg("無此看版。");
	    return FULLUPDATE;
	}
	SNPRINTF(title, "[連署板主] %s", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n%s%s", "連署板主", "英文名稱: ", topic, "申請 ID : ", cuser.userid);
	strcat(genbuf, "\n申請政見: \n");
	break;
    case 6:
        move(1,0); clrtobot();
        generalnamecomplete("請輸入看板英文名稱：",
                            topic, IDLEN+1,
                            SHM->Bnumber,
                            &completeboard_compar,
                            &completeboard_permission,
                            &completeboard_getname);
	if (!getbnum(topic))
	{
	    vmsg("無此看版。");
	    return FULLUPDATE;
	}
	SNPRINTF(title, "[罷免板主] %s", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n%s", "罷免板主", "英文名稱: ",
		 topic, "板主 ID : ");
        temp=getbnum(topic);
	assert(0<=temp-1 && temp-1<MAX_BOARD);
	for (int is_bm = 0; !is_bm;) {
	    if (!getdata(7, 0, "請輸入板主ID：", topic, IDLEN + 1, DOECHO))
		return FULLUPDATE;
            int unum = searchuser(topic, NULL);
            const boardheader_t *bp = &bcache[temp - 1];
            for (int m = 0; m < MAX_BMs; m++) {
                if (unum > 0 && user_person(&bp->moderators[m]) == (uint32_t)unum) {
                    is_bm = 1;
                    break;
                }
            }
            if (!is_bm)
                vmsg("此 ID 不是該看板的板主");
        }
	strcat(genbuf, topic);
	strcat(genbuf, "\n罷免原因: \n");
	break;
    case 7:
	if (!getdata(7, 0, "請輸入小組中英文名稱：", topic, 30, DOECHO))
	    return FULLUPDATE;
	SNPRINTF(title, "[連署小組長] %s", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n%s%s", "連署小組長", "小組名稱: ",
		 topic, "申請 ID : ", cuser.userid);
	strcat(genbuf, "\n申請政見: \n");
	break;
    case 8:
	if (!getdata(7, 0, "請輸入小組中英文名稱：", topic, 30, DOECHO))
	    return FULLUPDATE;
	SNPRINTF(title, "[罷免小組長] %s", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n%s",
		 "罷免小組長", "小組名稱: ", topic, "小組長 ID : ");
	if (!getdata(8, 0, "請輸入小組長ID：", topic, IDLEN + 1, DOECHO))
	    return FULLUPDATE;
	strcat(genbuf, topic);
	strcat(genbuf, "\n罷免原因: \n");
	break;
    case 9:
	if (!getdata(7, 0, "請輸入群組中英文名稱：", topic, 30, DOECHO))
	    return FULLUPDATE;
	SNPRINTF(title, "[申請新群組] %s", topic);
	SNPRINTF(genbuf, "%s\n\n%s%s\n%s%s",
		 "申請群組", "群組名稱: ", topic, "申請 ID : ", cuser.userid);
	strcat(genbuf, "\n申請政見: \n");
	break;
    default:
	return FULLUPDATE;
    }
    move(11, 0); clrtobot();
    outs("請輸入簡介或政見(至多五行)，要清楚填寫");
    for (temp = 12; temp < 17; temp++) {
	    if (!getdata(temp, 0, "：", topic, 60, DOECHO))
		break;
	    // do_petition_reply treats lines starting with PETITION_DIVIDER as
	    // section dividers; indent such lines so they stay plain text.
	    if (is_petition_divider(topic))
		strcat(genbuf, " ");
	    strcat(genbuf, topic);
	    strcat(genbuf, "\n");
	}
    if (temp == 12) {
	vmsg("未填寫簡介，取消連署");
	return FULLUPDATE;
    }
    // Petitions are public and abusing them is punished.
    getdata(b_lines - 1, 0, "確定要發起此連署嗎？(y/N) [N] ", topic, 3, LCECHO);
    if (topic[0] != 'y') {
	vmsg("取消連署");
	return FULLUPDATE;
    }
    strcat(genbuf, "連署結束時間: ");
    time4_t end4 = time4_add(now, 14 * DAY_SECONDS);
    SNPRINTF(topic, "(%u)", (uint32_t)end4);
    strcat(genbuf, topic);
    strcat(genbuf, Cdate4(&end4));
    strcat(genbuf, "\n\n");
    strcat(genbuf, PETITION_DIVIDER "支持" PETITION_DIVIDER "\n");
    strcat(genbuf, PETITION_DIVIDER "反對" PETITION_DIVIDER "\n");
    // Written aside, created through bof.
    post_draft_path(fpath, sizeof(fpath));
    memset(&petitionfile, 0, sizeof(petitionfile));

    if (!(fp = fopen(fpath, "w"))) {
	vmsg("開檔失敗，請稍候重來一次");
	return FULLUPDATE;
    }
    fprintf(fp, "%s%s %s%s\n%s%s\n%s%s\n", "作者: ", cuser.userid,
	    "看板: ", currboard,
	    "標題: ", title,
	    "時間: ", ctime4(&now));
    fprintf(fp, ANSI_COLOR(1;33) "若想加入連署請按 y 回應" ANSI_RESET "\n\n");
    fprintf(fp, "%s\n", genbuf);
    fclose(fp);
    STRLCPY(petitionfile.owner, cuser.userid);
    STRLCPY(petitionfile.title, title);
    petitionfile.filemode |= FILE_PETITION;
    if (PostAddRecord(currboard, &petitionfile, fpath) == -1) {
        unlink(fpath);
        vmsg(bof_fail_msg("開檔失敗，請稍候重來一次"));
        return FULLUPDATE;
    }
    unlink(fpath);
    setbtotal(currbid);
    {
        char direct[PATHLEN];
        setbfile(direct, currboard, FN_DIR);
        bof_post_ref_t ref = {
            .community = currboard, .bbs_dir = direct,
            .bbs_index = search_dir_by_filename(direct, petitionfile.filename, NULL),
            .bbs_header = &petitionfile,
        };
        bof_post_id_t pid = 0;
        if (ref.bbs_index > 0 && bof_bbs_get_post_id(&ref, &pid) == BOF_OK && pid > 0) {
            const boardheader_t *bh = getbcache(currbid);
            const char *opts[2] = { "支持", "反對" };
            const char *ptypes[10] = {
                "", "activity", "referendum", "new_board", "remove_board",
                "add_bm", "remove_bm", "add_group_lead", "remove_group_lead", "new_group"
            };
            pollsvc_new_t np = {
                .board = currboard,
                .title = title,
                .body = genbuf,
                .body_len = strlen(genbuf),
                .close_at = (int64_t)time4_to_time(end4),
                .max_choices = 1,
                .min_login_days = bh ? (int)bh->petition_limit_logins * 10 : 0,
                .has_max_badpost = 1,
                .max_badpost = (bh && bh->petition_limit_badpost) ? (255 - (int)bh->petition_limit_badpost) : -1,
                .post_id = pid,
                .kind = "petition",
                .petition_type = ptypes[type],
                .log_voter = 1, .log_ip = 1, .log_time = 1, .log_choice = 1,
                .noptions = 2,
                .options = opts,
            };
            pollsvc_create(currbid, usernum > 0 ? (uint64_t)usernum : 0, &np, NULL);
        }
    }
    do_petition_reply(&petitionfile);
    return FULLUPDATE;
}
