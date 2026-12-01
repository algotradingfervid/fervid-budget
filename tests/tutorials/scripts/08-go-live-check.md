# Video 8 — Go-live check: the first request, end to end

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/08-go-live-check.spec.ts`
Output: `output/tutorials/videos/08-go-live-check.*` · Target length: 5–6 minutes · Port 4228

**Starting state** (`companyAfter(page, 7)`): rules, people with approvers, three projects and ten heads,
budgets for this month and next, three vendors, the added recoverable category. Email stays off (video 7 saves no email settings).
No request exists yet. No month is locked.
**Ending state:** request 1 (`firstRequest` in `story.ts`) raised by Vikram Singh, approved by Anita Desai,
paid in full by NEFT and completed by Meera Nair, today; one backup made by hand. This is the last video,
so no `afterVideo8` exists.

Switching people: each person's scene opens on a transition card titled *Now signed in as …*; the sign-out
and sign-in (`signIn` in `state.ts`, with `story.teamPassword` or `admin.password`) run under the card.

Facts checked against the running app (port 4228, after `companyAfter(page, 7)`, on the DOSA build), not just the manual.
Re-checked 2026-12-02 on port 21008 (build bf70101 + helper fixes, branch vid2/08):
- The menu, the page heading and Home all say **Accounts queue** (no *Payment queue* anywhere).
- The pay screen's *Payment mode* list is NEFT, RTGS, UPI, Cheque. A blank *Transaction / UTR reference* is
  refused (*Enter Transaction / UTR reference.*). Not shown or claimed: a first payment with the reference
  *N/A* is accepted (only the later *correct reference* path refuses stand-ins like N/A).
- The *Confirm the payment* sheet now has a **Paying to** card (Account: *Deccan Cement and Steel Traders ·
  ••••5678 · IFSC HDFC0001234*) above *Fully settled*, and ends *Confirming saves the payment. It cannot be edited
  afterwards; an Admin or Accounts Manager can reverse it if it was wrong.* No confirm tick here: the vendor's
  bank details were entered, not changed. The narration no longer says a payment can never be changed.
- Priya's Home has a **Budget events** box (months to lock, this month without a budget, heads over budget,
  recent locks and unlocks, `internal/app/dashboard.go` `budgetEventsArea`); here it lists last month's lock from
  video 5. The *Variance grid* tile on Home opens the grid.
- Audit log rows now carry readable lines (*Status: Awaiting approval → Approved — awaiting payment*); still four
  Payment Request rows. Backups: no automatic row at the start (serve.sh sets the backup hour to 23).
- *Then the amount.* is folded into the line before it (for time: take 1 ran 359.1 s, take 2 360.2 s of 360 allowed). Take 3 also drops *And Anita is told it is waiting for her.* and *If anyone asks who approved a payment, this is where you look.*
- The checklist card's *Recoverables and notifications* line says *email off for now, notices in the app* (video 7 saves no email settings).

Round 1 facts:
- Vikram (Requester) sees a short menu: Home, Notifications, My requests (and *Coming soon*). **＋ New request** →
  step 1 *What are you asking to be paid?* → **Vendor invoice payment** → step 2 form.
- Form labels: Short title (hint *What your approver will see in their approval list.*), Project, Head
  (options read *Project / Head*), Amount (spelled out beneath: *One lakh eighty five thousand rupees only*),
  Vendor (type-ahead; option shows *Deccan Cement* / *Deccan Cement and Steel Traders*), Invoice number,
  Invoice date, Purpose, Supporting document (*Add invoice, receipt or proof*), Approver (fixed to
  *Anita Desai (your default)*, because approver choice is off), **Submit request**.
- After submitting: *Submitted. Anita Desai has been notified.*; number **SIP-2026-27-00001** (financial-year
  segment from video 2). The number is not in a caption: the voice's request-number rule reads only one
  year segment.
- Anita's home shows *Awaiting your approval* with *Waiting on you*. **Approvals** queue hint: *Every approval is a
  decision made after opening the request. There is no bulk approval, by design.* Request page: Attachments
  lists the PDF. **Approve ₹1,85,000.00** opens a sheet: *Amount approved*, *You may approve a smaller amount
  than was asked for.*, **Approve request**. The manual confirms it can never be raised.
- Meera's **Accounts queue**, tab *Approved, unclaimed*, row button **Take for processing** → *Record the payment*
  with *Reserved by you … nobody else can process this request*; *What was approved*; *Amount actually paid*
  pre-filled with ₹1,85,000.00; *Paid on* is today; *Payment mode* (NEFT, RTGS, UPI, Cheque);
  *Transaction / UTR reference*; **Payment settled →** → *Confirm the payment* sheet, *Fully settled* already
  chosen, *It cannot be edited or cancelled afterwards.* → **Confirm and save payment** → *Payment saved. The
  request is completed.* and *Full trail, request to payment*.
- **Variance grid** (Priya): Cement and steel row: Budget ₹25,00,000.00, Actual ₹1,85,000.00,
  Remaining ₹23,15,000.00, status *Under budget*.
- **Audit log**, Entity **Payment Request**, **Filter**: Submitted (Vikram), Approved (Anita), Reserved and
  Settled (Meera). The manual: the trail cannot be edited.
- **Backups**: **Create Backup** adds a row with *Files present · not restore-tested*. Daily automatic backup:
  `cmd/server/main.go` (one a day after `FERVID_BACKUP_HOUR`, default 2 a.m.); keeps 30 days of daily copies
  plus the newest copy of each of the last 12 months (`internal/config/config.go`, defaults). Copies sit on the
  same server; an off-machine copy is the operator's job (`docs/manual/admin/backups.html`).
- The Backups screen prints the recording machine's folder paths; the spec blurs those `code` elements
  (they would show a personal folder name, not anything Sunrise's admin would see). It also blurs the
  restore steps' `code` names that still say *fervid* (`fervid.db`, `FERVID_DB`, `FERVID_ATTACHMENT_DIR`),
  so the old name is never on screen.
- The recording server takes its daily backup when it starts (it is past the backup hour and none exists
  today), so the Backups list already has one row before *Create Backup*; the spec counts the rows first
  and expects one more, newest at the top.
- Accounts review is off in the story (`story.ts` `accountsReview: false`, the app's default), so Anita's
  approval goes straight to the Accounts queue (page heading *Accounts queue*). The pay screen has no
  deductions block in this case. The variance grid's columns are now Due, Budget, Actual, Remaining ₹,
  Used, Status, Action (no *Remaining %*); the status pill fits without scrolling sideways.

---

## Title card (narrated)

Bullets: Run one real request from start to finish · See the spend land against the budget · Check the
audit log and the backups, and go live

> Welcome to the last video in the series: the go-live check.
> Before everyone starts, run one real request from start to finish.
> Vikram Singh raises it, Anita Desai approves it, Meera Nair in accounts pays it, and Priya Sharma checks that it all adds up.
(A separate "four people" list card, a menu tour line, the payment trail and a backup-row line were cut after
the first take ran 362.5 s; the intro carries the four people.)

## Step 1 — Now signed in as Vikram Singh, site engineer

Under the card: sign in as Vikram, Home.

*Ring + New request.*
> On his home screen, he selects + New request.

*Click → type picker; ring Vendor invoice payment.*
> He has an invoice from Deccan Cement, so he picks Vendor invoice payment.

*Click → form; ring Short title.*
> First, a short title, which his approver sees in her list.

*Type the title.*
> Then where it is charged: Pune Metro Package 4, Cement and steel, and the amount.

*Pick the project, then the head; type 185000; ring the amount in words.*
> The form spells it out in words, so a missing zero is easy to spot.
> Now the vendor, the invoice number, and its date.

*Type "Deccan", pick Deccan Cement; type DCST/2026/1187; set the invoice date (3 days ago).*
> The purpose explains the spend to someone who was not on site.

*Type the purpose.*
> The company rules ask for a document, so he attaches the invoice.

*Attach `Deccan invoice DCST-2026-1187.pdf` (validProofPdf); ring Approver.*
> The approver is already set: Anita Desai.

*Glide to Submit request.*
> He selects Submit request.

*Submit → "Submitted. Anita Desai has been notified."; ring the request card.*
> It gets its number at once, in the shape you set in the company rules.

## Step 2 — Now signed in as Anita Desai, the approver

Under the card: sign in as Anita, Home. *Ring Awaiting your approval.*

> Anita's home screen shows the new request, marked Waiting on you.

*Click Approvals; ring the "no bulk approval" hint.*
> There is no approving in bulk: she opens each request.

*Open the request.*
> She reads the details, and checks the attached invoice.

*Scroll to Attachments, ring the PDF; glide to Approve ₹1,85,000.00.*
> All in order, so she selects Approve.

*Open the sheet; ring Amount approved.*
> She could approve less, but never more. Here, she approves it in full.

*Approve request → back on Approvals, queue empty.*
> It now goes to accounts.

## Step 3 — Now signed in as Meera Nair, accounts

Under the card: sign in as Meera, Accounts queue. *Ring the row.*

> Meera's Accounts queue shows the request under Approved, unclaimed.

*Glide to Take for processing.*
> She selects Take for processing, so nobody else can pay the same bill.

*Click → payment entry; ring What was approved.*
> The form shows what was approved, and fills in the amount to pay.

*Ring Amount actually paid (1,85,000.00).*
> She picks NEFT, and types the bank's transaction reference.

*Payment mode NEFT; type HDFCN26334081187; glide to Payment settled →.*
> Then she selects Payment settled.

*Sheet; ring Paying to (••••5678).*
> The sheet shows where the money goes: the vendor's bank account, with only the last four digits.

*Ring Fully settled (already chosen).*
> The amount matches, so it is fully settled.
> Once saved, it cannot be edited, so she checks, then confirms.

*Confirm and save payment → ring "Payment saved. The request is completed."*
> The payment is saved, and the request is completed.

## Step 4 — Now signed in as Priya Sharma, the administrator

Under the card: sign in as Priya, Home. *Ring the Budget events box.*

> Her home screen has a Budget events box: months to lock, heads over budget, and recent locks.

*Click the Variance grid tile.*
> The Variance grid compares each head's budget with what was paid this month.

*Ring the Cement and steel row (asserts Actual ₹1,85,000.00, Remaining ₹23,15,000.00).*
> On Cement and steel, the budget is ₹25,00,000. The actual is ₹1,85,000: Meera's payment.

*Scroll the table sideways; ring Under budget.*
> Under budget. The spend landed on the right head, in the right month.

## Step 5 — The audit log

Under the card: Audit log.

> The Audit log records who did what, and when. Nobody can edit it.
> To see this request's story, choose Payment Request, and select Filter.

*Entity Payment Request, Filter → four rows; scroll so Vikram's row (the last) is in view; ring the Action pills.*
> Vikram submitted it. Anita approved it. Meera reserved it, and settled it.

## Step 6 — Backups

Under the card: Backups (server folder paths blurred).

> A backup is a full copy of your requests, payments and documents.
> The system takes one by itself every night, and keeps copies going back a year.

*Ring Create Backup.*
> You can also take one yourself, before a big change. Select Create Backup.

*Click; ring the new row (Files present · not restore-tested).*
> Ask whoever installed the app to keep a copy elsewhere too, and to test a restore now and then.

## Step 7 — Your company is ready (go-live checklist card)

Card: Company rules · People and approvers · Projects and expense heads · Budgets · Vendors ·
Recoverables and notifications (*email off for now, notices in the app*) · One request, end to end · Backups.

> Sunrise Infra is ready to go live. Check every line on this list before your own company does.
> Then send everyone the address and their first password. Your company is ready.

## Recap (closing card, "That completes the series.")

Ticks: Vikram raised the first request, with the invoice attached · Anita approved it, and Meera paid it ·
The payment landed on the Cement and steel budget · The audit log told the story, and backups are in place

> You ran one request from start to finish, and checked the budget, the audit log and the backups.
> That completes the series. Welcome to DOSA, and thank you for watching.
> The Using DOSA day to day videos, on the same Help videos page, explain each everyday task in detail.
