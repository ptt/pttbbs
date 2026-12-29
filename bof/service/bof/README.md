# BoF server (`bof.svc`)

The application service of the BBS: what takes several steps in several
services, written once for every way into the BBS, which only has the
screens or the protocol. `mbbsd` calls it through
`bof/client/bofsvc.c`, `gw-http` through its own client.

## What belongs here

- **All writes of the web.** The gateway (`gw-http`) is to have no libbof and
  no cgo: whatever it changes through BoF, be it one step or many, goes
  through here. It is moved over a flow at a time.
- **Of mbbsd, what the web does too in several steps**, so that both go by
  the same rules. What stays in the terminal stays in mbbsd: bad posts
  (`bbs_bad_post` of `REMOVE_POST` only leaves the penalty and the mail to
  mbbsd), and whatever is about money, are not for the web. The one exception
  is a post that goes, which takes back what it earned there too: else it
  could be earned here and kept by deleting it there. Mails to many cost money
  past the free ones of the day: only mbbsd asks to be charged. mbbsd may call BoF for
  single steps.
- **No relaying of reads.** Lists, posts and the like are read from where
  they are (SHM, files, nest.svc, poll.svc, ...), without cgo in Go by
  `site/read` (see `bof/README.md`, "In Go").
  Passing them through here would only copy and encode them once more, and
  wait for the lock below. Whether someone may do one of the writes here
  (`BBS_CHECK_PETITION`) is not a read in this sense, but is not for lists.
- **The rules**, for whoever cannot link `site/policy` (mbbsd, `util/`):
  whether a person may do something (`BBS_CHECK_ABILITIES`), and what a person
  is to every board at once (`BBS_GET_COMMUNITY_ACCESS`, for lists). Programs
  in Go link the package, and do not ask here. These do not wait for the lock.
- **One lock.** Calls into libbof hold it, as it is not thread-safe, which
  takes some 400 comments or votes a second here: enough for the web, but
  what is asked for each page does not belong here. mbbsd comments by itself.
  What is slow and needs no BBS (hashing passwords) has a lock of its own.

It grows a flow at a time, as mbbsd moves onto it. Now: petitions, polls,
muting, moderators, deleting and removing posts (also many at once), their titles,
reviewing registration forms, contact emails, new accounts, mails to many;
and from the web
only: posting, comments and votes; settings, passwords and 2FA of accounts,
their permissions and deletion; boards and what their moderators change;
pinning, locking and marking posts, reports, mails.

## Layout

| Directory | What |
|---|---|
| `flow/` | The flows, a file each, on interfaces: tested without a BBS |
| `../../../service/bof/bbs/` | The BBS for them, through libbof (cgo): of the site, which hands it to the flows |
| `rpc/` | The commands, a file for each flow. The protocol is that of `bof/lib/svcrpc` (`bof/include/svcmsg.h` in C) |
| `../../../service/bof/cmd/bof.ctl/` | `bof.ctl`: ping, status, restart, stop |

The rules are not in libbof: the site gives them to the flows, asks them before
each call into libbof, and leaves the verdicts there for the call
(`bbs/judge.go`). What libbof asks that was not judged is denied.

A flow checks who asks, does its steps, and takes back the first ones if a
later one fails. What cannot be taken back (a poll that people may see) is
kept, and the reply tells what is missing.

Like other services it trusts who can open its socket (mode 0660) about who
the user is.
