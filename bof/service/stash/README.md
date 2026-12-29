# stash.svc

Flat `(root, name) -> value` key-value store shared by `person:<id>`,
`community:<id>`, and `site` roots, kept in one Pebble database under
`$BBSHOME/db/stash.db/`.

Use `stash.svc` for lightweight, self-owned, non-core data (such as Lemmy
`SavePost` bookmarks, UI preferences, drafts, and small board extras)
instead of adding a new daemon or bloating `person.svc` for each feature.

## Model

Each entry is addressed by `(root, name)`:

| Root | Scope |
|---|---|
| `person:<id>` | Stable numeric person ID (`> 0`, no leading zeros) |
| `community:<id>` | Stable numeric community/board ID (`> 0`, no leading zeros) |
| `site` | Site-wide entries |

- `name`: non-empty printable ASCII without whitespace or `\x00`, up to
  128 bytes. Use prefixes such as `bookmark:<post_id>`, `prefs:<key>`, or
  `draft:<key>` for `LIST` prefix scans.
- `value`: opaque bytes (typically UTF-8 JSON), up to 64 KiB per entry.
- Metadata: `updated` (Unix seconds, `int64`, Y2038-safe) and optional
  `expires` (`int64`, `0` means no expiry).
- Default per-root quota: 10,000 entries and 4 MiB total value bytes.

### Key Convention for Bookmarks (`SavePost`)

Bookmarks are stored as one key per post under `person:<person_id>`:

```
name = bookmark:<post_id>   value = {}
```

This keeps `SavePost` toggles O(1), avoids read-modify-write races, and
supports cursor pagination via `List(root, "bookmark:", cursor, limit)`.

## Storage

Single Pebble database at `$BBSHOME/db/stash.db/stash.pebble`:

| Key | Value |
|---|---|
| `V\x00<root>\x00<name>` | `updated` (`int64` BE) + `expires` (`int64` BE) + raw value bytes |
| `Q\x00<root>` | `count` (`int64` BE) + `bytes` (`int64` BE) |

Expired entries are treated as missing on `GET`/`LIST` and cleaned up on
`DELETE` or overwrite.

## Protocol

Unix socket: `$BBSHOME/run/stash.svc.sock`, speaking the common protocol of
the services (`bof/lib/svcrpc`), with `PING` and `STATUS`.

Commands, with their fields:

- `GET`: `root`, `name` -> `found`, and the item: `name`, `size`, `updated`,
  `expires`, `value` (as it is)
- `PUT`: `root`, `name`, `value`, `ttl_sec`?, `if_updated`? -> the item
  without `value`
- `DELETE`: `root`, `name` -> `deleted`
- `LIST`: `root`, `prefix`?, `cursor`?, `limit`?, `include_value`? -> `json`
  (the items), `next_cursor`?, and with `include_value` a `value` for each
  item, in the same order
- `LIST_ROOTS`: `prefix`?, `cursor`?, `limit`? -> `json`, `next_cursor`?
- `PURGE`: `root` -> `removed`

CLI helper: `stash.ctl -bbshome <dir> <ping|status|get|put|del|list|purge> ...`.

## What Belongs in `stash.svc` vs Separate Services

Decide by **write pattern and query shape**, not by whether the data is
read at login:

- **Belongs in `stash.svc`**:
  - Fully addressable by `(root, name)` with no secondary indexes.
  - Written and read by the same owner (`person:<id>` or
    `community:<id>`).
  - Examples (Lemmy-aligned names, `bbs_` prefix for BBS-only):
    - `bookmark:<post_id>` (`SavePost`)
    - `community_block:<community_id>` (`BlockCommunity`)
    - `draft:<id>` (posts not sent yet, at most 10, for 180 days)
    - `bio` (legacy `plans`)
    - `myfav` (favorite boards tree JSON)
    - web/UI preferences, compose drafts, collapsed/filter states, small
      extra board settings.
  - Intentionally not ported to `bof-gateway` / web:
    - `sig.<n>` (signatures): not supported, following Lemmy and Discourse.
    - `overrides` (friends) and `reject` (bad/ignored list): terminal
      session (`mbbsd`) only; not planned for web.
- **Keep in a separate service**:
  - **`notify.svc`**: written by *other* users' actions (replies,
    mentions), needs time ordering, per-user caps (500 / 90 days), and
    reverse lookup by `(post_id, floor)` when posts/comments are deleted.
  - **`readmark.svc`**: very high write frequency (updated on every post
    read) with a compact specialized bitmap/array representation.
  - **`person.svc`**: identity, auth, permissions, money, moderation
    state, and 2FA (core account state that requires strict syncing and
    backups).
  - **`gem.svc`**: hierarchical curated archives with copy-on-write trees
    and SHA-256 content deduplication.
