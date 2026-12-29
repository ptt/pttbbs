# person.svc

person.svc keeps the persons of the BBS: Lemmy's `person` (an ID never
reused, the name, whether deleted) and `local_user` (the account), in a
Pebble database under `$BBSHOME/db/person.db/`. It always gives the person
IDs, and keeps the accounts (every site runs it): every change goes
through it, and the BBS reads them from it and from the person SHM.

Accounts are named by person ID alone. A person ID is given once and never
again; a deleted account keeps its person (ID, name and firstlogin), so
that what it did still shows who did it, as Lemmy keeps deleted persons.
`.PASSWDS` (by slot, "usernum", whose slots went to new accounts) is no
longer written: person.svc reads it once, to import the accounts of an
older site (see Import), and writes down what each slot held then.

## Model

| Kind | What | Made by |
|---|---|---|
| account | a BBS account; `userec_t.person_id` has its ID | `REGISTER`, the import (accounts from before) |
| anonymous | the nickname of anonymous posts; never leads to the author, which only nest.svc keeps | `ANONYMOUS` |
| legacy | the userid of an account that cannot be told any more | `LEGACY` |

Old stored values name an account as `user_t` (its old slot and
firstlogin) or by slot alone. person.svc does not resolve them: the
converters of the upgrade (`upgrade/convert_persons`, `poll.ctl
convert-persons`, nest.svc's online conversion) read the table of legacy
slots instead.

## Storage

Three Pebble databases under `$BBSHOME/db/person.db/`:

```
core/        persons, accounts, indexes, and pending queues: synced, backed up (BACKUP)
  's'                              -> next person ID (u32 BE)
  'v'                              -> layout version (u32 LE; current: 7)
  'I'                              -> when .PASSWDS was imported (u64 BE)
  'E'                              -> when existing account emails were backfilled (u64 BE)
  'k'                              -> when look-alike skeletons were indexed (u64 BE)
  'p' id(u32 BE)                   -> Person (JSON: id, name, bbs_kind, bbs_firstlogin,
                                      published, deleted, bbs_purged_at, updated, bbs_deletion)
  'p' id(u32 BE) '$'               -> balance (i64 BE; omitted when 0)
  'p' id(u32 BE) 'a'               -> Auth (JSON: bbs_fhash, bbs_bhash; omitted when empty)
  'p' id(u32 BE) 'b'               -> Moderation (JSON: badpost, vl_count, times; synced)
  'p' id(u32 BE) 'c'               -> Activity (JSON: login days, posts, last login/seen/host)
  'p' id(u32 BE) 'o'               -> Settings (JSON: display_name, show_nsfw, uflag, ...; synced)
  'p' id(u32 BE) 'r'               -> Registration (JSON: email, justify, realname, ...; synced)
  'p' id(u32 BE) 'w'               -> Perms (JSON: userlevel, bbs_role, u_2fa; synced)
  'p' id(u32 BE) 'x'               -> Extra (JSON: angel, exmailbox, chess; synced)
  'p' id(u32 BE) 'z'               -> TOTP (JSON: totp_2fa_secret, bbs_backup_codes; synced)
  'n' lower(name)                  -> id (u32 BE): active (not removed/purged) accounts
  'a' nickname                     -> id (u32 BE): anonymous persons
  'g' lower(name)                  -> id (u32 BE): legacy persons
  'H' lower(name) 0x00 id          -> since, until (u64 BE each, optional 1-byte released flag)
  'K' skeleton(name) 0x00 id       -> '': look-alike name index (0/O, 1/I/L, 5/S, 2/Z)
  'e' norm_email                   -> id (u32 BE) + first_used (u64 BE); id 0: blocked
  'M' norm_email 0x00 id           -> first_used (u64 BE): accounts that verified norm_email
  'm' id norm_email                -> '': emails verified by account id
  'V' id method(u32 BE)            -> time (u64 BE) + key: account verification
  'W' method(u32 BE) key 0x00 id   -> '': reverse index of verifications
  'f'                              -> next registration form app_id (u32 BE)
  'F' id(u32 BE)                   -> latest RegForm of account id (JSON)
  'G' app_id(u32 BE)               -> person_id (u32 BE): form app_id lookup
  'Q' submitted_at(u64) app_id     -> person_id (u32 BE): pending registration form queue
  'J' id(u32 BE)                   -> first_accepted (u64 BE) + how: ever-registered marker
  'U' id(u32 BE)                   -> unlocked_at (u64 BE): last inactivity unlock time
  'B' id(u32 BE)                   -> packed u32 BE target person IDs: per-person block list
  'R' time(u64 BE) id              -> ip: recent registrations (pruned after 7 days)
  'D' id(u32 BE)                   -> purged_at (u64 BE): pending history/ purge replay marker

history/     append-only audit logs: backed up separately; failures never block core/
  'h' id(u32 BE) time(u64) seq(u32)-> RegFormEvent (JSON)
  'q' id(u32 BE) time(u64) seq(u32)-> EmailEvent (JSON: verify / unlock)
  'j' id(u32 BE) time(u64) seq(u32)-> RegEvent (JSON: accepted / revoked)

sessions/    the logins: not backed up, may be dropped at any time
  't' sha256(jwt)                  -> a login (Token, JSON)
  'T' id sha256(jwt)               -> '': the logins of a person
  'f' id                           -> failed logins in a row, locked until (Failures, JSON)
  'w' id                           -> last web login activity timestamp (u64 LE)
```

Per-account rows are clustered under `'p' + id + sub` so reading an account is
a single Pebble prefix scan and missing sub-rows equal zero/default values.
There is no longer a duplicated `userec_t` (`'l'`) row; BBS sites synthesize
`userec_t` on demand from the UTF-8 sub-rows (for archives or C callers).
`person.ctl upgrade` brings an older database (layout 5 or 6) to layout 7,
offline.

`history/` is written after `core/` commits; if `history/` cannot open or fails
a write, person.svc logs the error and continues serving logins and
registrations, returning `bbs_history_unavailable` on history queries.

The logins are apart in `sessions/` so that restoring a backup of `core/` never
brings back logins ended since; dropping `sessions/` only makes everyone log in
again. Only ending logins is synced there.

## The person SHM

While it keeps the accounts, person.svc also writes a read-only SHM of
them (`PERSON_SHM_NAME`, `bof/include/person_shm.h`) for everyone else: each
live account's person ID, userid (Lemmy's name, up to 20 characters),
published, permissions and role: what Lemmy shows of every author.
They are found by userid or person ID (`person_shm_find_name()`,
`person_shm_get()`) without asking person.svc; the rest (money, counters,
nickname, settings) is asked of it. It is made again at start (from
`local_user`, about 7 seconds for 2 million accounts; `-shm-capacity`, 64
bytes an account, about 160 MB in all) and changed with every
write. A restart refills a compatible one in place (dropping deleted
accounts; one refill at a time, and accounts changed or registered while
it scans keep their change); only a change of capacity or version makes a new one, the old
marked retired so readers map the new one.

Many processes read it at random, so it asks for 2 MB pages (fewer page
tables and TLB misses): with `CONFIG_HUGEPAGES` it uses huge pages
(hugetlbfs under `HUGEPAGES_PATH` on Linux — about 78 pages; two copies
while a change of capacity makes a new one before the old goes —
or `shm_create_largepage` on FreeBSD 13+), else it asks for transparent
huge pages (`MADV_HUGEPAGE` on Linux, which `/dev/shm` gives if mounted
with `huge=advise` or `within_size`; `MAP_ALIGNED_SUPER` on FreeBSD).

## The BBS

The BBS reaches person.svc through bof (`bof_bbs_register()`,
`bof_bbs_adjust()`, `bof_bbs_set_password()`, `bof_bbs_rename_account()`,
`bof_bbs_set_perms()` and the like), whose person.svc backend
(`bof/backend/person.c`) sends these requests. Money (`deumoney()`), purging
(`purge_user_account()`) and logins call it from libcmbbs.

- Registering (`setupnewuser()`): `REGISTER` with the new account;
  person.svc gives a person ID and keeps the record, while the person SHM
  has room (`shm-capacity`, see below). Without an answer, nobody can
  register. Accounts never expire, and a userid once had, even by a
  deleted account, is never given to another (`NAME_AVAILABLE`; renaming
  back to one's own old name is fine): what it did keeps meaning it.
  Nor is a name that looks like one another account has or had (0/O/o,
  1/I/i/L/l, 5/S/s, 2/Z/z in any case: `bbs_name_ambiguous`, also
  refused by `REGISTER` and `RENAME`), which regmaild checked against the
  accounts of the moment only. A sysop renaming an account may allow a
  look-alike (`lookalike` of `RENAME`) and give the old userid up for
  others (`release`: kept in its history, marked released).
- Verifications (what regmaild kept as verifydb): the key each account
  verified by each method (an email, a phone by SMS), by person ID
  (`VERIFY_SET`, `VERIFICATIONS`, `VERIFIED_BY`); mbbsd's sysop views,
  `/recover` and the SMS verification read them. BBS-only: Lemmy keeps no
  such record.
- Emails: an email verified by an account (at registration, a new
  contact email, the email verification, or set by an admin) is recorded
  for good, normalized (lower case; Gmail without dots and +tags). At
  most `email-max-accounts` accounts (default 1) may verify one email:
  they may set it again, others may not once that many did
  (`EMAIL_AVAILABLE`, asked before a code is sent; `REGISTER` and
  `SET_REGISTRATION` with `bbs_email_verified` record it at once). The
  emails of a deleted account are blocked: no new account may verify
  them. `EMAIL_USERS` (`person.ctl email`) lists every account that ever
  verified an email, even after it changed its own. Lemmy and Discourse
  allow one account an email and free it with the account; Reddit any.
  The emails accounts had at the upgrade are read once at start;
  `person.ctl block-emails` blocks those of the A lines of the old `etc/banemail`.
- Removing vs Purging:
  - `REMOVE` (the default admin action): sets `person.deleted` and
    `bbs_deletion` (leaving `bbs_purged_at` 0), drops `'n'`, ends web
    sessions, and removes from SHM. Userid stays reserved (`'H'`/`'K'`), and
    all account data, home, mailbox, and read marks remain so `RESTORE_PERSON`
    can restore the account identically (moderator/board roles removed while
    the account was removed are not restored automatically).
  - `PURGE` (permanent, irreversible): sets `bbs_purged_at`, deletes all
    per-account sub-rows, regforms (`F`/`G`/`Q`), verifications (`V`/`W`),
    `J`/`U`/`B`, and `history/` (`h`/`q`/`j`, crash-safe via `'D'` replay
    marker). The emails it verified stay blocked (`e` with ID 0), but no
    longer tell whose they were (`m`/`M`). The archive returned by `PURGE` still writes
    `person.json` (mode 600) into the purged home directory on BBS sites.
- Renaming (the user editor of admins): `RENAME`.
- Passwords (the user editor): `SET_PASSWORD` with the new hashes, which
  ends the logins of the web.
- Registrations are limited: at most `register-daily-max` (250) a day,
  `register-hourly-max` (60) an hour and `register-ip-daily-max` (10) a
  day from one IP; then `bbs_registration_limit`. (PTT1, 2025-07 to
  2026-12: 59 a day on average, 217 at most, 29 in an hour.)
- The person SHM holds `shm-capacity` accounts (0: `MAX_USERS`), set by
  the operator and never changed on its own: raise it at a restart when
  the log or `person.ctl metrics` says it is 90% full. When full, nobody
  can register (`bbs_too_many_users`); more accounts than it holds stop
  person.svc at start, as the BBS would not find them. Readers follow a
  new SHM by themselves (the old one is marked retired).
- Money (`moneyof()`, `deumoney()`, `deumoney_if_enough()`, `setumoney()`,
  `pay()`) goes to person.svc: each change is one
  synced write, and a `request_id` answered again as before, so asking
  again after a timeout does not pay twice. Only the balance is kept, not
  its history: transfers go to `etc/money` (into MySQL by uquery), each
  account's recent payments to its home; a ledger service may come later.
  The record gets the balance too. An account gets its balance from its
  record the first time it is asked. Without an answer, money cannot
  change and reads 0.
- Restoring an account from a backup of its record (the admins'
  `retrieve_backup`, from old copies of `.PASSWDS`) puts back its money, counters, permissions, role,
  registration and settings in one write (`RESTORE`,
  `bof_bbs_restore_account()`); its password and 2FA stay as they are.
- Red envelopes (`give_money`) take from the payer and give to every
  recipient in one write (`TRANSFER`, `bof_bbs_transfer()`): all or
  nothing, no refunds of half-done transfers.
- The counters (bad posts, violations, posts, login days, last login and
  host) change through `ADJUST`, with the money at once: a post deleted
  as bad takes one post and its fee in one write. The BBS asks it from
  `pwcuIncNumPost()`, `pwcuDecNumPost()`, `pwcuViolateLaw()`,
  `pwcuCancelBadpost()`, `pwcuLoginSave()`, `inc_badpost()`, the editors
  of admins, tickets and `util/update_online`.
- Permissions (userlevel) change by bits set and cleared at once
  (`PERMS`, `bof_bbs_set_perms()`), so that two changes at a time do
  not undo each other as rewriting a record read before did: pwcu,
  tickets, registration forms, moderators, the editor of admins,
  `check_moderators`, `check_inactive_bm`.
- So is the registration: email (Lemmy's `local_user.email`) and the
  BBS-only justify, real name, address, career and user agreement
  version (`'r'`, `SET_REGISTRATION`, `bof_bbs_set_registration()`),
  changed with the permissions in one write when a registration is
  accepted or rejected. These texts and the nickname are kept in UTF-8;
  the `userec_t` of the account (`'l'`) has a Big5 copy, cut to its
  fields. `person.ctl upgrade` converts an older person.db (layout 5),
  offline: a new `core/`, with the old one left as `core.big5/`.
- So are the personal settings: the nickname (Lemmy's
  `person.display_name`), `show_nsfw` (Lemmy's; the BBS's over 18), flags, login view, signature, comment theme,
  pager and invisibility (`'o'`), and the BBS-only extra: angel, bought
  mailboxes, chess records (`'x'`); `SET_SETTINGS`,
  `bof_bbs_save_settings()`. Flags are set and cleared, counts added, so
  that two sessions do not undo each other.
- So is the 2FA: its mode (`SET_2FA`, `bof_bbs_set_2fa()`; 0 drops the
  secret) and its TOTP secret and backup codes (`'z'`, `SET_2FA` with a
  secret, `bof_bbs_enable_2fa()`), with `.otpauth` in the home as its
  copy; codes are checked by person.svc (`VERIFY_2FA`,
  `bof_bbs_verify_2fa()`, and the logins), a backup code used up at once.
  A secret given with mode 0 is kept but not on (Lemmy's
  GenerateTotpSecret; UpdateTotp turns it on after a code checks). An
  account set up before gets its secret from `.otpauth` when first used. Changing the 2FA ends the web logins of the account.
- Who had a userid when (`NAME_HISTORY`, `WHO_HAD`) tells the account of
  an old post or list entry kept by userid, across renames and accounts
  of the same userid made again.

## Protocol

On `$BBSHOME/run/person.svc.sock`, the common protocol of the services
(`bof/lib/svcrpc`, in C `bof/include/svcmsg.h`), with `PING` and `STATUS`.
The reply is `OK` with the fields in the table, or `ERR` with `error`
(Lemmy's error names, e.g. `user_already_exists`, `couldnt_find_person`,
or `bad_request` for a field missing or not what it should be). Accounts
are named by person ID; a deleted one is `couldnt_find_person`.

Numbers are decimal, times are Unix seconds, and a bool is 1 or 0; what is
0 or empty may be left out. A list repeats the fields of its items, each
beginning with the first one named here. The structs of `store` go by the
names of their JSON tags (package `wire`); a struct in another has its name
before those of its fields (`bbs_five_win`, `set_money`).

An account (`store.Account`) is `id`, `name`, `published_at` (firstlogin),
`bbs_userlevel`, `bbs_role`, `bbs_fhash` and `bbs_bhash` (of the password),
`bbs_2fa`, the fields of its registration (`email`, `bbs_realname`, ...),
settings (`display_name`, `show_nsfw`, ...) and extra, and its counters
(`bbs_money`, `bbs_badpost`, ...). All texts on the wire are UTF-8: account
texts use SGR 66 for dual-color characters and U+F0000+byte escapes for
non-Big5 bytes so nothing is lost when converted to and from the Big5
records of the BBS. Non-UTF-8 account text is refused
with `invalid_body_field`.

| Request | Reply |
|---|---|
| `PERSON` id | the person |
| `GET_ACCOUNT` id | the account |
| `LIST_ACCOUNTS` from, limit | a list of accounts in order of ID, those from the person ID `from` on: up to `limit`, fewer if they are more than about 3.5 MB |
| `BY_NAME` name | `id` of the account, 0 if none |
| `ANONYMOUS` name | `id` of the nickname |
| `LEGACY` name | `id` of the old userid |
| `REGISTER` an account, ip | `id`; `bbs_registration_limit`, `bbs_too_many_users` |
| `RESTORE` id, an account | the account gets all of the one given (a backup) but the password and 2FA |
| `REMOVE` id, name, kind, by, reason | marks account removed (reversible); ends sessions and SHM |
| `RESTORE_PERSON` id (or 0 with name), name, by | restores a removed (not purged) account |
| `ACCOUNT_STATE` id (or name) | `state` (`active`, `removed`, `purged`, `none`), `id`, `published` |
| `PURGE` id, name, kind, by, reason | `archive` (JSON, kept in the archive of the home); permanently wipes PII |
| `RENAME` id, name, new_name, lookalike, release | |
| `SET_PASSWORD` id, name, bbs_fhash, bbs_bhash | |
| `NAME_HISTORY` name | `history`: who had it when (JSON) |
| `WHO_HAD` name, time | `id` then, 0 if none |
| `NAME_AVAILABLE` name, id | `user_already_exists`, `bbs_name_ambiguous` |
| `INACTIVE` id | `inactive` |
| `UNLOCK` id, by | |
| `PROFILE` id | `bbs_realname`, `bbs_career`, `bbs_address` (UTF-8) |
| `REG_HISTORY` id | `email_verified`, `accepted_application`, `bbs_first_accepted`, `bbs_events` (JSON) |
| `MONEY` id | `money` |
| `ADD_MONEY` id, money (to add), clamp, request_id, reason | `before`, `after`; `bbs_insufficient_money` |
| `SET_MONEY` id, money, request_id, reason | `before`, `after` |
| `TRANSFER` id, debit, credit, request_id, reason, to (each) | a `before` and `after` of id, then of each `to`; `bbs_insufficient_money` |
| `ADJUST` id, request_id, reason, a `store.Adjustment` | the counters, `money_before`; `bbs_insufficient_money` changes nothing |
| `COUNTERS` id | the counters |
| `PERMS` id, set, clear, request_id, reason | `before`, `after` |
| `SET_ROLE` id, set, clear | `before`, `after` |
| `SET_2FA` id, mode, totp_2fa_secret, bbs_backup_code (each) | |
| `VERIFY_2FA` id, code | `incorrect_totp_token` |
| `SET_SETTINGS` id, a `store.SettingsChange` | |
| `SET_REGISTRATION` id, reason, a `store.RegistrationChange` | `before`, `after` userlevel |
| `EMAIL_AVAILABLE` email, id (0: a new account) | `email_already_exists`, `bbs_email_blocked` |
| `EMAIL_OWNER` email | `id`, 0 if blocked |
| `EMAIL_USERS` email | `blocked`; a list of `id`, `name`, `time`, `current`, `deleted` |
| `EMAILS` id | `email` (each) |
| `EMAIL_TIMES` id | a list of `email`, `time` (first used, 0: unknown), newest first |
| `EMAIL_EVENTS` id | a list of `time`, `email`, `kind` (`verify`, `unlock:` and who did), oldest first |
| `VERIFY_SET` id, method, time (0: now), key | (key "" forgets it) |
| `VERIFICATIONS` id; `VERIFIED_BY` method, key | a list of `person`, `method`, `key`, `time`, `deleted` |
| `BLOCKS` id | a list of persons |
| `BLOCK` id, target_id, block | the target |
| `BLOCK_EMAILS` text (emails) | `count` newly blocked |
| `IMPORT_REGMAILD` text (lines `E userid email`, `V userid generation method time key`) | `text` (counts) |
| `NO_EMAIL` | `text`: lines `id userid firstlogin` of the accounts without a contact email |
| `CLEAR_EMAILS` dry, path (of a list of domains) | `text`: lines `id userid email` |
| `RESTORE_EMAILS` dry, text (lines `id email`; `-`: one it verified) | `text` (counts) |
| `REGFORM_SUBMIT` id, the fields of the form | the form |
| `REGFORM_GET` id | its latest form |
| `REGFORM_LIST` unread_only, limit, page_cursor | `next_page`, a list of forms |
| `REGFORM_APPROVE` id (of the form), admin_id, approve, deny_reason | the form |
| `REGFORM_DELETE` id, admin_id; `REGFORM_COUNT` | ; `count` pending |
| `REGFORM_HISTORY` id; `REGFORM_HISTORY_ALL` limit | `history` (JSON) |
| `IMPORT_REGFORM_EVENTS` entries (JSON) | `counts` (JSON) |
| `BACKUP` name | `path` of a Pebble checkpoint |
| `STATUS` | `text`: the commands done, the next person ID, Pebble's metrics |
| `STATS` | `text`: command counts/latencies as JSON (also appended daily to `$BBSHOME/log/person.stats.jsonl`) |
| `WATCH` | then an `INVALIDATE` message (person_id, reason) for each account whose logins the web must check again, until the connection ends |

## Import

The first start of person.svc (no `'I'` in person.db) imports the
accounts of `.PASSWDS` of an older site, before it serves: each gets a
person, oldest (firstlogin) first (about 4 minutes for 2M accounts, in
batches synced to person.db), and its record. A person kept from an earlier
run that stopped (the same name and firstlogin) is taken again. Then it
writes the table of legacy slots and marks person.db imported; `.PASSWDS`
is never read again. An account that cannot be imported (a bad or taken
name) stops person.svc: it is logged and written to
`legacy_slots.problems`; fix `.PASSWDS` and start again, or start with
`-import-force` to leave such accounts out. A site without `.PASSWDS` only
gets the mark if person.db has no persons yet (a new site); else it is
refused (wrong BBSHOME, `.PASSWDS` not put back) unless `-import-force`.

The table (`$BBSHOME/db/person.db/legacy_slots`, package `legacyslots`,
read in C by `common/bbs/legacy_slots.c`) is frozen: a header ("PTTSLOTS",
version, count) and, for each slot from 1, the person ID and firstlogin it
held (8 bytes; about 16 MB for 2M slots). Only converters read it: an old
`user_t` is the person of its slot if the firstlogin is the same; what
keeps only the slot (an anonymous post) is the person of the slot if made
by then. person.db of layout 4 kept every holder of a slot (`'u'`):
those the table does not have (deleted accounts whose slot was reused)
go to `legacy_slots.history`, which the Go readers (package
`legacyslots`) take too, before `'u'` is dropped.

## Logins

The web logs in through person.svc (Lemmy's `Login` and `login_token`):
`LOGIN` checks the password and the 2FA as the BBS does (libcmbbs) and
returns a JWT (HS256, key in `etc/person.svc.key`, made if none); `AUTH`
tells whose a JWT is. Deviations from Lemmy:

- `sub` is the person ID; there is no local_user ID of its own.
- Only the SHA-256 of a JWT is kept, so a copy of person.db logs nobody in.
- A login ends when the password changes, the account is purged, banned
  (no userlevel) or given to another person, or after 90 days unused.
- 2FA is asked at login only; the web has no `U_2FA_NEWIP`. The staff
  (`PERM_SYSOP`, `PERM_ACCOUNTS`, `PERM_BOARDS`, `PERM_BBSADM`,
  `PERM_POLICE_MAN`, `PERM_ACCTREG`) must have 2FA (`bbs_totp_required`).
- 10 failures in a row lock the account for 15 minutes
  (`bbs_account_locked`), wherever they come from (`VERIFY_2FA` too); a
  try is counted before it is checked, so tries at once cannot pass it.
  Limits by IP are for the API server in front.
- Logins are written to `logins.bad` as those of telnet.

| Request | Reply |
|---|---|
| `LOGIN` name, password, totp_2fa_token, ip, user_agent | `jwt`; `incorrect_login`, `missing_totp_token`, `incorrect_totp_token`, `site_ban`, `bbs_account_locked`, `bbs_totp_required` |
| `AUTH` jwt | `person_id`, `name`, `bbs_firstlogin`, `bbs_userlevel`; `not_logged_in` |
| `LOGOUT` jwt | |
| `LIST_LOGINS` id | a list of `id`, `published`, `last_used`, `ip`, `user_agent` |
| `REVOKE_LOGIN` id, login_id | |
| `REVOKE_ALL` id | `count` ended |

### Telnet

logind and mbbsd check passwords and 2FA codes through person.svc too, so failures on telnet and the web lock the same
account; without an answer from person.svc nobody logs in. They log the
attempts themselves (no JWT). Telnet keeps `U_2FA_NEWIP` and does not ask
the staff for 2FA. Checks of the password inside a session (e.g. before
changing settings) stay in mbbsd.

| Request | Reply |
|---|---|
| `CHECK_LOGIN` name, password, ip | `person_id`, or `nonce` if a 2FA code is to be asked; `incorrect_login`, `bbs_account_locked` |
| `CHECK_TOTP` nonce, code | `person_id`; `incorrect_totp_token`, `not_logged_in` (nonce unknown, used up or older than 5 minutes) |

## person.ctl

```
person.ctl ping | metrics | stats
person.ctl get <id>; person.ctl who <userid>
person.ctl backup [name]; person.ctl verify-backup <dir>
person.ctl daily-backup [-dest DIR] [-keep N] [-keep-local N] [-verify] [-log FILE] [name]
person.ctl login <userid> [totp] < password; person.ctl auth < jwt
person.ctl logins <userid>; person.ctl revoke <userid>
person.ctl restart
person.ctl import-regmaild [emaildb.db]; person.ctl verifications <userid>
person.ctl restore-emails [-n] [old .PASSWDS ...]
```

`import-regmaild` reads regmaild's SQLite once (`emaildb`, `verifydb`):
rows are kept by the account that had the userid (and, for verifydb, the
firstlogin) then; rows of accounts that cannot be told (gone before the
upgrade) are dropped, their emails free.
`restore-emails` gives back contact emails to accounts without one (mbbsd
set them to `x` for registration forms): one the account verified, else
the same account's (userid and firstlogin) in old `.PASSWDS` copies given
newest first; it never replaces an email nor takes another's.

## Backup

`core/` holds the accounts, the most important data of the site; it is
backed up daily as the other services are. `sessions/` is not (by design:
see Storage).

```
40 4 * * *  bin/person.ctl daily-backup      # crontab, [backup] of etc/person.svc.conf
```

`daily-backup` asks person.svc for Pebble checkpoints of `core/` (`db/person.db/backup/<name>`)
and `history/` (`db/person.db/backup-history/<name>`), adds `legacy_slots` to
the `core/` checkpoint, copies incrementally to `-dest` (and `-dest/history/`),
verifies both read-only on `verify` days, updates `latest` symlinks, and prunes
`core/` (`keep`, `keep_local`) and `history/` (`keep_history`,
`keep_history_local`) independently.

To restore: stop person.svc, move `db/person.db/core` (and `history`) away,
copy the backups into `db/person.db/core` and `db/person.db/history`, move
`legacy_slots` out of `core` into `db/person.db/` if needed, and start
person.svc.
