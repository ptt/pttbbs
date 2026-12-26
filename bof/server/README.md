# BoF server (`bof.svc`)

The application service of the BBS: what takes several steps in several
services, written once for every way into the BBS, which only has the
screens or the protocol. `mbbsd` calls it through
`common/bbs/bofsvc.c`; a web gateway may later.

## What belongs here

- **What both do.** Only flows that mbbsd and the web both offer. What
  stays in the terminal stays in mbbsd: bad posts (`bbs_bad_post` of
  `REMOVE_POST` only leaves the penalty and the mail to mbbsd), and whatever is about money, are not for the web. The
  one exception is a post that goes, which takes back what it earned there
  too: else it could be earned here and kept by deleting it there.
- **Actions, not data.** A request says who does what, and the reply is what
  came of it: small both ways, but for what the user wrote.
- **No relaying of reads.** Lists, posts and the like are read from where
  they are (SHM, files, nest.svc, poll.svc, ...). Passing them through here
  would only copy and encode them once more.
- **No single steps.** What is one call to one service, with nothing to
  check before or do after, is called there.
- **Nothing hot.** Calls into libbof hold one lock, as it is not
  thread-safe. That is fine at the pace people open polls, not for
  comments or the lists of boards.

It grows a flow at a time, as mbbsd moves onto it. Now: petitions, polls,
muting, moderators, deleting and removing posts (also many at once), their titles,
reviewing registration forms.

## Layout

| Directory | What |
|---|---|
| `flow/` | The flows, a file each, on interfaces: tested without a BBS |
| `bbs/` | The BBS for them, through libbof (cgo) |
| `rpc/` | The commands, a file for each flow. The messages are those of `service/svcmsg` (`include/svcmsg.h` in C) |
| `cmd/bof.ctl/` | `bof.ctl`: ping, status, restart, stop |

A flow checks who asks, does its steps, and takes back the first ones if a
later one fails. What cannot be taken back (a poll that people may see) is
kept, and the reply tells what is missing.

Like other services it trusts who can open its socket (mode 0660) about who
the user is.
