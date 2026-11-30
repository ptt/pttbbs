// The board digest (¬ÝªO¤åºK, include/gem.h): the directory GEM_DIGEST_DIR of
// the gem area of a board, kept by gem.svc.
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

