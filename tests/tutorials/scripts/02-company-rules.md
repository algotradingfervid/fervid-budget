# Video 2 — Company rules

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/02-company-rules.spec.ts`
Output: `output/tutorials/videos/02-company-rules.*` · Target length: 4½–5½ minutes · Port 4222

**Starting state** (`companyAfter(page, 1)`): only Priya Sharma, password `Priya#Sunrise2026`. The
Configuration screen shows the shipped values: prefix `PR`, Calendar year, width 6, attachments not
required, 10 MiB, urgency *Requires a reason*, approver choice on, payment modes
`NEFT, RTGS, UPI, Cheque, Cash, Card, DD`, the three reminder boxes blank.
The recording window starts signed out, on the sign-in page.

**Ending state** (what `companyAfter(page, 2)` reproduces; `afterVideo2` already posts exactly these):
prefix `SIP`, Financial year, width 5, attachments required, 10 MiB, *Requires a reason*,
approver choice off, `NEFT, RTGS, UPI, Cheque`, reminders 3 / 2 / 5. Accounts review stays off
(not shown; it needs an Accounts Manager, who does not exist yet).

Facts checked against the running app (port 4222, 2026-11-30; re-checked on port 21002 at bf70101, 2026-12-02) and the code:
- Six blocks, labels exactly: Request numbering (Prefix, Year segment, Number width), Attachments
  (*Require a supporting document on every request*, *Maximum file size (MiB)*), Urgency (*Marking a
  request urgent*), Approvals (*Let the employee choose a different approver*, *Block self-approval*
  ticked and greyed, *Second approval above a threshold* greyed), Payments (*Payment modes offered*),
  Reminders and ageing (*Remind after (days pending)*, *Then repeat every (days)*, *Reservation goes
  stale after (days)*). One **Save configuration** button just below those six blocks (with *Discard*);
  to its left *Every change here is written to the audit log.* Since the last recording the page goes on
  below the button with three more blocks that save on their own (*Recoverable categories*, *Accounts
  review*, *Statutory categories*), so the button is no longer at the bottom of the page.
- Home: *Good day, Priya Sharma*; the Administration card's first link is *Configuration* (the card now
  also lists *Help videos*). The sidebar shows the DOSA logo; no "Fervid" text anywhere on these screens.
- Financial year segment is `2026-27` (April start, `internal/store/requests.go` `yearSegment`), and the
  running number is kept per year segment (`request_number_seq` keyed by year), so it starts again each
  financial year. With width 5 the first number is `SIP-2026-27-00001`. The caption writes it as
  "SIP, 2026-27, 00001" because the voice's request-number rule only knows four-digit years.
- Saving redirects back to /configuration with no confirmation banner; the values are simply there.
- Payment modes hint: *Comma separated, in the order the payment form should offer them. Known modes:
  NEFT, RTGS, Bank transfer, Cheque, UPI, Cash, Card, DD (or Demand draft), Other.* A blank list is
  refused: *Payment modes offered: list at least one payment mode, such as NEFT, RTGS, UPI or Cheque.*
  The saved list is exactly `NEFT, RTGS, UPI, Cheque` (repeats would be dropped). Not shown on camera.
- Stale-form check: saving from a screen opened before another save is refused (*The configuration
  changed since you opened it: Priya Sharma changed “Prefix”. Nothing was saved. …*). The video uses one
  tab, so it never fires; not shown on camera.
- Audit log (menu *Audit log*, page heading *Audit Log*): sign-ins now have rows (*Logged in*), but the
  on-camera sign-in comes before the save, so the top row is *Priya Sharma · App Setting · Settings
  saved*. Its summary is *Updated configuration: …* naming the settings by their screen labels, followed by
  one readable line per change, in screen order, using the Configuration screen's own labels and values
  (a41cf56): *Prefix: PR → SIP*, *Year segment: Calendar year → Financial year*, *Number width: 6 → 5*,
  *Require a supporting document on every request: No → Yes*, *Let the employee choose a different
  approver: Yes → No*, *Payment modes offered: NEFT, RTGS, UPI, Cheque, Cash, Card, DD → NEFT, RTGS, UPI,
  Cheque*, *Remind after (days pending): Not set → 3*, *Then repeat every (days): Not set → 2*,
  *Reservation goes stale after (days): Not set → 5* (checked on port 21113, 2026-12-02). Then a closed
  *Technical details* disclosure with the raw before/after values.
- "Remind after" reminders are counted in days, not working hours (hint on screen).
- With approver choice off, every request goes to the person's default approver (Approvals hint);
  people are set up in video 3.

---

## Title card (narrated)

Bullets: Set how request numbers look · Decide what proof, urgency and approvals each request needs ·
Choose payment modes and reminders, and see the change in the audit log

> Welcome back to Setting up DOSA for a new company.
> In this video, you set the company rules for Sunrise Infra: request numbers, documents, urgency, approvals, payments, and reminders.
> These rules apply to everyone, so set them before anyone raises a request.

## Step 1 — Opening the company rules

> Sign in with your own password, as you did in the last video.

*Type email and password, select Login → Home.*
> On the Administration card, select Configuration.

*Click Configuration on the Administration card.*
> This screen holds the rules every request follows, in six blocks, from Request numbering down to Reminders and ageing.
> One button, just below those six blocks, saves them all.

## Step 2 — Request numbering

*Ring the Request numbering block.*
> Every request gets a number, so people can talk about it and find it later.
> First, the Prefix: a few letters at the front. Sunrise uses SIP, short for Sunrise Infra Projects.

*Type SIP.*
> Next, the Year segment. Sunrise's books run from April to March, so choose Financial year.

*Select Financial year.*
> Then the Number width: how many digits the running count has. Five is plenty, and the count starts again each financial year.

*Type 5.*
> So Sunrise's first request this year will be numbered SIP, 2026-27, 00001.
> Set this now. A later change affects only new requests, and you would end up with two shapes of number.

## Step 3 — Attachments and urgency

> Next, Attachments. A bill or quotation with each request makes approving and checking much easier.
> So tick Require a supporting document on every request.

*Tick it.*
> This never blocks anyone. If a document is genuinely missing, the person gives a reason instead, and the approver sees it.

*Ring Maximum file size.*
> Leave Maximum file size at 10. That is plenty for a clear scan of a bill.

*Ring Marking a request urgent.*
> Under Urgency, keep Requires a reason, so nobody marks a request urgent without saying why.
> Urgency changes who is told, and how soon. It never changes who may decide.

## Step 4 — Approvals and payments

*Ring the Approvals block.*
> Now Approvals. Sunrise wants every request to go to the person's own manager, not to anyone they pick.
> So untick Let the employee choose a different approver.

*Untick it.*
> Now each request goes to that person's default approver. You set those in the next video.

*Ring Block self-approval.*
> Block self-approval is always on: nobody can ever approve their own request.

*Ring Payment modes offered.*
> Under Payments, list the ways Sunrise actually pays, in the order the payment form should offer them.

*Type NEFT, RTGS, UPI, Cheque.*
> Sunrise pays by NEFT, RTGS, UPI, or cheque, and never in cash. A shorter list means fewer slips when accounts records a payment.

## Step 5 — Reminders, then save

*Ring Reminders and ageing.*
> Last, Reminders and ageing. These stop a request from sitting forgotten in someone's queue.
> Remind after is how long a request may wait with an approver before the first reminder. Sunrise uses 3 days.

*Type 3.*
> Then repeat every: how often the reminder comes back while nothing happens. Sunrise uses every 2 days.

*Type 2.*
> Reservation goes stale after: how long someone in accounts may hold a request without paying it. Sunrise allows 5 days.

*Type 5. Scroll to the save bar; ring the note and the button.*
> Notice the line beside the button: Every change here is written to the audit log.
> Select Save configuration.

*Click Save configuration → the page reloads at the top. Ring Request numbering.*
> The page reloads with Sunrise's rules in place.

## Step 6 — Every change is on record

Under the transition: open the Audit log.

> This is the Audit log, from the Admin group in the menu.

*Ring the top row.*
> The top row is the save you just made: when, who, and Settings saved.

*Ring the list of changes, cursor on Year segment.*
> Below it, each change is listed by its name on the screen, with the old value, an arrow, and the new value.
> For example, Year segment went from Calendar year to Financial year.

*Ring Technical details (left closed: it holds raw values).*
> Technical details holds the same change in full, if anyone ever needs the exact record.
> So if a rule ever changes, you can see who changed it, when, and what it was before.

## Recap (closing card, narrated)

Ticks:
- Request numbers: SIP, financial year, five digits
- A document, or a reason, on every request; urgency needs a reason
- Requests go to each person's default approver
- Paid by NEFT, RTGS, UPI or cheque; reminders after 3 days, then every 2
- Saw the change in the audit log

Next: Video 3 — Roles and people

> In this video, you set Sunrise Infra's request numbers, document and urgency rules, approvals, payment modes and reminders, and saw the change in the audit log.
> Next, we add the people, and decide who approves whom. See you there.
