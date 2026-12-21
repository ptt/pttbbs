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
	strcpy(fhdr->title, "熱線記錄");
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
	    "Usage: %s [options] -o output.DIR -d directory\n\n"
	    " -v\n"
	    "\tverbose\n"
	    " -d directory\n"
	    "\t(Required) The directory to search for posts.\n"
	    " -i index.DIR\n"
	    "\t(Can be specified zero or more times) The .DIR file to read from\n"
	    " -o output.DIR\n"
	    "\t(Required) Output DIR.\n"
	    " -t epoch\n"
	    "\tIgnore post before certain time point. (Default: 0)\n"
	    " -p prefixes\n"
	    "\tThe program will only search files for these prefixes. (Default: " DEFAULT_POST_PREFIXES ")\n",
	    progname);
}

static void die(const char *msg)
{
    fprintf(stderr, "%s\n", msg);
    exit(1);
}

int main(int argc, char **argv)
{
    const char *outdir = NULL, *bdir = NULL;
    time4_t ignore_before = 0;
    char *end;
    unsigned long t;

    if (argc <= 1) {
	usage(argv[0]);
	return 1;
    }

    int opt;
    while ((opt = getopt(argc, argv, "vd:i:o:t:p:")) != -1) {
	switch (opt) {
	    case 'v':
		verbose = 1;
		break;

	    case 'd':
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
    if (optind < argc) {
	fprintf(stderr, "Extra arguments: %s\n", argv[optind]);
	return 1;
    }

    if (!outdir)
	die("-o must be specified");
    if (!bdir)
	die("-d must be specified");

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

    int nr_indexed = 0, nr_written = 0, nr_failed = 0, nr_skip GCC_UNUSED = 0;
    int fout;
    int total;
    struct dirent **dirlist;

    if ((total = scandir(bdir, &dirlist, dirselect, mysort)) == -1) {
	fprintf(stderr, "scandir failed!\n");
    }

    if ((fout = OpenCreate(outdir, O_WRONLY | O_TRUNC)) == -1) {
	perror(outdir);
    }

    fileheader_t fhdr;
    char path[PATHLEN];
    for (int i = 0; i < total; ++i) {
	const char *filename = dirlist[i]->d_name;
	if (is_indexed(filename)) {
	    ++nr_indexed;
	    continue;
	}
	snprintf(path, sizeof(path), "%s/%s", bdir, filename);
	time4_t posttime = get_fhdr_stamp_ts(filename);
	if (time4_lt(posttime, ignore_before)) {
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
    free(indexed);

    fprintf(stderr, "%d already indexed, %d written, %d failed.\n",
	    nr_indexed, nr_written, nr_failed);
    return 0;
}
