# CR-01 · Paid on verbal approval: spec

**Date:** 27 Nov 2026 · **Source:** client QA doc of 24 Nov 2026 (REQ-CR-01), plus decisions the user made in chat on 26–27 Nov.
**Design:** `mockups/change-requests/cr-01-urgent-early-payment.html` (rev 4). Its screens and wording are the target. This spec replaces the mock's section 5 ("Data and model changes") with a simpler model; see the "Model" section below.

## The in-house process being replicated

1. A requester raises a request. Later they find the approver will be unavailable for a while.
2. They phone the approver (or ask in person) and get a verbal OK.
3. They convert the request to **urgent** and get Accounts to pay it on that verbal approval.
4. When the approver is back, they **record the approval** from their own login.

Rejection after a verbal approval doesn't happen in practice (user, 26 Nov). So the design has no reject, return or recover path once Accounts has acted on a verbal approval.

## Behaviour

### B1 · Requester marks a request urgent and records the verbal approval
- **Where:** the request page has a new action, **Mark as urgent**, shown to the request's own requester while the request is `pending`. If the request is already urgent, the button reads **Record verbal approval** and opens the same window.
- **The window collects:**
  - the urgency reason. It follows the existing urgency-reason policy (`urgencyMode`): required, free or disabled. If the policy is "disabled", the action is not offered and the store refuses it.
  - an optional section, "<Approver> is unavailable and approved this verbally". If ticked, it requires:
    - **how**: one of `phone`, `in_person`, `message`
    - **date**: a local calendar day, defaulting to today. It can't be in the future or before the local day the request was submitted.
    - **note**: optional, at most 500 characters
- **Who can do it:** only the requester, and only while the request is `pending`. Any other status or actor is refused.
- **What is saved:**
  - `urgent=1`, `urgency_reason`, and the verbal fields, with `verbal_recorded_by` set to the requester
  - an audit row with action `mark_urgent`. Its summary says whether the request was normal before ("(was normal)"), and includes the reason and the verbal approval: "from <approver> by phone, 18 Nov 2026".
- **Repeat use:** the window can be used again while the request is `pending`, for example to add a verbal approval later or to correct one. Each save writes a new audit row.
- **Notifications:**
  - if a verbal approval was recorded, the new event `request_verbal_approval` goes to the approver and the Accounts group
  - otherwise, if the request just became urgent, the existing `request_urgent` event goes to the approver (it is pending, so today's audience rule already sends it to the approver only)

### B2 · Editing a request into urgent alerts the approver
When the existing Edit page saves a pending request whose `urgent` changes from 0 to 1, the `request_urgent` event fires as well as `request_edited`. The Edit page gets no verbal-approval fields; the Mark as urgent window is the only place to record one.

### B3 · Accounts pays on verbal approval
- **Permission:** a new grant, `payment:pay_verbal`. Migration v21 gives it to the system Accounts and Administrator roles. Administrators can narrow it, as with any grant.
- **Accounts queue:** a new tab, **Urgent · verbal approval**, lists requests that are `pending AND urgent=1` within the viewer's request scope, sorted by submission. It appears only to people holding `payment:pay_verbal`. Each card shows the verbal approval if one was recorded ("Verbal approval from Kavita Rao by phone, 18 Nov (recorded by Arun Mehta)"). If none was recorded it says "No verbal approval recorded yet".
- **Pay on verbal approval:** opens a confirm window.
  - It shows the recorded verbal approval and a required tick box: "I've checked this verbal approval".
  - If no verbal approval was recorded, the window asks for how, date and note instead. Accounts recorded the approval, so `verbal_recorded_by` is the accountant.
  - Confirming sets, in one guarded UPDATE `WHERE status='pending' AND urgent=1`:
    - `status='processing'`, `processing_by=actor`, `processing_at=now`
    - `approved_amount=amount`, `approved_by=manager_id`, `approved_at=now`
    - `paid_on_verbal=1`, `verbal_checked_by=actor`
  - It then sends the accountant to the existing payment entry screen for that request.
  - It writes the audit action `reserve_verbal`.
  - It fires the new event `approval_to_record` to the approver and the requester.
  - **Refused when:**
    - the actor is the requester
    - the actor lacks the grant (handler and store both check)
    - the request is out of the actor's request scope (`paymentRequestScopeTx`)
    - the request is not pending or not urgent
    - the tick box is unticked
- **Recording the payment:** the existing `RecordPaymentForRequest` applies unchanged, with one difference. For a `paid_on_verbal=1` request, the "payment date cannot precede approval" check compares `paid_on` with `verbal_on`, not with `approved_at`. The ceiling is the approved amount, which equals the requested amount, so installments, partial settlements and holds behave as for any approved request. The payment entry screen shows a warning banner: "<Approver> hasn't recorded their approval in the app yet. Verbal approval: …".
- **Release:** releasing a `paid_on_verbal=1` reservation that has no payments sends the request back to `pending`, not `approved`. It clears:
  - `approved_amount`, `approved_by`, `approved_at`
  - `paid_on_verbal`, `verbal_checked_by`

  The verbal fields the requester recorded are kept.

### B4 · Late recording after an in-app approval (the client's PR-2026-000026 case)
- **Case:** an urgent request that was approved in the app the normal way, and whose payment actually went out earlier on a verbal approval.
- **What Accounts can do:** someone with `payment:pay_verbal` can tick **Paid earlier on verbal approval** on the payment entry screen and give how and date.
- **What happens:**
  - The request gets `paid_on_verbal=1` and the verbal fields (recorded and checked by the accountant), and `approval_recorded_at = approved_at`, because the approval is already in the app.
  - The date check then compares `paid_on` with `verbal_on`.
  - It is refused for non-urgent requests and without the grant.

### B5 · The approver records the approval
- **Who sees it:** a request with `paid_on_verbal=1 AND approval_recorded_at IS NULL` is "approval to be recorded". It is in the approver's **needs me** bucket and on the Approvals page.
- **Request page:** the approver sees a warning banner, "Paid ₹X on <date> on your verbal approval" (or "Accounts is paying this on your verbal approval" before any payment), with one action, **Record approval**.
- **Record approval** (POST, grant `approval:approve`):
  - **Allowed for:** the request's current `manager_id`, never its requester. The request may be in any status except `cancelled`.
  - **Saves:** `approval_recorded_at=now` and `approved_by=actor`, plus an audit row with action `record_approval`. The summary reads "<actor> recorded their approval for ₹X. Recorded N days after payment; verbal approval given D." N is the local day of recording minus the earliest `paid_on`. With no payment yet it reads "Recorded before payment".
  - **Refused when:** there is nothing to record, or the approval was already recorded.
  - **Notifications:** none beyond the in-app history. The existing settled emails have already gone out.
- **Reminders:** the pending-approval reminder job also covers "approval to be recorded" requests, at the same thresholds and with the same `reminder_pending` event.
- **Reassignment:** an administrator can reassign the approval while it is unrecorded. `ReassignRequest` treats "approval to be recorded" as reassignable whatever the status.

### B6 · Display
- **Status pills:**
  - While "approval to be recorded", the request's status pill reads **Paid · approval to be recorded** if any amount is paid, otherwise the usual status.
  - Every `paid_on_verbal=1` request also shows a **Paid on verbal approval** pill: on the request page header, the requests list card, the payment detail and the ledger row.
- **Request history:**
  - new entries for `mark_urgent`, `reserve_verbal` and `record_approval`, each with its own dot
  - `mark_urgent` uses the warn dot "!"
  - `reserve_verbal` uses the brand dot "◷"
  - `record_approval` uses the ok dot "✓"
- **Payment detail:** shows Verbal approval (approver, how, date), Recorded by / checked by, and Approval recorded (date and gap, or "To be recorded").
- **Payments ledger:** a filter option "Paid on verbal approval". CSV export gains the columns:
  - Paid on verbal approval
  - Verbal approver
  - How
  - Verbal approval date
  - Recorded by
  - Checked by
  - Approval recorded
  - Gap (days)
  - Verbal note
- **Manual:** the error-messages entry for "payment date cannot precede approval" mentions the verbal-approval route.

## Model (replaces mock section 5)

**Migration v21 `verbal_approval`:**
- **New columns on `payment_requests`:**
  - `verbal_how TEXT NOT NULL DEFAULT ''`: `''`, `phone`, `in_person` or `message`
  - `verbal_on TEXT`: local YYYY-MM-DD, NULL when none
  - `verbal_note TEXT NOT NULL DEFAULT ''`
  - `verbal_recorded_by INTEGER REFERENCES users(id)`
  - `verbal_checked_by INTEGER REFERENCES users(id)`
  - `paid_on_verbal INTEGER NOT NULL DEFAULT 0`
  - `approval_recorded_at TIMESTAMP`
- **Grant:** `INSERT OR IGNORE` of `payment:pay_verbal` for the system roles Accounts and Administrator, following the v5 pattern.
- **Notification settings:** `seedNotificationSettings` adds two events after the existing ones:
  - `request_verbal_approval`. Label "Verbal approval recorded", audience "Approver + Accounts group", IncludeManager and IncludeAccounts set. Subject "URGENT: {{number}} can be paid on a verbal approval — {{amount}} to {{payee}}".
  - `approval_to_record`. Label "Paid on verbal approval — approval to record", audience "Approver + requester", IncludeManager and IncludeRequester set. Subject "{{number}} is being paid on your verbal approval — record your approval".

  Body text follows the mock's emails. The `request_verbal_approval` audience must not drop Accounts on a pending request: the `audienceFor` urgent rule applies only to `request_urgent`.

**Other model changes:**
- **Vocabulary:** `resourceActions["payment"]` gains `pay_verbal`. `internal/app/permmap.go` gets its label, "Pay urgent requests on verbal approval".
- **`Request` struct:** gains `VerbalHow`, `VerbalOn`, `VerbalNote`, `VerbalRecordedBy *int64`, `VerbalRecordedByName`, `VerbalCheckedBy *int64`, `VerbalCheckedByName`, `PaidOnVerbal bool` and `ApprovalRecordedAt *time.Time`, plus a method `ApprovalToRecord() bool`. `requestSelect` and `scanRequest` read the new columns, joining users for the two names.
- **Statuses:** no new ones, and `legalTransitions` is unchanged. A verbal payment uses `pending → processing` through its own guarded UPDATE, the way the reservation code already moves requests in and out of `processing`.
- **Budget:** no grid or budget changes. Payments count on `paid_on` as today.

**Why not the mock's two new statuses:** with a stand-in approval plus a flag, every existing payment rule (ceiling, installments, partials, holds, month locks, settlement notices) works unchanged. Edit, withdraw, return, reject and cancel need no new refusals, because the request leaves `pending` the moment Accounts acts. Two new statuses would have touched the status table, every status switch, lists, pills and refusals. The behaviour people see is the same.

## Security and integrity rules
- Every rule is enforced in the store inside the write transaction. Handlers only reflect them. Permission flags are passed into the store the way `ReassignReservation(authorized)` does it, and the store fails closed.
- A requester can never pay or approve their own request: `PayOnVerbalApproval` refuses actor == requester, and `RecordApproval` refuses actor == requester.
- All POSTs go through the existing `write(...)` route wrapper (CSRF plus permission).
- The verbal fields can't be changed once `paid_on_verbal=1`: `MarkUrgent` requires `pending`.
- Payments stay immutable.

## Out of scope
- The approver "away until" status.
- The MD or another senior person giving the verbal approval (open question 2 on the mock). The verbal approver is always the assigned approver.
- Choosing a different approver from the Mark as urgent window. The window links to Edit, which already allows it.

## Done means
- `make vet test` passes.
- Both Playwright suites pass on separate databases.
- New store, app and e2e tests cover every rule above, and each was seen failing before its code was written.
- The whole flow has been driven in the browser:
  - requester marks urgent with verbal approval
  - Accounts pays on verbal approval
  - approver records the approval
  - history, ledger filter and CSV checked
- Merged to `main`. Not pushed and not deployed without the user's go-ahead.
