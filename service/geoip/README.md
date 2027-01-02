# geoip.svc

Where an address is: the name the site has for its network (故鄉, which lists of
people show, or the country if it has none), and its country (which the last
line of posts shows, `來自: 1.2.3.4 (臺灣)`). mbbsd asks it at logins, and bof.svc
for posts and mails from the web. Set `CONFIG_GEOIP_SVC` in `pttbbs.conf` to
use it.

Without an answer in 0.2 seconds, people and posts just have their address.

| File | |
|---|---|
| `etc/domain_name_query.cidr` | names of networks, in Big5 or UTF-8: `a.b.c.d/n name`, the first that matches |
| `db/geoip.db/country.mmdb` | countries, a MaxMind DB |
| `etc/geoip.svc.conf` | optional: any flag of `geoip.svc -h` |
| `log/geoip.svc.log` | |

Both are read again within seconds after they change; one that is broken is
not taken.

## The countries

`geoip.ctl update` gets them, for cron, once a month or so:

    45 4 3 * *  bin/geoip.ctl update

By default this is `user-country` of
[ip-location-db](https://github.com/sapics/ip-location-db), which is made
every day and is in the public domain (PDDL), so that the site need not tell
where it is from. Its checksum is verified, and it has to know some addresses,
before it replaces the one there. To get another, in `etc/geoip.svc.conf`:

    country-url = https://example.org/country.mmdb
    country-sha256-url = https://example.org/country.mmdb.sha256

or put a file there by other means, and name it with `country = PATH`. Any with
`country.iso_code` will do, but mind the license:

- GeoLite2-Country of MaxMind needs an account, and old versions have to be
  deleted within 30 days.
- DB-IP Lite (CC BY 4.0) wants a link to db-ip.com on the pages that use it.

Their names are those of Unicode CLDR for Taiwan, from `golang.org/x/text`, but
for a few in `daemon/names.go`.

## Protocol

`bof/lib/svcrpc`, at `run/geoip.svc.sock`.

| Command | Fields | Reply |
|---|---|---|
| `LOOKUP` | `ip` | `place`, `country_code` (ISO 3166-1), `country` (its name); what is not known is left out |

    $ bin/geoip.ctl lookup 140.112.172.1
    140.112.172.1	台灣大學	TW	臺灣
