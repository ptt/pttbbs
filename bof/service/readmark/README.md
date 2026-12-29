# readmark.svc

readmark.svc keeps the read marks of the BBS: which posts of each board a
person has read (Lemmy's `post_read`), and which were changed (commented)
since. The model and the session side are in BoF (`bof/readmarks.c`);
readmark.svc stores and merges them in a Pebble database under
`$BBSHOME/db/readmark.db/`. The BBS needs it (`svc.ctl start-all` / `shmctl init` starts it).

It is a service rather than a file in each home so that sessions of one
person merge instead of overwriting each other, the board list needs only
a bit per board at login, and hot persons stay in memory.

## Model

A person keeps, per board (keyed by `bbs_board_id`, the board's place in
the board cache):

- `w`: every post created at or before it is read;
- `ranges`: `[lo, hi]` of creation times whose posts of the board are all
  read, newest first, above `w`; each (and `w`) with `seen`, when the
  first of its posts was read;
- `recent`: `(create, modified)` of the newest posts read, to tell those
  commented since;
- `toggles`: posts marked unread, or read again, by hand, and when; they
  win over the ranges (Lemmy's `MarkPostAsRead` with `read` false/true);
- `reset`: when the board was last marked all unread (or read up to a
  time).

A post is keyed by the time in its file name (`M.<time>.A.xxx`), unique
in a board, which both the files and nest.svc keep. Reading a post adds
`[t, t]`; leaving the board joins ranges with no post of the board
between them (from its `.DIR`), so reading in order costs one range.

Deviation from Lemmy (a `post_read` row per post read): ranges, as
Discourse's `last_read_post_number`, so that the marks of a person stay
small.

Merging two marks of a board (two sessions, or a session and what is
kept) keeps the one with the newer `reset` whole; else what either read is
read, and for a toggled post the later toggle wins. A save sends only the
boards changed in the session, merged per board into what is kept.

## A session

1. At login BoF asks `BBS_GET_UNREAD_BOARDS`: a bit per board, set if the last
   post of the board (from SHM, as of a time `t0`) is unread. That is all
   the board list needs; posts made after `t0` count as unread.
2. Entering a board loads it (`BBS_GET_BOARD_READ_MARKS`); the rest are never loaded.
3. Leaving the session (or the save command of the board list, at most
   every 10 minutes) saves the boards changed (`BBS_SAVE_READ_MARKS`).

The calls time out after 1 second, then are asked again for 5 seconds
while the person is told to wait. If readmark.svc still does not answer,
the session is "down": every post counts as read, what is read is still
kept, and saved at the end if readmark.svc answers by then.

## Storage

```
'm' userid 0x00 bid(u32 BE) -> a board (marks encoding)
'p' userid                  -> published, bytes (u32 LE each)
'v'                         -> layout (u32 LE)
```

`userid` is lower case. A board is a row of its own, so a save writes only
the boards changed and a load is one prefix scan. The person row has the
firstlogin of the account (`published`): a call with another one (the
userid deleted and registered again) drops the marks of the old account
first. `bytes` is the size of the boards. Rows written before have a
third u32 (the time of the old `.brc3` merged last), which is ignored.

The boards of the persons seen lately are kept in memory (`cache-users`,
`cache-persons-mb`), as most logins are people back within the hour.
Saves are synced every `sync-interval` (1s). The WAL is best on a tmpfs
(`wal-dir`, default `$BBSHOME/tmp/svc/readmark`), so that backups on the
disk do not stall commits behind a slow fsync; the memtable is then
flushed every `flush-interval` (5m). See
`sample/etc/readmark.svc.conf`.

## Protocol

`$BBSHOME/run/readmark.svc.sock`, messages of `bof/lib/svcmsg` (with `PING`
and `STATUS`, `bof/lib/svcrpc`). A person is `name` (the userid) and
`published_at` (0 or not sent if not known: it neither checks nor drops).
`marks` is boards in the marks encoding (`marks/marks.go`), as they are kept.

| Command | Fields | Reply |
|---|---|---|
| `BBS_GET_READ_MARKS` | the person | `marks` |
| `BBS_GET_BOARD_READ_MARKS` | the person, `bbs_board_id` | `marks` of the board, if any |
| `BBS_GET_UNREAD_BOARDS` | the person | `checked_at` (`t0`), `boards` (how many), `bits`: bit `bbs_board_id - 1` set if the last post of the board, as of `t0`, is unread |
| `BBS_SAVE_READ_MARKS` | the person, `marks`, `nosync` | (merged per board) |
| `BBS_SYNC` | | (after `nosync` saves) |
| `BBS_DELETE_READ_MARKS` | `name` | (an account purged) |
| `BBS_RENAME_READ_MARKS` | `name`, `new_name` | (what `new_name` had is dropped) |
| `BACKUP` | `name` | `path` of the Pebble checkpoint |

## readmark.ctl

```
readmark.ctl ping | metrics
readmark.ctl dump <userid>              # from readmark.svc
readmark.ctl delete <userid>; readmark.ctl rename <from> <to>
readmark.ctl backup [name]
readmark.ctl daily-backup              # for cron, see [backup] of sample/etc/readmark.svc.conf
readmark.ctl verify-backup <dir>
readmark.ctl extract-backup <userid> <dir> | -list <dir>
```

A backup is a Pebble checkpoint (`db/readmark.db/backup/`, copied to the
`dest` of `[backup]`). To put one back, stop readmark.svc, copy it as
`db/readmark.db` and remove the WALs left in `wal-dir`, or they are
replayed over it. `extract-backup` reads a backup read only, without
readmark.svc: it prints a person's marks (as `dump`). It does not put
them back into readmark.svc, as a `BBS_SAVE_READ_MARKS` with the `published_at` of the
backup would drop the marks of a newer account of that userid.

## Limits

- **A year.** Posts created a year before login count as read, and marks
  older than a year (plus 35 days) are dropped.
- **Size.** A person keeps at most 256 KiB of boards; past it the boards
  read least lately go (their posts become unread, but for the year).
- **Ranges.** A board keeps at most 96 ranges: past it the two closest
  are joined, so the posts between them count as read. Reading out of
  order on a busy board (e.g. jumping by search) is what fills them.
- **Changed posts.** Only the newest 80 posts read remember when they were
  read. Older ones are told changed if modified after the `seen` of their
  range, so some are told changed that were not, never the other way.
- **Toggles.** A board keeps the 32 latest posts marked unread (or read
  again); older toggles go and those posts are as the ranges say.
- **Boards by place.** Marks are keyed by the board's place in the board
  cache. A board deleted and its place taken by a new one passes its marks
  on: posts of the new board created at or before the old `w` (e.g. moved
  in with old times) count as read.
- **Lost reads.** A session saves when it ends: a session killed without
  ending loses what it read. With the WAL on a tmpfs, a machine crash
  loses up to `flush-interval` of saves; otherwise up to `sync-interval`.
- **One layout.** A database of an older layout is refused at start
  (`UPDATING.md`).
