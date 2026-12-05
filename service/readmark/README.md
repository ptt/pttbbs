# readmark.svc

readmark.svc keeps the read marks of people with `CONFIG_READMARK`: which
posts of each board a person has read (Lemmy's `post_read`), and which
were changed (commented) since. The model and the session side are in
BoF (`bof/readmarks.c`); readmark.svc stores and merges them in a Pebble
database under `$BBSHOME/db/readmark.db/`. Without `CONFIG_READMARK` the
BBS keeps its old read records (`mbbsd/brc.c`, `.brc3`); the steps to move
over (and back) are in `UPDATING.md` ("readmark").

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

1. At login BoF asks `UNREAD_BOARDS`: a bit per board, set if the last
   post of the board (from SHM, as of a time `t0`) is unread. That is all
   the board list needs; posts made after `t0` count as unread.
2. Entering a board loads it (`LOAD_BOARD`); the rest are never loaded.
3. Leaving the session (or the save command of the board list, at most
   every 10 minutes) saves the boards changed (`SAVE`).

The calls time out after 1 second, then are asked again for 5 seconds
while the person is told to wait. If readmark.svc still does not answer,
the session is "down": every post counts as read, what is read is still
kept, and saved at the end if readmark.svc answers by then.

## Storage

```
'm' userid 0x00 bid(u32 BE) -> a board (marks encoding)
'p' userid                  -> published, bytes, brc (u32 LE each)
'v'                         -> layout (u32 LE)
```

`userid` is lower case. A board is a row of its own, so a save writes only
the boards changed and a load is one prefix scan. The person row has the
firstlogin of the account (`published`): a call with another one (the
userid deleted and registered again) drops the marks of the old account
first. `bytes` is the size of the boards; `brc` is the time of the
`.brc3` merged last.

The boards of the persons seen lately are kept in memory (`cache-users`,
`cache-persons-mb`), as most logins are people back within the hour.
Saves are synced every `sync-interval` (1s). The WAL is best on a tmpfs
(`wal-dir`, default `$BBSHOME/tmp/svc/readmark`), so that imports and
backups on the disk do not stall commits behind a slow fsync; the memtable
is then flushed every `flush-interval` (5m). See
`sample/etc/readmark.svc.conf`.

## Protocol

One request per connection on `$BBSHOME/run/readmark.svc.sock`; errors are
`ERR <reason>`. Boards are in the marks encoding (`marks/marks.go`).

| Request | Reply |
|---|---|
| `LOAD <userid> <published>` | `OK <n>` + the boards |
| `LOAD_BOARD <userid> <published> <bid>` | `OK <n>` + the board (`n` 0: none) |
| `UNREAD_BOARDS <userid> <published>` | `OK <n>` + `t0`, `nboards`, the bits |
| `SAVE <userid> <published> <n> [nosync]` + n | `OK 0` (merged per board) |
| `IMPORT_BRC3 <userid> <published> <n>` + n | `OK 0` (a `.brc3`, merged) |
| `SYNC` | `OK 0` (after `nosync` saves) |
| `DELETE <userid>` | `OK 0` (an account purged) |
| `RENAME <from> <to>` | `OK 0` (what `to` had is dropped) |
| `BACKUP [name]` | `OK <n>` + the directory of a Pebble checkpoint |
| `METRICS`, `PING` | |

`published` 0 is "not known": it neither checks nor drops.

## brc (`.brc3`)

`readmark.ctl import-brc3` converts the read records of `brc.c` into read
marks. While a site moves over (`readmark_percent`), readmark.svc also
merges a person's `.brc3` (brcstore first) when it is newer than the one
merged last, as the person comes, so people may move between the two at
any time. `export-brc3` writes the read marks back as `.brc3` to go back.
With `CONFIG_READMARK_TEST`, sessions on brc ask readmark.svc what they
would (and drop the answers) and merge their boards into it at the end,
to try the load first.

## readmark.ctl

```
readmark.ctl ping | metrics
readmark.ctl dump <userid>              # from readmark.svc
readmark.ctl delete <userid>; readmark.ctl rename <from> <to>
readmark.ctl import-brc3 [-files] [-brcstore dir] (-all | <userid>...)
readmark.ctl export-brc3 [-dry-run] [-brcstore dir] (-percent N | -all | <userid>...)
readmark.ctl backup [name]
readmark.ctl daily-backup              # for cron, see [backup] of sample/etc/readmark.svc.conf
readmark.ctl verify-backup <dir>
readmark.ctl extract-backup [-o file] <userid> <dir> | -list <dir>
```

A backup is a Pebble checkpoint (`db/readmark.db/backup/`, copied to the
`dest` of `[backup]`). To put one back, stop readmark.svc, copy it as
`db/readmark.db` and remove the WALs left in `wal-dir`, or they are
replayed over it. `extract-backup` reads a backup read only, without
readmark.svc: it prints a person's marks (as `dump`) or writes them as a
`.readmark` (`-o`). It does not put them back into readmark.svc, as a
`SAVE` with the `published` of the backup would drop the marks of a newer
account of that userid.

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
- **brc.** `.brc3` keeps 80 posts a board, so going back to brc
  (`export-brc3`) counts older posts as read. Read marks do not read a
  `.brc3` unless readmark.svc merges it (above) or it is imported.
- **One layout.** A database of an older layout is refused at start: move
  it away and import again (`UPDATING.md`).
