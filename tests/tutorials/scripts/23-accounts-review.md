# Video 23 — Accounts review: checking requests before payment

Series: *Using DOSA day to day* (shown as Video 3 of 8) · Spec: `tests/tutorials/23-accounts-review.spec.ts`
Output: `output/tutorials/videos/23-accounts-review.*` · Target length: 4–5 minutes
For: the accounts manager (here Suresh Menon, Finance Controller, role *Accounts Manager*).

**Starting state** (off camera): `companyAfter(page, 8)` (Sunrise Infra as the setup series left it),
then `reviewQueueFor23` in `state-23.ts`, values in `story-23.ts`:
- Priya turns on **Accounts review before payment** (Configuration) and sets Rajesh Iyer as Suresh's
  default approver (story.ts gives Suresh none, and approver choice is off, so he needs one to raise a
  statutory request).
- Three vendor invoices are raised by their requesters, each with a PDF bill, and approved in full by
  their default approvers: Farhan's excavator hire (Sahyadri, ₹1,20,000, Rajesh), Vikram's TMT steel
  (Deccan, ₹3,40,000, Anita), Kavya's internal audit fees (Kulkarni, ₹90,000, Rajesh).
- Suresh raises last month's TDS (statutory, ₹48,500, due the 7th of this month, a PDF working);
  Rajesh approves it.
- All four wait in Accounts review (₹5,98,500).

**Ending state:** steel approved for payment with TDS ₹340 and assigned to Meera with a note;
excavator sent back to Rajesh (Awaiting approval); TDS approved with no deductions and assigned to
Meera; Kavya's audit fees still waiting. No later video depends on it.

Facts checked in the code and the running app (port 4233):
- A manager's approval goes to `accounts_review` instead of `approved` only while the setting
  `accounts_review_enabled` is on (`store/request_transitions.go` ApproveRequest: "Now waiting for
  Accounts review."). The Configuration label is *Accounts review before payment*; it can only be
  turned on once someone other than an admin holds the Accounts Manager role.
- Also into review: a partly-paid request whose balance is kept payable, and a request an assignee
  releases. Urgent requests on a verbal approval are reviewed here too and sort first (tile
  *Urgent · verbal*, "shown first").
- Menu item **Accounts review** with a count; home tile **Waiting for Accounts review**.
- List page: eyebrow *Accounts Manager*, heading *Accounts review*, tiles *Waiting review* (count and
  total), *Urgent · verbal*, *Oldest*, *Assigned, not paid*; columns *Request*, *Payee · charge to*,
  *Amount*, *Approver · waited*, *Action* (button **Review**). A statutory row carries the pill
  *Statutory · TDS* and *Outside the budget*.
- Review page: **Check before you approve** with *Approved* (amount, approver, date, requested),
  *Payee* (with "Bank details on file · TDS 194Q at 0.1% on file": Accounts Managers see vendor bank
  details, view only), *Invoice* (number, date, "1 file
  attached"), *Charge to* (with "₹… left in <month>"), and the duplicate check "No other request with
  this vendor and invoice number."
- **Deductions**: *No deductions — transfer the full amount* / *Deduct from this payment*; one TDS line
  pre-filled from the vendor master ("Suggested from the vendor master: 194Q at 0.1% of ₹3,40,000.00.
  Change it if this invoice is different."), *＋ Add a deduction*. Net block: *Approved (gross)*
  ₹3,40,000.00, *TDS 194Q at 0.1%* − ₹340.00, *Net to transfer* ₹3,39,660.00; "The request completes at
  ₹3,40,000.00. The budget counts ₹3,40,000.00." An amount that is not its rate of the gross shows a
  warning under its line ("At 0.1% of … this would be …. Check the amount or the rate; it is saved as
  typed."): a warning only, never a refusal (`rateMismatch`, fervid-app.js).
- **Assign to** picker ("open = requests they hold now"): Meera Nair, Priya Sharma, You. Picking Meera
  turns the note label into *Note to Meera* and the button into **Approve & assign to Meera**. After
  saving: "… is approved for payment and assigned to Meera Nair." It shows in Meera's Accounts queue
  tab *Assigned to me* with the net and the note.
- **Send back** opens *Send back to Rajesh Iyer?*, field *What needs fixing* (at least 10 characters),
  "It goes back to Awaiting approval with Rajesh Iyer, and Farhan Qureshi is told." After: "… went back
  to Rajesh Iyer for approval." The notice event *Sent back from Accounts review* goes to the approver
  and the requester (both on by default; the approver's switch cannot be turned off). The Accounts Manager cannot reject: management owns the decision to pay.
- Statutory: raised by the Accounts Manager (or an admin) and approved by management; it then goes
  through review like any request. *No deductions* is pre-chosen. An Accounts Manager's own statutory
  request is reviewed by another Accounts Manager when one exists (the row then shows View and "You
  raised it · <name> reviews it"). Suresh is the only Accounts Manager in the story, so the page lets
  him review it and shows the hint "You raised this statutory request. No other Accounts Manager can
  review it, so you may; its history will say it was raised and reviewed by the same person." The
  person who raised it is still left out of *Assign to* ("You" disappears).
- Request numbers are never in a caption (voice.ts reads only a 4-digit year segment). Month names are
  never said: the TDS period and "left in <month>" follow the recording date.

---

## Title card (narrated)

Bullets: See what waits for your review, and why · Check a request, set its deductions and assign it ·
Send a request back, and handle a statutory payment

> Welcome to Using DOSA day to day.
> This video is for the accounts manager: the person who checks every approved request before any money goes to the bank.
> You will review requests, approve them for payment, send one back, and handle a statutory payment.

## Step 1 — Where Accounts review fits

Under the transition: a three-step card (Approve · Accounts review · Pay).

> When Accounts review before payment is switched on in Configuration, every approved request comes to you before it reaches the accounts team.

*Light 1.*
> First, a manager approves the request, as usual.

*Light 2.*
> Then it waits in Accounts review. You check it, decide what to deduct, such as TDS, and choose who will pay it.

*Light 3.*
> Finally, that colleague transfers the money, and records the payment.

## Step 2 — Your review list

Under the transition: the sign-in page.

> Sign in as yourself. Here, that is Suresh Menon, the finance controller.

*Type Suresh's email and password, click Login → Home. Ring the tile.*
> On your home screen, the Waiting for Accounts review tile counts what is waiting for you.

> To see the list, select Accounts review in the menu.

*Click the menu item. Ring the tiles.*
> The tiles at the top show four requests waiting, worth ₹5,98,500 in all.

*Ring the table.*
> Each row shows the request, the payee, the amount, and who approved it.

## Step 3 — Checking a request

> Let us start with Vikram's request for steel bars. Select Review.

*Click Review on the steel row. Ring Approved.*
> First, who approved it, and for how much: Anita Desai, for the full ₹3,40,000.

*Ring Payee.*
> Whom you are paying, with their bank details and TDS rate on file.

*Ring Invoice.*
> The invoice number and date, and the bill attached. Open it, and compare it with the request.

*Ring Charge to.*
> Where it is charged, and how much budget that head has left this month.

*Ring the duplicate check.*
> And DOSA has already checked that no other request uses the same vendor and invoice number.

## Step 4 — Deductions, and approving for payment

*Ring the deduction line and its hint.*
> Next, the deductions. Deccan's record says TDS under section 194Q at 0.1%, so DOSA has filled in one TDS line of ₹340.
> If this invoice is different, change the line, or select Add a deduction. If nothing should be cut, choose No deductions.
> If an amount does not match its rate, DOSA warns you, but still saves what you typed.

*Ring the net block.*
> On the right, the net to transfer is ₹3,39,660. That is what goes to the bank.
> The request still completes at the full ₹3,40,000, and the budget counts the full amount.

*Ring the picker.*
> Now choose who will pay it. Each name shows how many requests that person already holds.

*Click Meera Nair.*
> Pick Meera Nair, and add a short note for her if you like.

*Type the note.*
> Then select Approve & assign to Meera.

*Click. Ring the green message.*
> Done. It is now in Meera's Assigned to me tab, with the net amount and your note.

## Step 5 — Sending a request back

> Next, Farhan's request for excavator hire.

*Click Review on the excavator row.*
> Suppose the bill attached comes to ₹1,12,000, but the request asks for ₹1,20,000.
> Only management can change what was approved, so you send it back. Select Send back.

*Click Send back; ring the window.*
> Write what needs fixing, in plain words. The approver and the requester will both read it.

*Type the comment.*
> It goes back to Rajesh for approval. Select Send back.

*Click Send back. Ring the message.*
> When Rajesh approves it again, it comes back to you.

## Step 6 — Statutory payments

*Ring the statutory row.*
> Statutory payments, such as TDS or GST, come here too. You raise them, and management approves them.
> This one is last month's TDS. It is marked Statutory, and it sits outside the budget.

*Click Review.*
> Check it the same way. Nothing is cut from a tax payment, so No deductions is already chosen, and the net is the full ₹48,500.

*Ring the hint above the buttons.*
> You raised this one, so normally another accounts manager reviews it.
> Suresh is the only one here, so DOSA lets you, and the history notes it.

*Ring the picker.*
> And you are not in the list of payers, so somebody else pays it.

*Click Meera Nair, then Approve & assign to Meera.*
> Choose Meera, and approve it.

*Ring the list.*
> Only Kavya's audit fees are left, ready for your next review.

## Recap (closing card, narrated)

Ticks: Opened your review list from the menu · Checked the approval, payee, invoice, budget and
duplicates · Kept the suggested TDS and saw the net to transfer · Approved and assigned a request to
Meera · Sent one back with a clear reason · Approved a statutory payment for someone else to pay

Next: Video 4 — Paying approved requests

> In this video, you checked, approved and assigned requests, sent one back, and handled a statutory payment.
> Next, we see how the accounts team pays approved requests. See you there.

Typed on camera: the note "Pay by NEFT before Friday." and the send-back comment "The invoice says ₹1,12,000, not ₹1,20,000. Please check with Sahyadri." (story-23.ts).
Round 1: first take 387.7 s, trimmed second take 348 s. Round 2 (2026-12-02) adds bank details, the rate-mismatch warning and the own-statutory-review hint.
