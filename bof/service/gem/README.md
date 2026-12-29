# gem.svc

The gem areas (精華區, `man/`) of the boards, kept in one Pebble database
instead of a directory and a `.DIR` per folder and a file per article.

On PTT in 2026 `man/` held 36 million files (124 GB of articles, 207 GB on
disk) in 3.6 million directories; each directory costs about 8 KB (its inode,
its block, its `.DIR`) for the 128 bytes of its record, and the paste of a
directory copies the whole tree, which some users repeat until a board holds
millions of empty directories. gem.svc keeps:

- each distinct content once (SHA-256), however many entries have it;
- each directory as one record: the fields of its `.DIR` entries, from
  which `.DIR` is made again (`BBS_RENDER_GEMS`, `export`);
- text in UTF-8, as mailbox.svc and nest.svc keep it, whatever the site
  stores (see "Text");
- copies as references: a copied tree is shared until either side changes
  (copy on write), so a paste of a directory is O(1);
- the totals of each subtree, so that quotas are checked on every change.

## Model

A directory is a *listing*: its entries in order, each with the fields of
its `fileheader_t` (name, owner, title, date, filemode, modified, multi, and
the votes and comments of a post copied in), when it was made (`published`,
as Lemmy's) and what it is: a file (the SHA-256 of its content), a
directory (its listing), a symbolic link (its target) or missing (a `.DIR`
record whose file was gone). Listings and contents are reference counted.

The date listed is of `published`, as nest.svc and mailbox.svc list posts
and mails; nobody changes it. An entry is published when it is added or
copied; one imported (or upgraded) has the time in its name
(`M.<time>.A...` of stampfile), else its modified time, else none, and
then the date kept from `.DIR` is listed.

A change to a directory copies the listings from the first shared one down to
the changed one (path copying) and leaves whoever else shares them as they
were. A listing whose last reference goes away is freed in the background,
with what only it referred to.

Lemmy, Reddit and Discourse have no gem area (Reddit's subreddit wiki is the
closest: pages by path, no order, no collections of posts), so the model is
PTT specific. A gem area is a *root*:

| Root | Area | Files it was imported from |
|---|---|---|
| `board:<name>` | of a board | `man/boards/<c>/<name>` |
| `user:<id>` | the mail folder of a person | `home/<c>/<id>/man` |
| `site` | of the site (`Announce`) | `man/` (its own `.DIR`) |

An entry is known by its root and the path of names
(`fileheader_t.filename`) from the top of the area, as in `man/`: names are
unique within a directory, and a copy of a tree keeps the names below its top
entry. Listing IDs are internal. Each entry also keeps when it was made or
last changed (the time of its file, which mbbsd shows in the list).

### Keys

| Key | Value |
|---|---|
| `M next`, `M blob` | next listing ID, next content serial |
| `R` lower(root) | root listing ID, root name |
| `L` id | listing: totals, entries |
| `N` id | references to the listing |
| `B` sha256 | references to the content, its size, its serial |
| `C` serial index | content, 256 KB per key (in `contents.pebble`) |
| `M version` | layout of the keys (4) |
| `Q` id | listing with no reference left, to free |
| `K` lower(root) | lock of the area: root, by, reason, when |

Contents are found by their hash (`B`) but kept under a serial in the order
they were stored (`C`), in a Pebble of their own (`contents.pebble`, next to
the index `gem.pebble`): an import writes them in order, in tables that
overlap no other, which Pebble moves down its levels instead of merging the
whole key space again (keyed by hash in one database, an import of ptt2
piled up 736 tables in L0 and stalled). Contents are written before what
refers to them and removed after; an import writes them outside the
writer's lock (`StageBlobs`), which it then holds only to record them and
the listing. The lookups of `B` use the bloom filters of the last level
too (`Tx.lookupBlob`), which `DB.Get` skips. A database of layout 3 is
refused until upgraded (see "Upgrading from layout 3"); older ones: import
again.

### Text

Titles, owners and contents are kept in UTF-8, as Lemmy serves them and as
mailbox.svc and nest.svc keep mails and posts; a character split by an ANSI
color (two colors) becomes SGR 66. The protocol is UTF-8 too; the C client
converts from and to the encodings of the BBS for mbbsd and the tools, and
gem.svc writes renders (`BBS_RENDER_GEMS`, `BBS_GET_GEM_INDEX`, `BBS_GET_CACHED_GEM`, exports) in them
(`siteapi.Codec`, shared with mailbox.svc and nest.svc; `?` for what Big5-UAO
lacks). Imports read the BBS encodings.

A `fileheader_t` is made from the fields each time (`Meta.Header`), so a
title is no longer cut to its 64 bytes in the database: one longer, or with
characters Big5 lacks, is cut (or has `?`) only in renders and in what
the C client gives mbbsd, and a `SET_HEADER` that sends it back so (mbbsd
changing another field) keeps it whole. What is kept is valid UTF-8: a byte that is not
text in the BBS encoding (binary files, disk damage, UTF-8 sent to a Big5
site by a broken client) is kept as an escape (U+F0000 plus the byte, as
nest.svc and mailbox.svc do), written back as it was, and shown as `?`
where UTF-8 is shown (`svctext.Visible`). gem.svc logs the request that sent
such text. Bytes after the NUL of a field of `.DIR` and its padding are
not kept.

The file cache of `BBS_GET_CACHED_GEM` keeps the contents as sent, under the hash of
the content kept and the storage encoding.

### Totals and quotas

Each listing keeps the totals of its subtree (files, directories, links,
missing, bytes, depth) as users see them: a shared tree counts in every place
that has it. The totals of a board are those of its root. A change that would
take a total over its quota is refused (`bbs_gem_quota_exceeded`), unless it
does not make the total grow: an area already over its quota may still
shrink.

| Quota | Default | Boards over it in 2026 |
|---|---|---|
| `nodes`: entries in the area | 100000 | 48 |
| `dirs`: directories in the area | 20000 | 17 |
| `bytes`: bytes of the files | 1G | 17 |
| `width`: entries in one directory | 5000 | 60 |
| `depth`: levels of directories | 12 | 103 |
| `copy`: entries one copy may bring | 10000 | |

The defaults are 2.5 to 10 times the 99th percentile of the boards. Moves
within an area are not copies. Imports ignore quotas. Boards may have their
own (`[board <name>]` in `etc/gem.svc.conf`); the mail folders of people have
`[user_quota]` (20000 entries, 2000 directories, 200 MB by default); the site
has none. Deleted entries go to the trash of their area, which quotas
exclude. The `deleted` and `junk` boards only keep directories
deleted before CONFIG_GEM, so they may have no quota.

## Build and run

```
make
make install                   # gem.svc, gem.ctl -> $BBSHOME/bin
cp ../../../sample/etc/gem.svc.conf $BBSHOME/etc/   # optional
$BBSHOME/bin/gem.svc           # forks into the background; -D for foreground
```

The database is in `$BBSHOME/db/gem.db/` (`gem.pebble/` the index,
`contents.pebble/` the contents, backups in `backup/<name>/{index,contents}`). Flags: `-bbshome`, `-config`, `-datadir`, `-socket`
(`$BBSHOME/run/gem.svc.sock`), `-log` (`$BBSHOME/log/gem.svc.log`),
`-cache-mb`, `-workers`.

mbbsd reads an article as a file (the pager maps it). `BBS_GET_CACHED_GEM` writes
each distinct content once to `$BBSHOME/cache/gem/<2 hex>/<sha256>`
(`file_cache_dir`) and answers its path, which every mbbsd shares; gem.svc
scans the directory on start up and removes the least recently used files
when it grows over `file_cache_size` (1G; 0 turns it off). Mount it as a
tmpfs to keep it off the disk. Links and contents too big for the cache come
in the reply, as `BBS_GET_GEM_CONTENT`, and mbbsd writes them to `tmp/<pid>/gem/`.

gem.svc counts each command (how many, failed, microseconds summed and the
longest: `BBS_GET_GEMS` tells how often directories are read) and the file cache,
and appends them as a line of JSON a day (and when it stops) to
`$BBSHOME/log/gem.stats.jsonl`; `gem.ctl stats` shows them since. The file
cache (`extra.file_cache`) counts `gets`, `hits` (`hit_bytes`), `misses`,
`writes` (`write_bytes`, what went to the disk), `refetches` (contents
written again after they were removed: the cache was too small for them),
`too_big`, `inline`, `errors`, `evictions` (`evict_bytes`,
`evict_idle_seconds`: how long the removed files had been unused, summed),
`stale`, and the files, bytes and limit at the end. Many refetches, or a
short average idle time of the removed files, call for a bigger
`file_cache_size`.

## Importing

```
gem.ctl import-all -j 8        # the site and every board (existing ones skipped)
gem.ctl import-all -users      # ... and the mail folders of people
gem.ctl import Board           # one area (board:Board, user:id, site); -replace
gem.ctl verify                 # reference counts and totals
gem.ctl export Board /tmp/x    # back to files: .DIR, M.*, D*/ as before
gem.ctl render Board [path]    # the .DIR of a directory, made from the fields
gem.ctl index Board            # the table of contents (what mandex made)
gem.ctl resolve-links          # links -> what they point to (import-all does it)
```

The files are left as they are. An import keeps every `.DIR` record (empty or
bad names too, as missing), so `export` writes back the same `.DIR` files,
articles and symbolic links (but for what Big5-UAO cannot say twice the
same, and the bytes after the NULs of `.DIR`, see "Text"); files that no `.DIR` lists are counted
(`unlisted`) and not imported. The table of contents util/mandex wrote
(`.index`) is not kept either: the entry that linked to it (or named it)
becomes an entry of kind `index`, named `S.index` (mandex named it
`S<hex time>`, as any link `stamplink()` makes), titled without the size and
owned by `自動更新` instead of `每天自動更新`; it is listed with the time it
is listed (the date mbbsd shows), mbbsd shows what `BBS_GET_GEM_INDEX` makes, and
`export` writes it as a file, as it is then. New areas get no such entry:
the key `i` of the gem menu shows the table of contents anywhere.
Board names are case-insensitive: of directories differing only in case
(left over from renames), `import-all` makes the area of the one named as
in `.BRD` (else the latest modified) and adds the others whose `.DIR`
lists anything to it as directories titled `[舊目錄] <name>` (`attach`
of `BBS_IMPORT_GEM_AREA`), only when it makes the area, so a rerun adds none
again.

Symbolic links are imported as they are (their targets), then
`resolve-links` (`RESOLVE_LINKS`; `import-all` runs it at the end unless
`-no-resolve`) replaces each by what it points to as it is then, keeping its
header: a directory by the same listing, shared until either side changes
(as a copy), a file by the same content, `.index` by the table of contents.
Absolute targets are taken under BBSHOME or an old BBSHOME (`-old-home`,
default `/home/bbs`), or else by their real path (symbolic links followed)
under the real path of one; relative ones from the directory of the link;
and `etc/SONGBOOK` and `etc/SONGO` as the links `util/initbbs` made.
Targets are kept as `readlink` gave them, so `export` writes the same
links back. In a target `~/` stands for BBSHOME: `gem.ctl link` keeps
`~/etc/Welcome`, which `export` writes under BBSHOME.
A link pointing nowhere, out of `man/` and `home/*/*/man` (reported as "out
of the gem areas; for external links, check the RUNBOOK.md", see links to
files below), or to a directory it is in (which would then hold itself)
becomes missing (keeping its target, which `dump` and `ls` show), and is
reported.
The links of man/ were live: a change of the target showed through them; the
copies are not.

### Links to files of BBSHOME

A board may link to files of BBSHOME under the prefixes it is given, e.g. the
welcome screens of `etc/` that the sysops edit in the gem area of Note:

```
[board Note]                   # in etc/gem.svc.conf
links = etc/

gem.ctl link Note D2D4/D50D/S3FE93553 etc/Welcome_login.0
```

Such a link is listed and read as that file (mbbsd sees a file) and a change
is written to the file (a temporary file renamed over it), so the file is
kept in one place only; `resolve-links` keeps the links to those files as
links. Only `gem.ctl link` (`SET_LINK`) or an import makes one: a copy is
of the content, never the link, and a link of a board that may not (e.g.
moved or copied in a directory) reads nothing. Targets are relative to
BBSHOME and must stay in it, symbolic links included. The files are not in
the backups of gem.svc.

## Deleted entries

An entry deleted in mbbsd (`BBS_DELETE_GEM`, `gem.ctl delete`) is not removed: it
goes to the trash of its area, `trash:<root>` (e.g. `trash:board:Test`),
with where it was (directory and index), who deleted it and when, as Lemmy
marks a post deleted and an admin purges it later. The directories, their
numbering, totals and quotas are those of what is not deleted. The top of
the trash lists the deleted entries, the last deleted first, under names of
their own (`T.<time>.<hex>`); `BBS_GET_GEMS` there gives who deleted each in place
of its owner, and when in place of its time. A trash is read as any area
(`BBS_GET_GEMS`, `BBS_GET_GEM_CONTENT`, `BBS_GET_GEM_INDEX`; `BBS_COPY_GEM` out of it), and changed only by:

```
gem.ctl trash Board              # what was deleted, by whom, when, from where
gem.ctl restore Board T.1.ABC    # back where it was (its index; the end of
                                 # the top if its directory is gone; a new
                                 # name if its own is taken)
gem.ctl purge -days 30           # for cron: remove for good what every trash
                                 # has had for more than 30 days
gem.ctl purge Board T.1.ABC      # one entry, now
gem.ctl prune-missing [-n] [Board...]
                                 # the missing entries (broken links) of
                                 # every area to their trash; -n: list
```

Renaming an area moves its trash, deleting it drops it. `BBS_REMOVE_GEM`
(`gem.ctl rm`) still removes for good, as for the songs ordered past the
limit, and so does `BBS_EXPIRE_GEMS` (`gem.ctl expire -days 5 Note SONGO`, for cron):
the files of a directory older than some days, as `find .../Note/SONGO -mtime +5`
removed them.

## Backups and restores

gem.svc is all there is of the gem areas: `man/` is no longer written
nor backed up by `util/dailybackup.sh`, and old `man.*.tgz` only hold
the files as they were before the switch. The data directory
(`$BBSHOME/db/gem.db/`) has two databases, both needed and only usable
together, from the same backup:

| Directory | What |
|---|---|
| `gem.pebble/` | the index: areas, listings, reference counts, trash |
| `contents.pebble/` | the contents of the files |
| `backup/` | local checkpoints, each `<name>/index` and `<name>/contents` |

### Daily backup

```
gem.ctl daily-backup -dest $BBSHOME/backup/gem
```

Every flag defaults to `[backup]` of `etc/gem.svc.conf` (`dest`, `keep`,
`keep_local`, `verify`, `log`; see `sample/etc/gem.svc.conf`), so cron needs
no flags. A run takes `run/gem.backup.lock` without waiting (a run still
going makes it fail), and `log` (or `-log FILE`; `-log -` for the terminal)
gets the output appended between `====` lines; a failure is then also told
on stderr, so cron mails only failures.

1. A Pebble checkpoint of both databases into
   `db/gem.db/backup/daily-YYYYMMDD-HHMM/{index,contents}` (hard links on
   the same disk, seconds, while gem.svc keeps serving). The contents are
   taken after the index, so they have everything it refers to.
2. With `-dest DIR`, a copy to `DIR/daily-YYYYMMDD-HHMM/`. Pebble tables
   (`*.sst`) never change, so those the previous copy has are hard-linked
   to it and only new ones take space; each copy is still complete by
   itself.
3. With `-verify`, the checkpoint is opened read only and its reference
   counts and totals checked (as `verify-backup`). The copy is trusted and
   not read back, as that takes long when `-dest` is on NFS (as it usually
   is); run `verify-backup` on a copy by hand now and then.
4. Old `daily-*` backups are pruned (`-keep 14` copies under `-dest`,
   `-keep-local 2` checkpoints); a backup that does not verify prunes
   nothing (without `-verify` nothing stops the pruning), and other names
   are never pruned.

Without `-dest` the only backup is on the disk of the data; the examples
use `$BBSHOME/backup/` (relative paths are from `$BBSHOME`), so mount
another disk there or count on the copies off the host. With `[backup]` as
in the sample (`dest = ~/backup/gem`, `verify = 1,15`: the 1st and the 15th also verify
the checkpoint, which reads it all; `verify = sun` would be weekly), the crontab of user bbs (from `$BBSHOME`) is, e.g.:

```
30 4 * * *    bin/gem.ctl daily-backup
# Off the host too; one rsync of the whole tree, so -H keeps the links:
0  6 * * *    rsync -aH --delete backup/gem/ backuphost:backup/gem/
```

The exit code is non-zero when the copy or the verification fails. By
hand, e.g. before an `import -replace` or `verify -fix`:

```
gem.ctl backup                    # db/gem.db/backup/<time>
gem.ctl backup before-fix         # named; never pruned
gem.ctl backup $BBSHOME/backup/gem/x      # to that directory
```

### Verifying a backup

```
gem.ctl verify-backup $BBSHOME/backup/gem/daily-20261128-0430   # OK, or PROBLEMS FOUND (exit 1)
gem.ctl sharing $BBSHOME/backup/gem/daily-20261128-0430         # what is kept once for several places
```

They read the backup only, without gem.svc; `verify-backup` (and
`daily-backup -verify`) tell their progress on stderr, and `gem.ctl
verify` in the log of gem.svc. Run `verify-backup` on the newest backup
now (after setting the backups up, or before relying on one), and weekly
through `daily-backup -verify`. Now and then extract a few areas of a
backup (`extract-backup`, below) and look at them.

### Restoring everything

When the databases are lost or broken (a dead disk, Pebble cannot open
them, `verify` finds what `verify -fix` cannot mend). Every change since the
backup is lost: unlike the posts of nest.svc, the gem areas have no files
left to take newer changes from.

1. Choose the newest backup that verifies (`gem.ctl verify-backup`).
2. Stop gem.svc (mbbsd shows the gem areas as unavailable meanwhile), and
   make sure nothing starts it again:
   ```
   gem.ctl stop                    # returns once the gem.svc process has exited
   gem.ctl ping                    # must fail now
   ```
3. Move the broken databases aside, copy the backup in:
   ```
   cd $BBSHOME/db/gem.db
   mkdir broken && mv gem.pebble contents.pebble broken/
   cp -a $BBSHOME/backup/gem/daily-20261128-0430/index    gem.pebble
   cp -a $BBSHOME/backup/gem/daily-20261128-0430/contents contents.pebble
   ```
   Copy rather than hard-link (see "Hard links into a backup").
4. Start and check:
   ```
   $BBSHOME/bin/gem.svc
   gem.ctl verify
   gem.ctl roots | wc -l
   ```

Boards created, renamed or deleted since the backup do not match their
areas: `gem.ctl rename-root` or `delete-root` those left over; an area
missing for a new board is made when something is first added at its top.

### Converting or repairing the contents

Some old files hold NUL bytes of disk damage, and others may want fixing
by a program. The contents are many and few of them change (on PTT2 45
million), so a conversion has two steps:

1. `gem.ctl convert-plan` reads a backup while the site runs and keeps, in
   a patch (a Pebble of its own), the new content of each content that
   changes, keyed by the hash of the old one. Run again, it goes on where
   it stopped, also on a newer backup of the same database.
2. `gem.ctl convert-apply` puts the patch into the database in place,
   through gem.svc (`APPLY_PATCH`) while it serves, or on the data directory when
   it is stopped: the contents it still has take their new content, those
   made after the plan are converted the same way (the patch keeps its
   arguments), and the listings that refer to them are rewritten, keeping
   their IDs (copies stay shared) and times. It goes in units: the areas,
   then each listing shared by several places, big ones split by directory
   (`-max-entries`). Each unit is worked out from a snapshot without the
   writer's lock, then committed if the listings it rewrites and their
   reference counts are as read (writes elsewhere do not matter); the byte
   totals go up through every parent, which a pass over the listings at the
   start tells (read again if the counts show it changed). References to
   contents are moved one by one. Reads never wait, writes only for each
   commit. The new contents are written in the order of the old ones.

`gem.ctl convert` does both in one, without a backup nor a patch to keep:
it reads every content of the database itself while applying (the same
units), which reads more while gem.svc serves but needs no second step.

`gem.ctl dedupe-dirs` merges the directories alike (copies pasted in
`man/`, which an import kept apart: 1.7 million on PTT1 and PTT2) into
shared listings, as a paste in gem.svc makes them; see the RUNBOOK.

A patch is right for the database however it changed since the backup:
contents are keyed by their hash, and a content changed since has another.
It changes contents, not places: every file with that content changes.

What changes is given by `-strip-nul` (NUL bytes of text contents) and
`-filter CMD` (any program, see the RUNBOOK; it gets the contents as kept,
UTF-8), run in that order, on the contents picked by
`-match RE`, `-root A,B` (with their trash), `-min-size` and `-max-size`.
`-limit N` makes a trial patch (incomplete, refused by `convert-apply`) to
look at with `patch-ls` (the entries it changes) and `patch-diff` (one file).

### Upgrading from layout 3

Layout 3 kept the bytes of the BBS: each `fileheader_t` as it was, the
contents in the storage encoding (`M encoding`). gem.svc refuses such a
database; `gem.ctl upgrade [-strip-nul] [<data_dir>|<backup copy>]`
converts it in place: the data directory with gem.svc stopped, or a copy
of a backup (`index/`, `contents/`) while gem.svc runs. So the gem areas
need not be down for hours: lock them (`gem.ctl lock -all`, with the
gem.ctl of before if its gem.svc has another protocol), take a backup,
upgrade a copy of it, then stop gem.svc, put the copy in place of
`gem.pebble` and `contents.pebble`, start the new gem.svc and `gem.ctl
unlock -all` (the locks came with the copy). Meanwhile the areas are read
only; those made after the lock are not locked and not in the copy. The
RUNBOOK has the commands, and how to try it first on a copy.

1. Every listing is rewritten with the fields of its `fileheader_t`, the
   texts decoded from the encoding of the database (escapes for bytes that
   are not text in it), and so are the reasons of the locks.
2. The listings left to free are freed.
3. On a Big5 database, the contents are converted as by `convert` (on the
   data directory): Big5-UAO text to UTF-8, split characters as SGR 66,
   bytes that are not text as escapes (counted as `escaped`); contents
   already in UTF-8 are kept, so a run that stopped can be run again. `-strip-nul` drops the NUL bytes of text contents
   first.
   The byte totals above them follow.
4. `M version` becomes 4, and the database is verified.

On PTT (3.6 million listings, 36 to 45 million contents, nearly all
changing) step 1 reads and writes the listings once (minutes); step 3 reads
and rewrites every content (124 GB), not measured yet: expect hours. It can
be stopped and run again: listings rewritten are skipped by their version,
and contents in UTF-8 are not Big5-UAO, so none is converted twice; gem.svc
refuses the database until it finished. If it fails or verify finds
problems, put the backup back (see "Restoring everything") and report.
While gem.svc is down mbbsd tells that the gem areas are unavailable for
now.

### Getting entries out of a backup (read only)

`gem.ctl extract-backup` reads a backup directly, read only and without
gem.svc (as `nest.ctl extract-backup` does for posts), and writes a gem
area as files, as `gem.ctl export` does: `.DIR`, `M.*` and `D*/`, in the
encodings of the site, as `man/` had them.

```
B=$BBSHOME/backup/gem/daily-20261128-0430
gem.ctl extract-backup -list $B                              # the gem areas in it
gem.ctl extract-backup -o /tmp/restore/Test Test $B          # an area as files
gem.ctl extract-backup -trash -o /tmp/restore/Test.trash Test $B   # its trash then
```

The output directory must be new or empty (default `./<name of the
area>`). Look at it with any tool, or import it back (below). It works as
well on a copy of the backup on another host.

### Putting entries back

First, without a backup: an entry deleted in mbbsd (`d`, `D`) or with
`gem.ctl delete` is in the trash of its area until `purge` removes it (30
days by the sample crontab):

```
gem.ctl trash Test                # name (T.<time>.<hex>), who, when, from where
gem.ctl restore Test T.1764312345.1B2
```

From a backup, extract the area (above), lock the
area meanwhile (`gem.ctl lock Test restoring`, see "Locking an area"),
then:

- **A whole area** back as it was then (its entries changed since are
  lost; its trash stays as it is now):
  ```
  gem.ctl backup before-restore
  gem.ctl import -replace -dir /tmp/restore/Test Test
  ```
- **Some directories or files** into the live area: import the export as a
  scratch area (any root no board uses), copy from it, then drop it:
  ```
  gem.ctl import -dir /tmp/restore/Test board:RestoreTmp
  gem.ctl ls RestoreTmp D1A2
  gem.ctl cp RestoreTmp D1A2/D3B4 Test D1A2           # -name N if the name is taken
  gem.ctl delete-root board:RestoreTmp
  ```
  `cp` is checked against the quotas of the area (`copy`: 10000 entries at
  once by default); for more, raise them for that board in
  `etc/gem.svc.conf` (`[board <name>]`) and `gem.ctl restart`, or import the
  whole area.
- **The area of a deleted board** (deleting a board drops its area and its
  trash): once the board exists again, `gem.ctl import -replace -dir
  /tmp/restore/<old name> <board>` (creating the board made an empty
  area). The backup still has it under the old name (`extract-backup
  -list`).
- **The mail folder of a person** (`user:<id>`): the same, with root
  `user:<id>`.

Imports ignore quotas. Exported copies of the same tree are no longer
shared after the import (their contents still are, by hash). For a whole
board as it was on a day (its posts, header and files too), see
"Restoring one board to a day" in `bof/service/nest/README.md`.

### Locking an area

```
gem.ctl lock Test restoring from a backup
gem.ctl locks
gem.ctl unlock Test
```

A locked area (and its trash) can be read but not written: gem.svc refuses
(`bbs_gem_area_locked`) adding, changing, removing, deleting,
restoring and expiring entries, moving them in or out, copying into it,
and deleting or renaming the area, from mbbsd and from the tools; mbbsd
tells the user that the gem area is under maintenance. `BBS_PURGE_OLD_GEMS`
leaves its trash alone. `BBS_IMPORT_GEM_AREA` (also `-replace`), `BBS_EXPORT_GEM_AREA`, `VERIFY`
and copying out of it still work. The lock is kept in the index, so it
stays across restarts, and goes with backups taken meanwhile.

### Other situations

- **`verify` reports problems** (reference counts, totals): take a backup,
  then `gem.ctl verify -fix` (refused while an import runs). If gem.svc
  cannot open the databases, restore everything.
- **After a crash or power loss**: start gem.svc, then `gem.ctl verify`.
  Pebble replays its log; writes of the last moment may be lost.
- **Disk full**: local checkpoints hold on to tables Pebble has since
  compacted away. Lower `-keep-local` (at least 1) or remove old
  directories in `db/gem.db/backup/`. `gem.ctl pending` shows listings
  still to be freed after large deletes.
- **Moving the data to another disk or host**: stop gem.svc, `cp -a` both
  databases, point `-datadir` (or `data_dir` in `etc/gem.svc.conf`) there,
  start. Or restore a backup there.
- **Copying live data**: never `tar` or `rsync` `gem.pebble` or
  `contents.pebble` while gem.svc has them open; the copy is inconsistent.
  Use `gem.ctl backup` and copy the checkpoint.
- **Hard links into a backup**: tables (`*.sst`) are shared safely, but
  Pebble rewrites or recycles its other files (`MANIFEST-*`, `*.log`,
  `OPTIONS-*`) in place, which would change the backup too. Never let a
  gem.svc open a directory whose non-table files are hard links into a
  backup; `cp -a` it.
- **Only an old `man/` is left** (e.g. the `man.*.tgz` of the daily
  backup from before the switch): unpack it and `gem.ctl
  import -replace -dir <dir> <board>`, as the first import did.

## Checking the data

`gem.ctl dump` writes every entry as a line of JSON, for checks with `jq`
or a script instead of a new command each time. It reads a backup
(`-backup DIR`), or else asks gem.svc for a checkpoint (`BACKUP`, hard
links, seconds) and removes it afterwards: never the live database.

```
gem.ctl dump > /tmp/gem.jsonl                       # all areas
gem.ctl dump -trash -raw Test                       # one area, its trash, header bytes
gem.ctl dump -backup $B | jq -c 'select(.kind=="missing" and .name=="")'
```

Each line has `root`, `path` (the directories), `index` (from 0; mbbsd
shows index+1), `name`, `kind`, `owner`, `bbs_date`, `title` (UTF-8),
`bbs_filemode`, `updated` (mtime); files `size` (`-blob`: the content
hash), links `target`, directories `totals`, entries at the top of a trash
`trash` (where they were, by whom, when), and with `-raw` `bbs_header`, the
128 bytes of the record as `.DIR` has it (the memory encoding of the site),
in hex.
Parents come before what is below them.

## mbbsd

mbbsd shows the gem areas with `mbbsd/gem.c` (the menus, keys and prompts of
the old `announce.c`, which read and wrote `man/` and is gone) through the
client in `bof/client/gem.c` (`bof/include/gem_svc.h`); `svc.ctl start-all`
(`shmctl init`) starts `gem.svc`. Directories are still named by the paths of `man/`, which
`gem_path_parse()` maps to a root and a path, so the callers of `a_menu()` did
not change. Articles are read and edited through a file in `tmp/<pid>/gem/`.
A paste of a copied directory shares it (copy on write). The entry of kind
`index`, and the key `i`, show what `BBS_GET_GEM_INDEX` makes (one snapshot, each
directory read once, cut at 16 MB; `util/mandex` is gone). Deleting (`d`, `D`)
moves entries to the trash of the area (no more to the gem area of the board
`deleted`, nor files to the posts of the board); `u` opens the trash, path
`trash/<root>` for `gem_path_parse()`, read only but for `u` at its top, which
restores an entry where it was. Links are not followed: one left by an import
(before `resolve-links`) shows as broken. The films of the `Note` board, the
songs ordered (`SONGO` of its gem area) and the songbook (`SONGBOOK`, named
directly, no more through `etc/`), the creation, renaming and removal of
boards follow gem.svc as well.

A new site: `util/initbbs` starts gem.svc and makes the gem areas there
(the site, each board, and the songbook and the moving board of `Note`);
there is no `man/` (`docs/INSTALL.md`).

A site still on `man/`: import everything (`gem.ctl import-all -users`)
before the new mbbsd. `gem.ctl export` still writes an area back into the
files of `man/` (e.g. for another BBS), but mbbsd no longer reads them.

## Protocol

`$BBSHOME/run/gem.svc.sock`, messages of `bof/lib/svcmsg` (with `PING` and
`STATUS`, which has Pebble's metrics too; `bof/lib/svcrpc`). Errors have
`bbs_` names as Lemmy has no gem area (`bbs_couldnt_find_gem_area`,
`bbs_couldnt_find_gem`, `bbs_gem_already_exists`, `bbs_gem_quota_exceeded`,
...).

An area is `bbs_gem_area` (a bare board name is `board:<name>`). A directory
is that and `bbs_path`, names joined by `/`, empty for the top. An entry is a
directory, `bbs_gem_file` (its name) and `bbs_index`, where the client last
saw it (-1 or not sent if unknown). Adding at the top of an area that has
none makes it.

Reads take a `role`: `all` (the default; mbbsd checks people itself) or
`public` (the web, through mand): only boards and the site, without the
entries marked hidden or for moderators (`FILE_HIDE`, `FILE_BM`). A path
through such an entry is not found, and indexes are those the role lists,
so a page of the web is one call however deep it is. The totals of a
public listing leave out its hidden entries but not those deeper below.

Text is UTF-8, as gem.svc keeps it and as with the other services; only
renders (`BBS_RENDER_GEMS`, `BBS_GET_GEM_INDEX`, `BBS_GET_CACHED_GEM`) are in
the BBS encodings. Text that is not UTF-8 is refused with
`bbs_invalid_encoding`. The C client (`bof/client/gem.c`) converts what mbbsd
has and gives it `gem_entry_t` (`bof/include/gem_svc.h`) in the BBS encodings.

An entry is replied as these fields, those that are empty or 0 left out; a
list repeats them, each entry beginning with its `kind`:

- `kind` (`file`, `dir`, `link`, `missing`, `index`), `bbs_gem_file`,
  `bbs_nodes` (dir: entries below), `bbs_bytes` (file: size; dir: bytes
  below), `bbs_changed_at` (made or last changed);
- those of `fileheader_t`: `name` (the title), `creator_name`, `bbs_date` (as
  listed), `updated_at`, `bbs_money`, `bbs_modes`, `upvotes`, `downvotes`,
  `comments`.

A command that takes the "header" of an entry takes the latter and
`new_gem_file`, its new name.

| Command | Fields | Reply |
|---|---|---|
| `BBS_GET_GEM_AREAS` | | `bbs_gem_area`... |
| `BBS_STAT_GEM_AREA` | area | `files`, `dirs`, `links`, `missing`, `bytes`, `depth` |
| `BBS_GET_GEM_QUOTA` | area | `nodes`, `dirs`, `bytes`, `width`, `depth`, `copy` (0: none) |
| `BBS_GET_GEMS` | directory, `offset`, `limit` (-1 or not sent: all), `role` | `total` (entries of the directory), those of `BBS_STAT_GEM_AREA` below it, then entries |
| `BBS_GET_GEM` | entry, `role` | `bbs_index`, `bbs_target` (links), the entry |
| `BBS_GET_GEM_CONTENT` | entry, `role` | `bbs_changed_at`, `content` (UTF-8) |
| `BBS_GET_CACHED_GEM` | entry, `role` | `path` (a file, shared, read only) and its `bbs_bytes`, or `content`; `bbs_changed_at`; in the storage encoding |
| `BBS_CREATE_GEM` | `kind` (`file` or `dir`), directory, `pos` (-1: the end), header, `content` | `bbs_index`, the entry (an empty name is made up) |
| `BBS_EDIT_GEM` | entry, header (an empty name keeps the old one) | the entry. An owner, title or date that renders as the kept one is kept whole |
| `BBS_SET_GEM_CONTENT` | entry, `content` | |
| `BBS_SET_GEM_LINK` | entry, `bbs_target` | the entry, a link now |
| `BBS_REMOVE_GEM` | entry | (for good) |
| `BBS_REORDER_GEM` | entry, `pos` | `bbs_index` |
| `BBS_COPY_GEM`, `BBS_MOVE_GEM` | entry, `to_gem_area`, `to_path`, `pos`, header (kept if there is no `new_gem_file`) | `bbs_index`, the entry |
| `BBS_DELETE_GEM` | entry, `bbs_deleted_by` | `bbs_gem_file` (its name in the trash) |
| `BBS_GET_DELETED_GEMS` | area | of each: `bbs_gem_file`, `kind`, `deleted_at`, `bbs_deleted_by`, where it was (`bbs_index`, `old_gem_file`, `bbs_path`), `name` |
| `BBS_GET_DELETED_GEM` | area, `bbs_gem_file` | the same of one |
| `BBS_RESTORE_GEM` | area, `bbs_gem_file` | `bbs_index`, `bbs_gem_file`, `bbs_path`: where it is now |
| `BBS_PURGE_GEM` | area, `bbs_gem_file` | |
| `BBS_PURGE_OLD_GEMS` | `days` | `count`: what every trash had for longer |
| `BBS_PRUNE_MISSING_GEMS` | area or `*`, `bbs_deleted_by`, `dry` | `entry`... (to the trash; `dry`: listed only) |
| `BBS_EXPIRE_GEMS` | directory, `days` | `count` (files older than that, for good) |
| `BBS_CREATE_GEM_AREA`, `BBS_DELETE_GEM_AREA` | area | |
| `BBS_RENAME_GEM_AREA` | area, `new_gem_area` | |
| `BBS_IMPORT_GEM_AREA` | area, `replace`, `attach`, `dir` (absolute) | `ms`, `text` |
| `BBS_IMPORT_DIGEST` | area (a board), `dir` (absolute) | `ms`, `text`, `added`, `existing`, `missing`, `errors` |
| `BBS_EXPORT_GEM_AREA` | area, `dir` (absolute) | `text` |
| `BBS_GET_GEM_INDEX` | area | `content`: the table of contents |
| `BBS_RENDER_GEMS` | directory, `role` | `content`: the `.DIR` of the directory, made from the fields kept |
| `BBS_RESOLVE_GEM_LINKS` | `old_home`... (absolute) | `dirs`, `files`, `indexes`, `broken`, `loops`, `problem`... |
| `BBS_LOCK_GEM_AREA` | area, `locked_by`, `reason` | |
| `BBS_UNLOCK_GEM_AREA` | area | `unlocked`: whether it was locked |
| `BBS_GEM_AREA_LOCKS` | | `bbs_gem_area`, `locked_by`, `locked_at`, `reason` of each |
| `VERIFY` | `fix` | `ok`, `listings`, `blobs`, `entries`, `stored_bytes`, `pending`, `problem`... |
| `APPLY_PATCH` | `dir` (absolute), `pause`, `max`, `workers` | `text` (a patch of `convert-plan`, area by area; not during imports) |
| `DEDUPE` | `dry`, `batch`, `pause` | `text` (merges directories alike; not during imports) |
| `BACKUP` | `name` or an absolute path | `path` of the Pebble checkpoint |
| `COMPACT` | `which` (`index`, `contents`) | `seconds` |
| `PENDING` | | `count` of listings waiting to be freed |
| `STATS` | | `text`: the counts of the commands and the file cache as JSON (svcstats) |

## Quick guide

`RUNBOOK.md` has the common steps of this file in short, in Traditional
Chinese.
