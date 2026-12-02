# Video 22 — Approving requests

Series: *Using DOSA day to day* (shown as Video 2 of 8) · Spec: `tests/tutorials/22-approving-requests.spec.ts`
Output: `output/tutorials/videos/22-approving-requests.*` · Target length: 4–5 minutes · Port 21010 (round 2)

Audience: managers who approve their team's requests.

**Starting state** (`companyAfter(page, 8)` then `afterState22` in `state-22.ts`): the story company as the
setup series left it (there is no `afterVideo8`, so this is the end of video 7: no request yet). Off camera:
- Vikram Singh (approver Anita Desai) raises three vendor invoice payments on Pune Metro Package 4, each
  with a PDF attached (the company rules require one):
  1. *JCB hire for P-15 excavation*, Equipment hire, Sahyadri Earthmovers, ₹72,000 (to approve);
  2. *TMT steel bars for pier P-16*, Cement and steel, Deccan Cement and Steel Traders, ₹8,40,000, with
     *Deccan quotation DCST-2026-1204.pdf* attached (to send back);
  3. *Generator hire for night pour*, Equipment hire, Sahyadri, ₹38,000, marked urgent.
- Meera Nair (Accounts) pays request 3 on Anita's verbal approval (Accounts queue → *Urgent · verbal
  approval* → *Pay on verbal approval*; How *Phone call*, today, a note, *I've checked this verbal
  approval*), then records the payment in full by NEFT (*Payment settled* → *Confirm and save payment*).

**Ending state:** request 1 approved (waiting on Accounts), request 2 returned to Vikram with a reason,
request 3 completed with Anita's approval recorded. Anita's queue is empty; her Decided tab lists all three. No later video depends on it.

## Round 5 re-check (port 21203, 2 Dec 2026, app 19577fa)

- Approve sheet line now reads *₹6,00,000.00 budget in December · ₹38,000.00 paid · ₹0.00 approved this month,
  not yet paid · ₹0.00 approved in earlier months, still unpaid* (`headCommitment` in `internal/app/request_page.go`).
  Narration now says "from this month or earlier months".
- Cancellation pill: shown only when part of the unpaid figure has a cancellation requested (`unpaid.Frozen > 0`).
  None in this story, so not shown or narrated; the spec asserts it is absent.

## Round 2 re-check (port 21010, 2 Dec 2026, app bf70101 + 0b0f370)

- **Approve sheet now shows the head's budget**: `[data-head-commitment]` reads *Pune Metro Package 4 / Equipment
  hire: ₹6,00,000.00 budget in December · ₹38,000.00 paid · ₹0.00 approved, not yet paid. For information; it
  does not stop the approval.* (`headCommitment` in `internal/app/request_page.go`, shown to anyone who may
  view the grid). So the Variance grid detour is gone; the sheet line is rung instead.
- Retired head: the sheet adds *… You can still approve it, but Accounts cannot pay it until an administrator
  reactivates it.* (`request_detail.html`). Not on camera and not narrated (no retired head in the story; cut for length).
- **Verbal approvals**: only the giver records (`MayRecordVerbal`). The verbal request's action bar shows
  **I did not approve this** beside **Record approval**; the banner ends *If you did not give this approval,
  say so with “I did not approve this”.* The dispute sheet needs a note (*What happened*), marks the request
  *Verbal approval disputed*, removes it from the queue, stops further payment, and tells Accounts, the
  Accounts Managers and administrators. Not used on camera; button rung and explained.
- **Returned request**: on the returned steel request Anita's action bar has **Reject** and **Reassign
  approval**, so the approver can still reject a returned request.
- **Decided tab** (after all three decisions): 3 cards, *Completed · Paid on verbal approval · Nothing
  pending*; *Returned for correction · Waiting on Vikram Singh*; *Approved — awaiting payment · Waiting on
  Accounts*. It is the approver's history and keeps requests after Accounts takes or pays them.
- Home, Needs me, Approvals tabs, hint, approve and return sheets: unchanged from the facts below.

## Facts checked in the running app (port 4232, 30 Nov 2026)

- Anita's home (Manager · Requester): tiles *Needs my action* (→ `/requests?bucket=needs-me`), *My open
  requests*, *Awaiting my approval* (→ `/approvals`), *Cancellation requests*, *Partial payments to review*,
  *Variance grid*; areas *Needs your action* and *Awaiting your approval*. The menu shows *Approvals* with a
  count badge.
- *Needs my action* opens All requests on the **Needs me** tab. It holds her own returned requests, requests
  she must decide, and verbal pay-outs waiting for her to record her approval (`needsMeSQL` in
  `internal/store/request_list.go`).
- **Approvals** (*Manager queue*, heading *Waiting on you*): tabs *To approve*, *Cancellations*, *Partial
  review*, *Decided*; urgent first; hint *Every approval is a decision made after opening the request. There
  is no bulk approval, by design.* The paid-on-verbal request shows as a card with *Paid · approval to be
  recorded* and a **Record approval** button.
- Request page: *Details* (Amount, Project, Head, Vendor, GSTIN, Invoice number, Invoice date, Requested by,
  Approver, Urgency, Purpose); *Attachments* with **Download**; action bar **Reject**, **Return for
  correction**, **Approve ₹72,000.00**, **Reassign approval**.
- (Superseded in round 2: the approve sheet now shows the head's budget, see above.)
- Approve sheet: *Approve ₹72,000.00?*, *Amount approved*, *You may approve a smaller amount than was asked
  for.*, Note *optional* (*Recorded in the history and visible to everyone.*), *Accounts will be able to
  reserve this immediately. Vikram Singh can no longer edit it.*, **Approve request** → back to Approvals.
- Return sheet: *Return for correction*, *Vikram Singh can edit and resubmit. The number and history stay.*,
  *What needs correcting* (*Be specific — this is the whole message they get.*), **Return request** → back to
  Approvals. Reject sheet (not opened): *Rejection is final and read-only. Vikram Singh would have to raise a
  new request.*
- Verbal approval (`internal/store/verbal_pay.go`, templates `verbal_mark.html`, `verbal_pay.html`,
  `verbal_record.html`): only an **urgent** request **awaiting approval** can be paid on a verbal approval;
  the requester can record it (*Record verbal approval*: How — phone, in person, message — and Date), or
  Accounts enters it when paying; the payer needs the pay-on-verbal-approval permission (with Accounts review
  on, only an Accounts Manager), ticks *I've checked this verbal approval*, and may not pay a request they
  raised or approve. The approver then sees a banner *Paid ₹38,000.00 on … on your verbal approval* /
  *Meera Nair recorded that you approved by phone on …* / *Record your approval to complete the request.*
  **Record approval** opens *Record your approval*: Verbal approval (recorded by Meera Nair), Paid by Meera
  Nair, *You approve (requested amount)* ₹38,000.00, Note optional, *Nothing is paid again.* After saving:
  *Completed*, *Nothing pending*.

---

## Title card (narrated)

Bullets: Find what is waiting for you, and check a request before deciding · Approve a request, or send it
back with a clear reason · Record an approval you gave by phone

> Welcome to Using DOSA day to day.
> This video is for managers: the people who approve their team's requests.
> You will find what is waiting for you, check a request, approve it, send one back, and record an approval you gave by phone.

## Step 1 — Signing in as Anita Desai, the approver

> Anita Desai manages the Pune Metro project, and approves Vikram Singh's requests. She signs in with her email and password.

*Type email and password, Login; ring the Awaiting my approval tile (3).*
> Her home screen shows what is waiting. Awaiting my approval counts the requests she has to decide: three today.

*Ring Approvals in the menu (badge 3).*
> The same number shows next to Approvals in the menu, so she sees it on every page.

*Ring the Needs my action tile.*
> Needs my action is wider. It also counts her own requests that were sent back to her.


## Step 2 — The approvals queue

> To decide, she opens Approvals.

*Click Approvals; ring the urgent card.*
> Urgent requests come first, marked in red. We will come back to this one.

*Ring the excavator card.*
> Each card shows the number, the amount, who raised it, and the project and head it is charged to.

*Ring the no-bulk hint.*
> There is no approving in bulk. Every decision is made after opening the request.

## Step 3 — Check the request before deciding

*Open the excavator request; ring Details.*
> She opens Vikram Singh's request for ₹72,000, to hire an excavator. The details show the amount, the project and head, the vendor, the invoice, and the purpose.

*Scroll to Attachments; ring the file.*
> Under Attachments is the invoice he attached. Download opens it, so she can check that it matches the amount.

## Step 4 — Approving

> All in order, so she selects Approve.

*Click Approve ₹72,000.00; ring Amount approved.*
> The amount is already filled in. She may approve a smaller amount, but never more than was asked for. A note is optional. It goes on the request's history.

*Ring the budget line under the note.*
> Below, the sheet shows the Equipment hire budget for this month: ₹6,00,000.
> ₹38,000 is already paid. Nothing else is approved and waiting to be paid, from this month or earlier months. So ₹72,000 fits.

*Approve request → Approvals (2 cards); ring the menu badge.*
> Accounts can now take it for payment, and Vikram Singh can no longer change it. Her queue is down to two.

## Step 5 — Sending a request back

*Open the steel request; ring the attached quotation.*
> Next, steel bars for ₹8,40,000. But the file attached is a quotation, not the invoice.

*Ring Reject.*
> This is easy to fix, so she does not reject it. Rejecting is final: Vikram Singh would have to raise a new request.

*Return for correction; ring the text box.*
> She selects Return for correction, and writes exactly what to fix. This is the whole message he gets.

*Type the reason; Return request → Approvals (1 card).*
> He can correct it and send it again. It keeps its number and its history.
> If he cannot fix it, she can still open it and reject it.

## Step 6 — Recording an approval you gave by phone

*Ring the urgent card's Paid · approval to be recorded.*
> The last card is different. It says Paid, approval to be recorded.
> When an urgent request cannot wait, you can say yes by phone, in person, or by message.
> Accounts checks that, and can pay before you approve in the app. Only you can then record your approval.

*Click Record approval on the card → request page; ring the banner.*
> The banner says what happened: Meera Nair noted that Anita Desai approved by phone, checked it, and paid ₹38,000.

*Ring the banner's last line, which names I did not approve this (the button itself sits in the bottom bar under the caption).*
> If she never said yes, she selects I did not approve this. The request is marked as disputed, and Accounts is told at once.
> Here, she did say yes by phone.

*Record approval → sheet; ring the comparison.*
> Record approval shows the phone approval, the payment, and the amount she approves. Nothing is paid again.

*Type the note; Record approval; ring the request head (Completed, Nothing pending).*
> The request is now complete, and her approval is on its history.

*Approvals: no cards; ring To approve 0.*
> Her queue is clear.

*Click Decided; ring the first card.*
> Decided is her history. It keeps every request she decided, even after Accounts pays it, and shows where each one is now.

## Closing card (narrated)

> In this video, you found what was waiting for you, checked a request, approved it, sent one back, and recorded an approval you gave by phone.
> Open every request before you decide, and when something can be fixed, send it back with a clear reason.

Next: video 23, *Accounts review* (shown on the card as Video 3).
