# Video 31 — Correcting a payment

Series: *Using DOSA day to day* (shown as Video 11 of 16) · Spec: `tests/tutorials/31-correcting-a-payment.spec.ts`
Output: `output/tutorials/videos/31-correcting-a-payment.*` · Target length: 4–5 minutes · Audience: accounts staff

**Starting state** (`companyForVideo31` in `state-31.ts`): `companyAfter(page, 8)`, then three vendor invoices
raised through the real request form (invoice attached) and approved in full by the requester's default approver:

| No. | Raised by | Charged to | Payee | Amount |
|---|---|---|---|---|
| SIP-2026-27-00001 | Vikram Singh | Pune Metro Package 4 / Cement and steel | Deccan Cement and Steel Traders | ₹4,72,000 |
| SIP-2026-27-00002 | Farhan Qureshi | Nashik Highway Widening / Machinery hire | Sahyadri Earthmovers | ₹3,60,000 |
| SIP-2026-27-00003 | Kavya Reddy | Head Office / Professional fees | Kulkarni and Associates | ₹59,000 |

Then, through the real queue and pay screen, Meera pays in full, today:
- 00001 by NEFT with **the deliberate mistake**: reference `HDFCN26334104270` (bank's: `HDFCN26334104720`). PAY-1.
- 00002 by RTGS, reference `HDFCR52026120211804`. PAY-2 (the bank later rejects this transfer).
Meera then marks all her notifications read, so on camera only the reversal notice is new.

**Ending state:** PAY-1 corrected by Suresh (reference `HDFCN26334104720`, reason in the trail); PAY-2 reversed by
Suresh; PAY-3 paid by Meera on 00002 by RTGS (`HDFCR52026120212617`), completed; 00003 untouched. No later video depends on it.

## Facts checked (code and the running app, port 21107, 2026-12-02)

- **Who may correct or reverse**: `POST /payments/{id}/correct` and `/reverse` both need `payment:reverse`
  (`routes.go`), held by Admin and Accounts Manager. Both refuse the requester, anyone who ever approved, and anyone
  who handled the money: recorded, reserved or checked a payment on it (`linkedPaymentChangeTx`,
  `store/payment_reverse.go`). The page draws the card *Put this payment right* only for those allowed
  (`mayReversePayment`); Meera (payer, Accounts role) does not see it.
- **Payment page hint** (everyone): *This payment was recorded against SIP-… Its amount, date and payee are fixed: to
  change them, an Admin or Accounts Manager reverses it and Accounts pays the request again. They can also correct
  its reference, mode or remarks.*
- **Correct**: *Correct the reference, mode or remarks* (details), prefilled with the saved values; fields
  *Transaction / UTR reference*, *Payment mode*, *Processing note*, *Reason for the correction* (required);
  **Save correction**. Placeholders refused (`checkPlaceholderReference`: N/A, NA, nil, none, -, 0000, TBD…; shown
  as *"N/A" is not a transaction reference. Enter the UTR, cheque number or other reference the bank gave.*). Banner
  *Payment details corrected.* Trail: *Suresh Menon corrected the payment* and *…corrected a payment — Corrected
  PAY-1's reference. Reason: …*. Admin Audit log: *Payment corrected* and *Reference number: old → new*.
- **Locked month**: forms not drawn; hint *…can be neither corrected nor reversed until the month is unlocked.*
  (`payments.html`). Narrated on the rules card only.
- **Reverse**: *Reverse payment* (details) hint: *Use this when the amount, date or payee was wrong, or the money
  did not go out. The payment stays in the history, stops counting in every total, and SIP-2026-27-00002 goes back to
  the queue as approved for Accounts to pay again. … The requester, the approver, Meera Nair and whoever holds the
  request are told. You cannot then pay it yourself. This is not a refund.* Browser confirm *Reverse PAY-2 for
  ₹3,60,000.00? …*. Banner *Payment reversed. SIP-2026-27-00002 is approved and back in the queue to be paid again.*
  plus *This payment was reversed on 2 December 2026 — Reason: …*. Accounts review is off in Sunrise, so the
  request goes to Approved. A written-off balance (`completed_partial`) goes back to the approver in partial review.
- **Reverser can't pay again**: Suresh still sees *Take for processing* in the queue; selecting it is refused with
  the banner *You reversed a payment on this request, so someone else must pay it again.* (`ErrPayAfterReversing`).
- **Notices** (`fireReversal`): requester and approver get *…was reversed and will be paid again*; the payer and the
  holder get *SIP-2026-27-00002: a payment of ₹3,60,000.00 was reversed*; the reverser gets nothing. Checked for
  Farhan, Rajesh and Meera.
- **Re-payment by Meera** is allowed (only the reverser is refused). Ledger then shows PAY-2 *Reversed by Suresh
  Menon · paid by Meera Nair* and PAY-3 *Active*.
- **Ledger** lists Active payments by default; Status *All* (then **Filter**) shows the reversed row too.
- Voice: references never spoken; NEFT, RTGS and ₹ amounts use `voice.ts`; "N/A" is not spoken (said as "nil, or a
  row of zeros").

---

## Title card (narrated)

Bullets: Correcting a wrong bank reference, with a reason · Reversing a payment the bank rejected · Paying the request again

> This video is for the accounts team. Sometimes a saved payment turns out to be wrong.
> You will see how a wrong bank reference is corrected, how a payment the bank rejected is reversed, and how the request is paid again.

## Scene 1 — Spotting the mistake (Meera, sign-in page)

> Meera Nair signs in with her email address and password.

*Sign in; Payments ledger; ring the Deccan row's reference.*
> This morning she paid Deccan Cement ₹4,72,000 for steel bars.
> Checking the bank statement, she sees that two digits of the bank reference are the wrong way round.

*View → payment page (no Put this payment right card); ring the hint.*
> A saved payment is read-only, even for the person who saved it.
> The note says what can be done. An Admin or Accounts Manager can correct its reference, mode or remarks.
> A wrong amount, date or payee is different: they reverse the payment, and Accounts pays the request again.

> Meera recorded this payment, so she cannot correct it herself. She asks Suresh Menon, the finance controller.

## Scene 2 — Correcting the reference (Suresh; under the card: sign in, Payments ledger)

*View the Deccan payment; ring Put this payment right.*
> Suresh is an Accounts Manager, and had no hand in this request. On the same payment, he sees a card Meera did not: Put this payment right.

*Open Correct the reference, mode or remarks; ring the form.*
> He opens Correct the reference, mode or remarks. The form starts with what Meera saved.

*Type HDFCN26334104720; type the reason.*
> He types the reference from the bank statement, and a reason. The reason is required.
> Stand-ins such as nil, or a row of zeros, are refused. It must be the reference the bank gave.

*Save correction; ring the Reference.*
> Saved. The payment now shows the right reference.

*Scroll to the trail; ring the two correction lines.*
> The trail below says who corrected it, when, and why.
> The administrator's Audit log keeps the old reference and the new one, side by side.

## Scene 3 — Reversing a payment (under the card: Payments ledger)

*Ring the Sahyadri row.*
> Next, a message from the bank. The RTGS transfer of ₹3,60,000 to Sahyadri Earthmovers was rejected.
> The money never went out, but DOSA shows the bill as paid.

*View; open Reverse payment; ring its hint.*
> Suresh opens Reverse payment. It says what will happen.
> The payment stays in the history, but stops counting in every total. The request will be approved, and back with Accounts to be paid again.
> The requester, the approver and Meera are told. And Suresh cannot pay it himself.

*Type the reason; Reverse payment; accept the confirm; ring the two banners.*
> He writes the reason, selects Reverse payment, and confirms.
> The payment is marked reversed, with his reason. The request is approved, and back with Accounts to be paid again.

*Accounts queue; Take for processing on Sahyadri; ring the refusal.*
> Could Suresh pay it again himself? He tries, and DOSA refuses.

## Scene 4 — Who can put a payment right (list card)

> Only an Admin or an Accounts Manager can correct or reverse a payment, and always with a reason.
> Never on a request they raised or approved, or a payment they recorded.
> If the payment's month is locked, the choices are hidden until the month is unlocked.
> And if the request's balance had been written off, a reversal sends it back to the approver, to decide again.

## Scene 5 — Paying it again (Meera; under the card: sign in)

*Notifications (1); ring the reversal notice.*
> Back with Meera. Her notifications tell her the Sahyadri payment was reversed.
> The notice says where the request went: approved, and back with Accounts.

*Accounts queue; ring the Sahyadri row.*
> It is in her Accounts queue, approved, for the full ₹3,60,000.

*Take for processing; RTGS; type HDFCR52026120212617; Payment settled; ring the comparison.*
> The bank has now sent the money. She records the new RTGS reference, and checks the confirm sheet.

*Confirm and save payment; ring the green banner.*
> Saved. The request is completed again.

*Payments ledger; Status All; Filter; ring both Sahyadri rows.*
> In the Payments ledger, she sets Status to All. The reversed payment stays, marked Reversed by Suresh, and the new payment is beside it.

## Recap (closing card)

- A wrong reference, mode or remarks: an Admin or Accounts Manager corrects it, with a reason
- A wrong amount, date or payee, or money not sent: reverse it, then Accounts pays again
- Never by the requester, the approver, or whoever paid or reversed it
- The trail and the Audit log keep every change

> In this video, Suresh corrected a bank reference and reversed a rejected payment, and Meera paid the request again.
> Next, raising statutory payments.

Next card: Video 12 — Raising statutory payments.
