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
  calls one backend: the files of a classic BBS (`bof/fs/`), or a service
  such as `nest.svc` (Nest: Network of Entries, Scores & Threads, as birds
  live in nests; Pebble and SQLite; `bof/nest/`, where nest.svc is). A
  backend may be made of others: nest.svc's keeps posts in nest.svc and
  the files of the boards as its cache, by calling the files backend
  itself ([`bof/include/bof_fs.h`](include/bof_fs.h)), so the two stay in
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
| People | `person`, `local_user`, `GetPersonDetails`, `person_id` in requests | `bof_person_id_t` (from person.svc), `bof_actor_t`, `bof_person_t`, `bof_get_person()`; `bof_person_ref_t` names a person by ID, userid or account, and `bof_bbs_resolve_person()` finds it (deleted ones too); `bof_bbs_person_id()` gives the person ID of an account for replies (`creator_id`); `SaveUserSettings`, `ChangePassword`, `GenerateTotpSecret`, `UpdateTotp` and `AddAdmin` are `bof_save_user_settings()`, `bof_change_password()`, `bof_generate_totp_secret()`, `bof_update_totp()` and `bof_add_admin()`; changes of an account (checked against the actor: account admins, or the person for its own settings): `bof_bbs_set_perms()`, `bof_bbs_set_roles()`, `bof_bbs_set_2fa()`, `bof_bbs_set_registration()`, `bof_bbs_save_settings()` (`SaveUserSettings`) |
| Communities | `community`, `GetCommunity`, `ListCommunities`, `CreateCommunity`, `EditCommunity`, `RemoveCommunity` | `bof_community_t`, `bof_get_community()`, `bof_list_communities()`, `bof_bbs_community_id()`, `bof_create_community()` and `bof_edit_community()` (with the whole board header, `boardheader_t`), `bof_bbs_edit_settings()` (only what moderators change), `bof_remove_community()`; renaming, merging and rebuilding boards: `bof_bbs_rename_community()` (as Discourse renames a category), `bof_bbs_merge_communities()` (as Discourse moves topics), `bof_bbs_rebuild_community()` |
| Rules | checked in each call (bans, hidden posts, moderators) | `bof_bbs_can_read()` (`bof_bbs_can_read_at()` for the lists of boards), `bof_bbs_can_post()`, `bof_bbs_can_comment()`, `bof_bbs_is_moderator()`, `bof_bbs_may_moderate()` (with Discourse's category moderators: `bof_bbs_group_roles()`); checked by the API for an actor with `bbs_person` |
| IDs | `post.id`, `comment.id` (nest.svc's: a serial; the post and floor) | `bof_post_id_t`, `bof_comment_id()`, `bof_bbs_get_post_id()`, `bof_bbs_get_post_key()`, `bof_bbs_find_post()` |
| Posts | `CreatePost`, `EditPost`, `DeletePost`, `RemovePost`, `FeaturePost` | `bof_create_post()`, `bof_edit_post()`, `bof_delete_post()`, `bof_remove_post()`, `bof_feature_post()`; what PTT calls locking a post is hiding it, `bof_bbs_hide_post()` (`FILE_HIDE`; the content is kept as a revision and the file shows a placeholder; Lemmy clients see it removed), not Lemmy's `LockPost`, which is not there yet; restoring from the archive is `bof_bbs_restore_post()` (as Discourse's recover), not `deleted: false` / `removed: false` |
| Reading | `GetPosts`, `GetPost`, `MarkPostAsRead` | `bof_get_posts()` (with `read` and `bbs_changed`, Lemmy's `PostView.read` and `unread_comments > 0`, if asked), `bof_get_post()`, `bof_mark_post_as_read()` |
| Comments | `CreateComment` (+ `CreatePostLike` for a push or boo), `GetComments`, `EditComment`, `DeleteComment`, `RemoveComment`; Discourse's `post_revisions` | `bof_create_comment()`, `bof_get_comments()`, `bof_edit_comment()`, `bof_delete_comment()`, `bof_remove_comment()`, `bof_get_comment_revisions()` |
| Reports | `CreatePostReport`, `CreateCommentReport`, `ListReports`, `Resolve*Report` | `bof_create_report()`, `bof_list_reports()`, `bof_resolve_report()` |
| Modlog | `GetModlog`, `mod_*` | `bof_get_modlog()`, `bof_modlog_*()`; moderation calls take their record |
| Private messages | `CreatePrivateMessage`, `EditPrivateMessage`, `DeletePrivateMessage` (`deleted: false` restores), `MarkPrivateMessageAsRead`, `GetPrivateMessages` | `bof_create_private_message()`, `bof_edit_private_message()`, `bof_delete_private_message()`, `bof_mark_private_message_as_read()`, `bof_get_private_messages()`; a copy per mailbox (as Reddit's inbox and sent), named by mailbox and file name; BBS only: `bof_bbs_set_private_message_modes()`, `bof_bbs_delete_private_messages()`, `bof_bbs_mark_all_private_messages_as_read()`, `bof_bbs_get_private_message_file()`, `bof_bbs_rebuild_mailbox()`, `bof_bbs_mail_begin()`/`bof_bbs_mail_end()`/`bof_bbs_mail_to()`. Backends of their own (`bof_mailbox_ops_t`): with `CONFIG_MAILBOX` mailbox.svc keeps them (`bof/mailbox/`, `include/mailbox.h`); else the files (`bof/fs/mail.c`), with the time capsule as the trash |
| Bulk | Discourse's bulk delete | `bof_remove_posts()` |
| BBS only | - | `bof_bbs_set_post_modes()`, `bof_bbs_reset_post_score()`, `bof_bbs_mask_post()`, `bof_bbs_remove_crosspost()`; the content: `bof_bbs_get_post_file()` (to read), `bof_bbs_get_post_body()` (to edit), `bof_bbs_name_post()`, `bof_bbs_format_post_header()`, `bof_bbs_format_post_origin()`, `bof_bbs_format_comment()` and `bof_bbs_comment_width()` (the line of a comment; `bof_create_comment()` makes it from the text alone); the time capsule: `bof_bbs_get_post_revisions()`, `bof_bbs_get_post_revision_file()`, `bof_bbs_list_post_revisions()`, `bof_bbs_list_archived_posts()` (Discourse's `post_revisions`) |

The API grows one feature at a time, as `mbbsd` moves onto it.

## bof.svc

`bof.svc` (`bof/server/`) has the logic that takes several steps in
several services, such as a petition: a post, its poll, and the signatures
listed in the post. mbbsd asks it for those, and links BoF for the rest.
See its `README.md` for what belongs there.

## Gateways

A program other than the BBS, such as a Lemmy API server in front of it,
uses BoF the same way `mbbsd` does:

- **Linking and opening.** Link `bof/libbof_gateway.a` (BoF with the
  globals the programs of the BBS define themselves) and the libraries in
  `common/`, include [`bof/include/bof_gateway.h`](include/bof_gateway.h),
  and call `bof_gateway_open()` once: it enters `BBSHOME` and attaches the
  board cache of the running BBS.
- **UTF-8.** A gateway that speaks UTF-8 links the libraries built with
  texts in UTF-8 (`MB_IS_UTF8`) next to the site's own: `make -C bof utf8`
  makes `bof/libbof_gateway-utf8.a` and `common/*/lib*-utf8.a` (objects in
  `.obj-utf8/`), and the gateway compiles with `-DMB_IS_UTF8=1`. The files
  of the site stay in their encoding; texts BoF gives as the files keep
  them (such as `bof_community_t.title`) are converted with
  `storage_to_mb()`.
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
  `bof_bbs_can_read()`. For any caller, names and lists must stay in
  their board (`bof_bbs_valid_post_file()`).
- **Texts.** The files are in Big5 (with ANSI colors): a gateway converts
  to and from UTF-8. A new post is given by its body alone
  (`bof_create_post_t.body`), which BoF writes as the editor of the BBS
  would; posts are read from `bof_bbs_get_post_file()`.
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
   `nest.svc` backend (`bof/nest/`) is there, off unless a site turns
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
make -C bof         # builds libbof.a
make -C bof test    # runs the tests
```

The sources are in three parts:

| Directory | What | Header |
|---|---|---|
| `bof/` | The core: the API, its checks and the backend in use (`storage.c`), communities and persons (`people.c`), changes of the accounts and their backend in use (`accounts.c`), the rules of the BBS (`policy.c`), the records of the modlog (`modlog.c`), the settings and files of boards their moderators change (`settings.c`, `community_files.c`), new accounts (`register.c`), the copies of new posts (`new_post.c`), the API of the mails and their backend in use (`mail.c`), the read marks (`readmarks.c`), error names (`bof.c`), opening for gateways (`gateway.c`) | [`bof/include/bof.h`](include/bof.h), [`bof/include/bof_storage.h`](include/bof_storage.h), [`bof/include/bof_gateway.h`](include/bof_gateway.h) |
| `bof/files/` | The files of a BBS, as primitives with no actor or rules: records of lists, the content of posts, the line of a comment, aggregate boards, the time capsule | [`bof/include/bof_files.h`](include/bof_files.h) |
| `bof/fs/` | The files backend (`bof_community_files`): the calls of the API done with the files; of the mailboxes (`bof_mailbox_files`, `mail.c`) | [`bof/include/bof_fs.h`](include/bof_fs.h) |
| `bof/nest/` | The nest.svc backend (`bof_community_nest`): nest.svc, with the files backend as its cache; not the default | [`bof/include/bof_storage.h`](include/bof_storage.h) |
| `bof/mailbox/` | The mailbox.svc backend of the mailboxes (`bof_mailbox_svc`), with the files of the mailboxes as its cache; with `CONFIG_MAILBOX` | [`bof/include/bof_storage.h`](include/bof_storage.h), [`include/mailbox.h`](../include/mailbox.h) |
| `bof/person/` | The person.svc backend of the accounts (`bof_person_svc`) | [`bof/include/bof_storage.h`](include/bof_storage.h), [`include/cmbbs.h`](../include/cmbbs.h) |

The headers of BoF are in `bof/include/` (`pttbbs.mk` adds it to the
include path), so everything of BoF is under `bof/`.

BoF sources are plain ASCII C (Big5 texts are macros in
`include/common.h`); they use the shared headers in `include/` and the
libraries in `common/`, through `bof_int.h`. They do not include the
headers of mbbsd (`bbs.h`, `proto.h`, `var.h`), so they cannot use the
globals of a session (the current user, board, SHM): callers pass what
BoF needs. The exception is the read marks (`readmarks.c`),
which BoF keeps for the person in session, one per process, as the BBS
always has. The board cache (shared memory) and the accounts are
site-wide, not of a session: BoF reads communities and persons from them
(`people.c`).

## Author

BoF is designed and written by [Hung-Te Lin (piaip)](http://github.com/hungte).

## License

BoF is licensed under the [MIT License](LICENSE) (SPDX: `MIT`), every
file of it.
