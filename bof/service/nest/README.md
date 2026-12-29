# nest.svc

**Nest** (**N**etwork of **E**ntries, **S**cores & **T**hreads) is named
after BoF (Birds of a Feather), the layer it serves: birds live in nests,
and the birds of BoF keep their eggs in this one. It holds the posts
(entries), votes (scores), comments and crossposts (threads) of the
boards, and the edit history of posts and comments, in databases instead
of the files of `boards/`. mbbsd and the tools in `util/` reach it through
BoF (`bof/`, `bof/include/bof.h`) when built with `CONFIG_NEST`; the files of
the boards (`.DIR`, `M.*`) then become its **cache**, written by nest.svc.
How to switch a site to nest.svc is in `docs/guide/nest_migration.md`.

This file is for the operator: what is kept where, how to back it up, and
how to restore all or part of it.

## Data

Each engine (one, or one per disk; see "Several disks" in
`docs/guide/nest_migration.md`) keeps in its data directory (default
`$BBSHOME/db/nest.db/`, or each `engine` of `[engines]` in
`etc/nest.svc.conf`):

| File | What | Can be rebuilt |
|---|---|---|
| `posts.pebble/` | posts (metadata, body, counters, crossposts) | no |
| `comments.pebble/` | comments | no |
| `votes.pebble/` | votes (one per person and post) | no |
| `history.pebble/` | old revisions of edited posts and comments | no |
| `meta.sqlite3` (`-wal`, `-shm`) | index of `posts.pebble` for listings | yes, from `posts.pebble` |
| `communities.db` (first engine only) | the boards: ID, name, shard | **no** |
| `moderation.pebble/` (first engine only) | the modlog, reports and bans of the boards | **no** |
| `backup/` | local checkpoints (see below) | |

`communities.db` maps the community IDs that the posts keep to board
names and shards. Nothing else has that mapping: lose it and the posts no
longer know their boards. Back it up (the backups below always do).

`moderation.pebble` keeps the modlog, the reports and the bans (see "The
modlog, reports and bans"); the backups have it too.

Each post keeps the format of its body (`bbs_body_format`): BBS text, as
the BBS shows it, or Markdown (from Lemmy clients), kept as its source.
nest.svc renders Markdown posts for the BBS (the header lines from their
fields, then the text in color, `service/mdansi`), so their files in
`boards/` are not their content: `nest.ctl get-content` shows the source,
`nest.ctl render` what the BBS shows. Importing such a file again
(`import-board`) makes it a BBS post.

Not kept by nest.svc, so not in its backups: `.BRD`, the files of the
boards that are not posts (notes, ACL, polls, ...), mail (`home/`), the
gem areas (gem.svc, `service/gem`), read marks. Keep backing those up as
before (`util/dailybackup.sh`, `backpasswd.sh`).

Other files: socket `$BBSHOME/run/nest.svc.sock`, log
`$BBSHOME/log/nest.svc.log`. Flags of `nest.svc`: `-bbshome`, `-config`,
`-datadir` (single engine), `-socket`, `-log`, `-D` (foreground, log to
stdout); `nest.ctl` with no arguments lists its commands.

## Daily backup

```
nest.ctl daily-backup -dest $BBSHOME/backup/nest
```

Every flag defaults to `[backup]` of `etc/nest.svc.conf` (`dest` or
`cross`, `keep`, `keep_local`, `verify`, `log`; see
`sample/etc/nest.svc.conf`), so cron needs no flags. A run takes
`run/nest.backup.lock` without waiting (a run still going makes it fail),
and `log` (or `-log FILE`; `-log -` for the terminal) gets the output
appended between `====` lines; a failure is then also told on stderr, so
cron mails only failures.

1. Every engine takes a Pebble checkpoint of its databases into
   `<data dir>/backup/daily-YYYYMMDD-HHMM/` (hard links on the same disk,
   seconds, while nest.svc keeps serving). `communities.db` is copied last
   into the checkpoint of the first engine, so it knows every board the
   posts refer to. Either every engine gets its checkpoint or none does.
2. With `-dest DIR`, the checkpoint is copied to
   `DIR/daily-YYYYMMDD-HHMM/` (with several engines, each to
   `DIR/shard-N/daily-YYYYMMDD-HHMM/`). The copy is incremental: Pebble
   tables (`*.sst`) never change, so those the previous copy has are
   hard-linked to it, and only new tables take space. Each copy is still complete by itself; delete any of
   them freely.
3. With `-verify`, the copies are opened read only and checked. This
   reads every copy in full, which takes long when `-dest` is on NFS (as
   it usually is): verify twice a month (below), and by hand now and then.
4. Old backups are pruned: `-keep 14` copies per shard under `-dest`,
   `-keep-local 2` checkpoints next to the data. Only names starting with
   `daily-` are pruned, and nothing is pruned when the verification fails
   (without `-verify` nothing stops the pruning).

`meta.sqlite3` is not backed up: it is an index, rebuilt from
`posts.pebble` when a restored engine starts (about 25 minutes for 48
million posts).

Where the copies go:

| Option | Copy of shard N | Survives |
|---|---|---|
| (none) | only `<data dir N>/backup/<name>` | a bad change or bug, not a dead disk |
| `-dest DIR` | `DIR/<name>` (one engine), `DIR/shard-N/<name>` | the loss of the data disks, if DIR is another disk |
| `-cross` | `<data dir N+1>/backup/shard-N/<name>` | the loss of one disk (several engines on different physical disks only) |

With `[backup]` as in the sample (`dest = ~/backup/nest`, `verify = 1,15`:
the 1st and the 15th also verify the checkpoints, which reads them all; the copies are
not read back, as that is slow on NFS; `verify = sun` would be weekly), the crontab of user bbs (from `$BBSHOME`)
is, e.g.:

```
15 4 * * *    bin/nest.ctl daily-backup
# Off the host too; one rsync of the whole tree, so -H keeps the links:
45 5 * * *    rsync -aH --delete backup/nest/ backuphost:backup/nest/
```

The examples keep the copies in `$BBSHOME/backup/` (relative paths are
from `$BBSHOME`), next to what `util/dailybackup.sh` and `backpasswd.sh`
write. If that is on the disk of the data, mount another disk there or
count on the copies off the host.

Check `log/nest.backup.log` (or the exit code: non-zero when a copy or a
verification fails). A failed run leaves no half copy (`*.tmp-<pid>`
directories are removed by the next run).

By hand:

```
nest.ctl backup                  # checkpoint <data dir>/backup/<time>
nest.ctl backup before-upgrade   # ... named; never pruned
nest.ctl backup $BBSHOME/backup/nest/x   # to that directory (shard-N/ below it with several engines)
```

Take a named backup before anything risky (an upgrade, `merge-community`,
`purge-community`, `restore-community`, `import-board --overwrite`, a
`sync-dir --rebuild` of many boards), and remove it when no longer needed.

## Verifying a backup

```
nest.svc -verify $BBSHOME/backup/nest/daily-20261128-0415   # several engines: shard-*/daily-...
nest.svc -verify -quick $BBSHOME/db/nest.db        # live data, e.g. after a crash
```

Read only, without nest.svc; exits non-zero on errors, and tells its
progress on stderr (every million posts or keys). Run it on the
newest backup now (after setting the backups up, or before relying on
one), and weekly through `daily-backup -verify`. Give every shard of
the same backup at once (the first one holds `communities.db`). A
directory holding `shard-N/` subdirectories (as `nest.ctl backup /dir`
writes) may be given instead. `-quick` checks the integrity of the
databases and only the newest posts.

A backup is only good if it restores: now and then, restore one into a
scratch directory on another host and run `nest.svc -verify` and
`nest.ctl extract-backup` on it.

## Restoring everything

When the databases are lost or broken (a dead disk, a corruption Pebble
cannot open), put a whole backup in their place. Everything written since
the backup is lost from nest.svc (see "After a full restore" for what can
be taken back from the files of the boards).

1. Choose the backup: the newest one that verifies, the same name for
   every shard.
   ```
   ls $BBSHOME/backup/nest/
   nest.svc -verify $BBSHOME/backup/nest/daily-20261128-0415
   ```
2. Stop the BBS (mbbsd, and the cron jobs that write boards), then
   nest.svc, and make sure nothing starts it again meanwhile:
   ```
   nest.ctl stop                # returns once the nest.svc process has exited
   nest.ctl ping                # must fail now
   ```
3. Move the broken data aside (keep it until the restore is done; if the
   disk is fine, Pebble may still read parts of it):
   ```
   mv $BBSHOME/db/nest.db $BBSHOME/db/nest.db.broken
   ```
4. Copy the backup in as the data directory, one per engine (shard N to
   the `N`th `engine` of `[engines]`; never change their order):
   ```
   mkdir $BBSHOME/db/nest.db
   cp -a $BBSHOME/backup/nest/daily-20261128-0415/. $BBSHOME/db/nest.db/
   ls $BBSHOME/db/nest.db       # *.pebble, communities.db; no meta.sqlite3
   ```
   The first engine must have `communities.db`, and no engine may keep an
   old `meta.sqlite3` (nor `-wal`, `-shm`): an index of other data would
   be taken as it is. Copy, do not move or hard-link, the backup into
   place (see "Hard links into a backup" below).
5. Start nest.svc. Each engine without `meta.sqlite3` rebuilds it before
   nest.svc answers; follow `log/nest.svc.log` ("no meta.sqlite3;
   rebuilding it from Pebble...", a line of progress every million posts,
   then "meta.sqlite3 rebuilt in ..."). `bin/nest.svc` returns at once,
   and `nest.ctl ping` fails until then; do not start it with `nest.ctl
   restart`, which gives up waiting.
   ```
   $BBSHOME/bin/nest.svc
   tail -f $BBSHOME/log/nest.svc.log
   nest.ctl ping
   ```
   At start nest.svc also takes the boards from `.BRD` again, so boards
   created or renamed since the backup are known.
6. See below, then start the BBS.

From a remote copy, `rsync -a backuphost:backup/nest/<name>/
$BBSHOME/db/nest.db/` for step 4 (no `-H` needed for one backup).

### After a full restore

What nest.svc lost is what was written after the backup. The files of the
boards are newer, if their disk survived:

- **Posts written since the backup** are still in `.DIR` and their files.
  `sync-dir --rebuild` imports the records of `.DIR` that nest.svc does
  not have (with their comments, as the files show them), then writes
  `.DIR` again from nest.svc, keeping the old one as `.DIR.bak-<time>`:
  ```
  nest.ctl sync-dir --all --rebuild --dry-run
  nest.ctl sync-dir --all --rebuild
  ```
  Without it, mbbsd imports such a post anyway the first time it is
  touched, but the lists keep the scores of the old `.DIR`.
- **Comments, votes and edits since the backup** on posts that the backup
  has are lost, but their article files still show them until nest.svc
  renders those posts again (the next time they change). To make every
  board show what nest.svc has now, render them all:
  ```
  nest.ctl render-community --all boards --jobs 8
  ```
  If what the files showed matters, copy `boards/` aside before step 5.
- **Posts deleted since the backup** come back (the backup has them
  undeleted); delete them again if needed.
- **IDs**: post and comment IDs handed out after the backup are handed out
  again. If they were shown outside (web, Lemmy API links), the old links
  now point to other posts.

### Restoring one shard

With several engines, when one disk is lost and the others are fine:

- A shard other than the first: restore only that shard (steps 2 to 5 on
  that data directory). The live `communities.db` already knows its boards.
- The first shard holds `communities.db`: restore every shard from the same
  backup, so that the boards and the posts agree.

## Getting posts out of a backup (read only)

`nest.ctl extract-backup` reads a backup directly: no nest.svc, no
`meta.sqlite3`, nothing written to the backup or to the BBS. Use it on a
copy on another host too.

```
B=$BBSHOME/backup/nest/daily-20261128-0415   # several engines: shard-*/daily-...

nest.ctl extract-backup -list $B                     # ID, shard, name of every board
nest.ctl extract-backup -o /tmp/restore/Test Test $B # the posts of Test
```

- Give every shard of the backup (the board's own one is read first).
- The output directory gets one file per post, named by its post file
  (`M.1764312345.A.1B2`), rendered with its comments as mbbsd shows it
  (Big5; `-utf8` for UTF-8, `-legacy-format` for the old push lines), and
  `index.jsonl`: one JSON line per post (`id`, `post_file`, `title`,
  `creator_name`, `created_at`, `upvotes`, ..., `bbs_export_file`).
  `index.jsonl` has `creator_id` too, the real person behind anonymous
  posts: do not hand it out.
- `-deleted` also writes the deleted and removed posts, with their content.
- A board deleted and its name reused: find the old one's ID with `-list`
  (`(taken down)`), then `-id <ID>`.
- It scans every post of the shard, so a large backup takes a while.

To find a post: `grep` the title in `index.jsonl` (titles are UTF-8 there),
or the text in the files (`-utf8` makes that easier).

Never start a second nest.svc on a backup with the same `BBSHOME`: at start
it takes `.BRD` and renders into the live `boards/`.

## Looking for bad data (`nest.ctl dump`)

`nest.ctl dump` writes the posts as JSON Lines on stdout, for `jq` or a
script, instead of writing Go each time. It never writes through nest.svc.
Without `-dir` it asks the running nest.svc for a checkpoint of every
engine (`<data dir>/backup/dump-<pid>-<time>`, hard links, as `nest.ctl
backup` makes), dumps it and removes it, also on ^C or a closed pipe; a
run killed hard (`kill -9`) leaves the `dump-*` dirs to delete by hand.
Without nest.svc it reads the data dirs of `nest.svc.conf` read only.
`-dir` reads the given backups instead, like `extract-backup`.

```
nest.ctl dump > all.jsonl
nest.ctl dump -comments -votes -dir "$B" Test '#123' > test.jsonl   # B as above
jq -c 'select(.type == "post" and .community == "")' all.jsonl   # community not in communities.db
jq -c 'select(.bbs_invalid_utf8)' all.jsonl
```

- Communities are names or `#ID`; none means all. A name matches its
  taken-down communities too. `-dir` takes commas and globs (quote them);
  with several engines, give the backup of every engine.
- Each `"post"` line is followed by its `"comment"` lines (`-comments`) and
  `"vote"` lines (`-votes`). Names follow Lemmy (`community_id`,
  `creator_id`, `name` for the title, `published`, `updated`, `deleted`,
  `removed`, `locked` (here: hidden, what PTT calls locked), `score`,
  `comments`); BBS-only fields start with
  `bbs_` (`bbs_post_file`, `bbs_aid`, `bbs_floor`, `bbs_body_length`, ...).
- Times are RFC 3339 in UTC. Text is UTF-8 as stored; lines with text that
  is not valid UTF-8 have `bbs_invalid_utf8`. `-body` adds the post
  bodies, `-ip` the IPs of comments and votes.
- `creator_id` is the real person behind anonymous posts, and person IDs
  exceed 2^53 (jq before 1.7 rounds them): do not hand dumps out.
- It reads every post of each dir, in post ID order, without holding them
  in memory; orphan comments and votes (of no post) are not dumped
  (`nest.svc -verify` counts them).

## Finding posts and comments (`nest.ctl search-posts`, `search-comments`, `sql`)

`search-posts` asks the running nest.svc for posts by any mix of
community, author, publish time, keyword and regexp (Lemmy's Search for
posts, plus `-since`/`-until`/`-re`/`-removed`):

```
nest.ctl search-posts -author SomeOne -since today
nest.ctl search-posts -community Test -since 2026-11-01 -until 2026-11-08 tea
nest.ctl search-posts -days 7 -re '\?\x1b\[[0-9;]*m' -ids
```

- Community, author (any case) and time are filtered in `meta.sqlite3`;
  only then are bodies read for a keyword (any case) or `-re` (Go regexp),
  so narrow it first. `-title-only` looks only at titles.
- An author is looked up in `idx_posts_creator` (every ASCII case of the
  name), and a time within communities in `idx_posts_comm_file` (the time
  in `M.<time>.A.xxx`); both take milliseconds. A time alone, on every
  community, scans all posts (a minute or two).
- `-until` is exclusive. Times are local: `today`, `yesterday`, `7d`,
  `12h`, Unix seconds or `2026-11-29[ 15:04]`.
- `-ids` prints only the IDs, for `get-content`, `overwrite-content` and
  the like; `-tsv` prints the lines nest.svc sent.

`search-comments` is the comment counterpart (`SEARCH_COMMENTS`, Lemmy's
Search for comments, plus `-since`/`-until`/`-re`/`-removed`/`-history`):

```
nest.ctl search-comments -author SomeOne -since today
nest.ctl search-comments -days 7 tea
nest.ctl search-comments -community Test -since 2026-11-01 -history -removed spam
```

- With `-author`, it scans the per-author `u:` index in `comments.pebble`
  (any ASCII case); without `-author`, it scans the `t:` time index across
  shards in parallel.
- `-history` also searches previous revisions in `history.pebble` when a
  comment's current content does not match (edited comments).
- Sites upgraded from an older nest.svc can backfill the `t:` index online
  with `nest.ctl reindex-comments [-since T | -days N]`.

`sql` runs one read-only `SELECT` (or `WITH`, `EXPLAIN`) on
`meta.sqlite3` of every engine, with `communities.db` attached as `c`,
for what `search-posts` does not cover:

```
nest.ctl sql "SELECT p.id, cm.name, p.post_file, p.title FROM posts p
  JOIN c.community cm ON cm.id = p.community_id
  WHERE p.creator_name = 'SomeOne' COLLATE NOCASE ORDER BY p.id DESC LIMIT 20"
```

- It opens its own read-only connection; anything else is refused.
- With several engines each runs it (ORDER BY and LIMIT apply per
  engine) and the rows start with an `engine` column. `-limit` (default
  1000) caps the rows per engine; queries stop after two minutes.
- Bodies and comments are in Pebble, not SQL: use `search-posts` or
  `dump` for them.

## Persons: person IDs (`nest.ctl convert-persons`)

Records name persons by the person ID of person.svc, with the top bit set
(`model.PersonOf`: `creator_id` 9223372036854775850 is person 42).
Records written before person IDs name the BBS account instead (user_t:
firstlogin << 32 | its old slot of `.PASSWDS`). nest.svc reads those as
person IDs by the table of legacy slots person.svc wrote at its import
(`db/person.db/legacy_slots`, loaded until the conversion is done), so
that one vote per person,
editing or deleting one's own old comments and the moderators work while
both forms are kept; a vote kept under the old form is taken over when its
person votes again.

The conversion rewrites the old forms while nest.svc serves (posts,
comments, history, votes, meta.sqlite3, the moderators and the moderation
store), a batch at a time, in key order, and goes on where it stopped:

```
nest.ctl convert-persons start [batch [pause_ms [seconds]]]   # in the background
nest.ctl convert-persons status
nest.ctl convert-persons stop      # after the current batch; start goes on
```

`seconds` ends a run after that long (to measure it, or to run it at quiet
hours). When every engine is done, `person_meta` of `communities.db` says
`persons = person_id` and nest.svc stops normalizing. Accounts person.svc
does not know keep their old form. The author of a legacy anonymous post
(only the slot kept) is whoever held the slot when it was posted; `.DIR`
written by sync-dir gets the tagged person ID, or 0, never a bare slot. If person.svc does not answer, the run
stops with the error (nothing is taken as final); start it again. A write
landing on a record between the converter's second read and its write
(microseconds) would be lost: the converter skips records that changed
since it read them.

## Site signatures

The lines after the body and its last `--` (`※ 發信站: ..., 來自: ...`,
`※ 文章網址: ...`, `※ 編輯: ...`) are the site signature of the post. It
is kept in the metadata record of the post in `posts.pebble` (not in
`meta.sqlite3`, so it is backed up and survives a rebuild), apart from
the body, and rendered after it: editing the post (and `get-content`)
sees only the body with the signature file. The lines written with the
post are kept as they are (`BBSSiteSig`), and the line of the last edit
apart (`BBSEditMark`), replaced by each edit; `history` shows them as
they were at each revision. They have IPs: `dump` shows them only with
`-ip`.

Posts written before that, and imported ones, have it still in the body.
`split-site-sig` takes it out, and the edit lines out of it (posts with
other lines there, e.g. comments, stay as they are); it can run while
the BBS is up, and does nothing to posts done already:

```
nest.ctl backup before-site-sig
nest.ctl split-site-sig --all --dry-run   # posts, split, to render again
nest.ctl split-site-sig --all             # or: split-site-sig Test Gossiping
```

Posts look the same after it, except those with several edit lines (only
the last one stays) or edited since nest.svc kept the edit line apart
(that one replaces those of the body): they are rendered again.

## The modlog, reports and bans

With the nest backend, nest.svc also keeps the modlog of the boards and
the reports of posts and comments (`storage/moderation.go`), both global
(IDs of the whole site, as Lemmy's) and left alone when a board is moved
or restored:

- **modlog**: one record per moderation action. Lemmy keeps a table per
  kind of action; nest.svc keeps one log with the kind
  (`mod_remove_post`, `mod_remove_comment`, ... or
  `bbs_*` for what Lemmy lacks) and the post or comment, and also the
  records as mbbsd writes them: the public one and the audit one (who,
  from where).
- **reports**: Lemmy's `post_report` and `comment_report`, with
  `violates_instance_rules` for those against the rules of the site,
  which only the site's admins get (deliberate deviation: Lemmy also
  shows them to the moderators).
  What was reported never changes; whether it is resolved is kept apart,
  with indexes of the open ones (one open report per person and item)
  and of who reported when (the rate limits).

- **bans**: Lemmy's `community_person_ban` (`BanFromCommunity`), a person
  muted in a board until a time (PTT has no ban without an end). Lifting
  it removes it; the modlog (`mod_ban_from_community`, with who was
  banned) keeps the history. `muted/b_<board>` in the home of the person
  is its cache, which nest.svc writes and mbbsd and bof read to check
  posting, so checks need no IPC.

All are in `moderation.pebble`. Modlog records and what was reported are
never changed or deleted (but by `import-moderation --reset`), so a backup
hard-links most of what the last one had.

In the board, `modlog.audit` is the cache of the modlog (bof appends each
record after nest.svc took it; `nest.ctl render-modlog` writes it again),
and `modlog` is the public one that moderators may edit: bof appends to
it, nothing else writes it. A record nest.svc did not take (it was down)
is still appended to both files and logged in `log/bof_storage.log`.
Removing or hiding (PTT: locking) a post, or removing a comment, resolves
its reports, as Lemmy does.

| Command | Reply |
|---|---|
| `BBS_CREATE_MODLOG <board> <kind or -> <post_file or -> <floor> <mod_person_id> <undo> <bytes>` + mod_name, role, other_person, action, reason, text, audit_text, from (separated by NUL) | `OK <id>` |
| `BBS_RENDER_MODLOG <board>` | `OK <records> <bytes>`: `modlog.audit` again; `bbs_modlog_not_imported` while the file has records not imported |
| `GET_MODLOG <board or -> <kind or -> <mod_person_id> <other_person or -> <post_id> <comment_id> <before_id> <limit> <audit>` | `OK <n>`, the records newest first (Lemmy's GetModlog; 0 or `-` match all, `before_id` pages back), a line each: id, kind, published, board, undo, mod_person_id, mod_name, role, other_person, post_id, comment_id, action, reason, text, audit_text, from, expires (of a ban, taken from the ban just made; texts escaped as the lines of a report). Without `audit`, audit_text and from are empty, and so is the mod where a role is shown |
| `CREATE_POST_REPORT <board> <post_file> <creator> <creator_id> <violates_instance_rules> <size> <hash> <rate_max> <rate_window> <bytes>` + title, reason | `OK`, the report; `bbs_already_reported`, `rate_limit_error` |
| `CREATE_COMMENT_REPORT <board> <post_file> <floor> ...` (as above) + title, comment text, reason | the same |
| `RESOLVE_POST_REPORT` / `RESOLVE_COMMENT_REPORT <board> <id> <0 or 1> <resolver>` | `OK`, the report; `couldnt_resolve_report` |
| `BBS_RESOLVE_ITEM_REPORTS <board> <post_file> <floor> <0 or 1> <resolver>` | `OK <n>`: those of the post and its comments (floor 0), or of a comment |
| `LIST_REPORTS <board or -> <unresolved_only> <offset> <limit>` | `OK <count> <unresolved>`, the reports newest first: of the board but those that violate the rules of the site, or (`-`) those of all boards |
| `BBS_IMPORT_MODERATION <board> [reset]` | `OK <modlog> <reports> <reports without their post>` (`-` if imported before); `reset`: the modlog of the board again from `modlog.audit` (e.g. old records moved in after the import): records nest.svc has (by their audit text) keep what it knew, those the file lacks stay, all in time order with new IDs |
| `BAN_FROM_COMMUNITY <board> <person> <person_id> <0 or 1> <expires> <mod> <bytes>` + reason | `OK <1 if a ban was in effect>`; writes or removes `muted/b_<board>` |
| `LIST_COMMUNITY_BANS <board or -> [person]` | `OK <n>`, a line each: board, person, person_id, published, expires, mod, reason |
| `BBS_IMPORT_BANS` | `OK <bans> <of unknown boards>`: from `muted/b_*` in the homes, once for the site |
| `BBS_RENDER_BANS <board or ->` | `OK <n>`: the `muted/b_<board>` files of the bans in effect again |

A report is a line of tab-separated fields: type (1 post, 2 comment), id,
published, updated, resolved, floor, violates_instance_rules, size, hash,
creator, resolver, board, post_file, title, comment text, reason.

```
nest.ctl import-moderation <board>|--all [--jobs N]   # from modlog.audit and reports, once
nest.ctl import-moderation <board>|--all --reset      # the modlog again from modlog.audit
nest.ctl render-modlog <board>|--all [--jobs N]       # modlog.audit again
nest.ctl modlog <board>|- [kind|-] [limit [before_id]] # newest first
nest.ctl reports <board>|- [-open] [limit [offset]]
nest.ctl import-bans                                  # from muted/b_* in the homes, once
nest.ctl bans <board>|- [person]
nest.ctl render-bans [<board>|--all]
```

The records of `modlog.audit` from before are imported as they are
(`bbs_legacy`, with who and from where when the record says so; those
of muting and unmuting as `mod_ban_from_community`, with the person and
when it ends: the time of the record and the days); the public `modlog` stays the moderators' file.

## The recycle bin of a board

With the nest backend of mbbsd, a deleted or removed post stays in
nest.svc (marked so, its content in its history), and that is the recycle
bin moderators open with `~` in a board: bof lists it with
`GET_DELETED_POSTS_FILE <board> <start> <limit>` (the first taken down
first; `OK <n> <total>`, then per post `<post_file>`, `<creator>`,
`<created_at>`, `<filemode>`, `<money>`, `<deleted_at>`,
`deleted`/`removed`, by whom, `<title>`, by tabs), after what the time
capsule (`.timecap/`) archived before. Nothing new goes to the time
capsule: what it has expires as before (`util/timecap_expire.sh`), and a
post there is put back (`bof_bbs_restore_post()`) from it and imported, as
a post deleted before the switch. Posts the tools took down (by `system`:
`util/expire`, `util/redir`) are not listed.

What has been taken down for long is removed for good by
`nest.ctl purge-deleted -days 30` (`PURGE_DELETED_POSTS <days>`; quiet on
success, for cron; locked communities are left alone), as `gem.ctl purge`
and `mailbox.ctl purge` do for their trash:

```
20 5 * * *    bin/nest.ctl purge-deleted -days 30
```

## Putting content back

### Without a backup

nest.svc keeps what users and moderators delete; try these first:

| Case | Command |
|---|---|
| post deleted or removed | `nest.ctl recover M.xxx@Board` (or the post ID) |
| comment deleted or removed | `nest.ctl comments <post>` for its `SEQ`, then `nest.ctl recover-comment <post> <seq>` |
| post or comment edited | `nest.ctl history <post>` (or `comment-history <post> <seq>`) lists the revisions, `history <post> <rev>` shows one; put it back with `nest.ctl update` (a new revision) or `get-content` / `overwrite-content` (no revision) |

### A purged post

A purged post (`nest.ctl purge`, `purge-posts`, `purge-deleted`) is gone
from nest.svc, so take it from a backup: extract its board, put the file
back into the board, and have nest.svc import it.

```
nest.ctl extract-backup -o /tmp/restore/Test Test $B   # -deleted if it was deleted then
cp -p /tmp/restore/Test/M.1764312345.A.1B2 $BBSHOME/boards/T/Test/
nest.ctl recover M.1764312345.A.1B2@Test               # imports it from the file
nest.ctl sync-dir Test --add-missing                   # its record in .DIR
```

The post comes back as a new post with the same post file: a new post ID,
its title, author and date from the headers of the file, its comments
parsed from the file (floors kept; what deleted or removed comments said
is not in the file). Its votes, edit history and marks are not restored.

For several purged posts, or when their votes, history and IDs matter,
restore the board instead (below), with `-keep-newer` if it has posts
written since the backup.

### A whole board

`nest.ctl restore-community` makes the posts of a board what a backup has:
the same post IDs, contents, comments, votes, edit history and crossposts.
It reads the backup directly (read only, as `extract-backup`), locks the
board meanwhile, and writes its `.DIR` and article files again.

```
B=$BBSHOME/backup/nest/daily-20261128-0415   # several engines: shard-*/daily-...
nest.ctl restore-community -dry-run Test $B        # what it would do
nest.ctl restore-community Test $B                 # the board as it was then
nest.ctl restore-community -keep-newer Test $B     # ... keeping the posts written since
```

- The posts the backup has are put back as they were then: comments,
  votes and edits made on them since are lost.
- The posts it does not have (written, crossposted or moved to the board
  since) are purged, or kept with `-keep-newer`.
- Posts of the backup that are now in another board (`merge-community`
  since) stay there and are listed.
- Crossposts between the board and others are not fixed up: a copy of a
  purged post elsewhere stays, and so do the records of copies.
- The board must exist. A board deleted and created again has another
  community ID than in the backup: find the old one with `extract-backup
  -list` (`(taken down)`) and give `-id <ID>`.
- `.DIR` is written from nest.svc alone (the old one is kept as
  `.DIR.bak-<time>`), and the articles of the restored posts are rendered
  into the board: no `sync-dir` or `render-community` is needed after it.
  Take a named backup first (`nest.ctl backup before-restore`) if what the
  board has now may still be wanted.

Only the posts: the header, the other files and the gem area of the board
are in "Restoring one board to a day" below.

## Locking a board

```
nest.ctl lock-community Test restoring from a backup
nest.ctl locks
nest.ctl unlock-community Test
nest.ctl lock-community -all upgrading   # every board there is (LOCK_COMMUNITY *)
nest.ctl unlock-community -all
```

`-all` locks the boards there are; a board made after it is not locked.

A locked board can be read but not written: nest.svc refuses (`ERR
bbs_community_locked`) the posts, comments, votes, edits, deletions,
removals, recoveries and purges on it (`util/expire` included) and the
crossposts into or out of it, from mbbsd, the tools and the Lemmy API.
BoF returns `bbs_community_locked` for them, and mbbsd tells the user that
the board is under maintenance. The maintenance commands
of `nest.ctl` (`import-board`, `sync-dir`, `render-community`,
`restore-community`, `*-community`) still work. The lock is kept in
`communities.db`, so it stays across restarts until unlocked.

`restore-community` locks the board by itself while it runs, unless it is
locked already; a lock taken by hand stays after it, so that the board can
be checked before it is opened again.

## Restoring one board to a day

A board is kept in several places, each with its own backup:

| What | Kept by | Backup |
|---|---|---|
| posts, comments, votes, edit history | nest.svc | `nest.ctl daily-backup` (daily) |
| gem area and its trash | gem.svc | `gem.ctl daily-backup` (daily) |
| board header: title, moderators, flags | `.BRD` | `backup/BRD.NEW*` of `backpasswd.sh` (daily, 7 days) |
| other files of the board: notes, ACL, post types, polls, lotteries, the public modlog, time capsule | `boards/<c>/<name>/` | `board.<c>.tgz` of `util/dailybackup.sh` (each letter once a week) |

The modlog and the reports are not restored with a board: they record
what happened, the restore included.

Read marks and favorites belong to the people, not to the board, and are
not restored. The backups are taken at different times (the files of the
board may be days older), so choose the day by the nest.svc backup.

1. Lock its posts and its gem area: `nest.ctl lock-community <board>
   <reason>`, `gem.ctl lock <board> <reason>`.
2. Board header: `bin/showboard backup/BRD.NEW<n> <bid>` shows it as it
   was; set what differs in mbbsd (board settings). Do not copy `.BRD`
   records by hand.
3. Other files: unpack `board.<c>.tgz` in a scratch directory and copy back
   what is needed, but never `.DIR`, `.DIR.*` or the article files
   (`M.*`, `G.*`, `L.*`, `X.*`): those are the cache of nest.svc.
4. Gem area: `gem.ctl import -replace -dir` from an export of the gem.svc
   backup (`service/gem/README.md`, "Putting entries back").
5. Posts: `nest.ctl restore-community [-keep-newer] <board> <backup dirs>`
   (see "A whole board").
6. Look at the board in mbbsd, then `nest.ctl unlock-community <board>`
   and `gem.ctl unlock <board>`.

## Other situations

- **`meta.sqlite3` broken or lost** (nest.svc fails on SQLite errors,
  listings wrong): stop nest.svc, remove `meta.sqlite3`, `-wal` and `-shm`
  of that engine, and start it: it rebuilds the file. `nest.svc -rebuild`
  does the same in the foreground and exits.
- **Scores or numbers of comments wrong**: `nest.svc -recount` (nest.svc
  stopped) counts the comments and votes of every post again; it reads them
  all, so it takes hours. Then `nest.ctl sync-dir --all` writes them into
  `.DIR`.
- **After a crash or power loss**: `nest.svc -verify -quick <data dir>`,
  then start. Pebble replays its log; writes of the last moment may be
  lost.
- **`.DIR` or article files differ from nest.svc** (someone wrote the files
  directly, a file was removed): `nest.ctl sync-dir <board> --dry-run` shows
  it; `--full` rewrites the records, `--rebuild` writes `.DIR` from nest.svc
  alone, `nest.ctl render-community <board> boards` writes the article
  files again. Never restore board files from an old tarball over a live
  board: nest.svc keeps the posts, and the files are only its cache.
- **Records without content**: a record of `.DIR` whose article file was
  already gone when the board was imported is not in nest.svc, so nobody
  can read or delete it, and `--rebuild` keeps it. `--prune-missing` drops
  such records (not those marked deleted) and lists them. Records of ALLPOST
  (`BN_ALLPOST`) have no file of their own with a live ALLPOST: they go
  only if the post on the board at the end of their title is gone too.
  Check with `--dry-run` first:
  ```
  nest.ctl sync-dir --all --prune-missing --dry-run
  nest.ctl sync-dir --all --prune-missing
  ```
- **Disk full**: local checkpoints hold on to tables Pebble has since
  compacted away, so they grow with time. Lower `-keep-local` (at least 1),
  or remove old checkpoints in `<data dir>/backup/` (also those left by
  `nest.ctl backup <name>`; `shard-N/` there are the copies of `-cross`).
- **Moving the data to another disk or host**: stop nest.svc, copy each
  data directory (`cp -a`, or `rsync -a`), point `-datadir` or `[engines]`
  at the new places in the same order, start. Or restore a backup there.
- **Copying live data**: never `tar` or `rsync` a data directory that
  nest.svc has open; the copy is inconsistent. Use `nest.ctl backup` and
  copy the checkpoint.
- **Hard links into a backup**: tables (`*.sst`) are shared safely, but
  Pebble rewrites or recycles its other files (`MANIFEST-*`, `*.log`,
  `OPTIONS-*`) in place. Never let a running nest.svc open a directory
  whose non-table files are hard links into a backup; `cp -a` it.

## Quick guide

`RUNBOOK.md` has the common steps of this file in short, in Traditional
Chinese.
