# Video 27 — Recoverables: advances and deposits that come back

Series: *Using DOSA day to day* (shown as video 7 of 8) · Spec: `tests/tutorials/27-recoverables.spec.ts`
Output: `output/tutorials/videos/27-recoverables.*` · Port 4237 · Target length: about 5½ minutes (take 1, with fuller narration, ran 7:08 and was cut)

**Starting state** (`companyFor27` in `state-27.ts`, values in `story-27.ts`): `companyAfter(page, 8)` (the
company after the setup series; there is no `afterVideo8`, so video 8's cement request does not exist), then, through
the real screens, four recoverables raised by their people, approved in full by their default approvers and paid
(NEFT, fully settled) by Meera Nair today:

| # | Raised by | Type / category | Project | Paid to | Amount | Expected return |
|---|---|---|---|---|---|---|
| 1 | Farhan Qureshi | Deposit or guarantee / EMD | Nashik Highway Widening | Executive Engineer, PWD Nashik Division | ₹1,50,000 | 12 days ago (backdated) |
| 2 | Farhan Qureshi | Employee advance | Nashik Highway Widening | Farhan Qureshi | ₹40,000 | in 20 days |
| 3 | Anita Desai | Deposit or guarantee / Site rental deposit (video 7's category) | Pune Metro Package 4 | Shinde Agro Farms | ₹60,000 | 5 days ago (backdated) |
| 4 | Kavya Reddy | Deposit or guarantee / Security deposit | Head Office | Lakshmi Commercial Estates (also the counterparty) | ₹2,50,000 | in 330 days |

The form refuses a past expected return date, so #1 and #3 are raised 20 days ahead and then backdated with
`sqlite3` on the port's database, as the repo CLAUDE.md says (`backdateExpectedReturn`). Meera then records ₹55,000
**Money returned** on #3 (dated today: a recovery may not be dated before the payment).

**Ending state:** #1 reconciled (₹1,50,000 Money returned, by Meera); #2 ₹7,400 outstanding after ₹32,600 Expense
reconciled (Meera); #3 reconciled (₹5,000 Balance adjustment, by Suresh); #4 untouched; Vikram's ₹15,000 employee
advance submitted, awaiting Anita.

## Facts checked in the running app (port 4237, 2026-11-30)

- **Who works the screen.** Recoverables (menu, under Requests) needs `recoverable_report:view`; recording needs
  `payment:create` too. Accounts (Meera) and Accounts Manager (Suresh) have both. The requester can never record a
  recovery on their own request. **Balance adjustment** is refused to anyone who recorded, reserved or checked a payment
  on the request (ruling R5-1): for Meera the option reads "Balance adjustment (someone who did not handle this payment
  records it)" and is disabled; Suresh, who never handled the money, can record it.
- **New request** types: **Employee advance** ("Paid to you · usually recoverable") and **Deposit or guarantee**
  ("Paid to the counterparty · always recoverable"). The Employee advance form opens with **Refundable or recoverable**
  already chosen (the other choice is Budget expense); the category is fixed to Employee advance. Every recoverable asks
  for **Expected return date** and **Repayment or refund terms**; the advance asks **What the money is for**. With the
  company's rules a **Supporting document** (or a reason) is required.
- **Recoverable payments** (page title; menu "Recoverables"): banner "Kept out of budget actuals on purpose — A deposit
  is not an expense. These payments never appear in the variance grid or in project spend…"; tiles **Outstanding**
  (₹4.45 L, 4 recoverables), **Past expected return** (2 overdue), **Due in 30 days**, **Paid out this month**; tables
  **By category** (Overdue column in red) and **By counterparty**.
- **All recoverables** list: filters Search, Category, **Ageing** (All, Outstanding, Overdue, Due in 30 days, Due
  later, Not yet paid, Reconciled), **Apply**. Columns include Expected back and **Ageing** ("20 days to go", "12 days
  overdue"); the table is wider than the window and scrolls sideways. Clicking a tile opens the list with that filter.
  A request still awaiting approval is not counted (it has no payout).
- **Detail page:** Payout and Recovery pills; overdue banner **Past its expected return date**; **Recoverable details**
  with "Not in budget actuals"; **Recovery history** with the hint "…Expense reconciliations and adjustments record an
  approved accounting entry; they do not automatically charge a budget head…"; **Record recovery** form: **Recovery
  type** (Money returned, Expense reconciled, Balance adjustment), **Amount received or reconciled (₹)**, **Recovery
  date** (today by default), **Bank / accounting reference**, **Evidence and explanation** ("For an adjustment, include
  who authorised it and why."), button **Record recovery** with a browser confirm. Saved notice: "Recovery recorded.
  The outstanding balance and dated history have been updated." A nil balance shows Recovery **Reconciled**.
- **Budget:** `spendRowsSQL` leaves out every payment on a recoverable request; recovery entries never touch payments
  or budgets. The Variance grid's **Actual** stays ₹0.00 after ₹5,00,000 of recoverables are paid.
- **Re-checked 2026-12-02 (round 2, port 21103, main a41cf56):** payment modes are the company list (NEFT used);
  payment and recovery references are real values (the app now refuses "N/A", "-", "0000" on payments and a blank
  recovery reference); ageing reads "12 days overdue" / "20 days to go" (singular "1 day overdue" exists, not shown);
  the stale-save check applies to admin category rows only, which this video does not edit; the menu now shows
  "Change password", "Accounts queue" and a Notifications count, none narrated. No narration line changed.
- Spoken words: "PWD" is not in the voice's word list, so the narration says "the public works department".

---

## Title card (narrated)

Bullets: Raise an advance that comes back · Find what is overdue and what is due soon · Record money returned, bills,
and adjustments

> Welcome back to Using DOSA day to day.
> In this video, you follow money that Sunrise Infra pays out and expects back.

## Step 1 — Money that comes back

Card "Recoverables — Money paid out that comes back": Employee advances · Deposits · Tender money · Not budget spend.

> Some money the company pays out comes back. DOSA calls it a recoverable.
*Light 1.* > An employee advance comes back as bills, or as cash.
*Light 2.* > A deposit comes back when the lease ends.
*Light 3.* > An EMD for a tender comes back when the tender is decided.
*Light 4.* > None of it is budget spend.

## Step 2 — Raising an advance, as Vikram Singh

Under the card: signed in as Vikram, on New request.

*Ring the Employee advance and Deposit or guarantee cards.*
> Two request types can come back: Employee advance, and Deposit or guarantee.
> Vikram needs money for a site inspection in Nashik, so he picks Employee advance.
*Click Employee advance; fill the short title; ring Refundable or recoverable (already chosen).*
> Refundable or recoverable is already chosen, which keeps it out of the budget.
*Fill the expected return date (14 days ahead) and the terms; ring both.*
> He adds when the money comes back, and on what terms.
*Fill ₹15,000, What the money is for and Purpose; attach the inspection notice; click Submit request; ring the new request's header.*
> Then the amount, the purpose and a document, and Submit request. Once it is approved and paid, it shows on the Recoverables screen.

## Step 3 — The Recoverables screen, as Meera Nair

Under the card: signed in as Meera, Home.

> Meera, in accounts, opens Recoverables in the menu.
*Click Recoverables; ring the "Kept out of budget actuals on purpose" banner.*
> The note at the top says it plainly: these payments never appear in the variance grid.
*Ring Outstanding (₹4.45 L, 4 recoverables).*
> Outstanding is everything paid out and not yet back: ₹4,45,000.
*Ring Past expected return and Due in 30 days.*
> Past expected return is what is late. Due in 30 days is what should come back soon.
*Ring the By category table.*
> Below, the same money by category. Overdue amounts are in red.

## Step 4 — What is due, and what is overdue

*Click Due in 30 days; one row; scroll the table to Expected back and Ageing; ring them.*
> Due in 30 days shows Farhan's advance. Ageing counts the days to go.
*Scroll back; Ageing → Overdue; Apply; two rows; scroll to Ageing; ring it.*
> Now Overdue, and Apply. Two items are late.
*Scroll back; open the EMD; ring the "Past its expected return date" banner.*
> This EMD is late, so its page shows a warning. The tender is decided, and the money is back in the bank.

## Step 5 — Money returned in full

> Under Record recovery, Meera chooses Money returned, the full amount, the bank reference, and a note.
*Money returned; 150000; reference and note; Record recovery; accept the confirm; ring the new history entry.*
> After Record recovery and a confirm, the entry is saved for good, with her name and the date.
*Scroll to the top; ring the header (₹0.00, Recovery: Reconciled).*
> The balance is now nil, and the recovery is Reconciled.

## Step 6 — An advance settled in part, with bills

Under the card: Farhan's advance (opened from the Outstanding list).

*Ring the header (₹40,000.00).*
> Farhan brings hotel bills for ₹32,600 against his ₹40,000 advance. Bills are not cash, so Meera chooses Expense reconciled.
*Expense reconciled; 32600; reference and note; Record recovery; confirm; ring the entry (header now ₹7,400.00).*
> ₹7,400 stays outstanding until Farhan pays it back. And reconciling bills does not charge a budget head by itself.

## Step 7 — Writing off what will not come back, as Suresh Menon

Under the card: signed in as Suresh; the site rental deposit (opened from the Overdue list), scrolled to Recovery history.

*Ring Meera's earlier ₹55,000 Money returned entry.*
> The landowner returned ₹55,000 of this ₹60,000 deposit, and kept ₹5,000 for crop damage.
> Meera paid this deposit, so someone else must write off the rest: Suresh, the finance controller.
*Balance adjustment; 5000; Journal JV-2611; note naming Rajesh Iyer; ring the note.*
> He chooses Balance adjustment, and the note says who authorised it.
*Record recovery; confirm; ring the history list.*
> ₹55,000 returned, ₹5,000 written off. The deposit is reconciled.

## Step 8 — Recoverables and your budget

Under the card: Variance grid (this month).

*Ring the Actual tile (₹0.00).*
> On the Variance grid, actual spend is still nil, though ₹5,00,000 went out as recoverables.
> And when the money comes back, the budget does not change either.
*Click Recoverables; ring the tiles (0 overdue).*
> Back on Recoverables, nothing is overdue now.

## Recap (closing card, narrated)

Ticks: Raised an employee advance that comes back · Found what is due soon and what is overdue · Recorded a full
refund, and bills against an advance · Wrote off a small balance, with someone else's sign-off ·
Next: video 28, Notifications, search and history.

> You raised an advance, found what was late, and recorded a refund, bills and a write-off.
> Next: notifications, search and history. Thank you for watching.
