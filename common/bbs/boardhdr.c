#include <fcntl.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include "cmsys.h"
#include "cmbbs.h"
#include "common.h"
#include "config.h"
#include "var.h"

void
boardheader_storage_to_mem(boardheader_t *bh, size_t count)
{
    if (!NEED_STORAGE_CONV || !bh || count == 0)
        return;
    for (size_t i = 0; i < count; i++) {
        if (bh[i].bclass[4] == ' ')
            bh[i].bclass[4] = '\0';
        storage_to_mb(bh[i].bclass, bh[i].bclass, sizeof(bh[i].bclass));
        storage_to_mb(bh[i].desc, bh[i].desc, sizeof(bh[i].desc));
        storage_to_mb(bh[i].moderator_notes, bh[i].moderator_notes, sizeof(bh[i].moderator_notes));
    }
}

void
boardheader_mem_to_storage(boardheader_t *bh)
{
    if (!NEED_STORAGE_CONV || !bh)
        return;
    mb_to_storage(bh->bclass, bh->bclass, sizeof(bh->bclass));
    mb_to_storage(bh->desc, bh->desc, sizeof(bh->desc));
    mb_to_storage(bh->moderator_notes, bh->moderator_notes, sizeof(bh->moderator_notes));
}

int
get_boardheader(boardheader_t *bh, int bid)
{
    if (!bh || bid < 1 || bid > MAX_BOARD)
        return -1;
    const boardheader_t *src = getbcache(bid);
    if (!src || !src->brdname[0])
        return 0;
    *bh = *src;
    boardheader_storage_to_mem(bh, 1);
    return 1;
}

int
get_boardheader_by_name(boardheader_t *bh, const char *brdname)
{
    if (!bh || !brdname || !brdname[0])
        return -1;
    int bid = getbnum(brdname);
    if (bid <= 0)
        return 0;
    return get_boardheader(bh, bid);
}

// Converts bh to be stored over old. The fields are sized for Big5, so
// longer texts are cut in UTF-8: those not changed keep the bytes of old.
static void
boardheader_to_store(boardheader_t *bh, const boardheader_t *old)
{
    boardheader_t was = *old, in = *bh;

    if (!NEED_STORAGE_CONV)
        return;
    boardheader_storage_to_mem(&was, 1);
    boardheader_mem_to_storage(bh);
#define KEEP(f) \
    if (strcmp(in.f, was.f) == 0) memcpy(bh->f, old->f, sizeof(bh->f))
    KEEP(bclass);
    KEEP(desc);
    KEEP(moderator_notes);
#undef KEEP
}

int
modify_boardheader(const boardheader_t *bh, int bid)
{
    return modify_boardheader_texts(bh, bid, NULL, NULL);
}

/* title and notes (if not NULL): the whole description and notes for the
 * moderators, which bh may not hold in UTF-8. */
int
modify_boardheader_texts(const boardheader_t *bh, int bid, const char *title,
                         const char *notes)
{
    if (!bh || bid < 1 || bid > MAX_BOARD)
        return -1;
    boardheader_t s_bh = *bh;
    boardheader_to_store(&s_bh, getbcache(bid));
    if (title)
        mb_to_storage(title, s_bh.desc, sizeof(s_bh.desc));
    if (notes)
        mb_to_storage(notes, s_bh.moderator_notes,
                      sizeof(s_bh.moderator_notes));
    int ret = substitute_record(FN_BOARD, &s_bh, sizeof(boardheader_t), bid);
    if (ret == 0) {
        boardheader_t *cache_bh = getbcache(bid);
        if (cache_bh)
            *cache_bh = s_bh;
    }
    return ret;
}
