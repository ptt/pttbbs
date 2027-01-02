#include "bbs.h"
#include "notice.h"

// The texts given: of the site (Big5, or what it is built for) or UTF-8. AUTO
// takes each by what it is, as nest.ctl does: valid UTF-8 is UTF-8.
enum { ENC_AUTO, ENC_BIG5, ENC_UTF8 };
static int encoding = ENC_AUTO;

static int
from_utf8(const char *s)
{
    return encoding == ENC_UTF8 || (encoding == ENC_AUTO && text_is_utf8(s));
}

// Everything in fin, as a string.
static char *
read_all(FILE *fin)
{
    size_t len = 0, size = 65536, n;
    char *s = malloc(size), *p;

    while (s && (n = fread(s + len, 1, size - len - 1, fin)) > 0) {
	len += n;
	if (size - len > 1)
	    continue;
	if (!(p = realloc(s, size *= 2)))
	    free(s);
	s = p;
    }
    if (s)
	s[len] = 0;
    return s;
}

static int
keeplog(const char *body, const char *board, const char *title,
	const char *owner)
{
    fileheader_t fhdr;
    char genbuf[256], fpath[256];
    FILE *fout;
    int bid;
    
    setbpath(genbuf, board);
    stampfile(genbuf, &fhdr);
    STRLCPY(fpath, genbuf);
    
    if(!(fout = fopen(genbuf, "w"))) {
	perror(genbuf);
	return 1;
    }
    
    if (from_utf8(body)) {
	// It takes no more bytes than the UTF-8.
	size_t size = strlen(body) + 1;
	char *stored = malloc(size);
	if (!stored) {
	    perror(genbuf);
	    fclose(fout);
	    unlink(fpath);
	    return 1;
	}
	fputs(UTF8_TO_STORAGE(body, stored, size), fout);
	free(stored);
    } else
	fputs(body, fout);

    fclose(fout);
    
    strncpy(fhdr.title, title, sizeof(fhdr.title) - 1);
    fhdr.title[sizeof(fhdr.title) - 1] = '\0';
    
    STRLCPY(fhdr.owner, owner);
    setbfile(genbuf, board, FN_DIR);
    bof_actor_t sys = { .name = owner };
    bof_create_post_t req = {
        .community = board, .bbs_dir = genbuf, .bbs_header = BOF_POST(&fhdr),
    };
    if (bbs_create_post(&sys, &req, NULL) != BOF_OK) {
	// Not a post: the file written for it goes (e.g. nest.svc failed).
	fprintf(stderr, "failed to post to %s\n", board);
	unlink(fpath);
	return 1;
    }
    /* XXX: bid of cache.c's getbnum starts from 1 */
    if((bid = getbnum(board)) > 0)
	touchbtotal(bid);
    return 0;
}

int main(int argc, char **argv)
{
    FILE *fp;
    const char *myname = argv[0];

    if (argc > 2 && strcmp(argv[1], "-encoding") == 0) {
	if (strcasecmp(argv[2], "big5") == 0)
	    encoding = ENC_BIG5;
	else if (strcasecmp(argv[2], "utf-8") == 0 ||
		 strcasecmp(argv[2], "utf8") == 0)
	    encoding = ENC_UTF8;
	else if (strcasecmp(argv[2], "auto") != 0)
	    argc = 0;
	argc -= 2, argv += 2;
    }
    if (argc != 2 && argc != 5) {
	fprintf(stderr,
		"usage: %s [-encoding auto|utf-8|big5] <file>\n"
		"       %s [-encoding auto|utf-8|big5] "
		"<board name> <title> <owner> <file>\n"
		"  With only a file (\"-\": stdin), the board, title and owner are those of\n"
		"  the header in it; else the header is only text.\n"
		"  auto: each text (and the file) is UTF-8 if it is valid UTF-8, else Big5\n",
		myname, myname);
	return 1;
    }

    const char *fn = argv[argc - 1];
    char *body;
    if (strcmp(fn, "-") == 0)
	fp = stdin;
    else if (!(fp = fopen(fn, "r"))) {
	perror(fn);
	return 1;
    }
    if (!(body = read_all(fp))) {
	perror(fn);
	return 1;
    }

    attach_SHM();
    if (argc == 2) {
	const size_t size = strlen(body) * 4 + 1;
	char *utf8 = malloc(size), title[sizeof(fileheader_t)], owner[STRLEN];
	const char *missing;
	notice_t head;
	int bid;

	if (!utf8)
	    return 1;
	if (from_utf8(body))
	    strlcpy(utf8, body, size);
	else
	    MB_TO_UTF8(body, utf8, size);
	missing = parse_post_header(utf8, false, &head);
	free(utf8);
	if (missing) {
	    fprintf(stderr, "%s: no %s in the file, not posted; "
		    "give <board name> <title> <owner>\n", fn, missing);
	    return 1;
	}
	// As the board is named: the header may differ in case.
	if ((bid = getbnum(head.board)) <= 0) {
	    fprintf(stderr, "%s: no such board: %s\n", fn, head.board);
	    return 1;
	}
	return keeplog(body, getbcache(bid)->brdname,
		       UTF8_TO_MB(head.title, title, sizeof(title)),
		       UTF8_TO_MB(head.owner, owner, sizeof(owner)));
    }

    for (int i = 2; i <= 3; i++)
	if (from_utf8(argv[i])) {
	    size_t size = strlen(argv[i]) + 1;
	    char *mb = malloc(size);
	    if (!mb)
		return 1;
	    argv[i] = UTF8_TO_MB(argv[i], mb, size);
	}
    return keeplog(body, argv[1], argv[2], argv[3]);
}
