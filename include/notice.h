#ifndef INCLUDE_NOTICE_H
#define INCLUDE_NOTICE_H

// The notices of penalties (tickets »@³æ, suspensions, accounts removed), from
// templates of the site: for mbbsd, bof.svc and bin/spam_admin.
//
// Everything here is in UTF-8, whatever the program's encoding is.

#include <stdbool.h>
#include <stddef.h>
#include <time.h>

// By the system itself (content.svc, bin/spam_admin): in public, and to who
// got a ticket.
#define FN_SYSTEM_TICKET_POST  "etc/posts/spam_ban"
#define FN_SYSTEM_TICKET_MAIL  "etc/mails/spam_ban"
// By police and SYSOPs, in the BBS or on the web.
#define FN_POLICE_TICKET_POST  "etc/posts/violatelaw"
#define FN_POLICE_TICKET_MAIL  "etc/mails/violatelaw"

// What a template can have, each as {name}; also {site}, BBSMNAME.
typedef struct {
    const char *userid;
    const char *reason;     // put in one line, as titles may have it
    const char *result;     // what was given
    const char *details;    // what was found; NULL: none
    const char *police;     // who gave it; NULL: the system, not for {police}
    time_t time;            // also {date}
} ticket_t;

typedef struct {
    char board[32], title[256], owner[64];
    char *text;             // all of it, with the header
    const char *body;       // in text, after the header
} notice_t;

bool text_is_utf8(const char *s);

// Takes the board, title and owner from the header that text starts with, as
// every post has. Returns what is missing ("header", "author", "board" or
// "title"), or NULL. Mails have no board.
const char *parse_post_header(const char *text, bool mail, notice_t *out);

// Makes the notice of t from the template in path: a post with its header, or
// a mail, in UTF-8 or Big5, after lines of comments (#). Returns 0, or -1 with
// why in err if there is none, or it has no header or a {name} not known.
int notice_from_file(notice_t *out, const char *path, bool mail,
                     const ticket_t *t, char *err, size_t errsz);
// The same, but an error is logged with what was given.
int notice_or_log(notice_t *out, const char *path, bool mail,
                  const ticket_t *t);
void notice_free(notice_t *n);

#endif
