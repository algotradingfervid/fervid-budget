# Video 21 — Raising a request

Series: *Using DOSA day to day* (shown as Video 1 of 8) · Spec: `tests/tutorials/21-raising-a-request.spec.ts`
Output: `output/tutorials/videos/21-raising-a-request.*` · Target length: 4–5 minutes · Audience: requesters

**Starting state** (`companyBefore21` in `state-21.ts`): `companyAfter(page, 8)` (state.ts has steps up to
video 7, so this is the company after video 7), plus video 8's first request done through the same
screens: Vikram raises `story.firstRequest` (Deccan Cement, invoice DCST/2026/1187, ₹1,85,000, with the
invoice PDF), Anita approves it in full, Meera takes it and settles it by NEFT. On camera: Vikram Singh
signs in (`teamPassword`). Values only this video uses are in `story-21.ts`.

**Ending state:** one more open request: Vikram's reimbursement *Lodging for P-14 night pour*,
₹4,850, Pune Metro Package 4 / Site travel and lodging, waiting on Anita Desai. Nothing else changes
(the duplicate vendor invoice is cancelled, never saved).

Facts checked in the running app (port 21009, app bf70101 + vid2/base, 2026-12-02, signed in as Vikram):
- Vikram's menu: Home, Notifications, **My requests**, Help videos, Coming soon items; Change password under his name. Home tiles:
  **Needs my action**, **My open requests**; button **＋ New request**.
- My requests tabs: **Open**, **Needs me**, **Closed**, **All**; default tab is Open. Hint: "Closed includes
  completed, rejected, withdrawn and cancelled requests."
- Type picker heading "What are you asking to be paid?": **Vendor invoice payment**, **Vendor advance**,
  **Reimbursement** ("You already spent your own money for the company and want it back."), **Employee advance**,
  **Deposit or guarantee**, and a **Not sure which one?** note.
- Form fields: Short title, Project, Head (narrowed to the project), Amount (spelled out in words, e.g.
  "Four thousand eight hundred fifty rupees only"), **Needed by** ("Optional. It tells your approver how long
  they have."), for a reimbursement **Paid to** (the requester, fixed) and **Expense date**, Purpose,
  **Supporting document**, "If you cannot attach a document, say why", Approver (fixed to the default,
  "Anita Desai (your default)"; "You cannot approve your own request.").
- Submitting with no document and no reason: nothing saved, the form is drawn again with everything typed,
  and the banner "Attach a supporting document, or say why you cannot."
- The "say why" box is hidden as soon as a file is chosen (fervid-app.js), and shown again with no file.
- Amount "2e5" is refused: "Enter a valid amount using digits and up to two decimal places."
- File refusals (checked, not shown): an empty file "The file is empty. Choose the file again."; a
  password-protected PDF "This PDF needs a password to open. Save or print it without the password (for
  example Print → Save as PDF) and attach that copy."; over 10 MiB is stopped in the browser: "This file is
  11.0 MiB. Files must be 10 MiB or smaller, so choose a smaller copy (…)".
- Back after Submit, then Submit again (with the file chosen again: Back never keeps a chosen file): nothing
  is raised; banner "You already raised this request as SIP-2026-27-00002." with "If you pressed Back after
  submitting, there is nothing more to do…" and the tick box **This is a separate request**. My requests →
  Open still shows one request. (With no file, the document refusal comes first.)
- Submitted page: "Submitted. Anita Desai has been notified.", the number (SIP-2026-27-0000N), and
  **What happens next**: Anita reviews it → Accounts picks it up → It settles.
- Typing a vendor and an invoice number that was already raised shows "A similar request already exists"
  with the old request's card (Completed, Nothing pending) and the **Duplicate invoice override reason** field.
  Punctuation and case are ignored: "dcst 2026 1187" and "DCST 2026 1187" match DCST/2026/1187. Panel text:
  "An existing vendor invoice dated within a year of this one requires a written override reason."
  **Cancel** goes to Home; nothing is saved.
- Request page: status pill and "Waiting on Anita Desai" at the top; **History and conversation** at the
  bottom, with Add a comment.

---

## Title card (narrated)
Bullets: Raise a request: for a vendor bill, or money you spent yourself · Attach the bill, and fix what the
form asks for · Follow your request until it is paid.
> Welcome to Using DOSA day to day.
> This video is for everyone who asks the company for money.
> We will sign in as Vikram Singh, a site engineer on the Pune Metro project, and raise a request with him.

## Step 1 — Sign in and find My requests
> Sign in with your email address and your password.

*Type email and password, Login → Home. Ring the tiles.*
> Your home screen counts two things: what needs your action, and your open requests.
> Both are zero right now.

*Click My requests; ring the tabs.*
> My requests lists everything you have raised.
> Open holds the requests still on their way. Closed holds the finished ones.

*Click Closed; ring the cement request card.*
> Here is the cement bill Vikram raised earlier. It is completed: paid in full.

## Step 2 — Choose the kind of request
> To ask for money, select + New request.

*Click + New request; ring Vendor invoice payment.*
> First, pick what kind of request it is.
> Vendor invoice payment is for a bill from a vendor that the company must pay.

*Ring Reimbursement.*
> Reimbursement is for money you already spent from your own pocket, and want back.

## Step 3 — A reimbursement, step by step
> Vikram paid for two nights in a hotel during a night concrete pour. That is his own money, so he picks Reimbursement.

*Click Reimbursement; ring Short title.*
> Start with a short title. Your approver sees it in their list.

*Type "Lodging for P-14 night pour".*
> Then say where the money is charged: the project, and then the head, which is the budget line.

*Pick Pune Metro Package 4, then Pune Metro Package 4 / Site travel and lodging.*
> Now the amount, in rupees. Type the full number, in digits.

*Type 4850; ring the words.*
> The form writes it out in words, so a wrong zero is easy to spot.

*Ring Expense date.*
> A reimbursement also asks the date you spent the money.

*Enter two days ago.*
> In Purpose, explain the spend for someone who was not there.

*Paste the purpose (filled, not typed, to keep the pace); glide to Submit request.*
> Now, suppose Vikram forgets the hotel bill, and selects Submit request.

*Click → the form comes back; ring the red banner.*
> Nothing is saved. The form comes back with the problem in red at the top.
> Everything he typed is still there.

*Ring Supporting document.*
> Your company asks for a bill with every request.
> Attach a photo or a P D F of it here. If you cannot, say why in the box below.

*Attach "Hotel Shivneri receipt.pdf"; the reason box disappears; ring the document field.*
> Once a file is chosen, the box asking why goes away.
> A file that cannot be used, such as a locked P D F, is refused with a clear message.

*Ring Approver.*
> The approver is already set: Anita Desai, his manager. You can never approve your own request.
> Now select Submit request again.

*Submit → the Submitted page; ring the header.*
> Submitted. The request gets its number at once, and Anita is told it is waiting for her.

*Ring What happens next.*
> What happens next shows the same path: Anita reviews it, accounts pays it, and it settles.
> Now, what if Vikram goes back to the form by mistake, and submits it again?

*Back to the filled form (history two back: the entry before Submitted is the refused form's POST, which
Chrome only offers to resubmit); choose the receipt again; Submit request → the "You already raised this
request as …" banner; ring it.*
> DOSA notices. He already raised this request a few minutes ago, so it is not raised a second time.
> Tick This is a separate request only if you really need a second one.

## Step 4 — A vendor bill, and the duplicate warning
Under the card: the Vendor invoice payment form, amount 185000 already filled.
> Next, a vendor invoice. Deccan Cement has sent Vikram a bill, and he starts filling in the form.

*Type Deccan, pick Deccan Cement and Steel Traders, invoice "DCST 2026 1187" (spaces, not slashes);
the warning appears; ring it.*
> He types the invoice number with spaces instead of slashes, and still a warning appears: A similar request already exists.
> It is the same invoice, already paid. He must not raise it again.
> He selects Cancel. Nothing was saved.

*Cancel → Home.*
> If the same invoice really must be paid again within a year, the form asks you to explain why. That reason goes on record.

## Step 5 — Follow your request
*Ring the tiles.*
> Back home, My open requests now shows one.

*My requests → ring the reimbursement card.*
> In My requests, under Open, each card shows the amount, the status, and whose turn it is.

*Open it; ring the status line.*
> Open it to see the request page. At the top: who has it now. Here, it is waiting on Anita.

*Scroll to History and conversation; ring it.*
> At the bottom is the history: every step, with a name and a time.
> When Anita approves, and when accounts pays, it shows up here, and you get a notification.

## Recap (closing card)
Ticks: Found My requests, with its Open and Closed tabs · Raised a reimbursement with project, head, amount,
dates and the bill · Saw a refused form, the repeat check, and the duplicate invoice warning · Followed the request: who has it
now, and its history.
Next: Video 2 — Approving requests.
> You raised a request, attached the bill, and saw how the form stops mistakes.
> Next, we see the same request from the other side: how Anita approves it.
