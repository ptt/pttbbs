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

Mails are kept in UTF-8, as Lemmy serves `private_message.content`
(nest.svc keeps posts so too), converted by `fhdr.Codec`, shared with the
other services. A character split by an ANSI color (two colors) becomes
SGR 66. The files of a home and `.DIR` are the BBS encodings (Big5-UAO by
default): written from UTF-8 (`?` for what Big5-UAO lacks), read into
UTF-8 when imported. A byte that is not text is kept as an escape (a
character of the Supplementary Private Use Area-A), written back as it
was, and shown as `?` where UTF-8 is shown (`fhdr.Visible`). So a mail from the
Internet keeps everything it had in the database, whatever mbbsd can
show. What mbbsd sends (`CREATE_PRIVATE_MESSAGE`, `EDIT_PRIVATE_MESSAGE`)
must be of the BBS encodings, else it is refused with
`bbs_invalid_encoding`; an edit that sends the owner or title as the mail
renders them (a mark, say) keeps them whole.

Besides Lemmy's fields, a record has the PTT ones as fields of their own:
the file name (`M.*`, which names a mail within its mailbox, as `.DIR`
does), the owner and title as listed, the date (`MM/DD`), `bbs_marked`,
`bbs_replied`, `bbs_multi` and the `multi` of `fileheader_t` (money),
the size of the content and of its file. The `fileheader_t` of `.DIR` and
of the wire is made from them; `FILE_READ` is `read`.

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
| `M next` | next id (of records and contents) |
| `M version` | layout (3; layouts 1 and 2 keyed mailboxes by userid and contents by hash: import again) |
| `E` box `\0` id (8 bytes, big endian) | record |
| `F` box `\0` filename | id |
| `I` id | box |
| `B` sha256 | references, size, content id |
| `C` content id (8 bytes) index (4 bytes) | content (UTF-8), 256 KB per key |
| `S` box | counts: mails, unread, bytes of the files, trash (`BBS_STAT_MAILBOX`; written with each change, checked by `VERIFY`) |

box is lower(userid) `#` the firstlogin of the account in 8 hex digits
(Lemmy's `person.published`): mailbox.svc looks it up in `.PASSWDS` for
each command, so a new account of a userid never sees the mails of the
one before, even when `BBS_DROP_MAILBOX` failed as that was deleted.
`VERIFY` lists the mailboxes of accounts gone and `fix` drops them.
Contents are deduplicated by their SHA-256 but keyed by an id, so that
the bulk of the data is written in order.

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

### Moving a running site

A mailbox is imported, then live: `Import` records the time and size of
`.DIR` and does not write it, so the old mbbsd may keep writing the files
meanwhile. The first command on a mailbox makes it live
(`BBS_ENSURE_MAILBOX`, `store/state.go`): imported again from its files if
`.DIR` changed since (a cut import too), and with `import_on_use` one never
imported is imported then. Only live mailboxes are changed by mailbox.svc;
`.DIR` is written from the database when a mailbox becomes live with
records of missing files. `mailbox.ctl import-all -changed` makes every home
live, without locking. A mailbox with no state is live (imported before
states were kept, or new). Steps in [RUNBOOK.md](RUNBOOK.md).

### Mail files and the file cache

On ptt2 the files of the homes took 92 GB for 12.8 million mails that the
database keeps in 25 GB: a file per mail takes at least a block, and a mail
sent to many people is a file each. A mail's content never changes once it
is sent, so readers get it from a cache of files named by its hash (as the
gem areas do, `service/filecache`): `GET_PRIVATE_MESSAGE_CACHED` writes the
content once to `$BBSHOME/cache/mail/<2 hex>/<sha256>` (`file_cache_dir`,
up to `file_cache_size`, 1G) and answers its path, which every mbbsd
shares; the least recently used go. mbbsd reads mails through
`bof_bbs_private_message_path()` (`mail_file()`), which falls back to the
file in the home, and mailer.svc packs a home with the mails its files lack.

With `mail_files = false` mailbox.svc writes no mail files: a home keeps
only `.DIR` (128 bytes a mail), whose file names stay the keys of the mails.
`mailbox.ctl prune-files <id>|-all` removes the files already there (only
those whose content the database has). Turn it off only after every mbbsd
reads through the cache: older ones read the files.

mailbox.svc counts each command (how many, failed, microseconds summed and
the longest) and what it writes to the cache: mail files (`files`,
`file_bytes`), hard links of copies (`links`), files `removed`, and `.DIR`
records appended, replaced, removed, whole rewrites and their bytes, and
renders. It appends them as a line of JSON a day (and when it stops) to
`$BBSHOME/log/mailbox.stats.jsonl`; `mailbox.ctl stats` shows them since.
These tell what keeping the cache costs, e.g. to decide which mailboxes
need it.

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
word. Headers and contents go over the wire in the BBS encodings (headers
in the memory encoding, contents in the storage encoding), as mbbsd and the
tools use them; `CREATE_PRIVATE_MESSAGE_UTF8` and `GET_PRIVATE_MESSAGE ...
utf8` take and give UTF-8 as the database keeps it. Records go over the
wire as 216 bytes, little endian:

```c
struct mail_entry {               /* 216 bytes */
    fileheader_t header;          /* as in .DIR, memory encoding */
    uint64_t id;                  /* private_message.id */
    uint64_t bytes;               /* size of the file in the home */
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
| `CREATE_PRIVATE_MESSAGE_UTF8 <mailbox> <creator> <recipient> <filemode> <owner bytes> <title bytes> <content bytes>` + owner + title + content, all UTF-8 | `OK`, record. As mailer.svc delivers mails from the Internet with `CONFIG_MAILBOX`, so nothing is lost to Big5 before the database |
| `EDIT_PRIVATE_MESSAGE <mail> <bytes or -1>` + header [+ content] | `OK`, record: the header but its file name, and the content unless -1 |
| `MARK_PRIVATE_MESSAGE_AS_READ <mailbox> <filename or *> <0 or 1>` | `OK <changed>` |
| `BBS_SET_MAIL_MODES <mail> <set> <clear>` (filemode bits, decimal; cleared, then set) | `OK`, record |
| `DELETE_PRIVATE_MESSAGE <mailbox> <by> <n>`, then n lines of file names | `OK <deleted>` (to the trash) |
| `BBS_RESTORE_PRIVATE_MESSAGE <mail>` | `OK`, record |
| `BBS_PURGE_PRIVATE_MESSAGES <days>` or `BBS_PURGE_PRIVATE_MESSAGES <mail>` | `OK <n>` |
| `GET_PRIVATE_MESSAGES <mailbox> <inbox or trash> [<unread_only> [<offset> [<limit>]]]` | `OK <total> <n>`, n records: the inbox by id, the trash last deleted first; `limit` 0 or less is all |
| `GET_PRIVATE_MESSAGE <mail> [utf8]` | `OK <bytes>`, record, content (in the trash too): as the file in the home, or UTF-8 |
| `BBS_STAT_MAILBOX <mailbox>` | `OK <mails> <unread> <bytes> <trash>` |
| `BBS_RENDER_MAILBOX <mailbox>` | `OK <mails> <files restored>` |
| `BBS_IMPORT_MAILBOX <mailbox> [replace] [nosync]` | `OK <mails> <missing>`: from the cache files; `bbs_mailbox_exists` unless empty or `replace`; `bbs_couldnt_find_mailbox` if there is no such account; `nosync` commits without a sync (then `BBS_SYNC`) |
| `BBS_SYNC` | `OK`: the commits so far are durable |
| `BBS_DROP_MAILBOX <mailbox>` | `OK <n>` (with its trash, for good; of every account of that userid) |
| `BBS_EXPORT_MAILBOX <mailbox> <dir>` | `OK <mails> <files written>`: the files of the mails (not of the trash) of every account of that userid that are missing in dir (absolute), as in a home; for an account deleted, whose home is kept as purged, before `BBS_DROP_MAILBOX` |
| `BBS_RENAME_MAILBOX <from> <to>` | `OK <n>` (creator, recipient and deleted_by naming `from` too) |
| `BBS_MAILBOXES` | `OK <n>`, a mailbox per line |
| `VERIFY [fix]` | `OK <ok> <records> <blobs> <n>`, n problems |
| `BACKUP [<name> or <abs path>]` | `OK <dir>` (Pebble checkpoint) |
| `BBS_LOCK_MAILBOX <mailbox or *> [reason]` | `OK`: changes of the mailbox (or of all) fail with `bbs_mailbox_locked` until unlocked; reads and the `BBS_*_MAILBOX`, `VERIFY` and `BACKUP` admin commands still work. Kept over restarts. |
| `BBS_UNLOCK_MAILBOX <mailbox or *>` | `OK <0 or 1>` (whether it was locked) |
| `BBS_MAILBOX_LOCKS` | `OK <n>`, n lines `<mailbox> <since> <reason>` |
| `METRICS` | `OK <bytes>`, Pebble's metrics |
| `GET_PRIVATE_MESSAGE_CACHED <mailbox> <filename>` | `OK <bytes> <file>`: the content (storage encoding) in a shared file not to change; or `OK <bytes> -`, then the content |
| `BBS_SEARCH_PRIVATE_MESSAGES <bytes>` + JSON | `OK <count> <deleted>`, then `<count>` TSV lines (`id`, `mailbox`, `filename`, `creator`, `published`, `state`, `size`, `title`). Searches across mailboxes by creator, mailbox, time, keyword or regexp; with `bbs_delete_by`, moves matches to their mailboxes' trash |
| `BBS_ENSURE_MAILBOX <mailbox>` | `OK <1 if imported for it>`: the mailbox live, imported again if its `.DIR` changed since its import |
| `BBS_PRUNE_FILES <mailbox>` | `OK <files removed>`: the mail files of the home, not `.DIR` |
| `STATS` | `OK <bytes>`, the counts of the commands and the cache writes as JSON (svcstats) |

## Locks

A lock (as nest.svc's `lock-community`, a PTT feature that Lemmy does not
have) keeps people, mailer.svc and the tools from changing a mailbox while
it is imported or put back: mails from the Internet are then refused for
now, and the MTA sends them again later. `*` (`-all` of mailbox.ctl) locks
every mailbox; `mailbox.ctl import-all` takes it by itself, so no mail
comes into a mailbox before it is imported (which would then be skipped as
imported).

## mailbox.ctl

```
mailbox.ctl import-all [-j 8]     # every home/*/* with a .DIR (existing skipped), all locked
mailbox.ctl import <id> [-replace]
mailbox.ctl render <id>           # .DIR again from the database
mailbox.ctl render -all [-j 8]
mailbox.ctl ls <id> [-trash]
mailbox.ctl cat [-utf8] <id> <M.file>   # as in the home, or as kept (UTF-8)
mailbox.ctl stat <id>
mailbox.ctl trash <id>
mailbox.ctl restore <id> <M.file>
mailbox.ctl purge -days 30        # for cron
mailbox.ctl purge <id> <M.file>
mailbox.ctl mailboxes
mailbox.ctl rename <from> <to>    # the database only; mbbsd moves the home
mailbox.ctl drop <id>
mailbox.ctl lock <id|-all> [reason]; mailbox.ctl unlock <id|-all>; mailbox.ctl locks
mailbox.ctl verify [-fix]
mailbox.ctl metrics
mailbox.ctl backup [name]
mailbox.ctl daily-backup          # for cron, see [backup] of sample/etc/mailbox.svc.conf
mailbox.ctl verify-backup <dir>
mailbox.ctl extract-backup -list [id] <dir>
mailbox.ctl extract-backup [-o DIR] [-trash] [-published N] <id> <dir>
```

`etc/mailbox.svc.conf` (`sample/etc/mailbox.svc.conf`) sets the flags of
mailbox.svc and, in `[backup]`, the defaults of `daily-backup`. A backup is
a Pebble checkpoint: to put it back, stop mailbox.svc and copy it as
`db/mailbox.db/mailbox.pebble`. `extract-backup` reads a backup read only,
without mailbox.svc (as gem.ctl and nest.ctl do), and writes one mailbox
(or its trash) as a home has it: `.DIR` and the mail files. A backup has
no accounts, so an id that had several (deleted and registered again) is
picked by its firstlogin with `-published` (default the last).

## Switching

Stop the BBS, start mailbox.svc, `mailbox.ctl import-all`, build with
`CONFIG_MAILBOX` in `pttbbs.conf` and start the BBS. The files stay as they
are, so switching back is building without `CONFIG_MAILBOX` (mails
changed meanwhile are in the cache too; the trash is not).
