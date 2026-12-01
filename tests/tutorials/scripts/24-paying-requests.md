# Video 24 — Paying approved requests

Series: *Using DOSA day to day* (shown as Video 4 of 8) · Spec: `tests/tutorials/24-paying-requests.spec.ts`
Output: `output/tutorials/videos/24-paying-requests.*` · Target length: 4–6 minutes · Audience: accounts staff

**Starting state** (`companyForVideo24` in `state-24.ts`): `companyAfter(page, 8)` (the company as the setup
series left it: rules, people, projects, budgets for this month and next, vendors), then three vendor
invoices raised through the real request form, each with its invoice attached, and approved in full by the
requester's default approver:

| No. | Raised by | Charged to | Payee | Amount | Approved by |
|---|---|---|---|---|---|
| SIP-2026-27-00001 | Vikram Singh | Pune Metro Package 4 / Cement and steel | Deccan Cement and Steel Traders | ₹4,72,000 | Anita Desai |
| SIP-2026-27-00002 | Farhan Qureshi | Nashik Highway Widening / Machinery hire | Sahyadri Earthmovers | ₹3,60,000 | Rajesh Iyer |
| SIP-2026-27-00003 | Kavya Reddy | Head Office / Professional fees | Kulkarni and Associates | ₹59,000 | Rajesh Iyer |

(The request numbers carry the financial year, so they read SIP-2026-27-… in 2026-27.)

**Ending state:** 00001 paid in full by NEFT (completed); 00002 paid ₹2,00,000 by RTGS as an installment,
₹1,60,000 still approved and back in *Approved, unclaimed*; 00003 untouched. No later video depends on it.

## Facts checked (code and the running app, port 4234; re-checked 2026-12-02 on bf70101 + 0b0f370, port 21012)

- Meera (Accounts) sees **Accounts queue**, **Payments ledger** and **Variance grid** in her menu. Home has an
  *Approved and unclaimed* card. The queue page is titled **Accounts queue**; tiles *Approved, unclaimed* ·
  *Reserved by you* · *Reserved by others* · *On hold*; tabs *Approved, unclaimed* · *Urgent · verbal
  approval* · *Processing* · *On hold* · *Partial review* · *Paid*. Amounts read "remaining approved".
- **Reservation** (`accounts_queue.html`, `payment_entry.html`, `store/accounts_queue.go`): *Take for
  processing* reserves the request; the entry page shows *Reserved by you · nobody else can process this
  request* and a **Release** button. Releasing asks for a reason and the tick *I confirm no payment has been
  initiated for this request*, and puts the request back in the open queue. Whoever raised or approved a
  request cannot take it (the row says *You raised or approved it*, ruling R3-5). Colleagues see *Reserved by
  <name>*.
- **Pay screen:** *What was approved* card; **Remaining approved balance** (read-only, "A payment can never
  exceed this"); **Amount actually paid** prefilled with it, spelled out in words; banner *Matches the
  approved amount exactly* or *₹1,60,000.00 less than approved*; **Paid on** (defaults to today; a locked
  month refuses it); **Payment mode** (Choose… / NEFT / RTGS / UPI / Cheque, from the company rules);
  **Transaction / UTR reference**; *Add the bank advice*; *Processing note*. Button **Payment settled →**
  opens *Confirm the payment*, which saves nothing until **Confirm and save payment**. The sheet has a
  **Paying to** card (account name, account masked to the last four digits, IFSC). When the vendor's bank
  details changed after approval or in the last 30 days, the form and the sheet show a warning and the sheet
  asks for the tick *I confirmed the new bank details with the vendor* (`store.BankChange.NeedsConfirm`); the
  setup vendors' details never changed, so no tick appears in this video. The sheet's note: *It cannot be
  edited afterwards; an Admin or Accounts Manager can reverse it if it was wrong.* Mode and reference are
  both required; a reference of only spaces is refused (*Check the highlighted fields*).
- The running month is not locked in this company, so the Accounts queue has no lock banner and *Paid on*
  shows no lock warning.
- **Part payments:** for a payment short of the balance the sheet offers *Installment — pay the balance
  later* (Keep payable), *Fully settled* (Completed; a reason is required when short) and *Ask manager to
  accept a shortfall* (Manager review: goes to the approver, who decides whether to write off the rest).
  An installment returns the request to *approved* and clears the reservation (`RecordRequestPayment`:
  `releaseHolder`), so it reappears under *Approved, unclaimed* with the remaining amount. Saved banner:
  *Payment saved. The request is still payable for the remaining balance.*; the payment page shows *Still
  owed to the payee · remaining approved balance ₹1,60,000.00*. The requester (Farhan) gets the notice
  *SIP-…-00002: part of it was paid — ₹2,00,000.00 of ₹3,60,000.00 so far* ("the balance will be paid later
  on the same approval").
- **Payments ledger** (`/payments`): heading *Payments*, one month at a time with *N entries · active total*,
  filters Month, Status, Show, Search.
- **Budget:** the grid's actual is the sum of payments by head in the month of their **Paid on** date
  (`spendRowsSQL`, `paid_on>=? AND paid_on<?` in `store/budgets.go`). Approvals are not in it. After this
  video: Cement and steel ₹25,00,000 budget, ₹4,72,000 actual; Machinery hire ₹4,50,000 budget, ₹2,00,000
  actual.
- Voice: "UTR" never spoken (it is said as "transaction reference"); NEFT, RTGS and ₹ amounts use `voice.ts`.

---

## Title card (narrated)

Bullets: Find approved requests in your Accounts queue, and take one to pay · Record a payment in full, or in
part · See it in the Payments ledger and against the budget

> This video is for the accounts team. We follow Meera Nair, who pays the bills at Sunrise Infra.
> You will see where approved requests wait, how to take one, and how to record the payment.

## Step 1 — Your Accounts queue (on the sign-in page)

> Meera signs in with her email address and password.

*Type email and password, Login → Home. Ring the Approved and unclaimed card.*
> Her home screen lists the requests that are approved and waiting to be paid.
> To work on them, she opens the Accounts queue from the menu.

*Click Accounts queue. Ring the tiles.*
> The tiles count the work. Three requests are approved and not yet taken, worth ₹8,91,000 in all.

*Ring the Deccan row's amount.*
> Each row shows the payee, the project and head it is charged to, and the amount still to pay.

## Step 2 — Taking a request for processing

*Ring Take for processing on the Deccan row.*
> Before paying, Meera takes the request for herself, so nobody else in accounts can pay the same bill.

> She takes the steel bars for Pune Metro. Select Take for processing.

*Click → Record the payment. Ring the reserve bar.*
> The bar at the top says Reserved by you. Colleagues see the request as reserved by Meera.

*Ring Release (not clicked).*
> If she cannot finish it, she selects Release, and confirms that no payment was started at the bank.
> The request then goes back to the queue for anyone to take.

> One more rule: you cannot take a request you raised or approved yourself.

## Step 3 — Recording a payment in full

*Ring What was approved.*
> This card shows what was approved, and where it is charged.

*Scroll; ring Amount actually paid (₹4,72,000.00).*
> The amount actually paid is filled in with the remaining approved balance.
> A payment can never be more than that.

*Ring Paid on.*
> Paid on is today. If the bank paid on another day, change it here.
> This date decides which month's budget the payment counts in.

> Next, the payment mode, and the transaction reference from the bank. Both are required.

*Pick NEFT; type HDFCN26334104720; glide to Payment settled.*
> You can also attach the bank advice. Then select Payment settled.

*Click → Confirm the payment sheet, Fully settled ticked. Ring the comparison.*
> Nothing is saved yet. The amounts match, so Fully settled is chosen for her.

*Ring the Paying to card.*
> Paying to shows the vendor’s bank account, with only its last four digits.
> If those details changed recently, she must also tick that she checked them with the vendor.

> A saved payment cannot be edited. If it was wrong, an Admin or Accounts Manager must reverse it.
> So check it, then confirm.

*Confirm and save payment → payment page; ring the green banner.*
> Saved. The request is completed, and the payment gets its own number.

## Step 4 — Paying part of a request

Under the transition: the Accounts queue.

> Sometimes you pay a bill in parts.
> Sahyadri Earthmovers are approved for ₹3,60,000, and today Meera pays ₹2,00,000.

*Take for processing on Sahyadri; type 200000 in Amount actually paid; ring the warning banner.*
> The form spells out the amount, and warns that it is ₹1,60,000 less than approved.

*Pick RTGS; type ICICR52026113000418; Payment settled; ring the three choices.*
> Now she says what happens to the rest.

> Installment means the balance is still owed, and will be paid later.
> Fully settled closes the request with less paid, with a reason.
> And Ask manager to accept a shortfall sends it back to the approver, who decides whether the rest is written off.

> Sahyadri will get the rest next week, so she picks Installment.

*Tick Installment; Confirm and save payment; ring "Still owed to the payee".*
> Saved. ₹1,60,000 is still owed on the same approval.
> The request goes back to Approved, unclaimed, and the reservation ends, so anyone in accounts can pay the rest.
> Farhan, who raised it, gets a notice that part was paid, and the rest will follow.

## Step 5 — The Payments ledger

Under the transition: the Accounts queue, Sahyadri back under Approved, unclaimed with ₹1,60,000.00 remaining.
*Click Payments ledger; ring the two rows.*
> The Payments ledger lists every payment recorded: the date, the head, the amount, the payee, and the bank reference.
> It shows one month at a time, with its total at the top.

## Step 6 — How a payment counts against the budget

Under the transition: Variance grid.

> Finally, the Variance grid compares each head's budget with what was paid in the month.

*Ring Cement and steel.*
> On Cement and steel, the actual is now ₹4,72,000, Meera's first payment, out of a budget of ₹25,00,000.

*Ring Machinery hire.*
> On Machinery hire, the actual is ₹2,00,000: only what was paid.
> The ₹1,60,000 still owed counts when it is paid, in the month of its Paid on date.

> In this grid, an approval is not counted as spending. Only a recorded payment is.

## Recap (closing card)

- Found approved requests in the Accounts queue
- Took a request for processing, so nobody else can pay it
- Recorded one payment in full, and one in part as an installment
- Saw both in the Payments ledger and in the Variance grid

> Meera paid one request in full and one in part, and saw both in the ledger and against the budget.
> Next, a closer look at the variance grid and budgets.

Next card: Video 5 — The variance grid, Home and Budgets (title taken from the video 25 worktree's spec;
keep in step if it changes).
