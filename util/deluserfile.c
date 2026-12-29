/* 自動砍user目錄檔案程式 */

#include "bbs.h"

#define HOLDWRITELOG
#define DELZEROFILE

void del_file(char *userid)
{
    char user_home[PATHLEN];
    struct dirent *de;
    DIR *dirp;

    sethomepath(user_home, userid);

    if (!(dirp = opendir(user_home)))
	return;

    while ((de = readdir(dirp)))
    {
	char *fname = de->d_name;
	if (fname[0] > ' ' && fname[0] != '.')
	{
	    char user_file[PATHLEN];
	    sethomefile(user_file, userid, fname);
	    if (strstr(fname, "writelog"))
#ifdef HOLDWRITELOG
	    {
		char log_filename[PATHLEN];

		sethomefile(log_filename, userid, "writelog");
		bof_actor_t sys = { .name = "[備.忘.錄]" };
		bof_create_private_message_t req = {
		    .recipient = userid, .bbs_file = log_filename,
		    .bbs_title = "訊息記錄", .bbs_creator = "",
		    .bbs_filemode = FILE_READ,
		};
		if (bbs_create_private_message(&sys, &req, NULL) == BOF_OK)
		    unlink(log_filename);
	    }
#else
	    unlink(user_file);
#endif
	    else if (strstr(fname, "chat_"))
		unlink(user_file);
	    else if (strstr(fname, "ve_"))
		unlink(user_file);
	    else if (strstr(fname, ".old"))
		unlink(user_file);
	    else if (strstr(fname, "talk_"))
		unlink(user_file);
	}
    }
    closedir(dirp);
}

void mv_user_home(char *userid)
{
    char user_home[PATHLEN], dst[PATHLEN];

    printf("move user %s to %s\n", userid, DIR_PURGED_HOME);
    sethomepath(user_home, userid);
    purged_path(dst, sizeof(dst), DIR_PURGED_HOME, userid);
    if (dashd(dst)) {
	AUTO_STR(aside, "%s.%lld", dst, (long long)time(NULL));
	Rename(dst, aside);
    }
    if (Rename(user_home, dst) != 0)
	fprintf(stderr, "cannot move %s to %s: %s\n",
		user_home, dst, strerror(errno));
}

int main(void)
{
    struct dirent *de;
    DIR *dirp;
    char *userid, ch;
    int count = 0;
/* visit all users  */

    printf("new version, deleting\n");

    attach_SHM();
    require_person_svc();
    chdir(BBSHOME);

    for (ch = 'A'; ch <= 'z'; ch++)
    {
	if(ch > 'Z' && ch < 'a')
	    continue;
	printf("Cleaning %c\n", ch);
	AUTO_STR(homedir, BBSHOME "/home/%c", ch);
	if (!(dirp = opendir(homedir)))
	{
	    printf("unable to open %s\n", homedir);
	    continue;
	}

	while ((de = readdir(dirp)))
	{
	    userid = de->d_name;

	    /* 預防錯誤 */
	    if (is_validuserid(userid))
	    {
		if (!(count++ % 300))
		    printf(".\n");

		// Not found only means gone while the person SHM is built.
		if (!person_shm_ready()) {
		    fprintf(stderr, "person SHM not ready: aborted\n");
		    exit(1);
		}
		if (!searchuser(userid, NULL)) {
		    int state = PERSON_STATE_NONE;
		    if (person_svc_account_state(0, userid, &state, NULL, NULL) == 0 &&
		        (state == PERSON_STATE_PURGED || state == PERSON_STATE_NONE))
		        mv_user_home(userid);
		} else
		    del_file(userid);
	    }
	}
	closedir(dirp);
    }
    return 0;
}
