/*
 * bof_svc.h - the client of bof.svc (bof/service/bof), which does what takes
 * several steps (e.g. a post and its poll) once for mbbsd and the web.
 *
 * Texts are in the encoding of mbbsd. The calls return 0, or -1 and then
 * bofsvc_last_error() is the name of the error (Lemmy's, or bbs_*) and
 * bofsvc_last_message() why, for the user, if told ("" if not). They tell
 * bof.svc who the user is: call them for the user logged in only.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef _BOFSVC_H_
#define _BOFSVC_H_

#include <stdint.h>

#include "bof.h"
#include "poll_svc.h"

/* The name of the error when bof.svc does not answer. A write may have been
 * done if it stopped answering in the middle. */
#define BOFSVC_ERR_UNAVAILABLE "bbs_bof_unavailable"

typedef struct bofsvc_petition_t {
    const char *community;      /* the board to post it in */
    /* activity, referendum, new_board, remove_board, add_bm, remove_bm,
     * add_group_lead, remove_group_lead or new_group. */
    const char *type;
    /* By the type; NULL if not used. */
    const char *topic;          /* the activity, question or group */
    const char *board_name;
    const char *board_title, *board_class, *moderators;     /* new_board */
    const char *target_user;    /* remove_bm, remove_group_lead */
    const char *description;    /* lines */
} bofsvc_petition_t;

const char *bofsvc_last_error(void);
const char *bofsvc_last_message(void);

/* Posts a petition by user (from: the address) and opens its signing. file
 * gets the file name of the post. */
int bofsvc_create_petition(const char *user, const char *from,
                           const bofsvc_petition_t *petition,
                           char *file, size_t file_sz);

/* Signs the petition of a post, for or against; again: changes it. listed
 * gets 0 if it is signed but the list in the post could not be written. */
int bofsvc_sign_petition(const char *user, const char *from, int32_t post_id,
                         int support, const char *reason, int *listed);

/* Opens a poll as np says, records it in the modlog, and announces it in a
 * post of the board: post_id, 0 if it could not be posted. The user must
 * moderate the board. */
int bofsvc_create_poll(const char *user, const char *from,
                       const pollsvc_new_t *np, int64_t *id, int32_t *post_id);

/* Votes, if the user may; the message says why not. */
int bofsvc_vote_poll(const char *user, const char *from, int64_t id,
                     const int64_t *choices, int nchoices, const char *comment);

/* Closes a poll early, or cancels it, or all those of a board (returns how
 * many), with the modlog. */
int bofsvc_close_poll(const char *user, const char *from, int64_t id);
int bofsvc_remove_poll(const char *user, const char *from, int64_t id,
                       const char *reason);
int bofsvc_remove_polls(const char *user, const char *from,
                        const char *community, const char *reason);

/* Mutes person in a board for so many days, or (days 0) lets them write
 * again: with the modlog, and a mail to them. notified gets 0 if they could
 * not be told. */
int bofsvc_mute(const char *user, const char *from, const char *community,
                const char *person, int days, const char *reason,
                int *notified);

/* Sets who moderates a board (n userids, in place of those it has) and the
 * notes shown with them (NULL: as they are), with the modlog. Those who lack
 * the permission of moderators get it. The user must run the board: an
 * admin, or an operator of its groups. */
int bofsvc_set_moderators(const char *user, const char *from,
                          const char *community, const char *const *persons,
                          int n, const char *notes);

/* A post, by its board and file name. */
typedef struct bofsvc_post_t {
    const char *community;
    const char *bbs_post_file;
} bofsvc_post_t;

/* Changes the title of a post by its author, or a moderator (then with the
 * modlog). */
int bofsvc_edit_post_title(const char *user, const char *from,
                           const bofsvc_post_t *post, const char *name);

/* What came of a post that was deleted or removed. */
typedef struct bofsvc_gone_t {
    char bbs_archived_path[256];    /* where its content is, "" if lost */
    int bbs_content_result;         /* DELETE_FILE_CONTENT_* */
    int bbs_fee;                    /* the money its author gave back */
    int notified;                   /* removed: its author got it by mail */
} bofsvc_gone_t;

/* The author deletes a post. */
int bofsvc_delete_post(const char *user, const char *from,
                       const bofsvc_post_t *post, bofsvc_gone_t *out);

typedef struct bofsvc_removal_t {
    const char *reason;
    int bbs_keep_record;        /* leaves bbs_title in the list, as boards */
    const char *bbs_title;      /* with many readers do; NULL: the default */
    int bbs_bad_post;           /* the caller makes it one, and mails it */
} bofsvc_removal_t;

/* A moderator removes a post, with the modlog. */
int bofsvc_remove_post(const char *user, const char *from,
                       const bofsvc_post_t *post, const bofsvc_removal_t *how,
                       bofsvc_gone_t *out);

/* A moderator removes n posts of a board by their file names, with one record
 * in the modlog, but those pinned or marked. Returns how many, or -1;
 * notified gets how many authors got theirs by mail (only for few posts). */
int bofsvc_remove_posts(const char *user, const char *from,
                        const char *community, const char *const *files, int n,
                        const char *reason, int *notified);

/* A moderator removes the comments at n floors of a post, with one record in
 * the modlog, but those gone already. Returns how many, or -1; notified gets
 * how many authors got theirs by mail (only for few comments). */
int bofsvc_remove_comments(const char *user, const char *from,
                           const bofsvc_post_t *post, const int *floors, int n,
                           const char *reason, int *notified);

/* Makes email, which the user proved to read, the contact email; accept: also
 * accepts the account by it. Logs it, and mails the email before. */
int bofsvc_set_contact_email(const char *user, const char *from,
                             const char *email, int accept);

/* A mail to many. Someone who does not get it, and the name of the error;
 * BOFSVC_ERR_UNAVAILABLE: not known, bof.svc stopped answering. */
typedef struct bofsvc_bad_recipient_t {
    char name[BOF_PERSON_NAME_SIZE];
    char error[32];
} bofsvc_bad_recipient_t;

typedef struct bofsvc_group_mail_check_t {
    int free, chargeable, cost; /* mails left today, and those past them */
    int can_afford;
    int nbad;
} bofsvc_group_mail_check_t;

/* bad has room for n. */
int bofsvc_check_group_mail(const char *user, const char *from,
                            const char *const *recipients, int n,
                            bofsvc_group_mail_check_t *out,
                            bofsvc_bad_recipient_t *bad);

/* Sends and charges in batches: body is a file as the editor wrote it, and
 * failed has room for n. Returns how many got it; bofsvc_last_error() is why it
 * stopped early, "" if it did not. */
int bofsvc_send_group_mail(const char *user, const char *from,
                           const char *const *recipients, int n,
                           const char *title, const char *body, size_t len,
                           bofsvc_bad_recipient_t *failed, int *nfailed);

/* Whether a new account may have value as field (bbs_realname, bbs_career,
 * bbs_address); if not, bofsvc_last_message() says why. */
int bofsvc_check_profile(const char *from, const char *field,
                         const char *value);

/* Makes the account a (its texts, password hashes, uflag and show_nsfw), whose
 * email the person verified. *approved: see bof_bbs_create_account(). */
int bofsvc_create_account(const char *from, const struct bof_bbs_account_t *a,
                          int *person_id, int *approved);

/* Approves or denies (with a reason) a registration form kept by person.svc,
 * and mails its person. */
int bofsvc_review_regform(const char *user, const char *from, uint32_t app_id,
                          int approve, const char *reason);

/* Whether user may do each of n abilities to target (as bof_can(); of its
 * members only bbs_board_id, the record of the post, and the name of the person
 * are used): errs[i] and, if it is not NULL, whys[i]. If it fails, all of them
 * are BOF_ERR_BBS_BOF_UNAVAILABLE. These two wait for a short time only. */
int bofsvc_check_abilities(const char *user, const bof_ability_t *abilities,
                           int n, const bof_target_t *target,
                           bof_error_t *errs, bof_denial_t *whys);

/* What user is to the board at each place of the board cache (from 1, at
 * access[0]), for lists; 0 for those past the last one. *complete is 0 if it
 * is to be asked again soon. What a byte means is of the site. */
int bofsvc_get_community_access(const char *user, uint8_t *access, int n,
                                int *complete);

#endif
