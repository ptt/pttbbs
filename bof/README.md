# BoF - Birds Of Feather

*The meta layer between BBS and community systems.*

> Birds of a feather flock together.

**BoF** is a new layer, designed and built from scratch by
**[Hung-Te Lin (piaip)](http://github.com/hungte/)**, that sits between the user
interfaces of a community -- a telnet BBS, a web front end, a Lemmy app -- and
the systems that keep its data. Every interface talks to its community through
the same small, well-defined API; every storage system serves the same API from
behind. People who gather around the same things (the birds of a feather) should
be able to meet whichever door they come in by.

BoF grew up inside [PTT BBS](https://github.com/ptt/pttbbs), the largest
BBS in Taiwan, as the way to take the BBS apart: to let the telnet UI
(`mbbsd`) stop reaching into files on disk, and to let the same boards be
served to modern community clients and, one day, to the Fediverse. Its design is shaped by three community platforms: **Lemmy** for the core
API and data model, **Discourse** for discussion semantics, and **Reddit**
for the voting and scoring model.

## Why

A classic BBS is one big program in which the user interface, the
business rules and the on-disk formats (`.DIR`, `boards/`, `.PASSWDS`, ...)
are woven together. That made it fast and robust for decades, but it also
means every new client must reimplement the BBS, and every change to the
storage must touch the UI.

BoF cuts the BBS in two:

```mermaid
flowchart LR
    subgraph UI["User interfaces"]
        mbbsd["mbbsd (telnet)"]
        web["Web / apps"]
        lemmy["Lemmy clients (via a gateway)"]
    end
    subgraph BOF["BoF"]
        api["Lemmy-shaped API: posts, comments, reports, modlog"]
        virt["storage virtualization: one backend, checked requests"]
    end
    subgraph STORE["Storage backends"]
        files["BBS files (.DIR, boards/, time capsule)"]
        svc["services (nest.svc, ...)"]
    end
    mbbsd --> api
    web --> api
    lemmy --> api
    api --> virt
    virt --> files
    virt --> svc
```

## Design principles

- **Lemmy first.** The API follows [Lemmy](https://join-lemmy.org/docs/)
  (API v3): its entities (person, community, post, comment, post_like), its
  field and method names (`CreatePost`, `DeletePost`, `RemovePost`,
  `LockPost`, `CreateCommentLike`, ...), its ID semantics (global, stable,
  never reused) and its error names (`couldnt_find_post`, ...). A BBS that
  speaks Lemmy can be served to Lemmy clients and can federate.
- **Then Reddit, then Discourse.** What Lemmy cannot express follows
  Reddit (scores, crossposts, archived threads, ...), then Discourse (edit
  history, anonymous posting, slow mode, trust levels, ...). Only what none
  of them has is designed anew. BBS-only fields are prefixed with `bbs_`.
- **Identity is logical, layout is physical.** IDs and names follow
  Lemmy; how data is laid out on disk follows how it is used (for example,
  a post's comments are kept together, as a BBS shows them all at once).
- **In-process and fast.** For a telnet UI, BoF is a C library linked into
  the program, not a remote service: a key press must not wait for IPC.
  Gateways for other clients may expose the same API over the network.
- **One backend at a time, one API.** Below the API, the storage
  virtualization ([`bof/include/bof_storage.h`](include/bof_storage.h))
  calls one backend: the files of a classic BBS (`site/adapter/fs/`), or a service
  such as `nest.svc` (Nest: Network of Entries, Scores & Threads, as birds
  live in nests; Pebble and SQLite; `bof/backend/nest.c`, where nest.svc is). A
  backend may be made of others: nest.svc's keeps posts in nest.svc and
  the files of the boards as its cache, by calling the files backend
  itself ([`site/include/fs.h`](../site/include/fs.h)), so the two stay in
  step in one place rather than by a fan-out of writes. What the backend
  cannot do gives `bbs_storage_not_supported`. The checks of the actor and
  of the request are the API's (`bof/`), the same for any backend. The
  user interface does not know or care which backend it is. The
  mailboxes have backends of their own (`bof_mailbox_ops_t`: the files, or
  mailbox.svc), chosen apart from that of the boards, so a site may move
  one before the other. The accounts are person.svc's
  (`bof_person_ops_t`, `bof_person_svc`), named by person ID
  (`bbs_local_user` packs it with firstlogin), as nest.svc and poll.svc
  keep them; old slot values are only read
  (`bof_bbs_from_legacy_user()`).
- **Private stays private.** The real person behind an anonymous post,
  IP addresses and hidden boards are never exposed through BoF views.

## The API at a glance

The C API is declared in [`bof/include/bof.h`](include/bof.h). Every call
takes the actor (the authenticated local user) and a request struct, fills
a response struct, and returns a `bof_error_t`:

```c
bof_actor_t me = { .name = "piaip", .from = "140.112.1.1" };
bof_remove_post_t req = { .post = ref, .removed = 1, .reason = "spam" };
bof_post_result_t res;

bof_error_t err = bof_remove_post(&me, &req, &res);
if (err != BOF_OK)
    printf("failed: %s\n", bof_error_name(err));   /* e.g. couldnt_find_post */
```

| Area | Lemmy | BoF |
|---|---|---|
| Errors | `couldnt_find_post`, ... | `bof_error_t`, `bof_error_name()` |
| People | `person`, `local_user`, `GetPersonDetails`, `person_id` in requests | `bof_person_id_t` (from person.svc), `bof_actor_t`, `bof_person_t`, `bof_get_person()`; `bof_person_ref_t` names a person by ID, userid or account, and `bof_bbs_resolve_person()` finds it (deleted ones too); `bof_bbs_person_id()` gives the person ID of an account for replies (`creator_id`); `SaveUserSettings`, `ChangePassword`, `GenerateTotpSecret`, `UpdateTotp` and `AddAdmin` are `bof_save_user_settings()`, `bof_change_password()`, `bof_generate_totp_secret()`, `bof_update_totp()` and `bof_add_admin()`; changes of an account (checked against the actor: account admins, or the person for its own settings): `bof_bbs_change_person()` (what becomes of it, e.g. banned; the site says which permissions that is), `bof_bbs_set_roles()`, `bof_bbs_set_2fa()`, `bof_bbs_set_registration()`, `bof_bbs_save_settings()` (`SaveUserSettings`) |
| Communities | `community`, `GetCommunity`, `ListCommunities`, `CreateCommunity`, `EditCommunity`, `RemoveCommunity` | `bof_community_t`, `bof_get_community()`, `bof_list_communities()`, `bof_bbs_community_id()`, `bof_create_community()` and `bof_edit_community()` (the fields asked; what the BBS keeps beyond them stays), `bof_bbs_edit_settings()` (only what moderators change), `bof_remove_community()`; renaming, merging and rebuilding boards: `bof_bbs_rename_community()` (as Discourse renames a category), `bof_bbs_merge_communities()` (as Discourse moves topics), `bof_bbs_rebuild_community()` |
| Rules | checked in each call (bans, hidden posts, moderators) | `bof_can()`: whether an actor may do one of `BOF_ABILITIES` to a target, and why not (`BOF_DENIALS`), as Discourse's `Guardian`; the site decides (`bof_site_ops_t.can`), or else `policy.c`; checked by the API for an actor with `bbs_person` |
| IDs | `post.id`, `comment.id` (nest.svc's: a serial; the post and floor) | `bof_post_id_t`, `bof_comment_id()`, `bof_bbs_get_post_id()`, `bof_bbs_get_post_key()`, `bof_bbs_find_post()` |
| Posts | `CreatePost`, `EditPost`, `DeletePost`, `RemovePost`, `FeaturePost` | `bof_create_post()`, `bof_edit_post()`, `bof_delete_post()`, `bof_remove_post()`, `bof_feature_post()`; what PTT calls locking a post is hiding it, `bof_bbs_hide_post()` (`FILE_HIDE`; the content is kept as a revision and the file shows a placeholder; Lemmy clients see it removed), not Lemmy's `LockPost`, which is not there yet; restoring from the archive is `bof_bbs_restore_post()` (as Discourse's recover), not `deleted: false` / `removed: false` |
| Reading | `GetPosts`, `GetPost`, `MarkPostAsRead` | `bof_get_posts()` (with `read` and `bbs_changed`, Lemmy's `PostView.read` and `unread_comments > 0`, if asked), `bof_get_post()`, `bof_mark_post_as_read()` |
| Comments | `CreateComment` (+ `CreatePostLike` for a push or boo), `GetComments`, `EditComment`, `DeleteComment`, `RemoveComment`; Discourse's `post_revisions` | `bof_create_comment()`, `bof_get_comments()`, `bof_edit_comment()`, `bof_delete_comment()`, `bof_remove_comment()`, `bof_get_comment_revisions()` |
| Reports | `CreatePostReport`, `CreateCommentReport`, `ListReports`, `Resolve*Report` | `bof_create_report()`, `bof_list_reports()`, `bof_resolve_report()` |
| Modlog | `GetModlog`, `mod_*` | `bof_get_modlog()`, `bof_modlog_*()`; moderation calls take their record |
| Private messages | `CreatePrivateMessage`, `EditPrivateMessage`, `DeletePrivateMessage` (`deleted: false` restores), `MarkPrivateMessageAsRead`, `GetPrivateMessages` | `bof_create_private_message()`, `bof_edit_private_message()`, `bof_delete_private_message()`, `bof_mark_private_message_as_read()`, `bof_get_private_messages()`; a copy per mailbox (as Reddit's inbox and sent), named by mailbox and file name; BBS only: `bof_bbs_set_private_message_modes()`, `bof_bbs_delete_private_messages()`, `bof_bbs_mark_all_private_messages_as_read()`, `bof_bbs_get_private_message_file()`, `bof_bbs_rebuild_mailbox()`, `bof_bbs_mail_begin()`/`bof_bbs_mail_end()`/`bof_bbs_mail_to()`. Backends of their own (`bof_mailbox_ops_t`): with `CONFIG_MAILBOX` mailbox.svc keeps them (`bof/backend/mailbox.c`, `bof/include/mailbox_svc.h`); else the files (`site/adapter/fs/mail.c`), with the time capsule as the trash |
| Bulk | Discourse's bulk delete | `bof_remove_posts()` |
| BBS only | - | `bof_bbs_set_post_modes()`, `bof_bbs_reset_post_score()`, `bof_bbs_mask_post()`, `bof_bbs_remove_crosspost()`; the content: `bof_bbs_get_post_file()` (to read), `bof_bbs_get_post_body()` (to edit), `bof_bbs_name_post()`, `bof_bbs_format_post_header()`, `bof_bbs_format_post_origin()`, `bof_bbs_format_comment()` and `bof_bbs_comment_width()` (the line of a comment; `bof_create_comment()` makes it from the text alone); the time capsule: `bof_get_post_revisions()`, `bof_get_post_revision_file()`, `bof_list_post_revisions()`, `bof_bbs_list_archived_posts()` (Discourse's `post_revisions`); the archive of a board, old posts out of its list (Reddit's archived posts): `bof_bbs_get_archive_years()`, `bof_bbs_get_archive()` |

The API grows one feature at a time, as `mbbsd` moves onto it.

## bof.svc

`bof.svc` (`bof/service/bof/`) has the logic that takes several steps in
several services, such as a petition: a post, its poll, and the signatures
listed in the post. mbbsd asks it for those, and links BoF for the rest.
The web gateway is to ask it for all it writes, and to link no BoF.
See its `README.md` for what belongs there.

## In Go

BoF is one library, libbof, for whatever can link it. Go programs could by
cgo, but then wait for each other: libbof is not thread-safe. So for them:

- **Writes and rules of many steps are not written twice.** They go through
  `bof.svc` (`service/bof/`), which has libbof.
- **Who may do what is written in Go alone**: `../site/policy/`. bof.svc and
  the gateway link it; mbbsd asks bof.svc (`bofsvc_check_abilities()`,
  `bofsvc_get_community_access()`), and denies while it does not answer.
- **Reads are**, as an IPC for each would be too slow: `../site/read/`
  (boards, accounts and their files) and `../site/shm/` (the SHM). They
  never write.
  Its layout, and the constants of the BBS in `../site/siteconst/`, are generated
  from the C headers.

`service/` has the services that BoF keeps its data in, and `lib/` what any
program in Go may use: nothing in it knows the SHM or links the libraries of
the BBS. What does is in `../site/` (module `bof-site`), which is of the BBS
that BoF runs on: the four above, without cgo, and `../site/cbbs/`, on the
libraries of `common/`.

BoF never imports the site. A service that needs something of it declares an
interface (with the types of `siteapi/`), and its program, in
`../site/service/<name>/`, gives it what the site has. Only notify.svc needs
nothing and has its program here. ipc.svc, search.svc and utmp.svc are all
about the BBS, and wholly in `../site/service/`.

What a BBS had before the services is of the site too. The services see it
as `LegacyFiles` (nest.svc, gem.svc), `Cache` (mailbox.svc) and `Text`
(mailer.svc), and the files that the BBS still reads as `SiteFiles`
(nest.svc) and `Lists` (friend.svc); the importers of `.BRD`, `.DIR` and `man/`, `fileheader_t`
(`../site/fhdr/`) and the tables of Big5 (`../site/big5uao/`) are there.

The services keep UTF-8. A byte that is no text is kept as an escape, which
`lib/svctext` defines: it is in the databases and on the wire, so it is of
BoF. For what is not UTF-8 the site gives a `siteapi.Codec`:

- as a setting of a service, for the files that the site has now;
- as `siteapi.Legacy`, for old names, records and databases, which are in the
  encoding of the BBS whatever its settings are.

`main` sets both, and `siteapi.SiteLimits`, before anything else. A service
does not start without its `Codec`, and reading old text without `Legacy`
panics, rather than taking another encoding. `siteapi/test` has an encoding
for the tests of BoF.

Whoever changes a rule or a format in C changes it there as well.
`make -C site/read test` runs both on the same input and fails when they
differ; what is added to `site/read/` gets a case there.

## Gateways

A program other than the BBS, such as a Lemmy API server in front of it,
uses BoF the same way `mbbsd` does:

- **Linking and opening.** Link `bof/libbof_gateway.a` (BoF with the
  globals the programs of the BBS define themselves) and the libraries in
  `common/`, include [`bof/include/bof_gateway.h`](include/bof_gateway.h),
  and call `bof_gateway_open()` once: it enters `BBSHOME` and attaches the
  board cache of the running BBS.
- **UTF-8.** BoF builds once and speaks UTF-8 for every API text, struct
  and string in `bof_strings.h`, regardless of the site's memory encoding
  (`MB_IS_*`); gateways link `bof/libbof_gateway.a` and `common/*/lib*.a`
  directly without a separate UTF-8 build. BBS callers in another memory
  encoding (such as Big5 `mbbsd`) go through
  [`include/bof_compat.h`](../include/bof_compat.h) and
  [`site/include/site_convert.h`](../site/include/site_convert.h). The files on disk
  stay in the site's storage encoding; conversion happens only at disk
  boundaries.
- **One call at a time.** BoF is not thread-safe (the date functions of
  the common library, the backend in use, the read records of a
  session): a server serializes its calls (one lock) or runs them in
  worker processes. The read marks (`readmarks.c`) are those of one
  person at a time: before the calls of a user, a gateway makes them its
  person with `bof_bbs_read_marks_switch()`. It saves those of the one
  before, unless the gateway keeps persons (`bof_bbs_read_marks_cache()`:
  the least recently used are saved when dropped, the rest by
  `bof_bbs_read_marks_flush()` on a timer and at exit); calls of one
  person kept in one worker then rarely load or save them.
- **IDs.** Lemmy's IDs are nest.svc's, so a gateway needs it as the
  backend. A post ID gives its key (`bof_bbs_get_post_key()`), the key
  where it is now (`bof_bbs_find_post()`), which makes the
  `bof_post_ref_t` the other calls take; a comment ID is its post and
  floor (`bof_comment_id_split()`); `bof_bbs_community_id()` gives the ID
  of a community.
- **Who.** `bof_get_person()` gives the person of the authenticated user;
  an actor with it (`bbs_person`, with `name`, `from` and
  `bbs_local_user`) has BoF check the rules of the BBS on each call, as
  Lemmy does, and take nothing about a post from the request but its
  board and file name: the list is the board's, the record is read again
  from it, a new post or comment is the actor's (from its title and body,
  or from what was typed), and an edited body comes from `tmp/`. The
  reads take no actor: before listing or reading, check
  `BOF_CAN_SEE_COMMUNITY`. For any caller, names and lists must stay in
  their board (`bof_bbs_valid_post_file()`).
- **Texts.** API strings and in-memory bodies (`bof_create_post_t.body`,
  `bof_edit_post_t.body`) are UTF-8. Cached post and mail files returned by
  `bof_bbs_get_post_file()` or `bof_bbs_get_private_message_file()` are in
  the site's storage encoding (Big5 with ANSI colors).
- **Errors.** `bof_error_name()` gives Lemmy's names (`{"error": ...}`);
  the BBS's own are `bbs_`-prefixed.

| Lemmy | BoF |
|---|---|
| `GET /community`, `/community/list` | `bof_get_community()`, `bof_list_communities()` |
| `POST /community`, `PUT /community` | `bof_create_community()`, `bof_edit_community()` |
| `POST /community/remove` | `bof_remove_community()` |
| `GET /user` | `bof_get_person()` |
| `GET /post/list`, `/post` | `bof_get_posts()`, `bof_get_post()`, `bof_bbs_get_post_file()` |
| `POST /post`, `PUT /post`, `/post/delete`, `/post/remove`, `/post/feature` | `bof_create_post()`, `bof_edit_post()`, `bof_delete_post()`, `bof_remove_post()`, `bof_feature_post()` |
| `GET /comment/list`, `POST /comment`, `PUT /comment`, `/comment/delete`, `/comment/remove` | `bof_get_comments()`, `bof_create_comment()`, `bof_edit_comment()`, `bof_delete_comment()`, `bof_remove_comment()` |
| `POST /post/like` | `bof_create_post_like()` (nest.svc) |
| `/post/report`, `/comment/report`, `/report/list`, `/*/report/resolve` | `bof_create_report()`, `bof_list_reports()`, `bof_resolve_report()` |
| `GET /modlog` | `bof_get_modlog()` (nest.svc) |
| `POST /post/mark_as_read` | `bof_mark_post_as_read()` with `post_ids` and `read` (for the person of `bof_bbs_read_marks_switch()`) |

## Status and roadmap

BoF is new. It is being introduced into PTT BBS step by step, each step
keeping the BBS working exactly as before:

1. **Skeleton** -- library, error names, tests. *(done)*
2. **Posts** -- all the writes of posts on boards *(done)*; the board
   digest is a directory of the gem area (gem.svc), as Lemmy has none.
3. **Comments, reports, modlog** *(done)*.
4. **Listings** -- the post list and the read marks *(done)*; mbbsd
   uses them (readmark.svc keeps the marks).
5. **Storage virtualization** -- the files backend behind it *(done)*;
   `pttbbs.conf` picks the default backend (`BOF_DEFAULT_COMMUNITY`). The
   `nest.svc` backend (`bof/backend/nest.c`) is there, off unless a site turns
   nest.svc on (`CONFIG_NEST`): nest.svc is the database, and the files of the boards are
   its cache, which BoF reads directly.
6. **Communities** -- boards and moderators: read *(done)*; the board
   headers (`.BRD`) written through BoF, and removing, renaming, merging and
   rebuilding boards *(done)*; `mbbsd` and the utilities (`util/`) write
   `.BRD` only through BoF.
7. **Private messages** -- mails *(done)*: backends of their own, chosen
   apart from that of the boards: the files of the mailbox, or mailbox.svc
   with them as its cache (`CONFIG_MAILBOX`).
8. **People** -- accounts read *(done)*; in a database, with Lemmy person
   IDs, next.
9. **Gateways** for Lemmy clients.

## Lineage

The idea of BoF goes back to Hung-Te Lin's earlier design notes for a
successor to PTT BBS: "Replacement of PTT BBS" (2010-08-29) and the
"BOF 1.0 API Spec" (2011-06-07). Several of their ideas carry on here,
now expressed in Lemmy's terms:

- Every entity has a sequential, enumerable ID per type (users, forums,
  posts), and deletion is a mark inside the item rather than a removal --
  as Lemmy's serial IDs and its `deleted`/`removed` flags.
- A user is separate from the name it shows, with a display name and a
  status line -- as Lemmy's `person.name` and `display_name`.
- A trust ("credit") system earned by logging in and posting, replacing
  PTT's many posting limits -- as Discourse's trust levels.
- API namespaces for users, friend requests, sessions, forums and groups.

## Building and testing

Inside the PTT BBS tree, BoF is built with the rest of it:

```sh
make -C bof            # the libraries, and notify.svc
make -C site           # the programs of the other services
make -C bof lib        # the libraries only
make -C bof test       # runs its tests; test-lib those of the libraries
make -C site test      # those of the services that need the BBS, and of site/
```

The sources of BoF:

| Directory | What | Header |
|---|---|---|
| `bof/` | The core: the API, its checks and the backend in use (`storage.c`), communities and persons (`people.c`), changes of the accounts and their backend in use (`accounts.c`), the rules for a site without its own (`policy.c`), the records of the modlog (`modlog.c`), the settings and files of boards their moderators change (`settings.c`, `community_fields.c`), new accounts (`register.c`), the copies of new posts (`new_post.c`), the API of the mails and their backend in use (`mail.c`), the read marks (`readmarks.c`), error names (`bof.c`), opening for gateways (`gateway.c`) | [`bof/include/bof.h`](include/bof.h), [`bof/include/bof_storage.h`](include/bof_storage.h), [`bof/include/bof_gateway.h`](include/bof_gateway.h) |
| `bof/backend/nest.c` | The nest.svc backend (`bof_community_nest`): nest.svc, with the files backend as its cache; not the default | [`bof/include/bof_storage.h`](include/bof_storage.h) |
| `bof/backend/mailbox.c` | The mailbox.svc backend of the mailboxes (`bof_mailbox_svc`), with the files of the mailboxes as its cache; with `CONFIG_MAILBOX` | [`bof/include/bof_storage.h`](include/bof_storage.h), [`bof/include/mailbox_svc.h`](include/mailbox_svc.h) |
| `bof/backend/person.c` | The person.svc backend of the accounts (`bof_person_svc`) | [`bof/include/bof_storage.h`](include/bof_storage.h) |
| `bof/client/` | The C clients of the services (`bof/service/`), built into `libcmbbs`, which calls them too | [`bof/include/`](include): `person_svc.h`, `mailbox.h`, `gem.h`, ... |
| `bof/util/` | What both bof and the BBS use: files, records, times, text, UTF-8 and Big5, sockets, SHM; built into `libcmsys` | [`bof/include/`](include): `bof_util.h`, `bof_charset.h`, `multibyte.h`, `ansi.h`, `cleanup.h` |

The files backend is a part of the BBS, in `site/adapter/`, that the BBS gives
to BoF by linking with it: `bof_site` (`site/adapter/fs/backend.c`) names it as
the backend, or as the cache that the nest.svc backend keeps. BoF calls it
only through `bof_site`. Programs link both with `$(BOF_LIBS)`
(`pttbbs.mk`), and gateways `libbof_gateway`, which has both.

| Directory | What | Header |
|---|---|---|
| `site/adapter/files/` | The files of a BBS, as primitives with no actor or rules: records of lists, the content of posts, the line of a comment, aggregate boards, the time capsule | [`site/include/files.h`](../site/include/files.h) |
| `site/adapter/convert.c`, `host.c`, `common/bbs/accounts.c` | The records of the BBS from and to the structs of BoF (import and export); the lists and the board cache as BoF asks for them (`bof_site.h`) | [`site/include/site_convert.h`](../site/include/site_convert.h) |
| `site/adapter/fs/` | The files backend (`bof_community_files`): the calls of the API done with the files; of the mailboxes (`bof_mailbox_files`, `mail.c`) | [`site/include/fs.h`](../site/include/fs.h) |

Posts and mails in the API are `bof_post_t` and boards `bof_community_t`,
whichever backend keeps them, and accounts `bof_bbs_account_t`; the records
of the BBS (`fileheader_t` of `.DIR`, `boardheader_t` of `.BRD` and the board
cache, `userec_t`: `site/include/struct.h`) are known only to it.
The files backend converts at its edge, and mbbsd, whose lists read `.DIR`,
only where it calls BoF. An export changes the fields that differ and keeps
the rest of the record, and tells what it had no room for.

The headers of BoF are in `bof/include/` (`pttbbs.mk` adds it to the
include path), so everything of BoF is under `bof/`. What it must agree on
with the BBS, whose headers take it from there, is in `bof_const.h`: the flags
of posts and mails (as stored: their values never change), and the bits of
boards and accounts that the rules of BoF still look at. The rest is only of
the BBS (`site/include/bbs_const.h`), as are the names of files and
special boards (`site/include/site_common.h`). The buffers of BoF have sizes of its
own; how much a record of the BBS has room for is asked when it runs
(`bof_site_limits` of `bof_site.h`; in Go `siteapi.SiteLimits`).

BoF sources are plain ASCII C; the texts that people see are in
`bof_strings.h`, defined by the site (`common/bbs/bof_strings.c`), and its
settings in `bof_config.h`, which `mk/bof_config.py` makes from
`pttbbs.conf` and `include/config.h` without their Big5 texts.

What BoF calls of the BBS (the board cache, accounts, whether a name is
valid) is in `bof_site.h`: a BBS that links BoF defines those functions,
those texts and `bof_site`. BoF says what it wants, never where it is:

- Where posts and lists are is of the files backend (`bof_site.files`).
- What a BBS may leave out is a table, `bof_site.ops` (ours is in
  `site/adapter/host.c`): the texts of a community or the site, the logs, the
  special boards, the files of an account, until when somebody is banned.
  `bof_site.h` says what BoF does for each that is `NULL`
  (`site_default.c`). A provider that fails is an error, not a missing one.
- The texts are long fields (`BOF_FIELDS`) not read with `bof_community_t`,
  named as Lemmy, Discourse or Reddit do (`siteapi.Fields` in Go). Those that a
  BBS does not keep are in `stash.svc`, their scope and name being the root
  and the name there.

So BoF includes no header of the BBS but
`bof_config.h`; `make test` checks it, that its Go builds without cgo and the
site (but for `service/bof/bbs/`), and that what else it knows of the
BBS (`boundary.txt`) only gets less. It cannot use the
globals of a session (the current user, board) either: callers pass what
BoF needs. The exception is the read marks
(`readmarks.c`), which BoF keeps for the person in session, one per process,
as the BBS always has. The board cache (shared memory) and the accounts are
site-wide, not of a session: BoF reads communities and persons from them
(`people.c`).

## Author

BoF is designed and written by [Hung-Te Lin (piaip)](http://github.com/hungte).

## License

BoF is licensed under the [MIT License](LICENSE) (SPDX: `MIT`), every
file of it.
