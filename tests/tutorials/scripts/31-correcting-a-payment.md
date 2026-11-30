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

Then, through the real queue and pay screen, Meera pays 00001 in full by NEFT, today, with **the deliberate
mistake**: reference `HDFCN26334104270` (two digits swapped; the bank's is `HDFCN26334104720`). It is PAY-1.

**Ending state:** PAY-1 unchanged, with Meera's correction comment on 00001; 00003 paid in full by NEFT
(`SBINN26335059000`), completed; 00002 untouched. No later video depends on it.

## Facts checked (code and the running app, port 4241)

- **Every payment belongs to a request.** `paymentForm`/`paymentCreate` (`internal/app/payments.go`): "this is the
  only way users create payments"; `store.CreatePayment` (unlinked ledger payment) has no caller in the app.
- **A payment linked to a request cannot be edited, voided or given an attachment** — `store/payments.go`:
  `UpdatePaymentWithAttachment` "a payment linked to a request cannot be edited", `VoidPayment` "a payment linked to
  a request cannot be voided", `AddAttachment` "…cannot receive a new attachment". The rule is in the store, so it
  holds for every role, Admin included. `GET /payments/{id}/edit` on such a payment redirects to the payment with
  the banner *This payment cannot be edited* (not shown on camera: it needs a typed address).
- **Who may edit/void (old, unlinked payments only):** `payment:edit` and `payment:void` are held by Accounts (and so
  the Accounts Manager role, a copy of it) and Admin (`migrations.go` system roles). Needs a payment scope that
  reaches it, an open (unlocked) month, and not already voided. Editable fields: Project / Head, Paid on, Amount,
  Vendor / Payee, Payment mode, Invoice / Bill No, Reference No, Attachment (adds), Remarks. Void needs a Reason;
  the row stays in the ledger as *Removed* with the reason; status filter *Removed / voided*. The audit keeps
  before/after for edits and voids. Sunrise has no such rows, so this is said in one beat, not shown.
- **Ledger** (Meera): row Actions show only **View** for PAY-1 (Edit/Remove need `not .RequestID`). Reference column
  shows `NEFT · HDFCN26334104270`.
- **Payment page**: *Payment* card with **Read-only** badge; hint *This payment was recorded against SIP-2026-27-00001
  and can no longer be edited or cancelled. The current request balance is shown above.*; *Full trail, request to
  payment*; action bar *Refunds and reversals are outside this version.*, **Open the request**, **Back to ledger**.
- **Request page** (Meera has `request:comment`): *History and conversation* (*Everyone who can see this request
  sees this whole stream*), **Add a comment** (placeholder *Anyone who can see this request will see your
  comment.*), **Post comment**, **View the payment**. After posting, the payment's full trail ends with *Meera Nair
  commented*.
- **Audit log** (`/audit`) is admin only (Meera gets 403); it records the comment (*Commented*) and every payment
  action. The app has no route that deletes audit rows (not claimed on camera).
- **Other mistakes** (the manual's "When a settled payment is wrong", checked against the code): an installment
  leaves the balance payable on the same request (`RecordPaymentForRequest`); a short *Fully settled* closes the
  request (status completed, nothing reopens it); bank-side wrong amount/payee is outside DOSA.
- **Confirm sheet**: *Confirm the payment*; *Remaining before this payment* ₹59,000.00, *Actually paid* ₹5,900.00,
  *Difference ₹53,100.00 remaining ⚠*; **Go back** (keeps what was typed); with the amount matching, *Fully
  settled* is pre-ticked and the info banner reads *Confirming saves the payment — It cannot be edited or cancelled
  afterwards.* Saved banner: *Payment saved. The request is completed.*
- Voice: references never spoken; NEFT and ₹ amounts use `voice.ts`.

---

## Title card (narrated)

Bullets: Why a saved payment cannot be edited, cancelled or removed · Putting a mistake right in the request
conversation · Catching a mistake before you confirm

> This video is for the accounts team. Meera Nair has saved a payment with a mistake in it.
> You will see what can and cannot be changed once a payment is saved, how to put the record straight, and how to catch a mistake before it is saved.

## Step 1 — Spotting the mistake (on the sign-in page)

> Meera signs in with her email address and password.

*Type email and password, Login → Home; Payments ledger; ring the Deccan row's reference.*
> This morning she paid Deccan Cement ₹4,72,000 for steel bars.
> Checking the bank statement, she sees that she typed two digits of the bank reference the wrong way round.

*Ring the Actions cell.*
> In the Payments ledger, the row offers only View. There is no Edit, and no Remove.

*Click View → the payment page.*

## Step 2 — Why a saved payment cannot be changed

*Ring the Payment card (Read-only badge).*
> The payment card is marked Read-only.
> The note under it says the payment was recorded against the request, and can no longer be edited or cancelled.

> A payment is the outcome of its request. The requester and the approver were told what was paid, so the record stays exactly as it was saved.
> Nobody can edit it, cancel it or remove it. Not Meera, not Suresh the finance controller, not even an administrator.

*Scroll; ring "Refunds and reversals are outside this version."*
> You cannot add a bank advice to it later, either.
> And money that has left the bank is not reversed in DOSA.

> In the ledger, Edit and Remove appear only on old payments that have no request behind them.
> Removing one of those needs a reason, and the row stays in the ledger, marked Removed.

## Step 3 — Putting the record straight

> The place for a correction is the conversation on the request. Meera selects Open the request.

*Open the request; scroll to Add a comment; ring the box.*
> She writes what was wrong, and the correct reference from the bank statement.

*Type "Bank reference typed wrongly on this payment. The correct reference is HDFCN26334104720."; Post comment; ring it.*
> Her comment is now in the history, with her name and the time.
> Everyone who can see this request sees it: the requester, the approver and accounts.

*View the payment; ring the full trail.*
> The payment's full trail, from request to payment, now ends with her comment.
> The payment stays as it was saved, and the correction follows it, in order. Anyone checking later reads both.

> Your administrator's Audit log keeps every step as well: who did what, and when.

## Step 4 — Other mistakes, and what to do (list card)

> Other mistakes need other steps. Here are the common ones.
> A wrong reference, note or bank advice: post the right details as a comment on the request, as Meera did.
> You paid less, and saved it as an Installment: nothing is lost.
> The rest stays payable on the same request. Pay it from the Accounts queue when the bank sends it.
> You saved it as Fully settled, but more is still owed: the request stays closed.
> Explain it in the conversation. The rest needs a new request, approved in the usual way.
> The bank paid the wrong amount, or the wrong payee: that is put right in your accounts, outside DOSA.
> Write what happened in the conversation, so the history explains it.

## Step 5 — Catching a mistake before you save

Under the transition: the Accounts queue.

> The best correction is the one made before saving.
> Meera now pays Kulkarni and Associates ₹59,000 for the internal audit.

*Take for processing; type 5900 in Amount actually paid; NEFT; type SBINN26335059000.*
> She types the amount, the payment mode and the bank reference, and selects Payment settled.

*Payment settled → sheet; ring the comparison.*
> The sheet shows ₹5,900 actually paid, and ₹53,100 remaining.
> She meant ₹59,000. One zero is missing.

*Ring Go back.*
> Nothing is saved yet. She selects Go back, and puts the amount right.

*Go back; type 59000 (banner: Matches the approved amount exactly); Payment settled; ring the info banner.*
> Now the amounts match. The sheet reminds her that confirming saves the payment, and it cannot be edited or cancelled afterwards.
> So check the amount, the date and the reference once more, then confirm.

*Confirm and save payment; ring the green banner.*
> Saved, and right the first time.

## Recap (closing card)

- A saved payment cannot be edited, cancelled or removed, by anyone
- Put a wrong detail right with a comment on the request
- The history keeps the payment and the correction, in order
- Check the confirm sheet, and go back if anything is wrong

> In this video, Meera put a wrong bank reference right in the request conversation, and caught a wrong amount before saving.
> Next, raising statutory payments.

Next card: Video 12 — Raising statutory payments.
