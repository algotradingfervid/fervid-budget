# Video 35 — Forgot your password

Series: *Using DOSA day to day* (shown as Video 15 of 16) · Spec: `tests/tutorials/35-forgot-your-password.spec.ts`
Output: `output/tutorials/videos/35-forgot-your-password.*` · Target length: 4–5 minutes · Port 4245

Audience: everyone who signs in, and the administrators who help them.

**Starting state** (`companyAfter(page, 8)` then `afterState35` in `state-35.ts`): the story company as the
setup series left it, with the mail server removed on Notification rules (email off), the way DOSA is run
today beside the company's email approvals. Recording starts signed out, on `/login`.

**Mid-video, off camera** (under the Step 5 card): Priya saves video 7's mail settings again (email on).
Under the Step 6 card the page opens the reset link from the email Kavya asked for (read from this port's
outbox, since the recording server sends no mail).

**Ending state:** Vikram's password is `tempPassword` (state-35.ts); Kavya's is unchanged (the reset form is
shown, not submitted). Email is on. No later video depends on it.

## Scenes

0. Title card. Intro: what to do when you cannot sign in; with email and without it.
1. **A wrong password** — Vikram types his email and a wrong password → *Invalid email or password*. Check
   the email and Caps Lock. No account lock; *Too many attempts. Try again later.* after many tries in a
   minute. Points at *Can't sign in?*.
2. **When email is off** — *Can't sign in?* page: *Email password reset is not enabled for this
   installation…*; *Contact your administrator*: Priya Sharma and her email. Send your account email, never
   your password; she checks it is you.
3. **The administrator resets the password** — Priya signs in, Users, Edit on Vikram, *Reset password*
   (blank keeps the current one), types a temporary password, *Save user*. Old password stops working; he is
   signed out everywhere. Tell him privately.
4. **Signing in with the new password** — Vikram signs in: *Good day, Vikram Singh*. There is no page to
   change your own password; keep it private; once email is on, *Can't sign in?* lets you choose your own.
5. **When email is switched on** — the same page now offers *Request a one-time password reset link. It
   expires after 30 minutes.*, *Account email*, *Send reset link*. Kavya asks for a link → the same notice
   whatever the address.
6. **Choosing a new password from the link** — the email *Reset your DOSA password*; the link opens *Set a
   new password* (*New password*, *Confirm password*, *Reset password*); rules; other sessions signed out;
   link works once; *Request another reset link*.

Recap card; next: video 36, *Audit log and backups*.

The narration is in the spec (one source); it follows the scenes above line by line.

## Facts checked (code and the running app, port 4245, 1 Dec 2026)

- Sign-in page: heading *Sign in*, *Email*, *Password*, **Login**, link *Can't sign in?* (`/login/help`).
  A wrong email, wrong password or inactive account all answer *Invalid email or password*
  (`internal/app/login.go`).
- No account lock-out: `attempt_count` is recorded but never checked. The only limit is per client and
  per minute (default 30 posts a minute to the sign-in pages, `defaultLoginLimitPerIP`), answered with the
  plain page *Too many attempts. Try again later.* (`tooManyAttempts`, `internal/app/security.go`).
  The recording server raises the limit, so it is described, not shown.
- "Known device": a successful sign-in sets a cookie that only lets that browser keep trying when the
  sign-in pages are flooded. There is no *Remember me* box, so the video does not mention it.
- Email on or off: `notify.MailSetUp` — the saved SMTP host is on the operator's allowlist. The reset link
  is offered only when that holds and a From address and a trusted base URL are saved
  (`resetPageData`, `internal/app/password_reset.go`).
- Email off page: *Email password reset is not enabled for this installation. Your administrator can
  restore access without email.* Email on page: *Request a one-time password reset link. It expires after
  30 minutes.*, *Account email*, **Send reset link**. Both: *Contact your administrator*, *Priya Sharma ·
  priya.sharma@sunriseinfra.example*, *Send your account email and describe the sign-in problem. Never send
  your password. The administrator verifies your identity, opens Users and resets your password. Receive
  the replacement privately.*, *Back to sign in*.
- After *Send reset link*, always: *If an active account matches and email delivery is available, a reset
  link will arrive shortly. Check spam. If no email arrives, contact the administrator below.*
- Email subject *Reset your DOSA password*; link valid 30 minutes, once.
- *Set a new password*: *Use at least 12 characters, including a letter and a number. Existing sessions
  will be signed out.*, *New password*, *Confirm password*, **Reset password**, *Request another reset link
  · Back to sign in*.
- Users → **Edit** sheet: *Reset password* (placeholder *Leave blank to keep the current one*, at least 12
  characters), **Save user**. Saving a new password signs the person out everywhere and cancels any reset
  links already sent (`SaveUser`, `internal/store/users.go`).
- There is no page where a person changes their own password (only Users, for an admin, and the emailed
  link).
- **App bug found:** submitting *Set a new password* from a real reset link is refused with *Cross-origin
  form submission refused.* (HTTP 403). The reset pages send `Referrer-Policy: no-referrer`, so the browser
  sends `Origin: null` with the form, and `securityBoundary` refuses it. The video therefore shows the form
  but does not submit it.
