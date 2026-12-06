#include "bbs.h"

int dirselect(const struct dirent *dir)
{
    return strchr("MDSGH", dir->d_name[0]) && dir->d_name[1] == '.';
}

int mysort(const struct dirent **a, const struct dirent **b)
{
    return time4_cmp(get_fhdr_stamp_ts((*a)->d_name),
                     get_fhdr_stamp_ts((*b)->d_name));
}

// With nest.svc (BOF_FILES_ARE_CACHE), the list of a board is the cache of
// nest.svc: made again from nest.svc through BoF (as `nest.ctl sync-dir
// --rebuild` does), not from the files. Returns 1 if path was a board.
static int
rebuild_board(const char *path)
{
    char board[BRDNAME_SIZE];
    bof_actor_t sys = { .name = "system" };
    bof_bbs_rebuild_community_t req = { .community = board };
    bof_error_t err;

    if (!BOF_FILES_ARE_CACHE || !bpath_to_brdname(path, board, sizeof(board)))
        return 0;
    if ((err = bof_bbs_rebuild_community(&sys, &req, NULL)) != BOF_OK)
        fprintf(stderr, "%s: could not rebuild the board from nest.svc: %s\n",
                path, bof_error_name(err));
    else
        printf("%s: rebuilt from nest.svc\n", path);
    return 1;
}

// With mailbox.svc (CONFIG_MAILBOX), the list of a mailbox is its cache and
// the mail files may be gone (prune-files): made again from mailbox.svc.
// Returns 1 if path was a mailbox.
static int
rebuild_mailbox(const char *path)
{
    char userid[IDLEN + 1];
    bof_actor_t sys = { .name = "system" };
    bof_error_t err;

    if (!IS_ENABLED(CONFIG_MAILBOX) ||
        !hpath_to_userid(path, userid, sizeof(userid)))
        return 0;
    if ((err = bof_bbs_rebuild_mailbox(&sys, userid)) != BOF_OK)
        fprintf(stderr, "%s: could not rebuild the mailbox from mailbox.svc: %s\n",
                path, bof_error_name(err));
    else
        printf("%s: rebuilt from mailbox.svc\n", path);
    return 1;
}

int main(int argc, char **argv)
{
    int k;
    
    if(argc < 2) {
	fprintf(stderr, "Usage: %s <path1> [<path2> ...]\n", argv[0]);
	return 1;
    }
    
    for(k = 1; k < argc; k++) {
	int fdir, count, total;
	char *ptr, path[MAXPATHLEN];
	struct dirent **dirlist;
	
	if (rebuild_board(argv[k]) || rebuild_mailbox(argv[k]))
	    continue;
	sprintf(path, "%s/.DIR", argv[k]);
	if((fdir = OpenCreate(path, O_WRONLY | O_TRUNC)) == -1) {
	    perror(path);
	    continue;
	}
	
	if((total = scandir(argv[k], &dirlist, dirselect, mysort)) == -1) {
	    fprintf(stderr, "scandir failed!\n");
	    close(fdir);
	    continue;
	}
	
	ptr = strrchr(path, '.');
	for(count = 0; count < total; count++) {
	    FILE *fp;
	    struct stat st;
	    
	    strlcpy(ptr, dirlist[count]->d_name, sizeof(path) - (ptr - path));
	    if(stat(path, &st) == 0 && st.st_size > 0 &&
	       (fp = fopen(path, "r")) != NULL) {
		char buf[512];
		time4_t filetime;
		fileheader_t fhdr;
		
		memset(&fhdr, 0, sizeof(fhdr));
		/* set file name */
		STRLCPY(fhdr.filename, dirlist[count]->d_name);
		
		/* set file time */
		filetime = get_fhdr_stamp_ts(dirlist[count]->d_name);
		fhdr_set_date(&fhdr, filetime);
		
		/* set file mode */
		fhdr.filemode = FILE_READ;
		
		/* set article owner */
		fgets(buf, sizeof(buf), fp);
		if(strncmp(buf, "作者: ", 6) == 0 ||
		   strncmp(buf, "發信人: ", 8) == 0) {
		    int i, j;
		    
		    for(i = 5; buf[i] != ' '; i++);
		    for(; buf[i] == ' '; i++);
		    for(j = i + 1; buf[j] != ' '; j++);
		    j -= i;
		    if(j > IDLEN + 1)
			j = IDLEN + 1;
		    strncpy(fhdr.owner, buf + i, j);
		    fhdr.owner[IDLEN + 1] = '\0';
		    strtok(fhdr.owner, " .@\t\n\r");
		    if(strtok(NULL, " .@\t\n\r"))
			strcat(fhdr.owner, ".");
		    
		    /* set article title */
		    while(fgets(buf, sizeof(buf), fp))
			if(strncmp(buf, "標題: ", 6) == 0 ||
			   strncmp(buf, "標  題: ", 8) == 0) {
			    for( i = 5 ; buf[i] != ' ' ; ++i )
				;
			    for( ; buf[i] == ' ' ; ++i )
				;
			    strtok(buf + i - 1, "\n");
			    strncpy(fhdr.title, buf + i, TTLEN);
			    fhdr.title[TTLEN] = '\0';
			    for( i = 0 ; fhdr.title[i] != 0 ; ++i )
				if( fhdr.title[i] == '\e' ||
				    fhdr.title[i] == '\b' )
				    fhdr.title[i] = ' ';
			    printf("%s, owner: %s, title: %s\n", path, fhdr.owner, fhdr.title);
			    break;
			}
		} else if(strncmp(buf, "⊙ 歡迎光臨", 11) == 0) {
		    STRLCPY(fhdr.title, "會議記錄");
		} else if(strncmp(buf, "\33[1;33;46m★", 12) == 0||
			  strncmp(buf, "To", 2) == 0) {
		    STRLCPY(fhdr.title, "熱線記錄");
		}
//		if(!fhdr.title[0])
//		    STRLCPY(fhdr.title, dirlist[count]->d_name);
		fclose(fp);
		write(fdir, &fhdr, sizeof(fhdr));
	    }
	}
	close(fdir);
	for(total--; total >= 0; total--)
	    free(dirlist[total]);
	free(dirlist);
    }
    return 0;
}
