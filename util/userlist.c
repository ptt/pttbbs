#include "bbs.h"
#include "cmbbs.h"

extern SHM_t *SHM;

int main(int argc, char **argv) {
    int i, counter;

    attach_SHM();
    require_person_svc();
    require_utmp_shm();

    if(argc == 2) {
	/* list specific id */
	for (i = 0; i < USHM_SIZE; i++)
	{
	    userinfo_t *f = &UTMP->uinfo[i];
	    if(!f->pid)
		continue;
	    if(strcmp(f->userid, argv[1]) != 0)
		continue;
	    printf(
		    "id=%s money=%d\n",
		    f->userid, moneyof(f->person_id));
	}
    } 
    else 
    {
	for(i = counter = 0; i < USHM_SIZE; i++)
	    if(UTMP->uinfo[i].pid) {
		userinfo_t *f;
		
		f = &UTMP->uinfo[i];
		printf(
		    "%4d(%d) p[%d] i[%d] u[%s] n[%s] f[%s] m[%d] t[%lld]\n",
		    ++counter, i, f->chatmsg, f->invisible, f->userid,
		    f->nickname, f->from, f->mode, (long long)time4_to_time(f->lastact));
	    }
	printf("\nTotal: %d(%d)\n", counter, (int)person_shm_count());
    }
    return 0;
}
