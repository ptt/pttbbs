# Account Approval

Signing up (`new`) makes an account, whose contact email is verified by a
code. Approval (PERM_ACCEPTED, Lemmy's `accepted_application`) gives the
full permissions; an account gets it by one of the methods below.

## Configuring

### Enabled methods

`methods` of `etc/register.svc.conf` lists how accounts may be approved, in
the order offered, for mbbsd and the web:

```
methods = manual, email, sms
```

Without it no approval method is usable. After a change, do `bin/register.ctl
restart`: codes mailed but not typed yet are lost, and people have to ask for
new ones (codes by SMS are kept).

### `manual` method

The user fills a registration application (`etc/regnotes/`), which the
account sysops approve or reject in (0)Admin -> (R)egister.

New accounts and applications take the same texts (real name, school or
employer, an address in Taiwan), checked by `bof/service/person/profile` with the
words of `etc/reg_reject_str.*`.

### `email` method

Auto-approval by email: a verified email that `etc/email/auto_approve`
allows approves the account and becomes its contact email (setting such a
contact email does too). `etc/email/auto_approve.notice` is shown for
others.

### `sms` method

- Set up the user agreement: `etc/reg.sms.notes`

In order to use the `sms` method, it is required to put an user agreement at
`etc/reg.sms.notes`. Without this file the method is not offered.

- Point register.svc at your SMS backend in `etc/register.svc.conf`

```
sms-insert-addr = 127.0.0.1:80
sms-insert-host = sms.example.com
sms-insert-uri = /sms/insert
sms-insert-secret = ...
sms-url = https://www.example.com/sms
```

`sms-url` is optional (see below). Without `sms-insert-addr` the method is
not offered. register.svc keeps each try in
`db/register.db/sms/`: a code is good for `sms-code-ttl` (15m), an account
tries once every `sms-cooldown` (72h, which `SMS_COOLDOWN_DAYS` of
`pttbbs.conf` should match for the messages), and 10 wrong codes end a try.

- Implement your SMS backend

The current code is hard-coded to accept mobile phone numbers in Taiwan.
The user types a number in the format of `0912345678`, which register.svc
converts to the E.164 format; for example, the former number becomes
`886912345678`. To accept numbers from other countries, change
`ValidatePhone` in `bof/service/register/daemon/sms.go`.

Once the user inputs a valid number, it is checked against the
verifications that person.svc keeps (one phone, one account, ever). If the
number is not used, register.svc sends a HTTP POST request to:

```
http://{sms-insert-addr}{sms-insert-uri}
```

with the `Host` header `sms-insert-host` (default: `sms-insert-addr`).

**Request:**
The request body will be a url-encoded form content
(`application/x-www-form-urlencoded`) containing the following fields.

- `secret`: `sms-insert-secret`
- `phone`: the phone number in E.164 format
- `ip`: the IP address of the user (e.g. `127.0.0.1`)
- `code`: the OTP code

**Response:**
The response will be considered successful if the response code is `200` and
contains a session ID header named `X-Aotp-Session-Id`.
This session ID is logged to `log/register.svc.log` for debugging
purposes.

If your system ...

- ... directly sends the code to user's phone, then `sms-url` shall not be set
and the user will be asked to input the code directly.
- ... requires further user interactions to release the code, then configure
`sms-url` for `mbbsd` and the web to show while they wait for the code.

The following URL will be display to the user if `sms-url` is set.

```
{sms-url}?id={SESSION_ID}
```

where the `SESSION_ID` is the value of the mentioned HTTP response header.
