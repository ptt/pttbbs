/*
 * bofsvc.c - the client of bof.svc. See bof/include/bof_svc.h, and
 * bof/service/bof/rpc for the commands.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "client_int.h"
#include "bof.h"
#include "bof_svc.h"
#include "svcmsg.h"

// A command goes through several services.
#define BOFSVC_TIMEOUT_MS  (15000)
// The rules, which do not: a screen waits for them.
#define BOFSVC_RULES_TIMEOUT_MS  (1500)

static const char *const bof_socket = GET_SVC_SOCKET(bof);
static const char *last_error = svc_nothing, *last_message = svc_nothing;

const char *
bofsvc_last_error(void)
{
    return last_error;
}

const char *
bofsvc_last_message(void)
{
    return last_message;
}

// A text of mbbsd; none if NULL.
static void
add_text(svcmsg_t *m, const char *key, const char *value)
{
    if (!value)
        return;
    size_t sz = strlen(value) * 4 + 1;
    char *text = malloc(sz);
    if (!text) {
        m->failed = 1;
        return;
    }
    MB_TO_SERVICE(value, text, sz);
    svcmsg_add_str(m, key, text);
    free(text);
}

// The same for len bytes in the encoding of the files.
static void
add_file_text(svcmsg_t *m, const char *key, const char *value, size_t len)
{
    size_t sz = len * 4 + 1;
    char *text = calloc(1, sz);
    if (!text) {
        m->failed = 1;
        return;
    }
    if (len)
        STORAGE_TO_SERVICE_N(value, len, text, sz);
    svcmsg_add_str(m, key, text);
    free(text);
}

// The start of a request: who asks.
static svcmsg_t
request(const char *user, const char *from)
{
    svcmsg_t m = { 0 };
    svcmsg_add_str(&m, "user", user);
    svcmsg_add_str(&m, "from", from ? from : "");
    return m;
}

// Does a command; reply (NULL: not wanted) is to free if it returns 0.
static int
call_within(int timeout_ms, const char *command, svcmsg_t *req, svcmsg_t *reply)
{
    svcmsg_t local;
    char head[16], message[SVC_KEPT_SIZE];
    const char *v;

    if (!reply)
        reply = &local;
    svc_keep(&last_error, "");
    svc_keep(&last_message, "");
    if (svcmsg_call(bof_socket, command, req, head, sizeof(head), reply,
                    timeout_ms) < 0) {
        svc_keep(&last_error, BOFSVC_ERR_UNAVAILABLE);
        return -1;
    }
    if (strcmp(head, "OK") != 0) {
        v = svcmsg_get(reply, "error", NULL);
        svc_keep(&last_error, v ? v : "unknown");
        if ((v = svcmsg_get(reply, "message", NULL))) {
            SERVICE_TO_MB(v, message, sizeof(message));
            svc_keep(&last_message, message);
        }
        svcmsg_free(reply);
        return -1;
    }
    if (reply == &local)
        svcmsg_free(reply);
    return 0;
}

static int
call(const char *command, svcmsg_t *req, svcmsg_t *reply)
{
    return call_within(BOFSVC_TIMEOUT_MS, command, req, reply);
}

int
bofsvc_create_petition(const char *user, const char *from,
                       const bofsvc_petition_t *pet, char *file, size_t file_sz)
{
    svcmsg_t m = request(user, from), reply;
    const char *v;

    add_text(&m, "community_name", pet->community);
    add_text(&m, "petition_type", pet->type);
    add_text(&m, "topic", pet->topic);
    add_text(&m, "board_name", pet->board_name);
    add_text(&m, "board_title", pet->board_title);
    add_text(&m, "board_class", pet->board_class);
    add_text(&m, "moderators", pet->moderators);
    add_text(&m, "target_user", pet->target_user);
    add_text(&m, "description", pet->description);
    file[0] = '\0';
    if (call("BBS_CREATE_PETITION", &m, &reply) < 0)
        return -1;
    if ((v = svcmsg_get(&reply, "bbs_post_file", NULL)))
        strlcpy(file, v, file_sz);
    svcmsg_free(&reply);
    return 0;
}

int
bofsvc_sign_petition(const char *user, const char *from, int32_t post_id,
                     int support, const char *reason, int *listed)
{
    svcmsg_t m = request(user, from), reply;

    svcmsg_add_int(&m, "post_id", post_id);
    svcmsg_add_int(&m, "support", !!support);
    add_text(&m, "reason", reason);
    if (call("BBS_SIGN_PETITION", &m, &reply) < 0)
        return -1;
    *listed = svcmsg_get_int(&reply, "listed", 0) != 0;
    svcmsg_free(&reply);
    return 0;
}

int
bofsvc_create_poll(const char *user, const char *from, const pollsvc_new_t *np,
                   int64_t *id, int32_t *post_id)
{
    svcmsg_t m = request(user, from), reply;

    add_text(&m, "community_name", np->board);
    add_text(&m, "title", np->title);
    svcmsg_add_int(&m, "close_at", np->close_at);
    svcmsg_add_int(&m, "max_choices", np->max_choices);
    svcmsg_add_int(&m, "private", !!np->is_private);
    svcmsg_add_int(&m, "registered_before", np->registered_before);
    svcmsg_add_int(&m, "min_login_days", np->min_login_days);
    svcmsg_add_int(&m, "log_voter", !!np->log_voter);
    svcmsg_add_int(&m, "log_ip", !!np->log_ip);
    svcmsg_add_int(&m, "log_time", !!np->log_time);
    svcmsg_add_int(&m, "log_choice", !!np->log_choice);
    for (int i = 0; i < np->noptions; i++)
        add_text(&m, "option", np->options[i]);
    add_file_text(&m, "body", np->body, np->body_len);
    if (call("BBS_CREATE_POLL", &m, &reply) < 0)
        return -1;
    *id = svcmsg_get_int(&reply, "poll_id", 0);
    *post_id = svcmsg_get_int(&reply, "post_id", 0);
    svcmsg_free(&reply);
    return 0;
}

int
bofsvc_vote_poll(const char *user, const char *from, int64_t id,
                 const int64_t *choices, int nchoices, const char *comment)
{
    svcmsg_t m = request(user, from);

    svcmsg_add_int(&m, "poll_id", id);
    for (int i = 0; i < nchoices; i++)
        svcmsg_add_int(&m, "choice", choices[i]);
    add_text(&m, "comment", comment);
    return call("BBS_VOTE_POLL", &m, NULL);
}

int
bofsvc_close_poll(const char *user, const char *from, int64_t id)
{
    svcmsg_t m = request(user, from);

    svcmsg_add_int(&m, "poll_id", id);
    return call("CLOSE_POLL", &m, NULL);
}

int
bofsvc_remove_poll(const char *user, const char *from, int64_t id,
                   const char *reason)
{
    svcmsg_t m = request(user, from);

    svcmsg_add_int(&m, "poll_id", id);
    add_text(&m, "reason", reason);
    return call("REMOVE_POLL", &m, NULL);
}

int
bofsvc_remove_polls(const char *user, const char *from, const char *community,
                    const char *reason)
{
    svcmsg_t m = request(user, from), reply;
    int n;

    add_text(&m, "community_name", community);
    add_text(&m, "reason", reason);
    if (call("REMOVE_POLLS", &m, &reply) < 0)
        return -1;
    n = svcmsg_get_int(&reply, "removed", 0);
    svcmsg_free(&reply);
    return n;
}

int
bofsvc_mute(const char *user, const char *from, const char *community,
            const char *person, int days, const char *reason, int *notified)
{
    svcmsg_t m = request(user, from), reply;

    add_text(&m, "community_name", community);
    add_text(&m, "person_name", person);
    svcmsg_add_int(&m, "ban", days > 0);
    if (days > 0)
        svcmsg_add_int(&m, "days", days);
    add_text(&m, "reason", reason);
    if (call("BAN_FROM_COMMUNITY", &m, &reply) < 0)
        return -1;
    *notified = svcmsg_get_int(&reply, "notified", 0) != 0;
    svcmsg_free(&reply);
    return 0;
}

int
bofsvc_set_moderators(const char *user, const char *from, const char *community,
                      const char *const *persons, int n, const char *notes)
{
    svcmsg_t m = request(user, from);

    add_text(&m, "community_name", community);
    for (int i = 0; i < n; i++)
        add_text(&m, "person_name", persons[i]);
    add_text(&m, "bbs_moderator_notes", notes);
    return call("BBS_SET_MODERATORS", &m, NULL);
}

static svcmsg_t
post_request(const char *user, const char *from, const bofsvc_post_t *post)
{
    svcmsg_t m = request(user, from);

    add_text(&m, "community_name", post->community);
    add_text(&m, "bbs_post_file", post->bbs_post_file);
    return m;
}

int
bofsvc_edit_post_title(const char *user, const char *from,
                       const bofsvc_post_t *post, const char *name)
{
    svcmsg_t m = post_request(user, from, post);

    add_text(&m, "name", name);
    return call("EDIT_POST", &m, NULL);
}

static int
call_gone(const char *command, svcmsg_t *m, bofsvc_gone_t *out)
{
    svcmsg_t reply;
    const char *v;

    memset(out, 0, sizeof(*out));
    if (call(command, m, &reply) < 0)
        return -1;
    if ((v = svcmsg_get(&reply, "bbs_archived_path", NULL)))
        strlcpy(out->bbs_archived_path, v, sizeof(out->bbs_archived_path));
    out->bbs_content_result = svcmsg_get_int(&reply, "bbs_content_result", 0);
    out->bbs_fee = svcmsg_get_int(&reply, "bbs_fee", 0);
    out->notified = svcmsg_get_int(&reply, "notified", 0) != 0;
    svcmsg_free(&reply);
    return 0;
}

int
bofsvc_delete_post(const char *user, const char *from,
                   const bofsvc_post_t *post, bofsvc_gone_t *out)
{
    svcmsg_t m = post_request(user, from, post);

    return call_gone("DELETE_POST", &m, out);
}

int
bofsvc_remove_post(const char *user, const char *from,
                   const bofsvc_post_t *post, const bofsvc_removal_t *how,
                   bofsvc_gone_t *out)
{
    svcmsg_t m = post_request(user, from, post);

    add_text(&m, "reason", how->reason);
    add_text(&m, "bbs_title", how->bbs_title);
    svcmsg_add_int(&m, "bbs_keep_record", !!how->bbs_keep_record);
    svcmsg_add_int(&m, "bbs_bad_post", !!how->bbs_bad_post);
    return call_gone("REMOVE_POST", &m, out);
}

int
bofsvc_set_contact_email(const char *user, const char *from,
                         const char *email, int accept)
{
    svcmsg_t m = request(user, from);

    add_text(&m, "email", email);
    svcmsg_add_int(&m, "accept", !!accept);
    return call("SET_CONTACT_EMAIL", &m, NULL);
}

int
bofsvc_review_regform(const char *user, const char *from, uint32_t app_id,
                      int approve, const char *reason)
{
    svcmsg_t m = request(user, from);

    svcmsg_add_int(&m, "app_id", app_id);
    svcmsg_add_int(&m, "approve", !!approve);
    add_text(&m, "deny_reason", reason);
    return call("APPROVE_REGISTRATION_APPLICATION", &m, NULL);
}

int
bofsvc_remove_posts(const char *user, const char *from, const char *community,
                    const char *const *files, int n, const char *reason,
                    int *notified)
{
    svcmsg_t m = request(user, from), reply;
    int removed;

    add_text(&m, "community_name", community);
    for (int i = 0; i < n; i++)
        add_text(&m, "bbs_post_file", files[i]);
    add_text(&m, "reason", reason);
    if (call("BBS_REMOVE_POSTS", &m, &reply) < 0)
        return -1;
    removed = svcmsg_get_int(&reply, "removed", 0);
    *notified = svcmsg_get_int(&reply, "notified", 0);
    svcmsg_free(&reply);
    return removed;
}

int
bofsvc_remove_comments(const char *user, const char *from,
                       const bofsvc_post_t *post, const int *floors, int n,
                       const char *reason, int *notified)
{
    svcmsg_t m = post_request(user, from, post), reply;
    int removed;

    for (int i = 0; i < n; i++)
        svcmsg_add_int(&m, "bbs_floor", floors[i]);
    add_text(&m, "reason", reason);
    if (call("BBS_REMOVE_COMMENTS", &m, &reply) < 0)
        return -1;
    removed = svcmsg_get_int(&reply, "removed", 0);
    *notified = svcmsg_get_int(&reply, "notified", 0);
    svcmsg_free(&reply);
    return removed;
}

int
bofsvc_check_profile(const char *from, const char *field, const char *value)
{
    svcmsg_t m = request(STR_REGNEW, from);

    svcmsg_add_str(&m, "field", field);
    add_text(&m, "value", value);
    return call("CHECK_PROFILE", &m, NULL);
}

int
bofsvc_create_account(const char *from, const bof_bbs_account_t *a, int *person_id,
                      int *approved)
{
    svcmsg_t m = request(a->name, from), reply;

    svcmsg_add_str(&m, "bbs_fhash", a->bbs_fhash);
    svcmsg_add_str(&m, "bbs_bhash", a->bbs_bhash);
    svcmsg_add_str(&m, "display_name", a->display_name);
    svcmsg_add_str(&m, "bbs_realname", a->bbs_realname);
    svcmsg_add_str(&m, "bbs_career", a->bbs_career);
    svcmsg_add_str(&m, "bbs_address", a->bbs_address);
    svcmsg_add_str(&m, "email", a->email);
    svcmsg_add_int(&m, "show_nsfw", !!a->show_nsfw);
    svcmsg_add_int(&m, "bbs_uflag", a->bbs_uflag);
    if (call("CREATE_ACCOUNT", &m, &reply) < 0)
        return -1;
    *person_id = (int)svcmsg_get_int(&reply, "person_id", 0);
    *approved = (int)svcmsg_get_int(&reply, "bbs_approved", 0);
    svcmsg_free(&reply);
    return 0;
}

// Those of a reply after the n in out, which has room for max; how many then.
static int
bad_recipients(const svcmsg_t *reply, bofsvc_bad_recipient_t *out, int n,
               int max)
{
    const char *key, *v;
    size_t pos = 0;

    while (n < max && (v = svcmsg_next(reply, &pos, &key, NULL))) {
        if (strcmp(key, "bad_recipient") == 0)
            strlcpy(out[n].name, v, sizeof(out[n].name));
        else if (strcmp(key, "bad_reason") == 0)
            strlcpy(out[n++].error, v, sizeof(out->error));
    }
    return n;
}

int
bofsvc_check_group_mail(const char *user, const char *from,
                        const char *const *recipients, int n,
                        bofsvc_group_mail_check_t *out,
                        bofsvc_bad_recipient_t *bad)
{
    svcmsg_t m = request(user, from), reply;

    for (int i = 0; i < n; i++)
        svcmsg_add_str(&m, "recipient_name", recipients[i]);
    if (call("BBS_CHECK_GROUP_PRIVATE_MESSAGE", &m, &reply) < 0)
        return -1;
    out->free = svcmsg_get_int(&reply, "bbs_free", 0);
    out->chargeable = svcmsg_get_int(&reply, "bbs_chargeable", 0);
    out->cost = svcmsg_get_int(&reply, "bbs_cost", 0);
    out->can_afford = svcmsg_get_int(&reply, "bbs_can_afford", 0) != 0;
    out->nbad = bad_recipients(&reply, bad, 0, n);
    svcmsg_free(&reply);
    return 0;
}

// protocol.GroupMailBatch
#define GROUP_MAIL_BATCH 50

int
bofsvc_send_group_mail(const char *user, const char *from,
                       const char *const *recipients, int n,
                       const char *title, const char *body, size_t len,
                       bofsvc_bad_recipient_t *failed, int *nfailed)
{
    const char *error = "";
    int sent = 0, next = 0;

    *nfailed = 0;
    while (next < n && !*error) {
        const int start = next;
        svcmsg_t m = request(user, from), reply;

        for (; next < n && next < start + GROUP_MAIL_BATCH; next++)
            svcmsg_add_str(&m, "recipient_name", recipients[next]);
        add_text(&m, "bbs_title", title);
        add_file_text(&m, "content", body, len);
        svcmsg_add_int(&m, "bbs_raw", 1);
        svcmsg_add_int(&m, "bbs_charge", 1);
        if (call("BBS_CREATE_GROUP_PRIVATE_MESSAGE", &m, &reply) < 0) {
            error = last_error;
            next = start;
            break;
        }
        sent += svcmsg_get_int(&reply, "sent", 0);
        *nfailed = bad_recipients(&reply, failed, *nfailed, n);
        svcmsg_free(&reply);
    }
    // Only of the batch without an answer it is not known.
    for (int i = next; i < n; i++) {
        bofsvc_bad_recipient_t *f = &failed[(*nfailed)++];
        strlcpy(f->name, recipients[i], sizeof(f->name));
        strlcpy(f->error, i < next + GROUP_MAIL_BATCH ||
                strcmp(error, BOFSVC_ERR_UNAVAILABLE) != 0 ? error :
                "couldnt_create_private_message", sizeof(f->error));
    }
    return sent;
}

/* ------------------------------------------------------------------------
 * The rules
 * ------------------------------------------------------------------------ */

static bof_error_t
error_of(const char *name)
{
    if (!*name)
        return BOF_OK;
    for (int e = BOF_OK + 1; e < BOF_ERR_MAX; e++)
        if (strcmp(bof_error_name(e), name) == 0)
            return e;
    return BOF_ERR_UNKNOWN;
}

static bof_denial_t
denial_of(const char *name)
{
    for (int d = 0; d < BOF_NUM_DENIALS; d++)
        if (strcmp(bof_denial_name(d), name) == 0)
            return d;
    return BOF_DENIED_ROLE;
}

int
bofsvc_check_abilities(const char *user, const bof_ability_t *abilities, int n,
                       const bof_target_t *target, bof_error_t *errs,
                       bof_denial_t *whys)
{
    svcmsg_t m = request(user, NULL), reply;
    const bof_post_t *post = target ? target->post : NULL;
    const char *key, *v;
    size_t pos = 0;
    int nerrs = 0, nwhys = 0;

    for (int i = 0; i < n; i++) {
        errs[i] = BOF_ERR_BBS_BOF_UNAVAILABLE;
        if (whys)
            whys[i] = BOF_DENIED_NONE;
        svcmsg_add_str(&m, "ability", bof_ability_name(abilities[i]));
    }
    if (target && target->community && target->community->bbs_board_id > 0)
        svcmsg_add_int(&m, "bbs_board_id", target->community->bbs_board_id);
    if (post) {
        time_t made = time4_to_time(get_fhdr_stamp_ts(post->bbs_post_file));
        svcmsg_add_str(&m, "creator_name", post->creator_name);
        svcmsg_add_int(&m, "published_at", made);
        svcmsg_add_int(&m, "hidden", bof_bbs_post_hidden(post));
        svcmsg_add_int(&m, "locked", bof_bbs_post_locked(post));
        svcmsg_add_int(&m, "deleted", post->bbs_post_file[0] == '.' ||
                       post->creator_name[0] == '-');
    }
    if (target && target->person)
        svcmsg_add_str(&m, "person_name", target->person->name);
    if (call_within(BOFSVC_RULES_TIMEOUT_MS, "BBS_CHECK_ABILITIES", &m,
                    &reply) < 0)
        return -1;
    while ((v = svcmsg_next(&reply, &pos, &key, NULL))) {
        if (strcmp(key, "error") == 0 && nerrs < n)
            errs[nerrs++] = error_of(v);
        else if (strcmp(key, "why") == 0 && nwhys < n && whys)
            whys[nwhys++] = denial_of(v);
    }
    svcmsg_free(&reply);
    return nerrs == n ? 0 : -1;
}

int
bofsvc_get_community_access(const char *user, uint8_t *access, int n,
                            int *complete)
{
    svcmsg_t m = request(user, NULL), reply;
    const char *v;
    size_t len = 0;

    if (call_within(BOFSVC_RULES_TIMEOUT_MS, "BBS_GET_COMMUNITY_ACCESS", &m,
                    &reply) < 0)
        return -1;
    v = svcmsg_get(&reply, "access", &len);
    memset(access, 0, n);
    if (v)
        memcpy(access, v, MIN(len, (size_t)n));
    *complete = svcmsg_get_int(&reply, "complete", 0) != 0;
    svcmsg_free(&reply);
    return v ? 0 : -1;
}
