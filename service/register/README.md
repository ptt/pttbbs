# register.svc

register.svc runs the steps of registering and of getting an account
back (/recover) that need a code sent out, so that mbbsd and the web share
one set of codes and limits. person.svc keeps the accounts; register.svc
only proves that someone holds an email.

- Socket: `$BBSHOME/run/register.svc.sock`; config:
  `$BBSHOME/etc/register.svc.conf` (see `sample/etc/register.svc.conf`).
- Mails go out through mailer.svc (`run/mailer.svc.out.sock`), with the
  template `etc/registermail` and the code in the subject (`BBSENAME`).
- Codes are kept in memory only: a restart asks people for a new code.

## Protocol

As person.svc: one command per connection, a header line and its payload,
then `OK <n>\n` and n bytes, or `ERR <reason>\n`.

| Command | Reply |
|---|---|
| `PING` | |
| `METRICS` | counts since the start |
| `EMAIL_SEND <purpose> <person> <ip> <n>` + email | a ticket |
| `EMAIL_RESEND <ticket>` | mails sent for it |
| `EMAIL_CHECK <ticket> <n>` + code | `<purpose> <person> <email>` |
| `RECOVER_SEND <ip> <n>` + `userid email` | a ticket (the same either way) |
| `FORGOT_ID <ip> <n>` + email | (nothing) |
| `SMS_STATUS <person>` | `none`, `pending <session>` or `expired <days>` |
| `SMS_SEND <person> <ip> <n>` + phone | the session of the SMS service |
| `SMS_CHECK <person> <n>` + code | the phone (E.164) |

Purposes: `register` (a new account), `contact` (changing the contact
email), `verify` (registering an account by email), `unlock` (an inactive
account, to its contact email), `confirm` (the contact email now, before
an account without 2FA sets a new one). A ticket is good for
`code-ttl`, `sends` mails and `tries` wrong codes; it is dropped once
checked. Errors: `bad_request`, `bbs_rate_limited` (`email-hourly-max`,
`ip-hourly-max`), `bbs_code_expired`, `bbs_wrong_code`,
`bbs_too_many_tries`, `bbs_mail_failed`.

SMS (`sms-insert-*`, see `docs/guide/register.md`) keeps each try in
`$BBSHOME/db/register.db/sms/`, as it lasts days; its errors add
`bbs_bad_phone`, `bbs_phone_used`, `bbs_sms_pending`, `bbs_sms_failed`
and `bbs_sms_disabled`.

Disposable (throwaway) email domains are refused for every code (a new
email with `bbs_email_disposable`; an account's own counts as none):
`register.ctl update-disposable` (cron) fetches the public lists into
`etc/disposable_domains`, adding `etc/disposable_domains.local` and
leaving out `etc/disposable_domains.allow`; register.svc reads it again
when it changes. `person.ctl clear-disposable-emails` clears such contact
emails accounts have. An email whose domain has no MX record (or the
null MX) gets no code either (`bbs_email_no_mx`, `require-mx`); a DNS
lookup that fails otherwise lets the mail go.

The C client is `common/bbs/register_svc.c`; `register.ctl send` and
`check` try it by hand.
