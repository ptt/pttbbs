# Upgrade Tools

This directory contains upgrading tools and scripts. Usually you should
stop the whole BBS and then run the scripts here.

See also `UPDATING.md` (which steps each version needs) and
`docs/guide/nest_migration.md`.

## With nest.svc

With nest.svc (`CONFIG_NEST`), the files of the boards (`.DIR`, articles)
are only its cache, and `.BRD` is mirrored into it. These tools write the
files directly, not through BoF, so:

- Run the tools that rewrite posts (`convert_utf8`, `convert_sgr_66`)
  before the boards are imported into nest.svc (`nest.ctl import-board`);
  on a site already on nest.svc, the next render or sync of nest.svc
  reverts them. Stop nest.svc, run them, and import the boards again.
- The gem areas in gem.svc are not files any more: instead of
  `convert_sgr_66`, use `gem.ctl convert-plan -sgr66` and `convert-apply`
  (see `bof/service/gem/RUNBOOK.md`).

## comment_readonly

`comment_readonly` keeps the comments of the boards with moderators as
they are (`BRD_COMMENT_READONLY`: people may neither edit nor delete their
own), as many moderators want when the comments move to nest.svc. Run it
by hand once when switching (dry run unless `-w`); it writes `.BRD`
through BoF, which tells nest.svc.

```bash
make -C upgrade comment_readonly
upgrade/comment_readonly        # dry run
upgrade/comment_readonly -w
```

## purge_pruned

person.svc leaves some old accounts out when it imports `.PASSWDS` (see
`UPDATING.md`); their IDs and emails are free at once, but their homes and
what the services keep of them stay. `purge_pruned` moves each home to
`purged/home/<userid>.pruned` and drops the rest through BoF, as for a
deleted account. Run it with the site up (dry run unless `-w`; `-s LINE`
resumes).

```bash
make -C upgrade purge_pruned
upgrade/purge_pruned        # dry run
upgrade/purge_pruned -w
```
