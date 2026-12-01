# Video 7 — Recoverable categories and notifications

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/07-recoverables-and-notifications.spec.ts`
Output: `output/tutorials/videos/07-recoverables-and-notifications.*` · Port 4227 · Target length: 5–6 minutes

**Starting state:** `companyAfter(page, 6)`: everything up to the three vendors.
**Ending state** (what `companyAfter(page, 7)` reproduces, unchanged `afterVideo7`): the recoverable category
**Site rental deposit** (Related project, active) added through the **Add category** form (the form posts exactly
active=on, name, requires); the Email delivery settings of `story.notifications` (From name *Sunrise Infra — DOSA*) saved with **Save email settings**.
No notification rule is changed: the rule editor is opened and closed with **Cancel**. No test email is sent.

Facts checked against the running app (port 4227, 2026-11-30, re-checked for DOSA) and the manual:
- Recoverable categories have no menu entry: they are the **Recoverable categories** block near the foot of
  **Configuration**, below **Save configuration** (Accounts review and Statutory categories follow it). Columns: Category, Requires, Active, In use, Actions.
- The six built-in categories and what they require: Employee advance (Nothing extra), EMD (Related project), PBG
  (Related project), ICD (Counterparty company), Security deposit (Counterparty company), Other (Nothing extra).
- The add form: **New category** (placeholder "e.g. Retention deposit"), **Must also capture** (Nothing extra,
  Related project, Counterparty company, Related project and counterparty company), **Add category**. The hint
  under it: "All recoverables always capture the reason, an expected return date and the refund terms."
- A new category goes to the top of the list (sort order 0) and the page returns to the top of Configuration.
- Each row has its own **Save**; Employee advance is built in (no Delete: "Built in: employee advances need it. Untick
  Active to retire it."). Unticking **Active** saves at once; the category stops being offered on new requests, and requests already
  using it keep it. **Delete** works only for a category no request uses (manual).
- The register (Recoverables) groups by category (manual).
- Notification rules: "In-app notifications always fire; email is opt-in per event." Every event's Email is
  **Off** in a new company. The running app lists 33 events (the manual says 28), so the narration gives no count.
  Goes to reads e.g. "Approver", "Requester + Accounts group", "Assigned accountant", "Accounts Managers".
- **Email is off** (`internal/app/notification_rules.go` `mailWarnings`): a warning banner inside Email delivery.
  With no SMTP host saved: "Email is off: no mail server is set up, so notifications are shown in the app only."
  With a saved host the installer has not allowed: "Email is off: the saved SMTP host … is not in
  FERVID_SMTP_ALLOWED_HOSTS, so no email is sent and notifications are shown in the app only." serve.sh allows
  `smtp.sunriseinfra.example`, so the recording shows the first notice before saving and none after.
- Failed emails (`admin.html`): a red banner at the top lists emails the app gave up on, with **Retry** / **Retry all**
  (hidden while email is off) and **Dismiss**. Not present in a new company, so only mentioned.
- In-app notifications are under **Notifications** in the menu (an envelope icon, not a bell).
- The rule editor for **Request submitted**: **Also send an email for this event**, **Who it goes to** (The
  requester / The approver / The Accounts group; the boxes decide the in-app audience too), Always also send To,
  Always copy (Cc), Subject, Message, with placeholders in double braces; **Cancel**, **Save rule**.
- **Email delivery**: SMTP host, Port, Username, From name, From address, Base URL for links, Management copy list
  ("Copied on approvals and on urgent requests once they are approved."). The password is not on the screen: "The
  mail server password is set on the server by whoever installed DOSA (see the deployment guide). It is never stored
  in the database, and there is deliberately no field for it here." **Send a test email to** is prefilled with your own address.
- The recording server sends nothing: a test email would fail, so it is never clicked (README gotcha).
- Pending reminder timings come from Configuration (video 2: 3 days, repeat every 2).

---

## Title card (narrated)

Bullets: Understand recoverables, and why their categories matter · Add Sunrise Infra's own category · Decide who
is told what, and set up email

> Welcome back to Setting up DOSA for a new company.
> In this video, you set up the kinds of money Sunrise Infra expects back, and decide who is told what, and how.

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
*Ring the In-app pills.*
> In-app notifications are always on. People see them under Notifications, the moment it happens.
*Ring the Email pills.*
> Email is your choice, event by event. In a new company, every email starts switched off.
*Ring Goes to.*
> Goes to says who is told: for example the requester, the approver, or the accounts team.
> Now select Edit on Request submitted.
*Click Edit; ring Also send an email for this event.*
> Also send an email turns on email for this event.
*Ring Who it goes to.*
> Who it goes to picks the people: here, the approver.
*Ring Subject and Message.*
> Below are the subject and the message. Words in double curly brackets are filled in from each request, such as its number.
> Leave email off until your email settings work, so select Cancel.
*Click Cancel (nothing saved).*

## Step 5 — Email settings

Under the card: top of Notification rules.

*Ring the "Email is off" notice inside Email delivery.*
> Email needs a mail server. Until one is set up, this notice says Email is off, and people are told in the app only.
> Your IT team will give you the details: the SMTP host, the port, and the mailbox username.
*Fill smtp.sunriseinfra.example, type 587; fill budget@sunriseinfra.example.*
> From name and From address are what people see in their inbox.
> Base URL for links is the address of DOSA, so a link in an email opens the right request.
*Fill Sunrise Infra — DOSA, budget@sunriseinfra.example, https://budget.sunriseinfra.example.*
> The Management copy list is copied on approvals, and on urgent requests once approved. Sunrise Infra adds its Managing Director, Rajesh Iyer.
> Then select Save email settings.
*Fill rajesh.iyer@sunriseinfra.example; click Save email settings; the notice is gone (the host is allowed); ring SMTP host.*
> The notice has gone, because whoever installed DOSA has allowed this mail server.
> If yours still says Email is off after saving, the server is not allowed yet. That is normal. DOSA keeps everyone informed under Notifications until it is.
*Ring the password note.*
> The mailbox password is never typed here. Whoever installed DOSA keeps it safely on the server.
*Ring Send a test email to / Send a test email (never clicked).*
> Send a test email proves the settings work. If it fails, ask whoever installed DOSA to check the mail server.
> Any email that cannot be sent is listed at the top of this page, ready to retry.
> Once a test email arrives, come back and switch on email for the events that matter most, such as Request submitted.

## Recap (closing card, narrated)

Ticks: Learned what recoverables are, and why categories matter · Added Site rental deposit, tied to a project · Saw
who is told about each event, in the app and by email · Saved the email settings, ready for a test email

> In this video, you added a recoverable category, saw who is told about each event, and saved the email settings.
> Next is the go-live check: the first request, from start to finish. See you there.
