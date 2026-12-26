#include "bbs.h"


char (*list)[IDLEN + 1];    /* the userids of the angels */
int count;
char *mailto = NULL;
char *mailfile = NULL;

void readData();
void sendResult();
void mailUser(char *userid);

int main(int argc, char* argv[]){
    if (!IS_ENABLED(CONFIG_ANGEL))
        return 0;
    if (chdir(BBSHOME) != 0) {
	perror("chdir");
	return 1;
    }
    if (argc < 2) {
	fprintf(stderr, "Usage: %s file [userid]\n", argv[0]);
	exit(1);
    }
    mailfile = argv[1];

    if (argc > 2)
	mailto = argv[2];

    readData();
    if (mailto)
	mailUser(mailto);
    else
	sendResult();

    return 0;
}

void readData(){
    int id, cap = 0, r;
    userec_t user;
    passwd_iter_t *it;

    attach_SHM();
    require_person_svc();

    if (!(it = passwd_iter_open()))
	exit(1);
    count = 0;
    while ((r = passwd_iter_next(it, &id, &user)) > 0) {
	if (!(user.userlevel & PERM_ANGEL))
	    continue;
	if (count == cap) {
	    cap = cap ? cap * 2 : 1024;
	    if (!(list = realloc(list, cap * sizeof(*list))))
		exit(1);
	}
	strlcpy(list[count++], user.userid, sizeof(list[0]));
    }
    passwd_iter_close(it);
    // Not only some of the angels.
    if (r < 0) {
	fprintf(stderr, "accounts: %s\n", person_svc_last_error());
	exit(1);
    }
}

void sendResult(){
    int i;
    for (i = 0; i < count; ++i)
	mailUser(list[i]);
}

void mailUser(char *userid)
{
    int count;
    FILE *fp, *fp2;
    time_t t;
    bof_bbs_mail_t hm;
    char buf[512];

    fp2 = fopen(mailfile, "r");
    if (fp2 == NULL) {
	fprintf(stderr, "Cannot open file %s\n", mailfile);
	return;
    }

    fp = bof_bbs_mail_begin(&hm);
    if (fp == NULL) {
	fprintf(stderr, "Cannot mail to %s\n", userid);
	fclose(fp2);
	return;
    }

    t = time(NULL);
    fprintf(fp, "作者: [小天使系統]\n"
	    "標題: 給小天使的一封信\n"
	    "時間: %s\n",
	    ctime(&t));

    while ((count = fread(buf, 1, sizeof(buf), fp2))) {
	fwrite(buf, 1, count, fp);
    }
    fclose(fp2);
    if (bof_bbs_mail_to(&hm, userid, "[小天使系統]", "給小天使的一封信", 0) < 0) {
	fprintf(stderr, "Cannot mail to %s\n", userid);
	return;
    }
    printf("%s\n", userid);
}
