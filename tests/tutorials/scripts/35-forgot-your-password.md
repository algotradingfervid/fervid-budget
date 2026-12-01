# Video 35 — Forgot your password

Series: *Using DOSA day to day* (shown as Video 15 of 16) · Spec: `tests/tutorials/35-forgot-your-password.spec.ts`
Output: `output/tutorials/videos/35-forgot-your-password.*` · Target length: 4–5 minutes · Port 21111

Audience: everyone who signs in, and the administrators who help them.

**Starting state** (`companyAfter(page, 8)`): the story company as the setup series left it. Email is off
(video 7 saves no mail server), the way DOSA runs today beside the company's email approvals. Recording
starts signed out, on `/login`.

**Ending state:** Vikram's password is `vikramOwnPassword` (state-35.ts). Email stays off throughout. No later
video depends on it.

## Scenes

0. Title card. Intro: what to do when you cannot sign in, and how to change your own password.
1. **A wrong password** — Vikram types his email and a wrong password → *Invalid email or password*. Check
   the email and Caps Lock. Only wrong passwords count; after many, DOSA stops sign-in for a while
   (*Too many wrong passwords for this account.*) and says how long to wait, or to use a device you have
   signed in on before. Points at *Can't sign in?*.
2. **When email is off** — *Can't sign in?* page: *Email password reset is not enabled for this
   installation. Your administrator can restore access without email.*; *Contact your administrator*:
   Priya Sharma and her email. Send your account email, never your password; she checks it is you.
3. **The administrator sets a temporary password** — Priya signs in, Users, Edit on Vikram. *Sign-in email*:
   an administrator can correct a mistyped address (saving a new one signs them out everywhere). *Reset
   password* (blank keeps the current one), types a temporary password, *Save user*. Old password stops
   working; he is signed out everywhere. Tell him privately.
4. **Signing in with the temporary password** — Vikram signs in: *Good day, Vikram Singh*. He should change
   it at once; *Change password* is under his name at the bottom of the menu.
5. **Changing your own password** — *Change password* page (*Current password*, *New password*, *Confirm new
   password*, **Change password**). Notice: *Your password has been changed. You are still signed in here;
   every other device has been signed out.* Anyone can use it any time.

Recap card; next: video 36, *Audit log and backups*.

The narration is in the spec (one source); it follows the scenes above line by line.

## Changed from the round-1 video (and why)

- Removed scenes 5–6 (*When email is switched on*, *Choosing a new password from the link*) and the
  `emailOn` / outbox helpers: email stays off on camera; the help page offers no reset link.
- Removed "DOSA has no page where you change your own password": there is one now (/account/password),
  shown in the new scene 5.
- Removed "DOSA does not lock your account after wrong tries … Too many attempts. Try again later.": that
  text no longer exists. Limits now count only wrong passwords and answer with the sign-in page and a
  sentence such as *Too many wrong passwords for this account. Use a device you have signed in on before,
  or wait N minutes and try again.*
- Added the *Sign-in email* field (administrators can correct a mistyped email).

## Facts checked (code and the running app, port 21111, 2 Dec 2026)

- Sign-in page: heading *Sign in*, *Email*, *Password*, **Login**, link *Can't sign in?* (`/login/help`).
  A wrong email, wrong password or inactive account all answer *Invalid email or password*
  (`internal/app/login.go`).
- Limits (`loginPost`, `internal/app/login.go`; `internal/app/security.go`): only wrong passwords are counted,
  per client address (30) and per account (10) in 15 minutes; a right password gives its slots back. A known
  device is never stopped by the account limit. Refusals redraw the sign-in page with a sentence, for example
  *Too many wrong passwords for this account. Use a device you have signed in on before, or wait 15 minutes
  and try again.* The recording server raises the limits, so this is described, not shown.
- Email off page (`login_help`, `resetPageData`): *Email password reset is not enabled for this
  installation. Your administrator can restore access without email.* *Contact your administrator*,
  *Priya Sharma · priya.sharma@sunriseinfra.example*, *Send your account email and describe the sign-in
  problem. Never send your password. The administrator verifies your identity, opens Users and resets your
  password. Receive the replacement privately.*, *Back to sign in*.
- Users → **Edit** sheet (administrator): *Sign-in email* with hint *Correct a mistyped address here. Saving a
  new one signs them out everywhere; they sign in with the new address.*; *Reset password* (placeholder
  *Leave blank to keep the current one*, at least 12 characters), **Save user**. A new password bumps the
  user's session version (signed out everywhere) and deletes their reset links (`internal/store/users.go`).
- Sidebar: *Change password* under the user block (`shell.html`), also in the phone More sheet.
- *Change password* page (`account.html`, `password_change.go`): eyebrow *Your account*, sub *Use at least 12
  characters, including a letter and a number. You stay signed in here; every other device is signed out.*
  Fields *Current password*, *New password*, *Confirm new password*, button **Change password**. Wrong current
  password: *Your current password is not correct.* (5 wrong in 15 minutes, then a wait). New must differ from
  current. Success notice: *Your password has been changed. You are still signed in here; every other device
  has been signed out.*
