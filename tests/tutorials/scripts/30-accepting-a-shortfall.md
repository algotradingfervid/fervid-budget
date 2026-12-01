# Video 30 — Accepting a shortfall

Series: *Using DOSA day to day* (shown as Video 10 of 16) · Spec: `tests/tutorials/30-accepting-a-shortfall.spec.ts`
Output: `output/tutorials/videos/30-accepting-a-shortfall.*` · Target length: 4–5 minutes · Audience: accounts staff and approvers

**Starting state** (`companyForVideo30` in `state-30.ts`): `companyAfter(page, 8)`, then two vendor invoices raised
by Vikram Singh through the real request form (invoice attached) and approved in full by Anita Desai, his approver:

| No. | Charged to | Payee | Approved | Off camera |
|---|---|---|---|---|
| SIP-2026-27-00001 | Pune Metro Package 4 / Equipment hire | Sahyadri Earthmovers | ₹1,80,000 | Meera pays ₹1,50,000 by RTGS and picks *Ask manager to accept a shortfall*, reason "The log book shows the crane stood idle for two days. Holding back ₹30,000 for those two days." |
| SIP-2026-27-00002 | Pune Metro Package 4 / Cement and steel | Deccan Cement and Steel Traders | ₹3,20,000 | approved, unpaid (paid short on camera) |

The recording window starts signed out; Step 1's transition signs Meera in off screen.

Typed on camera: the cement reason "40 of 800 bags never came. Deccan sent a credit note for ₹16,000." and Anita's note "The idle days were our power failure. Please pay ₹30,000 this week." (`state-30.ts`).

**Ending state:** 00002 *Completed — partly paid* (₹3,04,000 paid, ₹16,000 written off, accepted by Anita); 00001 back to
*Approved — awaiting payment* with ₹30,000 payable. No later video depends on it.

## Facts checked (code and the running app, port 4240)

- Pay sheet (`payment_entry.html`): for a payment short of the balance, *Choose what happens to the remaining balance.*
  with *Installment — pay the balance later* (Keep payable), *Fully settled* (Completed; reason required when short)
  and *Ask manager to accept a shortfall* — "Pause further payment while the approver decides whether to write off
  the remaining balance." (Manager review). Field *Reason for any deduction or shortfall* (required for the last two).
- Saved: *Payment saved. The request is with the manager.*; pill *Partial — manager review*, *Waiting on Anita Desai*;
  *Still owed to the payee · awaiting manager decision ₹16,000.00*. The request leaves Meera's *Approved, unclaimed*
  tab and sits under *Partial review*.
- Who decides: only the request's approver (`ManagerID`) holding `approval:accept_partial` (store `AcceptPartial`,
  `ContinuePartial`, `RaiseConcern`), never whoever paid it (R4-1). Anita (Manager) is Vikram's approver.
- Anita's Home: tile and card *Partial payments to review*, link *Open the partial reviews →* to
  `/approvals?bucket=partial-review` (heading *Waiting on you*, tab *Partial review 2*). Notifications read "… was
  partly paid — your review is needed" (in-app; no email is set up).
- Request page shows *Decide the partial payment* → `/requests/{id}/partial-review`: Approved / Total paid to date /
  Still owed to the payee; banner *Meera Nair marked this a genuine partial payment* with her reason; *The payment that
  was recorded · Cannot be edited*; *History and conversation*; *Reply to Accounts*. Action bar: *Choose a writeoff
  only when the balance is no longer owed.* · *Raise a concern* · *Accept and close*; form *Pay the remaining balance
  later* — "Keep ₹… payable on this approval. No new request is needed." — *Payment plan or reason* (required),
  button *Keep balance payable*.
- *Accept and close* sheet: *Accept ₹3,04,000.00 and close?*, "₹16,000.00 will never be paid against this request",
  rows Approved / Total paid and accepted / Written off from this request; closes as *Completed — partly paid*; Note
  optional. Afterwards the request shows *Balance written off · shortfall accepted by Anita Desai ₹16,000.00*,
  *Nothing pending*.
- *Keep balance payable* → request *Approved — awaiting payment*, *Waiting on Accounts*, *Still owed to the payee ·
  remaining approved balance ₹30,000.00*; Meera's queue: *Approved, unclaimed 1 · ₹30,000.00*, row "remaining approved".
- *Raise a concern* (sheet *What is wrong*, required): request stays in review as *Partial — under discussion*;
  the accountant answers in the conversation and the review returns to the approver. Nothing is reversed.
- Grid (Pune Metro, this month): Cement and steel actual ₹3,04,000.00; Equipment hire ₹1,50,000.00. Only payments
  count (`spendRowsSQL`); the written-off amount never does.
- Voice: "UTR", "OPC" and request numbers are never spoken.

---

## Title card (narrated)

Bullets: Pay less than approved, and ask the approver to accept it · Accept the shortfall, or keep the balance payable ·
See the result on the request and in the Variance grid

> Sometimes Accounts pays less than was approved. The vendor gave a discount, or part of the goods never came.
> This video shows what Accounts chooses then, and how the approver accepts the shortfall, or says the rest is still owed.

## Step 1 — Paying less than approved

Under the card: signed in as Meera, Accounts queue. *Ring the Deccan row.*
> Meera Nair in accounts has opened her Accounts queue.

> Deccan Cement were approved ₹3,20,000 for 800 bags of cement.
> Only 760 bags came, and Deccan sent a credit note for ₹16,000.

*Take for processing; type 304000; ring the warning.*
> Meera takes the request and types what she actually paid, ₹3,04,000.
> The form warns that it is ₹16,000 less than approved.

*Pick NEFT, type the reference, Payment settled; ring the three choices.*
> She selects Payment settled. Now she must say what happens to the ₹16,000.
> Installment keeps the balance payable, to be paid later, and tells the requester what has been paid.
> Fully settled closes the request at once, when the difference is already agreed. The history records what was written off, and why.
> Ask manager to accept a shortfall puts the decision with the person who approved the request.

> The bags will never come, so the approver should agree that the ₹16,000 is not owed.
> Meera asks Anita, and gives the reason.

*Tick Ask manager to accept a shortfall, type the reason, glide to Confirm and save payment.*
> The reason is shown to the approver, so make it clear. Then confirm.

*Confirm; ring the Partial — manager review pill.*
> Saved. The request is now Partial, manager review, waiting on Anita Desai.
> Nothing more can be paid on it until she decides.

## Step 2 — What the approver sees

Under the card: signed in as Anita, Home. *Ring the Partial payments to review card.*
> Anita Desai approves Pune Metro's requests. Her home screen has a card: Partial payments to review.
> There are two. One is a crane hire Meera paid short earlier today.

*Open the partial reviews; ring the cement row.*
> She opens the partial reviews. The cement order is the one Meera just sent.

*Open it; ring Decide the partial payment.*
> On the request, she selects Decide the partial payment.

*Click; ring the comparison.*
> The page shows what was approved, what was paid, and what is still owed.

*Ring Meera's reason.*
> Below it, Meera's reason, in her own words. The payment itself cannot be changed here.

## Step 3 — Accepting the shortfall

*Scroll down; ring the action bar.*
> Anita has three answers.
> Accept and close writes off the rest.
> Raise a concern asks Accounts a question first. Meera answers in the conversation, and the request stays open meanwhile.

*Ring Pay the remaining balance later.*
> And Keep balance payable, below, says the rest is still owed.

> The bags never came, so she selects Accept and close.

*Click; ring the sheet's comparison.*
> The sheet spells it out. ₹16,000 will never be paid against this request.
> A note is optional.

*Accept and close; ring the status.*
> The request is now Completed, partly paid.

*Ring Balance written off · shortfall accepted by Anita Desai.*
> The ₹16,000 is shown as written off, with Anita's name, for anyone who reads it later.

## Step 4 — When the rest is still owed

Under the card: Waiting on you, Partial review tab.
> Now the crane hire. Meera paid ₹1,50,000 of ₹1,80,000, and held back ₹30,000 for two idle days.

*Open it; Decide the partial payment; ring the reason.*
> But the crane stood idle because the site's power failed.
> That was not Sahyadri's fault, so the ₹30,000 is still owed.

*Scroll to Pay the remaining balance later; ring it.*
> So Anita does not accept the shortfall.
> Under Pay the remaining balance later, she writes why, and when to pay.

*Type the note; Keep balance payable; ring the status.*
> The request is approved again, waiting on Accounts.

*Ring Still owed to the payee.*
> ₹30,000 is still to pay, on the same approval. No new request is needed.

## Step 5 — Back with Accounts, and on the budget

Under the card: signed in as Meera, Accounts queue. *Ring the Sahyadri row (₹30,000.00 remaining approved).*
> Back in Meera's Accounts queue, the crane hire is waiting again, for the remaining ₹30,000.

*Click Variance grid; ring Cement and steel.*
> On the Variance grid, Cement and steel shows ₹3,04,000: only what was paid.
> A written-off amount never counts as spending.

*Ring Equipment hire.*
> Equipment hire shows ₹1,50,000 for now. The ₹30,000 counts when Meera pays it.

## Recap (closing card)

- Paid less than approved, and asked the approver to accept the shortfall
- Accepted a shortfall, so the request closed as Completed, partly paid
- Kept a balance payable when the rest was still owed
- Saw that only what is paid counts on the Variance grid

> In this video, Meera paid two bills short. Anita accepted one shortfall, and kept the other balance payable.
> The Variance grid counted only what was paid. Next, how to correct a payment.

Next card: Video 11 — Correcting a payment.
