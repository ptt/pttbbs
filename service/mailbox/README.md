# mailbox.svc

mailbox.svc keeps the mailboxes of people with `CONFIG_MAILBOX`: a Pebble
database is the mailbox, and `home/<c>/<id>/.DIR` with the mails (`M.*`) is
its cache. Mails from and to the Internet are mailbox.svc's (`service/mailer`),
which delivers into mailbox.svc as any other client. Operations are in
[RUNBOOK.md](RUNBOOK.md).

It is a service of its own, not part of mailbox.svc, so that parsing mails
from the Internet, packing homes and SMTP never take the mailboxes down,
and mailbox.svc can be restarted or reconfigured while mailboxes keep working.

## Model

A mail is Lemmy's `private_message`: a global serial `id` (never reused),
`creator` and `recipient` (BBS userids; empty for a mail from the Internet
or the system, whose sender is only in the header), `published`, `updated`,
`read` and `deleted`.

Deliberate deviation from Lemmy: Lemmy keeps a message once, and only its
creator may delete it. PTT keeps a copy per mailbox, the recipient's and
the sender's own copy ("saved copy", `mail_save_memo()`), each read, marked
and deleted on its own, as Reddit's inbox and sent. So a record is a
message **in a mailbox** (`bbs_mailbox`); copies share the same content
(SHA-256, stored once) and their cache files are hard links. A copy made by
`copy_of` points at the record it was copied from (`bbs_copy_of`).

Each record keeps the `fileheader_t` of `.DIR` as it is (128 bytes, in the
memory encoding): the file name (`M.*`), owner, date, title and filemode
(`FILE_READ`, `FILE_MARKED`, `FILE_REPLIED`, `FILE_MULTI`). The file name
names a mail within its mailbox, as `.DIR` does.

The order of a mailbox is the order of the ids (when the mails came), as
`.DIR` appends.

## Trash

A deleted mail is not removed: it goes to the trash of its mailbox
(Lemmy's `deleted`), with who deleted it and when, as gem.svc's trash. It
leaves `.DIR` and its cache file is removed. `BBS_RESTORE_PRIVATE_MESSAGE`
puts it back where it was (by its id); `BBS_PURGE_PRIVATE_MESSAGES <days>`
(`mailbox.ctl purge -days 30`, for cron) removes for good what has been in a
trash for longer. mbbsd's recycle bin of the mailbox (`~`) is this trash.

## Keys

One Pebble database, `$BBSHOME/db/mailbox.db/mailbox.pebble`:

| Key | Value |
|---|---|
| `M next` | next id |
| `M version` | layout of the keys (1) |
| `E` lower(mailbox) `\0` id (8 bytes, big endian) | record |
| `F` lower(mailbox) `\0` filename | id |
| `I` id | lower(mailbox) |
| `B` sha256 | references, size |
| `C` sha256 index (4 bytes) | content, 256 KB per key |

## Cache

mailbox.svc is the only writer of the cache: after a change is committed it
writes the mail file and updates `.DIR` with the functions of libcmbbs
(`append_fileheader()` and friends: the same locks as mbbsd, and the
conversion of the storage encoding). `BBS_RENDER_MAILBOX` writes `.DIR`
again from the database and restores missing files. mbbsd and the tools
read the cache as before and write through BoF (`bof_*_private_message()`,
bof/include/bof.h), which sends the commands below.

A new mail alerts its recipient if online (`ALERT_NEW_MAIL`) unless it is
created read (`FILE_READ`).

## Protocol

`$BBSHOME/run/mailbox.svc.sock` (0660). One command per connection: a
line of words separated by single spaces, then the payload it announces.
The reply is `OK ...` (and its payload) or `ERR <code> [detail]`, with
Lemmy's names (`couldnt_find_private_message`,
`couldnt_create_private_message`, `couldnt_update_private_message`,
`invalid_body_field`) and `bbs_` ones (`bbs_couldnt_find_mailbox`,
`bbs_mailbox_exists`, `bbs_storage_error`, `bbs_bad_request` for a
malformed command).

A mailbox is a BBS userid (case-insensitive; records keep it as
registered). A mail is `<mailbox> <filename>`. `-` stands for an empty
word. Records go over the wire as 216 bytes, little endian:

```c
struct mail_entry {               /* 216 bytes */
    fileheader_t header;          /* as in .DIR, memory encoding */
    uint64_t id;                  /* private_message.id */
    uint64_t bytes;               /* size of the content */
    int64_t  published;
    int64_t  updated;             /* 0 if never edited */
    int64_t  deleted_at;          /* 0 unless in the trash */
    char     creator[16];         /* userid or empty */
    char     recipient[16];       /* userid or empty */
    char     deleted_by[16];      /* userid or empty */
};
```

| Command | Reply |
|---|---|
| `PING` | `PONG` |
| `CREATE_PRIVATE_MESSAGE <mailbox> <creator> <recipient> <bytes> [<copy_of mailbox> <copy_of filename>]` + header + content | `OK`, record. The header gives owner, title, filemode and multi; the file name, date and modified time are made by mailbox.svc. With `copy_of`, `bytes` is 0 and the content is that mail's (a hard link in the cache). |
| `EDIT_PRIVATE_MESSAGE <mail> <bytes or -1>` + header [+ content] | `OK`, record: the header but its file name, and the content unless -1 |
| `MARK_PRIVATE_MESSAGE_AS_READ <mailbox> <filename or *> <0 or 1>` | `OK <changed>` |
| `BBS_SET_MAIL_MODES <mail> <set> <clear>` (filemode bits, decimal; cleared, then set) | `OK`, record |
| `DELETE_PRIVATE_MESSAGE <mailbox> <by> <n>`, then n lines of file names | `OK <deleted>` (to the trash) |
| `BBS_RESTORE_PRIVATE_MESSAGE <mail>` | `OK`, record |
| `BBS_PURGE_PRIVATE_MESSAGES <days>` or `BBS_PURGE_PRIVATE_MESSAGES <mail>` | `OK <n>` |
| `GET_PRIVATE_MESSAGES <mailbox> <inbox or trash> [<unread_only> [<offset> [<limit>]]]` | `OK <total> <n>`, n records: the inbox by id, the trash last deleted first; `limit` 0 or less is all |
| `GET_PRIVATE_MESSAGE <mail>` | `OK <bytes>`, record, content (in the trash too) |
| `BBS_STAT_MAILBOX <mailbox>` | `OK <mails> <unread> <bytes> <trash>` |
| `BBS_RENDER_MAILBOX <mailbox>` | `OK <mails> <files restored>` |
| `BBS_IMPORT_MAILBOX <mailbox> [replace]` | `OK <mails> <missing>`: from the cache files; `bbs_mailbox_exists` unless empty or `replace` |
| `BBS_DROP_MAILBOX <mailbox>` | `OK <n>` (with its trash, for good) |
| `BBS_RENAME_MAILBOX <from> <to>` | `OK <n>` (creator, recipient and deleted_by naming `from` too) |
| `BBS_MAILBOXES` | `OK <n>`, a mailbox per line |
| `VERIFY [fix]` | `OK <ok> <records> <blobs> <n>`, n problems |
| `BACKUP [<name> or <abs path>]` | `OK <dir>` (Pebble checkpoint) |
| `BBS_LOCK_MAILBOX <mailbox or *> [reason]` | `OK`: changes of the mailbox (or of all) fail with `bbs_mailbox_locked` until unlocked; reads and the `BBS_*_MAILBOX`, `VERIFY` and `BACKUP` admin commands still work. Kept over restarts. |
| `BBS_UNLOCK_MAILBOX <mailbox or *>` | `OK <0 or 1>` (whether it was locked) |
| `BBS_MAILBOX_LOCKS` | `OK <n>`, n lines `<mailbox> <since> <reason>` |
| `METRICS` | `OK <bytes>`, Pebble's metrics |

## Locks

A lock (as nest.svc's `lock-community`, a PTT feature that Lemmy does not
have) keeps people, mailer.svc and the tools from changing a mailbox while it
is imported or put back: mails from the Internet are then refused for now,
and the MTA sends them again later. `*` locks every mailbox;
`mailbox.ctl import-all` takes it by itself, so no mail comes into a
mailbox before it is imported (which would then be skipped as imported).

## mailbox.ctl

```
mailbox.ctl import-all [-j 8]     # every home/*/* with a .DIR (existing skipped), all locked
mailbox.ctl import <id> [-replace]
mailbox.ctl render <id>           # .DIR again from the database
mailbox.ctl render -all [-j 8]
mailbox.ctl ls <id> [-trash]
mailbox.ctl cat <id> <M.file>
mailbox.ctl stat <id>
mailbox.ctl trash <id>
mailbox.ctl restore <id> <M.file>
mailbox.ctl purge -days 30        # for cron
mailbox.ctl purge <id> <M.file>
mailbox.ctl mailboxes
mailbox.ctl rename <from> <to>    # the database only; mbbsd moves the home
mailbox.ctl drop <id>
mailbox.ctl lock <id|'*'> [reason]; mailbox.ctl unlock <id|'*'>; mailbox.ctl locks
mailbox.ctl verify [-fix]
mailbox.ctl metrics
mailbox.ctl backup [name]
mailbox.ctl daily-backup          # for cron, see [backup] of sample/etc/mailbox.svc.conf
mailbox.ctl verify-backup <dir>
```

`etc/mailbox.svc.conf` (`sample/etc/mailbox.svc.conf`) sets the flags of
mailbox.svc and, in `[backup]`, the defaults of `daily-backup`. A backup is
a Pebble checkpoint: to put it back, stop mailbox.svc and copy it as
`db/mailbox.db/mailbox.pebble`.

## Switching

Stop the BBS, start mailbox.svc, `mailbox.ctl import-all`, build with
`CONFIG_MAILBOX` in `pttbbs.conf` and start the BBS. The files stay as they
are, so switching back is building without `CONFIG_MAILBOX` (mails
changed meanwhile are in the cache too; the trash is not).
