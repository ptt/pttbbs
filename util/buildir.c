/*
 * buildir: makes the .DIR of a directory from the posts in it (owner and
 * title from their headers, sorted by time).
 *
 *   buildir [-v] [-p prefixes] <dir>...
 *	makes <dir>/.DIR again; boards with nest.svc and mailboxes with
 *	mailbox.svc are made again from the service instead.
 *   buildir [-v] [-p prefixes] [-i index.DIR]... [-t epoch] -o out.DIR <dir>
 *	writes the posts of <dir> that no index.DIR lists (e.g. to restore
 *	from a backup with mergedir2); refuses an out.DIR in a board with
 *	nest.svc.
 */
#include "bbs.h"

#define DEFAULT_POST_PREFIXES "MDSGH"

static int verbose = 0;
static const char *accept_prefixes = DEFAULT_POST_PREFIXES;

#define DETECT_OK (0)
#define DETECT_FAILED (-1)

static int detect_header(fileheader_t *fhdr, const char *path)
{
    const char *filename = strrchr(path, '/');
    if (filename == NULL)
	filename = path;
    else
	++filename;

    struct stat st;
    if (stat(path, &st) != 0 || st.st_size == 0)
	return DETECT_FAILED;

    FILE *fp = fopen(path, "r");
    if (fp == NULL)
	return DETECT_FAILED;

    memset(fhdr, 0, sizeof(*fhdr));
    /* set file name */
    strcpy(fhdr->filename, filename);

    /* set file time */
    time4_t filetime = get_fhdr_stamp_ts(filename);
    fhdr_set_date(fhdr, filetime);

    /* set file mode */
    fhdr->filemode = FILE_READ;

    /* set article owner */
    char buf[512];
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
	strncpy(fhdr->owner, buf + i, j);
	fhdr->owner[IDLEN + 1] = '\0';
	strtok(fhdr->owner, " .@\t\n\r");
	if(strtok(NULL, " .@\t\n\r"))
	    strcat(fhdr->owner, ".");

	/* set article title */
	while(fgets(buf, sizeof(buf), fp))
	    if(strncmp(buf, "標題: ", 6) == 0 ||
		    strncmp(buf, "標  題: ", 8) == 0) {
		for( i = 5 ; buf[i] != ' ' ; ++i )
		    ;
		for( ; buf[i] == ' ' ; ++i )
		    ;
		strtok(buf + i - 1, "\n");
		strncpy(fhdr->title, buf + i, TTLEN);
		fhdr->title[TTLEN] = '\0';
		for( i = 0 ; fhdr->title[i] != 0 ; ++i )
		    if( fhdr->title[i] == '\e' ||
			    fhdr->title[i] == '\b' )
			fhdr->title[i] = ' ';
		if (verbose)
		    fprintf(stderr, "%s, owner: %s, title: %s\n",
			    path, fhdr->owner, fhdr->title);
		break;
	    }
    } else if(strncmp(buf, "⊙ 歡迎光臨", 11) == 0) {
	strcpy(fhdr->title, "會議記錄");
    } else if(strncmp(buf, "\33[1;33;46m★", 12) == 0||
	    strncmp(buf, "To", 2) == 0) {
	strcpy(fhdr->title, "訊息記錄");
    }
    if(!fhdr->title[0])
	strcpy(fhdr->title, "無標題");
    fclose(fp);
    return DETECT_OK;
}

static int dirselect(const struct dirent *dir)
{
    return strchr(accept_prefixes, dir->d_name[0]) && dir->d_name[1] == '.';
}

static int mysort(const struct dirent **a, const struct dirent **b)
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

// The file names already in the .DIR files given (-i), sorted.
static char (*indexed)[FNSIZE];
static size_t nr_index, cap_index;

static int cmp_name(const void *a, const void *b)
{
    return strncmp((const char *)a, (const char *)b, FNSIZE);
}

static int insert_filenames(const char *dirpath)
{
    int fd = open(dirpath, O_RDONLY);
    if (fd < 0) {
	perror("open");
	return 0;
    }

    ssize_t n;
    fileheader_t fhdr;
    while ((n = read(fd, &fhdr, sizeof(fhdr))) == sizeof(fhdr)) {
	if (nr_index == cap_index) {
	    cap_index = cap_index ? cap_index * 2 : 4096;
	    indexed = realloc(indexed, cap_index * sizeof(*indexed));
	    if (!indexed) {
		perror("realloc");
		exit(1);
	    }
	}
	strlcpy(indexed[nr_index++], fhdr.filename, FNSIZE);
    }

    close(fd);
    return n == 0;
}

static int is_indexed(const char *filename)
{
    char key[FNSIZE];
    strlcpy(key, filename, sizeof(key));
    return nr_index &&
	bsearch(key, indexed, nr_index, sizeof(*indexed), cmp_name) != NULL;
}

static void usage(const char *progname)
{
    fprintf(stderr,
	    "Usage: %s [options] <dir>...\n"
	    "       %s [options] [-i index.DIR]... [-t epoch] -o output.DIR <dir>\n\n"
	    "Without -o, makes <dir>/.DIR again from the posts in <dir>.\n\n"
	    " -v\n"
	    "\tverbose\n"
	    " -i index.DIR\n"
	    "\t(Zero or more times) Skip the posts listed in index.DIR.\n"
	    " -o output.DIR\n"
	    "\tWrite to output.DIR instead of <dir>/.DIR (one <dir> only).\n"
	    " -t epoch\n"
	    "\tIgnore posts before this time. (Default: 0)\n"
	    " -p prefixes\n"
	    "\tOnly files of these prefixes. (Default: " DEFAULT_POST_PREFIXES ")\n",
	    progname, progname);
}

static void die(const char *msg)
{
    fprintf(stderr, "%s\n", msg);
    exit(1);
}

// Writes the posts of dir (not indexed, not before ignore_before) to out.
static int build(const char *dir, const char *out, time4_t ignore_before)
{
    int nr_indexed = 0, nr_written = 0, nr_failed = 0, nr_skip GCC_UNUSED = 0;
    int fout, total;
    struct dirent **dirlist;
    fileheader_t fhdr;
    char path[PATHLEN];

    if ((total = scandir(dir, &dirlist, dirselect, mysort)) == -1) {
	perror(dir);
	return -1;
    }
    if ((fout = OpenCreate(out, O_WRONLY | O_TRUNC)) == -1) {
	perror(out);
	for (int i = 0; i < total; ++i)
	    free(dirlist[i]);
	free(dirlist);
	return -1;
    }

    for (int i = 0; i < total; ++i) {
	const char *filename = dirlist[i]->d_name;
	if (is_indexed(filename)) {
	    ++nr_indexed;
	    continue;
	}
	snprintf(path, sizeof(path), "%s/%s", dir, filename);
	if (time4_lt(get_fhdr_stamp_ts(filename), ignore_before)) {
	    ++nr_skip;
	} else if (detect_header(&fhdr, path) == DETECT_OK) {
	    if (write(fout, &fhdr, sizeof(fhdr)) != sizeof(fhdr))
		perror("write");
	    ++nr_written;
	} else {
	    ++nr_failed;
	}
    }
    close(fout);

    for (int i = 0; i < total; ++i)
	free(dirlist[i]);
    free(dirlist);

    fprintf(stderr, "%s: %d already indexed, %d written, %d failed.\n",
	    out, nr_indexed, nr_written, nr_failed);
    return 0;
}

int main(int argc, char **argv)
{
    const char *outdir = NULL, *bdir = NULL;
    time4_t ignore_before = 0;
    int nr_dirs, ret = 0;
    char *end;
    unsigned long t;

    int opt;
    while ((opt = getopt(argc, argv, "vd:i:o:t:p:")) != -1) {
	switch (opt) {
	    case 'v':
		verbose = 1;
		break;

	    case 'd': // as the old buildir2
		if (bdir)
		    die("-d can only be specified once.");
		bdir = optarg;
		break;

	    case 'i':
		if (!insert_filenames(optarg)) {
		    fprintf(stderr, "Failed to read DIR: %s\n", optarg);
		    return 1;
		}
		break;

	    case 'o':
		if (outdir)
		    die("-o can only be specified once.");
		outdir = optarg;
		break;

	    case 't':
		errno = 0;
		t = strtoul(optarg, &end, 10);
		if (!isdigit((unsigned char)optarg[0]) || *end || errno ||
		    t > UINT32_MAX)
		    die("Unable to parse option -t");
		ignore_before = (time4_t)(uint32_t)t;
		break;

	    case 'p':
		accept_prefixes = optarg;
		break;

	    default:
		usage(argv[0]);
		return 1;
	}
    }
    nr_dirs = argc - optind + (bdir != NULL);
    if (nr_dirs < 1) {
	usage(argv[0]);
	return 1;
    }

    if (!outdir) {
	if (nr_index || ignore_before)
	    die("-i and -t need -o.");
	for (int k = optind; k < argc; ++k) {
	    char path[PATHLEN];
	    if (rebuild_board(argv[k]) || rebuild_mailbox(argv[k]))
		continue;
	    snprintf(path, sizeof(path), "%s/" FN_DIR, argv[k]);
	    if (build(argv[k], path, 0) < 0)
		ret = 1;
	}
	if (bdir && !rebuild_board(bdir) && !rebuild_mailbox(bdir)) {
	    char path[PATHLEN];
	    snprintf(path, sizeof(path), "%s/" FN_DIR, bdir);
	    if (build(bdir, path, 0) < 0)
		ret = 1;
	}
	return ret;
    }

    if (nr_dirs != 1)
	die("-o takes one directory.");
    if (!bdir)
	bdir = argv[optind];

    // With nest.svc the list of a board is only its cache: the output must
    // not become the .DIR of a board. Posts nest.svc lacks are imported
    // (nest.ctl import-board), and the list made from nest.svc
    // (nest.ctl sync-dir --rebuild).
    if (BOF_FILES_ARE_CACHE) {
	char board[BRDNAME_SIZE];
	if (bfile_to_brdname(outdir, board, sizeof(board)))
	    die("With nest.svc, the output may not be in a board directory: use "
		"`nest.ctl import-board` and `nest.ctl sync-dir --rebuild` instead.");
	if (bpath_to_brdname(bdir, board, sizeof(board)))
	    fprintf(stderr, "Note: with nest.svc the files of board %s are its "
		    "cache; do not move the output into the board.\n", board);
    }

    if (nr_index)
	qsort(indexed, nr_index, sizeof(*indexed), cmp_name);
    fprintf(stderr, "%d entries loaded.\n", (int)nr_index);
    ret = build(bdir, outdir, ignore_before) < 0;
    free(indexed);
    return ret;
}
