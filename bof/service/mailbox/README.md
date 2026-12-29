# mailbox.svc

mailbox.svc keeps the mailboxes of people with `CONFIG_MAILBOX`: a Pebble
database is the mailbox, and `home/<c>/<id>/.DIR` with the mails (`M.*`) is
its cache. Mails from and to the Internet are mailbox.svc's (`bof/service/mailer`),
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
(nest.svc keeps posts so too), and the protocol is UTF-8 as with the other
services. A character split by an ANSI color (two colors) becomes SGR 66.
The files of a home and `.DIR` are the cache, in the BBS encodings
(Big5-UAO by default): written from UTF-8 by `siteapi.Codec` (`?` for what
Big5-UAO lacks), read into UTF-8 when imported. The C client
(bof/client/mailbox.c) converts what mbbsd has and gives it back the BBS
encodings. A byte that is not text is kept as an escape (a character of the
Supplementary Private Use Area-A), written back as it was, and shown as `?`
where UTF-8 is shown (`svctext.Visible`); mailbox.svc logs which mail and
field had them. So a mail keeps everything it had, whatever mbbsd can show.
Text that is not UTF-8 is refused with `bbs_invalid_encoding`. An edit
whose owner or title renders as the kept one (mbbsd sends back what it
shows, cut to `fileheader_t`) keeps it whole.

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
puts it back where it was (by its id); `BBS_PURGE_OLD_PRIVATE_MESSAGES`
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
gem areas do, `bof/lib/filecache`): `BBS_GET_CACHED_PRIVATE_MESSAGE` writes the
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

`$BBSHOME/run/mailbox.svc.sock`, messages of `bof/lib/svcmsg` (with `PING` and
`STATUS`, `bof/lib/svcrpc`). Texts are UTF-8; a mailbox (`bbs_mailbox`) is a
userid in any case, and a mail is named by its mailbox and its file name
(`bbs_mail_file`). Errors: `bbs_bad_request`, `couldnt_find_private_message`,
`bbs_couldnt_find_mailbox`, `bbs_mailbox_exists`, `bbs_mailbox_locked`,
`bbs_invalid_encoding`, `invalid_body_field`, `bbs_storage_error`.

A mail is these fields, those that are empty or 0 left out; a list repeats
them, each mail beginning with its `id`: `id`, `bbs_mailbox`, `bbs_mail_file`,
`name` (the title), `bbs_owner` (the sender as listed), `creator_name`,
`recipient_name`, `published_at`, `updated_at`, `deleted_at` (in the trash),
`bbs_deleted_by`, `bbs_date` (as listed), `bbs_modes` and `bbs_money`
(`fileheader_t.filemode` and `multi`), `bbs_bytes` (of the file in the home).

| Command | Fields | Reply |
|---|---|---|
| `CREATE_PRIVATE_MESSAGE` | `bbs_mailbox`, `creator_name`, `recipient_name`, `bbs_owner`, `name`, `bbs_modes`, `bbs_money`; `content`, or `bbs_copy_mailbox` and `bbs_copy_mail_file` | the mail. Its file name, date and modified time are made by mailbox.svc. A copy has the content of that mail (a hard link in the cache). |
| `EDIT_PRIVATE_MESSAGE` | the mail, `bbs_owner`, `name`, `bbs_modes`, `bbs_money`, `content` (kept if not sent) | the mail |
| `MARK_PRIVATE_MESSAGE_AS_READ` | the mail (`bbs_mail_file` may be `*`), `read` | `count` changed |
| `BBS_SET_MAIL_MODES` | the mail, `set`, `clear`: bits, cleared, then set | the mail |
| `DELETE_PRIVATE_MESSAGE` | `bbs_mailbox`, `bbs_deleted_by`, `bbs_mail_file`... | `count` moved to the trash |
| `BBS_RESTORE_PRIVATE_MESSAGE` | the mail | the mail |
| `BBS_PURGE_PRIVATE_MESSAGE` | the mail | `count` |
| `BBS_PURGE_OLD_PRIVATE_MESSAGES` | `days` | `count` |
| `GET_PRIVATE_MESSAGES` | `bbs_mailbox`, `bbs_trash`, `unread_only`, `offset`, `limit` (0 or less: all) | `total`, then the mails: the inbox by id, the trash last deleted first |
| `GET_PRIVATE_MESSAGE` | the mail (in the trash too) | the mail, `content` |
| `BBS_GET_CACHED_PRIVATE_MESSAGE` | the mail | `path` of a shared file not to change and its `bbs_bytes`; or `content`. In the storage encoding. |
| `BBS_STAT_MAILBOX` | `bbs_mailbox` | `mails`, `unread`, `bbs_bytes`, `trash` |
| `BBS_RENDER_MAILBOX` | `bbs_mailbox` | `count` of mails, `restored` files |
| `BBS_IMPORT_MAILBOX` | `bbs_mailbox`, `replace`, `nosync` | `count`, `missing`: from the cache files; `bbs_mailbox_exists` unless empty or `replace`; `bbs_couldnt_find_mailbox` if there is no such account; `nosync` commits without a sync (then `BBS_SYNC`) |
| `BBS_SYNC` | | the commits so far are durable |
| `BBS_DROP_MAILBOX` | `bbs_mailbox` | `count` (with its trash, for good; of every account of that userid) |
| `BBS_EXPORT_MAILBOX` | `bbs_mailbox`, `dir` (absolute) | `count` of mails, `written` files: the files of the mails (not of the trash) of every account of that userid that are missing in dir, as in a home; for an account deleted, whose home is kept as purged, before `BBS_DROP_MAILBOX` |
| `BBS_RENAME_MAILBOX` | `bbs_mailbox`, `new_mailbox` | `count` (creator, recipient and deleted_by naming the old one too) |
| `BBS_MAILBOXES` | | `bbs_mailbox`... |
| `BBS_ENSURE_MAILBOX` | `bbs_mailbox` | `imported`: the mailbox live, imported again if its `.DIR` changed since its import |
| `BBS_PRUNE_FILES` | `bbs_mailbox` | `count`: the mail files of the home removed, not `.DIR` |
| `BBS_SEARCH_PRIVATE_MESSAGES` | `bbs_mailbox`, `creator_name`, `q`, `title_only`, `bbs_regexp`, `bbs_since`, `bbs_until`, `bbs_show_trash`, `sort` (`New` or `Old`), `page`, `limit`, `bbs_delete_by` | `count`, `deleted`, the mails of all mailboxes that match; with `bbs_delete_by`, they are moved to the trash of their mailboxes |
| `BBS_LOCK_MAILBOX` | `bbs_mailbox` (or `*`), `reason` | changes of the mailbox (or of all) fail with `bbs_mailbox_locked` until unlocked; reads and the admin commands still work. Kept over restarts. |
| `BBS_UNLOCK_MAILBOX` | `bbs_mailbox` (or `*`) | `unlocked`: whether it was locked |
| `BBS_MAILBOX_LOCKS` | | `bbs_mailbox`, `locked_at`, `reason` of each |
| `VERIFY` | `fix` | `ok`, `records`, `blobs`, `problem`... |
| `BACKUP` | `name` (or an absolute path) | `path` of the Pebble checkpoint |
| `STATS` | | `text`: the counts of the commands and the cache writes as JSON (svcstats) |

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
