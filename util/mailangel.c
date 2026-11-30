#include "bbs.h"


int total[MAX_USERS + 1];
int *list;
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
    int i, j;
    userec_t user;
    FILE* fp;

    attach_SHM();

    fp = fopen(FN_PASSWD, "rb");
    j = count = 0;
    while (fread(&user, sizeof(userec_t), 1, fp) == 1) {
	++j; /* j == uid */
	if (user.userlevel & PERM_ANGEL) {
	    ++count;
	    ++total[j]; /* make all angel have total > 0 */
	} else { /* don't have PERM_ANGEL */
	    total[j] = INT_MIN;
	}
    }
    fclose(fp);

    list = (int *) malloc(count * sizeof(int));
    j = 0;
    for (i = 1; i <= MAX_USERS; ++i)
	if (total[i] > 0) {
	    list[j] = i;
	    ++j;
	}
}

void sendResult(){
    int i;
    for (i = 0; i < count; ++i) {
	mailUser(SHM->userid[list[i] - 1]);
//	printf("%s\n", SHM->userid[list[i] - 1]);
    }
}

void mailUser(char *userid)
{
    int count;
    FILE *fp, *fp2;
    time4_t t;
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
    fprintf(fp, "作者: 小天使系統\n"
	    "標題: 給小天使的一封信\n"
	    "時間: %s\n",
	    ctime4(&t));

    while ((count = fread(buf, 1, sizeof(buf), fp2))) {
	fwrite(buf, 1, count, fp);
    }
    fclose(fp2);
    if (bof_bbs_mail_to(&hm, userid, "小天使系統", "給小天使的一封信", 0) < 0) {
	fprintf(stderr, "Cannot mail to %s\n", userid);
	return;
    }
    printf("%s\n", userid);
}
