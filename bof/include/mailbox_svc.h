/*
 * mailbox.h - the client of mailbox.svc (bof/service/mailbox), which keeps the
 * mailboxes with CONFIG_MAILBOX: the files of a mailbox (home/<c>/<id>/.DIR
 * and M.*) are its cache, which mailbox.svc alone writes.
 *
 * mbbsd and the tools change mails through BoF (bof_*_private_message() of
 * bof/include/bof.h), which calls these, also the mailbox_*() of whole
 * mailboxes as an account is removed, renamed or restored
 * (bof_bbs_purge_person() and friends).
 * See bof/service/mailbox/README.md for the protocol, which is UTF-8:
 * header texts stay UTF-8, while raw mail content is converted between
 * UTF-8 and the storage encoding.
 *
 * Calls return 0 (or a count) on success and -1 on failure;
 * mailbox_last_error() is then the error of mailbox.svc
 * ("couldnt_find_private_message", ...) or of the connection.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#ifndef INCLUDE_MAILBOX_H
#define INCLUDE_MAILBOX_H

#include <stddef.h>
#include <stdint.h>

#include "bof.h"

/* A mail, its header texts in UTF-8. */
typedef struct mail_entry_t {
    bof_post_t header;
    uint64_t id;            /* private_message.id */
    uint64_t bytes;         /* size of the content */
    int64_t  published;
    int64_t  updated;       /* 0 if never edited */
    int64_t  deleted_at;    /* 0 unless in the trash */
    char     creator[16];
    char     recipient[16];
    char     deleted_by[16];
} mail_entry_t;

/* Error codes of mailbox.svc that callers act on. */
#define MAILBOX_ERR_NOT_FOUND  "couldnt_find_private_message"
#define MAILBOX_ERR_NO_MAILBOX "bbs_couldnt_find_mailbox"
#define MAILBOX_ERR_EXISTS     "bbs_mailbox_exists"
#define MAILBOX_ERR_LOCKED     "bbs_mailbox_locked"

/* Talks to mailbox.svc at path (NULL: $BBSHOME/run/mailbox.svc.sock). */
void mailbox_set_socket(const char *path);

/* The last error ("" if none), and whether it has the code. */
const char *mailbox_last_error(void);
int mailbox_last_error_is(const char *code);

/* A new mail in mailbox (header: creator_name, name, bbs_modes and
 * bbs_money) with
 * content, or the content of the mail copy_file of copy_mailbox (content
 * NULL). creator and recipient may be NULL. The record is put in out. */
int mailbox_create(const char *mailbox, const char *creator,
                   const char *recipient, const bof_post_t *header,
                   const void *content, size_t len, const char *copy_mailbox,
                   const char *copy_file, mail_entry_t *out);
/* Changes the header (but its file name) and the content (unless NULL) of
 * a mail; the record in out. */
int mailbox_edit(const char *mailbox, const char *filename,
                 const bof_post_t *header, const void *content, size_t len,
                 mail_entry_t *out);
/* Marks a mail (or all, filename "*") read (or unread). Returns how many
 * changed. */
int mailbox_mark_read(const char *mailbox, const char *filename, int read);
/* Sets and clears filemode bits of a mail; the record in out. */
int mailbox_set_modes(const char *mailbox, const char *filename,
                      uint16_t set, uint16_t clear, mail_entry_t *out);
/* Moves mails to the trash. Returns how many. */
int mailbox_delete(const char *mailbox, const char *by,
                   const char *const *filenames, int n);
/* Puts a mail of the trash back; the record in out. */
int mailbox_restore(const char *mailbox, const char *filename,
                    mail_entry_t *out);
/* Lists up to limit mails of the mailbox (trash: of its trash) from
 * offset. Returns the number listed; *total (if given) counts all. */
int mailbox_list(const char *mailbox, int trash, int unread_only, int offset,
                 int limit, mail_entry_t *out, int *total);
/* A mail (also in the trash): its record and content in the storage
 * encoding, to free() (NUL terminated, its length in *len). */
char *mailbox_get(const char *mailbox, const char *filename,
                  mail_entry_t *out, size_t *len);
/* A mail as a file to read (as in the home), its path in out: the file
 * cache of mailbox.svc (returns 1; shared, do not change or remove it), or
 * else fpath, written (returns 0). */
int mailbox_get_cached(const char *mailbox, const char *filename,
                       const char *fpath, char *out, size_t outsz);
/* The counts of a mailbox. */
int mailbox_stat(const char *mailbox, int *mails, int *unread,
                 uint64_t *bytes, int *trash);

/* Whole mailboxes: .DIR again from mailbox.svc; from the files (replace: even
 * if mailbox.svc has it); removed with its trash; renamed. Return a count. */
int mailbox_render(const char *mailbox);
int mailbox_import(const char *mailbox, int replace);
int mailbox_drop(const char *mailbox);
/* The files of the mails (not of the trash) of every account of the userid
 * mailbox that are missing in dir (absolute), as in a home: for an account
 * deleted, before mailbox_drop(). Returns the mails. */
int mailbox_export(const char *mailbox, const char *dir);
int mailbox_rename(const char *from, const char *to);

#endif /* INCLUDE_MAILBOX_H */
