# Video 7 — Recoverable categories and notifications

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/07-recoverables-and-notifications.spec.ts`
Output: `output/tutorials/videos/07-recoverables-and-notifications.*` · Port 21202 (round 5) · Target length: 4–5 minutes

**Starting state:** `companyAfter(page, 6)`: everything up to the three vendors.
**Ending state** (what `companyAfter(page, 7)` reproduces, `afterVideo7`): the recoverable category
**Site rental deposit** (Related project, active) added through the **Add category** form (the form posts exactly
active=on, name, requires). **Email stays off**: nothing is saved in Email delivery (round 2: `afterVideo7` no longer
saves the sender, base URL or management copy). No notification rule is changed: the rule editor is opened and closed
with **Cancel**. No test email is sent, and no mail server is shown being set up.

Facts checked against the running app (port 21007, 2026-12-02, app bf70101 + helper fixes 0b0f370; re-checked round 5 on port 21202, app 19577fa: only the event count changed, and the inbox is empty so no greyed "No longer needs you" notices appear):
- Recoverable categories have no menu entry: they are the **Recoverable categories** block near the foot of
  **Configuration**, below **Save configuration** (Accounts review and Statutory categories follow it). Columns:
  Category, Requires, Active, In use, Actions. Each row edits in place: the name is an input and **Requires** is a
  select (Nothing extra / Related project / Counterparty company / Related project and counterparty company), with a
  per-row **Save**; the Active tick saves on change.
- Stale check (commit 45b536d): each row form now carries `revision` and `seen`; a save from an older page is refused
  and redrawn with a sentence naming the change. The **Add category** form has no stamp and still adds normally; the
  video only adds, so nothing on camera meets the refusal. `afterVideo7`'s post (active, name, requires) still works.
- The six built-in categories: Employee advance (Nothing extra), EMD (Related project), PBG (Related project), ICD
  (Counterparty company), Security deposit (Counterparty company), Other (Nothing extra).
- The add form: **New category** (placeholder "e.g. Retention deposit"), **Must also capture**, **Add category**.
- Employee advance is built in (no Delete: "Built in: employee advances need it. Untick Active to retire it.").
  **Delete** is refused by the server for a category requests use (template comment, manual).
- Notification rules: 46 events (counted on screen, round 5, app 19577fa; the spec asserts 46 rows; was 44). The intro line: "Who is told what, and
  how. The person who must act next is always told in the app; you choose who else is told, and whether an email
  goes out too." Every In-app pill is **On**; every Email pill is **Off** in a new company.
- Goes to wording now reads e.g. Cancellation requested: "Approver + the accountant holding it (all of Accounts if
  nobody holds it)" (the spec asserts this exact text).
- Rule editor for **Request submitted**: **Also send an email for this event**; **Who it goes to**: The requester /
  **The approver (always: they must act on it)** ticked and disabled (the locked box) / The Accounts group; hint "The
  person who must act next is always told in the app. You can add other recipients."; then To, Cc, Subject, Message;
  **Cancel**, **Save rule**.
- Follow-up fix (a41cf56): the **Port** box is blank until a port is saved (placeholder 587 only), and the note under
  the fields reads "The mail server password is set on the server by whoever installed DOSA (see the deployment guide).
  It is never stored in the database, and there is deliberately no field for it here." It no longer names an
  environment variable, so no "FERVID" text is on screen (the spec asserts both).
- **Email delivery** with no host saved shows the warning "Email is off: no mail server is set up, so notifications are
  shown in the app only." (`mailOffWarning`, `internal/app/notification_rules.go`). Fields are left empty on camera.
- **Notifications** (menu, ✉): heading Notifications, tabs All / Unread / Mentions / Reminders; empty state "Nothing
  here yet — You will be told when something needs you." Each notice ends "Open request →" (`notifOpenLabel`). No
  notice exists before video 8, so the empty inbox is shown and video 8's first notice to Anita is pointed to.
- serve.sh still allows `smtp.sunriseinfra.example`; nothing shown relies on it.

---

## Title card (narrated)

Bullets: Understand recoverables, and why their categories matter · Add Sunrise Infra's own category · See who is
told what, with email off for now

> Welcome back to Setting up DOSA for a new company.
> In this video, you set up the kinds of money Sunrise Infra expects back, and see who is told what, and how.

## Step 1 — Money that comes back

Card "Recoverables — Money the company expects back": Employee advances · Deposits · Tender money · The category matters.

> Most money the company pays out is spent for good. But some of it is expected back.
*Light 1.* > An advance to an employee for site travel comes back as bills, or as cash.
*Light 2.* > A security deposit, for example with a landlord, comes back when the contract ends.
*Light 3.* > An earnest money deposit for a tender, called an EMD, comes back when the tender is decided.
*Light 4.* > DOSA calls this money a recoverable, and whoever raises one picks a category from your list.
> The category groups the register, and decides what extra details are asked for, such as the project.

## Step 2 — The categories you start with

Under the card: the sign-in page (the recorded window starts signed out).

> Sign in, then open Configuration, under Admin in the menu.
*Sign in on camera with `admin.password`; click Configuration; scroll to Recoverable categories; ring the table.*
> Recoverable categories sit near the bottom of Configuration, below Save configuration.
> Six come with the app, from Employee advance to Other.
*Ring the Requires column.*
> Requires shows the extra details each one asks for, such as the project for an EMD.

## Step 3 — Adding a category of your own

Under the card: scroll to the New category form.

> Sunrise Infra pays landowners a deposit for land next to its sites, so it adds a category for that.
> The deposit belongs to a site, so in Must also capture, choose Related project. Then select Add category.
*Type Site rental deposit; choose Related project; click Add category; scroll to the new row (top of the list); ring it.*
> Site rental deposit is now at the top of the list, and your team can choose it straight away.
*Ring its Active box.*
> To retire a category later, untick Active. Old requests keep it, and new ones can no longer choose it.
> Delete works only for a category that no request has used.

## Step 4 — Notification rules: who is told what

Under the card: Notification rules, scrolled to the table.

> On Notification rules, under Admin, each row is something that happens to a request: submitted, approved, paid, and so on.
> There are 46 in all.
*Ring the In-app pills.*
> In-app is On for every one. People see these under Notifications, in the menu, the moment it happens.
*Ring the Email pills.*
> Email is Off for every one, and it can stay off until your company decides to use email.
*Ring Goes to on Cancellation requested.*
> Goes to says who is told.
> A cancellation request, for example, goes to the approver and the accountant holding it, or to all of Accounts if nobody holds it.
> Now select Edit on Request submitted.
*Click Edit; ring Who it goes to, cursor on the locked approver box.*
> In Who it goes to, The approver is ticked and greyed out, because they must act on it.
> The person who must act next is always told in the app, and that cannot be switched off.
*Cursor to The Accounts group.*
> You can tick the requester or the Accounts group too, if they should also know.
> Nothing needs changing today, so select Cancel.
*Click Cancel (nothing saved).*

## Step 5 — Email is off for now

Under the card: top of Notification rules.

*Ring the "Email is off" notice inside Email delivery.*
> At the top, Email delivery says Email is off. No mail server is set up, so everyone is told in the app only.
> That is fine. Sunrise Infra runs DOSA alongside its usual email approvals for now, so it leaves email off.
*Ring the Email delivery fields (all empty; Port is blank, showing only its grey 587 hint).*
> These settings stay empty for now.
*Ring the password note under the fields.*
> As this note says, the mail server password is set on the server by whoever installed DOSA.
> When the company is ready, they set up the mail server, and email is turned on here, event by event.

## Step 6 — In-app notices still work

> Now open Notifications, in the menu.
*Click Notifications in the sidebar; ring the tabs.*
> This is where each person's notices arrive, with tabs for Unread, Mentions and Reminders.
*Ring the empty-state row.*
> It is empty for now, because no request has been raised yet.
> Each notice says what happened, and ends with Open request, which takes you straight to it.
> In the next video, Vikram raises the first request, and Anita is told here, with email still off.

## Recap (closing card, narrated)

Ticks: Learned what recoverables are, and why categories matter · Added Site rental deposit, tied to a project · Saw
who is told about each event; the person who must act always is · Left email off: everyone is told in the app

> In this video, you added a recoverable category, saw who is told about each event, and saw that DOSA tells everyone in the app while email is off.
> Next is the go-live check: the first request, from start to finish. See you there.
