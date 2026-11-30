// The board digest (¬ÝªO¤åºK, include/gem.h): the directory GEM_DIGEST_DIR of
// the gem area of a board, kept by gem.svc with CONFIG_GEM, else in man/.
// A post is named there as on the board (M.*), so it is collected once.

#include "bbs.h"
#include "gem.h"

static void
digest_item(fileheader_t *h, const fileheader_t *post)
{
    memset(h, 0, sizeof(*h));
    STRLCPY(h->filename, post->filename);
    // The copies of the old digest were G.*; locked posts are L.*.
    if (h->filename[0] == 'G' || h->filename[0] == 'L')
        h->filename[0] = 'M';
    STRLCPY(h->owner, post->owner);
    memcpy(h->date, post->date, sizeof(h->date));
    snprintf(h->title, sizeof(h->title), "¡º %s", post->title);
}

static void
digest_dir_item(fileheader_t *h, const char *by)
{
    memset(h, 0, sizeof(*h));
    STRLCPY(h->filename, GEM_DIGEST_DIR);
    STRLCPY(h->owner, by);
    STRLCPY(h->title, GEM_DIGEST_TITLE);
    fhdr_set_date(h, (time4_t)time(NULL));
}

#if IS_ENABLED(CONFIG_GEM)

static void
board_root(char *root, size_t sz, const char *board)
{
    snprintf(root, sz, "board:%s", board);
}

static int
root_has_digest(const char *root)
{
    gem_entry_t e;
    if (gem_entry(root, "", -1, GEM_DIGEST_DIR, &e, NULL, NULL, 0) == 0)
        return e.kind == GEM_KIND_DIR;
    return gem_last_error_is(GEM_ERR_NOT_FOUND) ||
           gem_last_error_is(GEM_ERR_NO_ROOT) ? 0 : -1;
}

int
gem_digest_exists(const char *board)
{
    char root[GEM_ROOT_SIZE];
    board_root(root, sizeof(root), board);
    return root_has_digest(root);
}

int
gem_digest_find(const char *board, const char *name)
{
    char root[GEM_ROOT_SIZE];
    gem_entry_t e;
    int idx;

    board_root(root, sizeof(root), board);
    if (gem_entry(root, GEM_DIGEST_DIR, -1, name, &e, &idx, NULL, 0) < 0)
        return -1;
    return idx;
}

int
gem_digest_add(const char *board, const fileheader_t *post, const char *fpath,
               const char *by)
{
    char root[GEM_ROOT_SIZE];
    fileheader_t h;
    int r;

    board_root(root, sizeof(root), board);
    if ((r = root_has_digest(root)) < 0)
        return -1;
    if (!r) {
        digest_dir_item(&h, by);
        r = gem_add(GEM_KIND_DIR, root, "", -1, &h, NULL, 0, NULL);
        if (r < 0 && gem_last_error_is(GEM_ERR_NO_ROOT) &&
            gem_root_create(root) == 0)
            r = gem_add(GEM_KIND_DIR, root, "", -1, &h, NULL, 0, NULL);
        // Made meanwhile by someone else.
        if (r < 0 && !gem_last_error_is(GEM_ERR_EXISTS))
            return -1;
    }
    digest_item(&h, post);
    if (gem_add_file(root, GEM_DIGEST_DIR, -1, &h, fpath, NULL) >= 0)
        return 0;
    return gem_last_error_is(GEM_ERR_EXISTS) ? 1 : -1;
}

#else // !CONFIG_GEM

// The index of the entry name in the list dir, or -1.
static int
find_in(const char *dir, const char *name)
{
    fileheader_t fh;
    int i = 0, found = -1;
    FILE *fp = fopen(dir, "rb");

    if (!fp)
        return -1;
    for (; found < 0 && fread(&fh, sizeof(fh), 1, fp) == 1; i++)
        if (strncmp(fh.filename, name, sizeof(fh.filename)) == 0)
            found = i;
    fclose(fp);
    return found;
}

#define listed(dir, name) (find_in(dir, name) >= 0)

int
gem_digest_exists(const char *board)
{
    char apath[PATHLEN], adir[PATHLEN], path[PATHLEN];

    setapath(apath, board);
    snprintf(adir, sizeof(adir), "%s/" FN_DIR, apath);
    snprintf(path, sizeof(path), "%s/" GEM_DIGEST_DIR, apath);
    return dashd(path) && listed(adir, GEM_DIGEST_DIR);
}

int
gem_digest_find(const char *board, const char *name)
{
    char apath[PATHLEN], ddir[PATHLEN];

    setapath(apath, board);
    snprintf(ddir, sizeof(ddir), "%s/" GEM_DIGEST_DIR "/" FN_DIR, apath);
    return find_in(ddir, name);
}

int
gem_digest_add(const char *board, const fileheader_t *post, const char *fpath,
               const char *by)
{
    char apath[PATHLEN], adir[PATHLEN], path[PATHLEN], ddir[PATHLEN];
    char dst[PATHLEN];
    fileheader_t h;

    setapath(apath, board);
    snprintf(adir, sizeof(adir), "%s/" FN_DIR, apath);
    snprintf(path, sizeof(path), "%s/" GEM_DIGEST_DIR, apath);
    snprintf(ddir, sizeof(ddir), "%s/" FN_DIR, path);
    if (!dashd(apath))
        Mkdir(apath);
    if (!dashd(path) && Mkdir(path) < 0)
        return -1;
    if (!listed(adir, GEM_DIGEST_DIR)) {
        digest_dir_item(&h, by);
        if (append_fileheader(adir, &h) < 0)
            return -1;
    }

    digest_item(&h, post);
    snprintf(dst, sizeof(dst), "%s/%s", path, h.filename);
    if (dashf(dst) || listed(ddir, h.filename))
        return 1;
    if (Copy(fpath, dst) < 0)
        return -1;
    if (append_fileheader(ddir, &h) < 0) {
        unlink(dst);
        return -1;
    }
    return 0;
}

#endif // CONFIG_GEM
