/*
 * The client of poll.svc (bof/client/pollsvc.c) against a running poll.svc:
 * test_pollsvc_c_client <socket>. Strings are Big5, as mbbsd sends them.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "poll_svc.h"

static int failures;

#define EXPECT(cond)                                                       \
    do {                                                                   \
        if (!(cond)) {                                                     \
            fprintf(stderr, "%s:%d: expected %s (last error: %s)\n",       \
                    __FILE__, __LINE__, #cond, pollsvc_last_error());      \
            failures++;                                                    \
        }                                                                  \
    } while (0)

#define VOTE_B5 "\xa7\xeb\xb2\xbc"      /* "vote" in Big5 */
#define OPT_A   "\xa5\xd2"              /* first heavenly stem */
#define OPT_B   "\xa4\x41"              /* second heavenly stem */

int
main(int argc, char **argv)
{
    const char *opts[] = { OPT_A, OPT_B, "c" };
    const char body[] = "\x1b[1;33m" VOTE_B5 "\x1b[m\nline 2\n";
    pollsvc_new_t np = {
        .board = "Test", .title = VOTE_B5 " test", .body = body, .body_len = strlen(body),
        .close_at = time(NULL) + 3600, .max_choices = 2,
        .log_voter = 1, .log_choice = 1,
        .noptions = 3, .options = opts,
    };
    pollsvc_brief_t list[8];
    pollsvc_poll_t p;
    int64_t id = 0, due[8];

    if (argc != 2) {
        fprintf(stderr, "usage: %s <socket>\n", argv[0]);
        return 2;
    }
    pollsvc_set_socket(argv[1]);

    EXPECT(pollsvc_create(5, 77, &np, &id) == 0 && id > 0);
    EXPECT(pollsvc_set_post(id, 123) == 0);
    EXPECT(pollsvc_list(5, 9, list, 8) == 1);
    EXPECT(list[0].id == id && list[0].max_choices == 2 &&
           list[0].post_id == 123 && !list[0].voted);
    EXPECT(strcmp(list[0].title, VOTE_B5 " test") == 0);
    EXPECT(pollsvc_has_unvoted(5, 9) == 1);
    EXPECT(pollsvc_has_unvoted(6, 9) == 0);

    EXPECT(pollsvc_get(id, 9, &p) == 0);
    EXPECT(p.community_id == 5 && p.creator == 77 && !p.closed_status);
    EXPECT(strcmp(p.board, "Test") == 0);
    EXPECT(p.noptions == 3 && strcmp(p.options[1].text, OPT_B) == 0);
    EXPECT(p.body && strcmp(p.body, body) == 0);
    EXPECT(p.log_voter && !p.log_ip && p.log_choice);
    int64_t choices[] = { p.options[0].id, p.options[2].id };
    pollsvc_poll_free(&p);

    EXPECT(pollsvc_vote(id, 9, choices, 2, "1.2.3.4", "good\n") == 0);
    EXPECT(pollsvc_vote(id, 9, choices, 1, NULL, NULL) < 0 &&
           pollsvc_last_error_is(POLLSVC_ERR_ALREADY_VOTED));
    EXPECT(pollsvc_vote(id, 10, choices, 0, NULL, NULL) < 0 &&
           pollsvc_last_error_is(POLLSVC_ERR_BAD_CHOICE));
    EXPECT(pollsvc_has_unvoted(5, 9) == 0);
    EXPECT(pollsvc_skip(id, 10) == 0);
    EXPECT(pollsvc_list(5, 10, list, 8) == 1 && list[0].skipped);

    EXPECT(pollsvc_close(id) == 0);
    EXPECT(pollsvc_close(id) < 0 && pollsvc_last_error_is(POLLSVC_ERR_CLOSED));
    EXPECT(pollsvc_results(id, &p) == 0);
    EXPECT(p.closed_status && p.voters == 1 && p.noptions == 3);
    EXPECT(p.options[0].votes == 1 && p.options[1].votes == 0 &&
           p.options[2].votes == 1);
    EXPECT(p.nlogged == 1 && p.logged[0].person == 9 &&
           p.logged[0].nchoices == 2 && p.logged[0].ip[0] == '\0');
    EXPECT(p.ncomments == 1 && strcmp(p.comments[0].text, "good\n") == 0);
    pollsvc_poll_free(&p);

    // A dual-color character (split by SGR) comes back as SGR 66.
    const char dual[] = "\x1b[1;31m\xa7\x1b[1;33m\xeb\x1b[m\n";
    int64_t id2 = 0;
    np.body = dual;
    np.body_len = strlen(dual);
    EXPECT(pollsvc_create(5, 77, &np, &id2) == 0);
    EXPECT(pollsvc_get(id2, 0, &p) == 0 && p.body &&
           strcmp(p.body, "\x1b[1;31;66;1;33m\xa7\xeb\x1b[m\n") == 0);
    pollsvc_poll_free(&p);
    EXPECT(pollsvc_remove_community(5) == 1);
    EXPECT(pollsvc_remove(id2) < 0 && pollsvc_last_error_is(POLLSVC_ERR_CLOSED));

    EXPECT(pollsvc_due_reports(due, 8) == 1 && due[0] == id);
    EXPECT(pollsvc_ack_report(id, 456) == 0);
    EXPECT(pollsvc_due_reports(due, 8) == 0);
    EXPECT(pollsvc_get(id + 100, 0, &p) < 0 &&
           pollsvc_last_error_is(POLLSVC_ERR_NOT_FOUND));

    // A petition: found by its post, signed again in place, never reported.
    int64_t pet = 0;
    np.kind = "petition";
    np.petition_type = "new_board";
    np.post_id = 789;
    np.max_choices = 1;
    np.noptions = 2;
    np.log_ip = 1;
    EXPECT(pollsvc_create(5, 77, &np, &pet) == 0);
    EXPECT(pollsvc_list(5, 9, list, 8) == 0);
    EXPECT(pollsvc_get_by_post(789, 9, &p) == 0);
    EXPECT(p.b.id == pet && strcmp(p.kind, "petition") == 0 &&
           strcmp(p.petition_type, "new_board") == 0 && !p.b.voted);
    int64_t yes = p.options[0].id, no = p.options[1].id;
    pollsvc_poll_free(&p);
    EXPECT(pollsvc_vote(pet, 9, &yes, 1, "1.2.3.4", VOTE_B5) == 0);
    EXPECT(pollsvc_vote(pet, 9, &no, 1, "1.2.3.5", OPT_A) == 0);
    EXPECT(pollsvc_results(pet, &p) == 0);
    EXPECT(p.nlogged == 1 && p.logged[0].person == 9 &&
           p.logged[0].nchoices == 1 && p.logged[0].choices[0] == no &&
           strcmp(p.logged[0].ip, "1.2.3.5") == 0);
    EXPECT(p.ncomments == 1 && strcmp(p.comments[0].text, OPT_A) == 0);
    pollsvc_poll_free(&p);
    EXPECT(pollsvc_get_by_post(790, 9, &p) < 0 &&
           pollsvc_last_error_is(POLLSVC_ERR_NOT_FOUND));
    EXPECT(pollsvc_close(pet) == 0);
    EXPECT(pollsvc_due_reports(due, 8) == 0);

    pollsvc_set_socket("/nonexistent/poll.svc.sock");
    EXPECT(pollsvc_has_unvoted(5, 9) < 0 &&
           pollsvc_last_error_is(POLLSVC_ERR_UNAVAILABLE));

    printf("%s\n", failures ? "FAIL" : "PASS");
    return failures ? 1 : 0;
}
