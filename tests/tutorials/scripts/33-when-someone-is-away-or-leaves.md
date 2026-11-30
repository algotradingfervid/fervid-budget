# Video 33 — When someone is away or leaves

Series: *Using DOSA day to day* (shown as Video 13 of 16) · Spec: `tests/tutorials/33-when-someone-is-away-or-leaves.spec.ts`
Output: `output/tutorials/videos/33-when-someone-is-away-or-leaves.*` · Target length: 5½–6 minutes (first take 6:04 was over the limit; narration trimmed) · Port 4243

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

**Ending state:** Vikram's default approver is Rajesh Iyer; requests 1 and 2 are with Rajesh for approval,
each with the reason *Anita is on leave until 14 December.*; request 3 is reserved by Suresh Menon; Kavya
Reddy is inactive. No later video depends on it.

## Facts checked in the running app (port 4243, 1 Dec 2026)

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
  decision, reservations they hold, people who have them as default approver — a confirmation page lists
  it first. Kavya has none, so *Save user* deactivates her directly; Status *Inactive*.

---

## Title card (narrated)

Bullets: Move pending approvals to another manager, and change a default approver · Take over a payment
reserved by someone who is away · Switch off a person who leaves, without losing their history

> Welcome back to Using DOSA day to day.
> People go on leave, fall ill, or leave the company. Their work should not wait for them.
> You will move approvals to another manager, take over a reserved payment, and switch off a person who leaves.

## Step 1 — Anita is on leave

> Anita Desai approves Vikram Singh's requests, and she is on leave for two weeks. Priya Sharma, the administrator, makes sure nothing waits for her.

*Priya signs in; All requests; ring the two cards waiting on Anita.*
> All requests shows who each request is waiting on. Two of Vikram's requests are waiting on Anita.
> Priya does two things. First, she sends Vikram's new requests to someone else. Then she moves the two that are already waiting.

## Step 2 — Changing a default approver

Under the transition: open Users.

*Ring Vikram's row.*
> On the Users screen, the Default approver column shows where each person's requests go.

*Edit on Vikram; choose Rajesh Iyer; ring the field.*
> In Vikram Singh's Edit panel, she chooses Rajesh Iyer, the managing director, as his default approver.

*Save user; ring Vikram's Default approver cell.*
> From now on, Vikram's new requests go to Rajesh. When Anita is back, Priya changes it back the same way.
> This does not move requests already sent. Those stay with Anita, so Priya moves them next.

## Step 3 — Moving a pending approval

*All requests; open the binding wire request; ring Reassign approval.*
> She opens the first request, for ₹46,500. At the bottom is Reassign approval.
> Only the approver, or an administrator, sees it. Anita could also have moved them herself before her leave.

*Click it; choose Rajesh Iyer in Send it to; type the reason; ring the sheet.*
> She chooses Rajesh, and writes why. The list offers only people who can approve, never the person who raised the request.

*Reassign → Approvals; ring the notice.*
> The request keeps its number and its history. Rajesh is told, and the reminder clock starts again.
> She moves the second request the same way.

*Open the dewatering pump request; Reassign approval; Rajesh; reason; Reassign. All requests; ring both cards.*
> Both are now waiting on Rajesh, in his Approvals.
> If one is urgent, Rajesh is now the one who can give his yes by phone.

## Step 4 — A payment reserved by someone who is away

Under the transition: sign in as Suresh Menon; open the Accounts queue on Processing.

> Now Accounts. Meera Nair reserved the crane hire request, for ₹1,15,000, to pay it. Then she was called away.
> While it is reserved, nobody else can pay it. Suresh Menon, the Accounts Manager, opens the Processing tab.

*Ring the row (Reserved by Meera Nair, Reassign).*
> It says Reserved by Meera Nair. As Accounts Manager, Suresh can reassign it.

*Click Reassign; ring What do you want to do.*
> He has two choices. Release it puts the request back in the queue, for anyone in Accounts. Reassign to someone else hands it to one person.

*Ring the red banner.*
> First, he checks with Meera that she has not started the transfer in the bank. Otherwise it could be paid twice.

*Reassign to someone else; Reassign to Suresh Menon; reason; tick the confirmation.*
> He takes it over himself, writes why, and confirms that no payment was started.

*Reassign → request page; ring the head (With Accounts — taken by you).*
> It is now his to pay, and Vikram and Anita are told.
> If Meera knows she will be away, she can release it herself first, with Release reservation on the request. Only an Accounts Manager or an administrator can move someone else's.

## Step 5 — When someone leaves

Under the transition: sign in as Priya; open Users.

> Last, when someone leaves for good. Kavya Reddy, the office administrator, leaves Sunrise today. Video 3 of the setup series showed where this is done.

*Edit on Kavya; untick Active; ring it.*
> Priya opens Kavya's Edit panel, unticks Active, and selects Save user.

*Save user; ring Kavya's Status (Inactive).*
> Kavya can no longer sign in, but her name stays on everything she did.
> If anything were still waiting on her, DOSA would list it first: requests for her decision, payments she reserved, and people she approves for. Move those the way you just saw, then deactivate.

## Closing card (narrated)

Ticks: Changed Vikram's default approver while Anita is on leave · Moved two waiting approvals to Rajesh,
with a reason · Took over a payment Meera had reserved, after checking nothing was paid · Switched off Kavya,
who left, and kept her history

> In this video, you kept work moving while people were away, and when someone left.
> Always write a clear reason. It goes on the request's history, so everyone knows why the work moved.

Next: video 34, *Changing budgets during the year*.
