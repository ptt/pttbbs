# poll.svc

Keeps the board polls in SQLite (`$BBSHOME/db/poll.db/poll.sqlite3`) and
closes them when their time is up. mbbsd (`CONFIG_POLL_SVC`) opens polls,
votes and lists them through it. When polls close (on time, or early by a
moderator) poll.svc runs `$BBSHOME/bin/pollreport` (`util/pollreport`,
`-report-cmd`), which posts the reports through bof and acknowledges them;
reports left due are tried again every 10 minutes.

The wire protocol is described at the top of `daemon/server.go`.

## Model

Lemmy has no polls, so the model follows Reddit (a poll belongs to a post,
with options, an end time and the user's selection) and the tables of
Discourse's poll plugin (`poll`, `poll_option`, `poll_vote`). BBS-only
columns and tables have a `bbs_` prefix. Deviations:

- `poll_voter` keeps one row per ballot: its primary key makes a person vote
  once, in the same transaction as the choices, and it holds what the BBS
  logs (IP, comment).
- Ballots cannot be changed.
- Who may vote in a private poll is the board's list (`can_vote`, as
  Discourse's groups), checked by mbbsd.
- `bbs_poll_skip` keeps who chose not to be asked about a poll again.

Persons are the packed local_user numbers of nest (usernum and firstlogin).

## Operation

```
bin/poll.svc                 # daemonizes; log in log/poll.svc.log
bin/poll.ctl restart|stop|ping|metrics
bin/poll.ctl running         # open polls of all boards
bin/poll.ctl all             # every poll (flags: r removed, p private, d report due)
bin/poll.ctl list <bid>      # open polls of a board
bin/poll.ctl show <poll_id>  # results
bin/poll.ctl due             # closed polls whose report is not posted
```

poll.ctl prints texts in Big5 when the locale says Big5 (`-encoding` to
choose).

Back up `db/poll.db/` with the SQLite backup API or while the service is
stopped (the database is in WAL mode).
