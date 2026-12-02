# Video 33 — When someone is away or leaves

Series: *Using DOSA day to day* (shown as Video 13 of 16) · Spec: `tests/tutorials/33-when-someone-is-away-or-leaves.spec.ts`
Output: `output/tutorials/videos/33-when-someone-is-away-or-leaves.*` · Target length: 5½–6½ minutes · Port 21208 (round 5 re-record, app 19577fa, 2 Dec 2026)

Audience: administrators and the Accounts Manager, who keep work moving when an approver or an accounts
person is away, and when someone leaves.

**Starting state** (`companyAfter(page, 8)` then `afterState33` in `state-33.ts`): the story company as the
setup series left it. Off camera:
- Vikram Singh (default approver Anita Desai) raises three vendor invoice payments on Pune Metro Package 4,
  each with a PDF attached:
  1. *Binding wire for pier P-17*, Cement and steel, Deccan Cement and Steel Traders, ₹46,500 (waiting on Anita);
  2. *Dewatering pump for P-18*, Equipment hire, Sahyadri Earthmovers, ₹54,000 (waiting on Anita);
  3. *Crane hire for girder lifting*, Equipment hire, Sahyadri, ₹1,15,000.
- Anita approves request 3. Meera Nair reserves it for payment (*Record payment* on the request), and is away.
- Kavya Reddy raises *Internal audit fees, first half-year* (Head Office / Professional fees, Kulkarni and
  Associates, ₹59,000, PDF attached); her approver Rajesh returns it: *Please attach the signed engagement
  letter.*

**Ending state:** Vikram's default approver is Rajesh Iyer; requests 1 and 2 are with Rajesh for approval,
each with the reason *Anita is on leave until 14 December.*; request 3 is reserved by Suresh Menon; Kavya
Reddy is inactive and her returned request is rejected (*Kavya has left Sunrise.*); Home's *Waiting on someone who can't act* area is empty again. No later video depends on it.

## Facts checked in the running app (port 21208, 2 Dec 2026, round 5, app 19577fa)

Round-5 re-checks (probe specs against the running app):
- **Home area for stuck work.** After Kavya is deactivated, Priya's Home shows the area *Waiting on someone
  who can't act* (count 1) with *SIP-2026-27-00004 · Internal audit fees, first half-year*, *Raised by Kavya
  Reddy* + *inactive*, *Returned for correction*, *Waiting on Kavya Reddy (inactive). The approver or an
  administrator can reject it with a reason*, ₹59,000.00, foot link *Open the list →*
  (`/requests?bucket=stranded`, whose intro says to use Reassign approval, Reassign for the ones held to pay,
  or reject a returned request). The area shows to user:edit holders (`dashboard.go`). Before the
  deactivation the area is absent; after the rejection it is gone again. Now shown on camera.
- **Rejected banner fixed.** After Priya rejects, the request reads *Rejected — final* and *Priya Sharma
  rejected this* / *"Kavya has left Sunrise."* (the round-2 bug is fixed), so the reject is now submitted
  on camera.
- **Role change warns too.** Unticking Manager on Anita: page *Save changes to Anita Desai?*, *2 unfinished
  requests are waiting on Anita Desai to decide. Anita Desai is the default approver for 1 user.*, lists
  both requests and Vikram, tick *I will reassign these requests to another approver, and give these users
  a new default approver*, **Cancel**, **Save anyway** (`userChangeNeedsConfirm`). Narrated in one beat, not
  shown. (Anita's roles are *Manager Requester*.)
- **Reservation handover notices.** After Suresh takes over: Meera gets *…was reassigned to Suresh Menon*;
  Vikram and Anita get *…is now being processed by someone else*. Narration now names all three (was:
  "Vikram and Anita are told").
- **Release page wording** unchanged: *Release it* — *Back to Approved — awaiting payment. Anyone in
  Accounts can pick it up.*; the submit button reads **Release reservation** or **Reassign** after the
  choice.
- Reassign sheet, approval-move notices (Rajesh/Anita/Vikram), Users columns, deactivation page and reject
  sheet: re-checked, same as round 2 below. Anita and Meera are active, so their waiting lines carry no
  mark.
- Engine: `serve.sh` failed on this app (`heads are never deleted` trigger blocks the sample-data
  delete); serve.sh now drops and re-creates the two never-deleted triggers around that delete.


Round-2 re-checks:
- **Approval moves tell everyone.** After Priya reassigns SIP-2026-27-00001: Rajesh gets *…was reassigned to
  you as its approver*; Anita gets *SIP-2026-27-00001 is no longer waiting on you*; Vikram gets
  *SIP-2026-27-00001 now waits on Rajesh Iyer* (`fireApproverChanged`, `notify_hook.go`). Narration now says
  "Rajesh is told, and so are Anita and Vikram" (was: "Rajesh is told, and the reminder clock starts again").
- **Verbal pay-outs stay with the giver.** `store.VerbalReassignRefusal`: while an approval paid on a verbal
  yes waits to be recorded, only the giver may record it; Reassign approval is hidden even for the admin and
  a post is refused (*… gave the verbal approval this request was paid on, so only … can record it. It
  cannot be reassigned.*); once the giver is deactivated an administrator may reassign it
  (`MayRecordVerbal`). Checked by `TestVerbalGiverReassignIsRefusedWithASentence` and
  `TestVerbalGiverIsStoredAndTheApprovalCannotMoveAway` (pass). Not shown on camera; narrated in one beat.
  The giver is the request's assigned approver, so "Rajesh can now give his yes by phone" still holds.
- **Deactivation warning.** Deactivating Kavya with a returned request: page *Deactivate Kavya Reddy?*,
  *Nothing has been saved yet.*, banner *1 unfinished request raised by Kavya Reddy is waiting on them:
  returned for correction, or on hold for their answer.* / *Once deactivated they cannot sign in to answer
  the request they raised. The approver or an administrator can reject a returned request with a reason,
  such as "The requester has left." …*; table row *Returned for correction ₹59,000.00*; tick *I will have
  their request rejected, released or cancelled*; **Cancel**, **Deactivate anyway**. The same page also
  lists requests waiting for the person's decision, reservations they hold and users who have them as
  default approver (`strandedConfirm`, `deactivation.go`).
- **"(inactive)".** All requests card: *Raised by Kavya Reddy* with an *inactive* tag. Reject sheet: *Reject
  this returned request?* / *It is waiting on Kavya Reddy (inactive) to correct it. Rejection closes it for
  good; Kavya Reddy would have to raise a new request.*, *Reason for rejection*, **Cancel**, **Reject
  permanently**. A request waiting on a deactivated approver reads *Waiting on … (inactive). Ask an
  administrator to reassign it*; a reader who may reassign it reads *Use Reassign approval to send it to
  another approver* instead (`view_helpers.go`; not shown). A reservation held by a deactivated accountant
  reads *Reserved by … (inactive)* on the Processing tab.
- **Returned request of a leaver.** Priya (admin) sees **Reject** on Kavya's returned request; submitting it
  closes the request (*Rejected — final*). (Round 2 left it unsubmitted because the banner named the
  approver; fixed by round 5.)

Earlier checks (still true):

- **All requests** cards end with *Waiting on Anita Desai* (or *Waiting on Meera Nair (Accounts)* for a
  reserved one; *With Accounts — taken by Meera Nair*).
- **Users** (Priya): columns Name, Email, Roles, Default approver, Status, Edit. Edit sheet: *Default
  approver for their own requests* (offers None, Anita Desai, Farhan Qureshi, Priya Sharma, Rajesh Iyer for
  Vikram), hint *Only active users who can approve requests…*, *Active*, **Save user**, **Cancel**. Changing a
  default approver changes only the user row (`store/users.go` `saveUserTx`): requests already sent stay
  with their approver.
- **Reassign approval** (request page action bar): shown to the request's own approver, or to a holder of
  user:edit (the administrator) (`approval_reassign.go`, `mayReassignApprover`). Sheet *Reassign
  SIP-2026-27-00001*, *Currently with Anita Desai*, **Send it to** (Choose an approver; the current approver
  and the reader are disabled; never the requester or anyone who handled its payment), **Why** (required,
  placeholder *Recorded in the history and visible to everyone who can see this request.*), hint *The
  request keeps its number and its history. The new approver is told, and the reminder clock starts
  again.*, **Back**, **Reassign**. After saving, Priya lands on Approvals with *SIP-2026-27-00001 is now
  with Rajesh Iyer for approval.* Rajesh's home shows *Awaiting my approval 2*.
- Verbal approval (`store/verbal_pay.go`): Accounts pays an urgent request on the verbal approval of its
  *assigned* approver, so once moved, that is Rajesh.
- **Accounts queue** (Suresh, Accounts Manager): tab *Processing 1*, row status *Reserved by Meera Nair*,
  action **Reassign** (needs reservation:reassign: Accounts Manager and Admin; never someone who raised or
  approved the request, `mayHandOn`). Page *Release or reassign this request*: *Reserved by Meera Nair*,
  banner *Confirm no payment has been started*; *What do you want to do*: **Release it** (*Back to
  Approved — awaiting payment. Anyone in Accounts can pick it up.*) or **Reassign to someone else** (*Stays
  in Processing, assigned to the person you choose.*); **Reassign to** (Priya Sharma, Suresh Menon),
  **Reason**, *I confirm no payment has been initiated for this request*; *The requester and the approver
  are both notified.*; **Back to the queue**, **Reassign**. After saving: the request page, *With Accounts —
  taken by you*.
- The holder (Meera) sees **Release reservation** on the request (reservation:release, Accounts role).
- Deactivating (`deactivation.go`): if anything still depends on the person — requests waiting for their
  decision, reservations they hold, people who have them as default approver, and (round 2) requests they
  raised that are returned or on hold — a confirmation page lists it first (see round-2 checks above). After
  *Deactivate anyway*, Users shows Kavya's Status *Inactive*.

---

## Title card (narrated)

Bullets: Move waiting approvals to another manager, and change a default approver · Take over a payment
reserved by someone who is away · Switch off a person who leaves, and close what they left behind

> Welcome back to Using DOSA day to day.
> People go on leave, fall ill, or leave the company. Their work should not wait for them.
> You will move approvals to another manager, take over a reserved payment, and switch off a person who leaves.

## Step 1 — Anita is on leave

> Anita Desai approves Vikram Singh's requests, and she is on leave for two weeks. Priya Sharma, the administrator, makes sure nothing waits for her.

*Priya signs in; All requests; ring the two cards waiting on Anita.*
> All requests shows who each request is waiting on. Two of Vikram's requests are waiting on Anita.
> Priya sends Vikram's new requests to someone else first. Then she moves these two.

## Step 2 — Changing a default approver

Under the transition: open Users.

*Ring Vikram's row.*
> On the Users screen, the Default approver column shows where each person's requests go.

*Edit on Vikram; choose Rajesh Iyer; ring the field.*
> In Vikram Singh's Edit panel, she chooses Rajesh Iyer, the managing director, as his default approver.

*Save user; ring Vikram's Default approver cell.*
> From now on, Vikram's new requests go to Rajesh.
> This does not move requests already sent. Those stay with Anita.

## Step 3 — Moving a pending approval

*All requests; open the binding wire request; ring Reassign approval.*
> She opens the first request, for ₹46,500. At the bottom is Reassign approval.
> Only the approver, or an administrator, sees it.

*Click it; choose Rajesh Iyer in Send it to; type the reason; ring the sheet.*
> She chooses Rajesh, and writes why. The list offers only people who can approve.

*Reassign → Approvals; ring the notice.*
> Rajesh is told, and so are Anita and Vikram.
> She moves the second request the same way.

*Open the dewatering pump request; Reassign approval; Rajesh; reason; Reassign. All requests; ring both cards.*
> Both are now waiting on Rajesh. If one is urgent, Rajesh can now give his yes by phone.
> A request Accounts already paid on Anita's yes by phone cannot be moved. Only she can record that approval.

## Step 4 — A payment reserved by someone who is away

Under the transition: sign in as Suresh Menon (Accounts Manager); open the Accounts queue on Processing.

> Now Accounts. Meera Nair reserved the crane hire request, for ₹1,15,000, then was called away.
> While it is reserved, nobody else can pay it.

*Ring the row (Reserved by Meera Nair, Reassign).*
> As Accounts Manager, Suresh Menon can reassign it.

*Click Reassign; ring What do you want to do.*
> Release it puts the request back in the queue, for anyone in Accounts. Reassign to someone else hands it to one person.

*Ring the red banner.*
> First, he checks with Meera that she has not started the transfer in the bank. Otherwise it could be paid twice.

*Reassign to someone else; Reassign to Suresh Menon; reason; tick the confirmation.*
> He takes it over himself, writes why, and confirms that no payment was started.

*Reassign → request page; ring the head (With Accounts — taken by you).*
> It is now his to pay. Meera, Vikram and Anita are all told.

## Step 5 — When someone leaves

Under the transition: sign in as Priya; open Users.

> Last, when someone leaves for good. Kavya Reddy, the office administrator, leaves Sunrise today.

*Edit on Kavya; untick Active; ring it.*
> Priya opens Kavya's Edit panel, unticks Active, and selects Save user.

*Save user → Deactivate Kavya Reddy?; ring the banner and the list.*
> DOSA stops first and lists what Kavya leaves behind. Nothing is saved yet.
> Rajesh returned one of her requests for correction. Once she leaves, nobody will correct it.
> Taking away someone's role warns you the same way.

*Tick the confirmation; Deactivate anyway; Home; ring the area Waiting on someone who can't act.*
> Kavya can no longer sign in. Her name stays on everything she did, marked inactive.
> Home now lists it under Waiting on someone who can't act: work stuck with someone who left, or lost the role to act.
> For an approval, use Reassign approval. For a payment held in Accounts, use Reassign.

*Open the row; Reject; type the reason; ring the sheet (Kavya Reddy (inactive)).*
> Nobody can correct Kavya's request now. Her approver, or an administrator, rejects it with a reason.

*Reject permanently; ring the head (Rejected — final, Priya Sharma rejected this). Then Home: the area is gone.*
> It is closed for good, and leaves the Home list.

## Closing card (narrated)

Ticks: Changed Vikram's default approver while Anita is on leave · Moved two waiting approvals to Rajesh,
with a reason · Took over a payment Meera had reserved, after checking nothing was paid · Switched off Kavya,
who left, and closed the request she left behind

> In this video, you kept work moving while people were away, and when someone left.
> Always write a clear reason. It goes on the request's history.

Next: video 34, *Changing budgets during the year*.
