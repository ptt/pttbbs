/*
 * accounts.c - the records of accounts of the BBS (userec_t) from and to the
 * structs of bof (Birds Of Feather), and the accounts for bof_site.h.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "cmbbs.h"
#include "common.h"
#include "site_convert.h"
#include "bof_site.h"
#include "person_shm.h"
#include "person_svc.h"

// Room for any text field of a record in every encoding.
#define TEXT_SIZE 512

void
bof_text_import(char *dst, size_t dstsz, const char *src, size_t sz, int stored)
{
    char s[TEXT_SIZE];
    size_t n = strnlen(src, sz);

    memcpy(s, src, n);
    s[n] = '\0';
    if (stored)
        STORAGE_TO_UTF8(s, dst, dstsz);
    else
        MB_TO_UTF8(s, dst, dstsz);
}

int
bof_text_export(char *dst, size_t sz, const char *text, int stored)
{
    char was[TEXT_SIZE], s[TEXT_SIZE * 2];

    bof_text_import(was, sizeof(was), dst, sz, stored);
    if (strcmp(was, text) == 0)
        return 0;
    if (stored)
        UTF8_TO_STORAGE(text, s, sizeof(s));
    else
        UTF8_TO_MB(text, s, sizeof(s));
    memset(dst, 0, sz);
    if (strlen(s) < sz) {
        memcpy(dst, s, strlen(s));
        return 0;
    }
    // Between characters, in the encoding s is in.
    size_t n = sz - 1;
    if (stored ? STORAGE_IS_UTF8 : MB_IS_UTF8) {
        while (n > 0 && ((unsigned char)s[n] & 0xC0) == 0x80)
            n--;
    } else {
        size_t i = 0;
        while (i < n)
            i += (unsigned char)s[i] >= 0x80 ? 2 : 1;
        if (i > n)
            n--;
    }
    memcpy(dst, s, n);
    return 1;
}

static bof_bbs_account_t *
import_account(bof_bbs_account_t *a, const userec_t *u, int stored)
{
    bof_bbs_counters_t *c = &a->bbs_counters;

    if (!u)
        return NULL;
    memset(a, 0, sizeof(*a));
#define TEXT(dst, src, conv) \
    bof_text_import(dst, sizeof(dst), u->src, sizeof(u->src), conv)
    a->id = (bof_person_id_t)u->person_id;
    TEXT(a->name, userid, 0);
    a->published_at = time4_to_time(u->firstlogin);
    a->bbs_perms = u->userlevel;
    a->bbs_roles = u->role;
    TEXT(a->bbs_fhash, pw_fhash, 0);
    TEXT(a->bbs_bhash, pw_bhash, 0);
    a->bbs_2fa = u->u_2fa;
    TEXT(a->email, email, 0);
    TEXT(a->bbs_justify, justify, stored);
    TEXT(a->bbs_realname, realname, stored);
    TEXT(a->bbs_address, address, stored);
    TEXT(a->bbs_career, career, stored);
    a->bbs_ua_version = u->ua_version;
    TEXT(a->display_name, nickname, stored);
    a->show_nsfw = u->over_18;
    a->bbs_uflag = u->uflag;
    a->bbs_loginview = u->loginview;
    a->bbs_signature = u->signature;
    a->bbs_comment_theme = u->comment_theme;
    a->bbs_pager = u->chatmsg;
    a->bbs_invisible = u->invisible;
    TEXT(a->bbs_myangel, myangel, 0);
    a->bbs_timesetangel = time4_to_time(u->timesetangel);
    a->bbs_timeplayangel = time4_to_time(u->timeplayangel);
    a->bbs_exmailbox = u->exmailbox;
    a->bbs_five[0] = u->five_win;
    a->bbs_five[1] = u->five_lose;
    a->bbs_five[2] = u->five_tie;
    a->bbs_chc[0] = u->chc_win;
    a->bbs_chc[1] = u->chc_lose;
    a->bbs_chc[2] = u->chc_tie;
    a->bbs_chess_elo_rating = u->chess_elo_rating;
    c->money = c->money_before = u->money;
    c->badpost = u->badpost;
    c->vl_count = u->vl_count;
    c->numposts = u->numposts;
    c->numlogindays = u->numlogindays;
    c->timeviolatelaw = time4_to_time(u->timeviolatelaw);
    c->timeremovebadpost = time4_to_time(u->timeremovebadpost);
    c->lastlogin = time4_to_time(u->lastlogin);
    c->lastseen = time4_to_time(u->lastseen);
    TEXT(c->lasthost, lasthost, 0);
#undef TEXT
    return a;
}

#define CLAMP(v, lo, hi) ((v) < (lo) ? (lo) : (v) > (hi) ? (hi) : (v))

void
bof_counters_export(userec_t *u, const bof_bbs_counters_t *c)
{
    u->money = (int32_t)CLAMP(c->money, INT32_MIN, INT32_MAX);
    u->badpost = CLAMP(c->badpost, 0, UINT8_MAX);
    u->vl_count = CLAMP(c->vl_count, 0, UINT16_MAX);
    u->numposts = (uint32_t)CLAMP(c->numposts, 0, UINT32_MAX);
    u->numlogindays = (uint32_t)CLAMP(c->numlogindays, 0, UINT32_MAX);
    u->timeviolatelaw = time_to_time4((time_t)c->timeviolatelaw);
    u->timeremovebadpost = time_to_time4((time_t)c->timeremovebadpost);
    u->lastlogin = time_to_time4((time_t)c->lastlogin);
    u->lastseen = time_to_time4((time_t)c->lastseen);
    bof_text_export(u->lasthost, sizeof(u->lasthost), c->lasthost, 0);
}

static int
export_account(userec_t *u, const bof_bbs_account_t *a, int stored)
{
    int cut = 0;

#define TEXT(dst, src, conv) \
    cut |= bof_text_export(u->dst, sizeof(u->dst), src, conv)
    u->person_id = (uint32_t)a->id;
    TEXT(userid, a->name, 0);
    u->firstlogin = time_to_time4((time_t)a->published_at);
    u->userlevel = a->bbs_perms;
    u->role = a->bbs_roles;
    TEXT(pw_fhash, a->bbs_fhash, 0);
    TEXT(pw_bhash, a->bbs_bhash, 0);
    u->u_2fa = CLAMP(a->bbs_2fa, 0, UINT8_MAX);
    TEXT(email, a->email, 0);
    TEXT(justify, a->bbs_justify, stored);
    TEXT(realname, a->bbs_realname, stored);
    TEXT(address, a->bbs_address, stored);
    TEXT(career, a->bbs_career, stored);
    u->ua_version = CLAMP(a->bbs_ua_version, 0, UINT8_MAX);
    TEXT(nickname, a->display_name, stored);
    u->over_18 = CLAMP(a->show_nsfw, 0, UINT8_MAX);
    u->uflag = a->bbs_uflag;
    u->loginview = a->bbs_loginview;
    u->signature = CLAMP(a->bbs_signature, 0, UINT8_MAX);
    u->comment_theme = CLAMP(a->bbs_comment_theme, 0, UINT8_MAX);
    u->chatmsg = CLAMP(a->bbs_pager, 0, UINT8_MAX);
    u->invisible = CLAMP(a->bbs_invisible, 0, UINT8_MAX);
    TEXT(myangel, a->bbs_myangel, 0);
    u->timesetangel = time_to_time4((time_t)a->bbs_timesetangel);
    u->timeplayangel = time_to_time4((time_t)a->bbs_timeplayangel);
    u->exmailbox = (uint32_t)CLAMP(a->bbs_exmailbox, 0, UINT32_MAX);
    u->five_win = CLAMP(a->bbs_five[0], 0, UINT16_MAX);
    u->five_lose = CLAMP(a->bbs_five[1], 0, UINT16_MAX);
    u->five_tie = CLAMP(a->bbs_five[2], 0, UINT16_MAX);
    u->chc_win = CLAMP(a->bbs_chc[0], 0, UINT16_MAX);
    u->chc_lose = CLAMP(a->bbs_chc[1], 0, UINT16_MAX);
    u->chc_tie = CLAMP(a->bbs_chc[2], 0, UINT16_MAX);
    u->chess_elo_rating = CLAMP(a->bbs_chess_elo_rating, 0, UINT16_MAX);
#undef TEXT
    bof_counters_export(u, &a->bbs_counters);
    return cut;
}

bof_bbs_account_t *
bof_account_import(bof_bbs_account_t *a, const userec_t *u)
{
    return import_account(a, u, 0);
}

bof_bbs_account_t *
bof_account_import_stored(bof_bbs_account_t *a, const userec_t *u)
{
    return import_account(a, u, 1);
}

int
bof_account_export(userec_t *u, const bof_bbs_account_t *a)
{
    return export_account(u, a, 0);
}

int
bof_account_export_stored(userec_t *u, const bof_bbs_account_t *a)
{
    return export_account(u, a, 1);
}

// One not in the person SHM is an error, as person.svc failing.
int
bof_site_get_account(int id, bof_bbs_account_t *out)
{
    memset(out, 0, sizeof(*out));
    if (id <= 0 || !person_shm_ready() || !person_shm_get((uint32_t)id, NULL))
        return -1;
    if (person_svc_account((uint32_t)id, out) != 0) {
        memset(out, 0, sizeof(*out));
        return -1;
    }
    return 0;
}

int
bof_site_find_account(const char *name, bof_bbs_account_t *out)
{
    int id;

    memset(out, 0, sizeof(*out));
    if (!name || !*name || (id = searchuser(name, NULL)) <= 0 ||
        bof_site_get_account(id, out) != 0 || !out->name[0])
        return -1;
    return id;
}

uint32_t
user_person(const user_t *u)
{
    uint32_t v = (uint32_t)u->unum;

    if (!v)
        return 0;
    // Old ones (a slot of .PASSWDS) were converted at the upgrade.
    return (v & PERSON_TAG) ? v & ~PERSON_TAG : 0;
}

void
user_set_person(user_t *u, uint32_t person)
{
    person_shm_entry_t e;

    memset(u, 0, sizeof(*u));
    if (!person)
        return;
    u->unum = (int)(PERSON_TAG | person);
    // published, as firstlogin was (old readers see no slot).
    if (person_shm_get(person, &e))
        u->firstlogin = (time4_t)e.published;
}

int
user_name(const user_t *u, char *buf, size_t sz)
{
    uint32_t person = user_person(u);
    return person ? person_userid(person, buf, sz) : -1;
}

pid_t
bof_site_session_pid(uint32_t person)
{
    userinfo_t *u = person ? utmp_person(person, 1) : NULL;
    return u && u->person_id == person && u->pid > 0 ? u->pid : 0;
}
