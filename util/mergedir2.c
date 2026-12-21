#define _UTIL_C_
#include "bbs.h"

static void usage(const char *progname) {
    fprintf(stderr, "Usage: "
	    "%s <output> <dir1> <dir2> ...\n\n"
	    "Merges multiple DIR files, removing deleted (check by filename field; will not check filesystem) posts.\n"
	    "\n"
	    "The files are sorted with post time derived from filename.\n"
	    "If post time happens to be the same, the order will be the same as specified in the command line.\n"
	    "Dot-DIR file is processed in the order that specified in command line.\n"
	    "Later occurences of the same filename replaces previous files.\n"
	    "\n"
	    "This program is useful when merging from backup. Here's an example invocation of this use case:\n"
	    "$ %s .DIR.merge /backup-path/.DIR .DIR && cp .DIR .DIR.bak && mv .DIR.merge .DIR\n"
	    "Note: You might want to `shmctl touchboard <brdname>` afterwards. This program will not do this for you.\n"
	    "With nest.svc (CONFIG_NEST) the .DIR of a board is only its cache: this program refuses to write into a board.\n"
	    "\n",
	    progname, progname);
}

typedef struct {
    int order;
    fileheader_t header;
} annotated_header_t;

static annotated_header_t *hdrs;
static size_t nr_hdrs, cap_hdrs;

static int valid(const fileheader_t *h)
{
    return h->owner[0] && h->filename[0] && h->filename[0] != '.';
}

// By file name, and the later of the same name last.
static int cmp_by_filename_order(const void *pa, const void *pb)
{
    const annotated_header_t *a = pa, *b = pb;
    int r = strncmp(a->header.filename, b->header.filename, FNSIZE);
    return r ? r : (a->order > b->order) - (a->order < b->order);
}

static int cmp_by_posttime_order(const void *pa, const void *pb)
{
    const annotated_header_t *a = pa, *b = pb;
    time4_t ta = get_fhdr_stamp_ts(a->header.filename);
    time4_t tb = get_fhdr_stamp_ts(b->header.filename);
    if (ta != tb)
	return time4_cmp(ta, tb);
    return (a->order > b->order) - (a->order < b->order);
}

static int read_dir(const char *path, int offset)
{
    fileheader_t h;
    int fd = open(path, O_RDONLY);
    if (fd < 0) {
	perror(path);
	return -1;
    }

    int count = 0;
    ssize_t n;
    while ((n = read(fd, &h, sizeof(h))) == sizeof(h)) {
	if (!valid(&h))
	    continue;
	if (nr_hdrs == cap_hdrs) {
	    cap_hdrs = cap_hdrs ? cap_hdrs * 2 : 4096;
	    hdrs = realloc(hdrs, cap_hdrs * sizeof(*hdrs));
	    if (!hdrs) {
		perror("realloc");
		exit(1);
	    }
	}
	hdrs[nr_hdrs].order = offset + count++;
	hdrs[nr_hdrs].header = h;
	nr_hdrs++;
    }

    close(fd);
    return n == 0 ? count : -1;
}

int main(int argc, char **argv) {
    if (argc < 3) {
	usage(argv[0]);
	return 1;
    }

    const char *path = argv[1];
    int offset = 0;

    // With nest.svc the list of a board is only its cache, and records put
    // there by hand are unknown to nest.svc (lost on the next sync, or
    // never shown elsewhere): restore posts into nest.svc instead.
    if (BOF_FILES_ARE_CACHE) {
	char board[BRDNAME_SIZE];
	if (bfile_to_brdname(path, board, sizeof(board))) {
	    fprintf(stderr, "With nest.svc, the output may not be in a board "
		    "directory (%s): import the posts with `nest.ctl import-board` "
		    "and run `nest.ctl sync-dir --rebuild` instead.\n", board);
	    return 1;
	}
	fprintf(stderr, "Note: with nest.svc, do not move the output into a "
		"board; see docs/guide/nest_migration.md.\n");
    }

    for (int i = 2; i < argc; ++i) {
	int nr = read_dir(argv[i], offset);
	if (nr < 0) {
	    return 1;
	}
	offset += nr;
    }

    // Later occurrences of a file name replace earlier ones.
    size_t kept = 0;
    if (nr_hdrs)
	qsort(hdrs, nr_hdrs, sizeof(*hdrs), cmp_by_filename_order);
    for (size_t i = 0; i < nr_hdrs; ++i) {
	if (i + 1 < nr_hdrs && !strncmp(hdrs[i].header.filename,
					hdrs[i + 1].header.filename, FNSIZE))
	    continue;
	hdrs[kept++] = hdrs[i];
    }
    if (kept)
	qsort(hdrs, kept, sizeof(*hdrs), cmp_by_posttime_order);

    int fd = open(path, O_CREAT|O_TRUNC|O_WRONLY, 0644);
    if (fd < 0) {
	perror(path);
	return 1;
    }

    for (size_t i = 0; i < kept; ++i) {
	if (write(fd, &hdrs[i].header, sizeof(hdrs[i].header)) !=
	    sizeof(hdrs[i].header)) {
	    perror("write");
	    return 1;
	}
    }
    close(fd);
    free(hdrs);
    return 0;
}
