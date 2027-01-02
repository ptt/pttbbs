# register.svc

register.svc runs the steps of registering and of getting an account
back (/recover) that need a code sent out, so that mbbsd and the web share
one set of codes and limits. person.svc keeps the accounts; register.svc
only proves that someone holds an email.

- Socket: `$BBSHOME/run/register.svc.sock`; config:
  `$BBSHOME/etc/register.svc.conf` (see `sample/etc/register.svc.conf`).
- Mails go out through mailer.svc (`run/mailer.svc.out.sock`), with the
  templates `etc/reg/verification` (codes), `etc/reg/recover` and
  `etc/reg/recover_id` (/recover). In them `{code}`, `{minutes}` (how long it
  is good) and `{ip}` (who asked) are filled in, or `{ids}` in the last one.
  Lines at their start with `#` are comments. A template of codes without
  `{code}`, or any with another `{word}`, mails nothing: the calls fail with
  `bbs_mail_template_invalid`, and the log tells why (also at the start).
- Codes are kept in memory only: a restart asks people for a new code.

## Protocol

The common one of the services (`bof/lib/svcrpc`), with `PING` and `STATUS`
(counts since the start).

| Command | Fields | Reply |
|---|---|---|
| `METHODS` | `no_sms` (optional: a test site) | `methods`: how the site accepts accounts, in the order offered, with commas |
| `EMAIL_SEND` | `purpose`, `person_id`, `ip`, `email`, `no_mail` (optional: a test site) | `ticket`; with `no_mail`, `code` instead of a mail |
| `EMAIL_RESEND` | `ticket` | `sends`: mails sent for it |
| `EMAIL_CHECK` | `ticket`, `code`, `keep` (optional: see below) | `purpose`, `person_id`, `email` |
| `EMAIL_POLICY` | `email` | `contact`, `auto_approve` |
| `RECOVER_SEND` | `ip`, `person_name`, `email` | `ticket` (the same either way) |
| `FORGOT_ID` | `ip`, `email` | (nothing) |
| `SMS_STATUS` | `person_id`, `no_sms` (optional: a test site; `code` of a try with it) | `state`: `none`, `pending` (and `session`, `url`, `expires_at`) or `expired` (and `days`, `retry_at`) |
| `SMS_SEND` | `person_id`, `ip`, `phone`, `no_sms` (optional: nothing is sent, and the reply has `code`) | as `SMS_STATUS`: `session` is of the SMS service, `url` is where to get the code (`sms-url`; empty: it is sent to the phone) |
| `SMS_CHECK` | `person_id`, `code` | `phone` (E.164) |

`methods` of the config opens `manual`, `email` and `sms`; `METHODS` leaves
out an `sms` without its service or its terms (`etc/reg.sms.notes`). Whether
an account may use one is up to who asks.

Purposes: `register` (a new account), `contact` (changing the contact
email), `verify` (approving an account by an email in
`etc/email/auto_approve`), `unlock` (an inactive
account, to its contact email), `confirm` (the contact email now, before
an account without 2FA sets a new one). A ticket is good for
`code-ttl`, `sends` mails and `tries` wrong codes; it is dropped once
checked, unless with `keep`, which leaves it good for another check for
`code-ttl` from the first one. Errors: `bad_request`, `bbs_rate_limited` (`email-hourly-max`,
`ip-hourly-max`), `bbs_code_expired`, `bbs_wrong_code`,
`bbs_too_many_tries`, `bbs_mail_failed`, `bbs_mail_template_invalid`.

SMS (`sms-insert-*`, see `docs/guide/register.md`) keeps each try in
`$BBSHOME/db/register.db/sms/`, as it lasts days. A right code stays
good until it expires, for who fails to accept the account after it. Its errors add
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

`EMAIL_POLICY` answers `contact` and `auto_approve` (0 or 1) from `etc/email/contact` (who may be a contact email; Discourse's
allowed / blocked email domains) and `etc/email/auto_approve` (whose email
approves the account; Discourse's auto approve email domains), each
with `[allowed]` and `[blocked]` rules (`A`ddress, `D`omain and
subdomains, `S`ame domain only, `P`art, `%` all); `EMAIL_SEND` of a new
email (`register`, `contact`, `verify`) refuses one not taken as a contact
email (`bbs_email_not_allowed`). A missing file is an empty
one (every contact email, no auto-approval); `sample/etc/email/` has the
defaults. Sites convert `etc/whitemail` and `etc/banemail` by hand
(UPDATING.md); they are not read any more.

The C client is `bof/client/register_svc.c`; `register.ctl send` and
`check` try it by hand.
