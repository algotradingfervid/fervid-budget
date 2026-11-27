# Accounts Manager review, deductions and statutory payments (CR-03 + CR-05)

Status: design, agreed with the product owner on 2026-11-27 in conversation. Not built.
It replaces the CR-03 and CR-05 mock-ups (`mockups/change-requests/cr-03-*`, `cr-05-*`) where they disagree.

## 1. Intent

The client's Accounts team has four people. One of them is a senior accountant, who handles all statutory and banking work and guides the other three. The product owner wants the app to follow how that team actually works:

1. Management approves a payment request, as today.
2. The **Accounts Manager** (the senior accountant) looks at every approved request and decides what actually goes to the bank. They decide what is cut for TDS, TCS, GST or any other statutory deduction.
3. The Accounts Manager assigns the request to one Accounts colleague.
4. That colleague transfers the net amount, records the bank entry and closes the request.

Statutory dues (TDS, TCS, GST, EPF, ESI, professional tax and so on) are paid through the same app. The Accounts Manager raises a request and management approves it. **Management must approve because paying a statutory due is a cash-flow decision.** Management may choose to delay and accept a penalty.

Each month the app shows the TDS and TCS **deducted** on payments next to the TDS and TCS **paid** to the government. **This is a comparison for reporting only.** Nothing is enforced, matched or blocked. If the senior accountant sees a gap, correcting it is their job. Rules may be added later, once real data has gone through.

## 2. Goals, non-goals, anti-goals

**Goals**
- Every manager-approved request goes to an Accounts review stage first. Nothing reaches the colleagues any other way.
- The Accounts Manager records the deductions on each request. The app shows the net amount to transfer and assigns the request to one person.
- The request settles at the **full approved amount**: what went to the bank plus the deductions. The budget counts the full amount in the month of the bank transfer.
- A Statutory payment request type, raised only by the Accounts Manager or an admin and approved by management. It can be **split across several projects** in one request.
- A monthly TDS/TCS comparison report: deducted on payments versus paid to the government.

**Non-goals**
- Paying TDS to the government is not linked to individual vendor payments. The app does not reconcile challans line by line or enforce any match.
- The app does not calculate tax. The TDS section and rate stored on the vendor are only a suggestion the Accounts Manager can accept or change.
- No configurable workflow builder or approval chains per type.
- The "Other expense" card from the CR-03 mock-up (food, office basics) is parked as a separate small item.
- No automatic reassignment when an assignee is away.

**Anti-goals** (failures even if the feature technically works)
- TDS counted twice in a project's budget: once on the vendor payment and again when the TDS is paid to the government.
- A request looking "short paid" or needing a write-off reason just because TDS was deducted.
- A colleague changing the deductions the Accounts Manager decided.
- Requests getting stuck with no way through when the Accounts Manager is absent. An admin must always be able to act.

## 3. Decisions (made by the product owner in conversation)

| # | Decision |
|---|---|
| D1 | **The Accounts Manager is a person.** The senior accountant gets a new role that bundles new permissions. It is not hard-wired. |
| D2 | **Every manager-approved request goes to Accounts review.** There is no bypass for small or simple payments. |
| D3 | **In review, the Accounts Manager enters the deductions,** of any kind (TDS, TCS, GST, other), then assigns the request to one colleague (or to themselves). |
| D4 | **A request settles at the full approved amount:** bank transfer plus deductions. The budget counts the full amount. Government settlement of TDS is outside this request. |
| D5 | **Statutory payment is a request,** raised by the Accounts Manager and approved by management (a cash-flow decision). Then it follows the same review → assign → pay path. |
| D6 | **Statutory types tied to employee costs count in the project budget:** EPF, ESI and professional tax. All employees are billed to projects; head-office staff sit in a "Headquarters" project. **TDS, TCS and GST do not count** in the budget, because the vendor payment already counted the TDS and GST is a tax settlement. |
| D7 | **One statutory request can be split across several projects:** one challan, one approval, one bank payment, with each project's head charged its share. |
| D8 | **Only TDS and TCS are compared** (deducted versus paid). GST, EPF, ESI and professional tax are only listed and reported. |
| D9 | **The comparison is for reporting only.** There are no rules and no enforcement. |

## 4. Calls made by Claude (stated to the product owner; not objected to)

| # | Call |
|---|---|
| C1 | **Approach:** a new `accounts_review` status (approach 1 below). |
| C2 | **The Accounts Manager can assign a request to themselves.** |
| C3 | **The colleague transfers the net amount and cannot change the deductions.** If the bank amount must differ, they send the request back to the Accounts Manager. The existing release action, returning to review, does this. |
| C4 | **If the Accounts Manager finds a problem, they send the request back to the approving manager** with a comment. The request returns to `pending` with that approver. They cannot reject outright, because management owns the decision to pay. |
| C5 | **Urgent payments on verbal approval (CR-01) also pass through the Accounts Manager.** They sort first in the review list. See §7.4. |
| C6 | **Requests already approved or being processed at go-live stay where they are.** Only approvals made after go-live enter Accounts review. |
| C7 | **Only the Accounts Manager (and an admin) can see the Statutory payment card.** |
| C8 | **A statutory payment has no single project or head of its own.** Employee-related types carry split lines; TDS, TCS and GST carry none. |
| C9 | **The comparison is per company per month,** with the project split of deductions shown as a drill-down. |
| C10 | **Which month each side counts in.** "Deducted" counts in the month of the vendor's bank transfer. "Paid to government" counts in the statutory request's **period**, not the month it was paid. So October's TDS paid on 7 November sits beside October's deductions. Period is compulsory for TDS and TCS. The interest or penalty part is **excluded** from the comparison and shown in its own column. |
| C11 | **Verbal pay-out now needs Accounts Manager rights.** It requires `accounts_review:approve` as well as `payment:pay_verbal`. The plain Accounts role keeps its v21 grant, but that grant alone no longer lets anyone use the verbal action. No migration removes a grant. |
| C12 | **Income tax** (company tax, paid by quarter or year) is **outside the budget** and has no split lines, like TDS, TCS and GST. A penalty follows its category: on EPF, ESI or professional tax it counts on the split heads; on TDS, TCS, GST or income tax it stays outside the budget and shows in the register's penalty column and its totals. |
| C13 | **Statutory requests without a project.** The Accounts Manager picks the approver like on any request, from the people who hold approval rights. Validation has a no-head path for statutory categories that sit outside the budget: the approver check uses the global approval permission, not a head's scope. These requests show in request lists, the Approvals list, Accounts review and the queue. They never show in the variance grid, and a project filter leaves them out. |
| C15 | **A switch turns Accounts review on.** It is an app setting, `accounts_review_enabled`, shown in Configuration as "Accounts review before payment". It defaults to **off**, both on existing databases and in the test fixtures. An admin turns it on once the Accounts Manager role has been given to someone. While it is off, approval works as it does today. While it is on, D2 applies to every approval. Statutory payments, deductions and reports work either way. This also covers C6 cleanly, and it avoids a period where review items wait with no Accounts Manager. |
| C16 | **How a payment's amount is stored.** `payments.amount` stays the **settled (gross) amount**, ₹1,00,000. A new `payments.deductions_total` holds ₹2,000, so the bank amount is `amount − deductions_total`. Every existing sum (budget grid, request paid, vendor paid, settlement) therefore counts the gross amount with no change. Only screens that show money leaving the bank (payment register, payment detail, payment entry) show the bank amount and the deductions. A split statutory payment stores `payment_splits(head_id, amount)` lines, and the grid charges those lines to their heads in place of `payments.head_id`. Statutory payments outside the budget are stored with `head_id` NULL. |
| C14 | **Deductions lock once any payment exists.** A later review after a partial payment only reassigns. Deductions are stored per payment and are only ever carried by the first payment, so they cannot be counted twice. |

## 5. Approaches considered

1. **A new "Accounts review" stage.** *Chosen.* This adds a status between `approved` and the payment work. The deductions live on the request, assignment reuses the existing reservation code, and payments carry their deductions. Labels are clear ("Accounts review", "Assigned to Lakshmi"), and the existing hand-over, release and stale reminders keep working.
2. **Reuse "take".** Only the Accounts Manager could reserve requests, then they would reassign them. It is cheaper by about 2 days. But the deductions have nowhere to live before payment, and every request would read "taken by the Accounts Manager" while it waits for review. Rejected as unclear.
3. **A configurable workflow builder.** Far beyond the need, and it would take weeks. Rejected.

## 6. How it works today (verified in code)

- **Statuses:** `internal/store/request_transitions.go:46-71`. `processing` is moved by the Accounts code with its own guarded UPDATEs. The status column only forbids `'draft'`, so a new status needs no table rebuild.
- **Manager approval:** pending → approved (`ApproveRequest`, request_transitions.go). Accounts reserves a request with approved → processing, setting `processing_by` (`internal/store/accounts_queue.go`). Release and reassign already exist, with a reason, an audit row and a notification.
- **Payment entry:** `internal/app/templates/payment_entry.html:206` currently says "Deductions such as TDS or retention were handled outside this system." A short payment that closes the request needs a written reason (`accounts_queue.go:366`).
- **Budget actuals:** `internal/store/grid.go:26-28` sums `payments.amount` by `payments.head_id` in the month of `paid_on`, and skips recoverable payments. Reports are built from the grid.
- **Vendors:** they already store `tds_section` and `tds_rate` (`internal/store/vendors.go:40`).
- **Latest migration:** v21 (CR-01). The audit e2e specs pin the permission count (67) and the notification event count (25), so any new grant or event must update `tests/e2e/audit-a-*` and `audit-f-*`.
- **Roles are data:** migrations add grants and never reseed (`migrations.go:600-603`).

## 7. Design

### 7.1 Workflow

```
pending --manager approves--> accounts_review --AM: deductions + assign--> processing (assigned to X) --> completed
                                    |  \--AM: send back (comment)--> pending (same approver)
                                    \--requester asks to cancel--> cancellation_requested (declined -> back to accounts_review)
processing --assignee releases (reason)--> accounts_review
```
- The old pending → approved step becomes pending → accounts_review for every approval made after go-live. The `approved` status stays for in-flight rows (C6) and is still handled everywhere it is today.
- The Accounts Manager approves and assigns in one action. That sets `status='processing'`, `processing_by=assignee`, `assigned_by=AM` and `accounts_reviewed_by/at`.
- The deductions are saved on the request in the same transaction.
- One write transaction (`beginWriteTx`) with a guarded `UPDATE … WHERE status='accounts_review'`. All eligibility and permission checks are read inside that transaction (see the payment-concurrency lesson). If two Accounts Managers act at once, the second sees "Already decided by X".
- Release (C3) returns a request to `accounts_review`, not to an open pool. Once launched, there is no open pool for new requests.
- Today's "continue after a partial payment" step reopens the request to the open pool. Under this design it returns to `accounts_review`.
- Edits after an approval still go back to the manager as today. A stale review form is refused through the existing decision-revision token.

### 7.2 Deductions

- **Where they live:** a deduction line has a kind (`tds`, `tcs`, `gst`, `other`), an optional section (for example "194C"), an optional rate, an amount in paise, and an optional note.
- **Entering them:** the Accounts Manager enters the lines on the review screen. For a vendor with a TDS section and rate on file, one TDS line is pre-filled from the gross amount. The Accounts Manager confirms it or changes it.
- **Net to transfer** = approved amount − sum of deductions. It must be greater than 0. A deduction cannot be negative.
- **Payment entry:** the assignee sees the gross amount, each deduction and the net amount to transfer. They enter the bank amount and reference. The deductions are read-only for them.
- **What the payment records:** the bank amount plus a copy of the request's deductions, so each payment's deductions are fixed in history.
- **Settlement** compares the approved amount against bank amount plus deductions. With no shortfall, the request is fully settled, and no short-payment reason is asked for.
- **Budget actuals:** the grid adds the deductions to the payment amount, so the head shows the full ₹1,00,000 in the month of the bank transfer.
- **Partial payments:** the deductions go with the first payment and are then locked (C14).
- **TCS direction is an open question** (§10). Until it is answered, TCS is treated like TDS, as an amount withheld from the transfer.

### 7.3 Statutory payment request type

- **The card:** a new type `statutory`, whose picker card appears only to holders of the new `request:create_statutory` permission (Accounts Manager and admin).
- **Fields:**
  - category (TDS, TCS, GST, EPF, ESI, professional tax, income tax; held in a seeded, admin-editable master, built like the recoverable categories)
  - period (a month, or a quarter or financial year for income tax)
  - authority paid (free text, pre-filled from the category)
  - statutory due date (reuses `needed_by`)
  - amount
  - "of which interest / penalty" (0 ≤ penalty ≤ amount)
  - optional challan or reference
  - purpose and attachment
  - approver (management, chosen as for any request)
- **Employee-related categories** (EPF, ESI, professional tax; set per category with a `budget_scope` flag) need **one or more split lines** (project → head, amount). The lines must add up to the amount, and each head must belong to its project. In the budget, each head is charged its line's share in the month paid.
- **TDS, TCS, GST and income-tax categories** have no split lines and never count as budget spend (C12, C13).
- **Flow:** it goes through approval, Accounts review and assignment like any other request. Statutory requests usually carry no deductions.
- **After payment:** the challan or reference is taken from the payment reference if the request's own field is empty.
- **Duplicates:** the same category and period raised twice shows the duplicate warning, and needs an override reason to go ahead.

### 7.4 CR-01 verbal approval

Today Accounts pays an urgent request on verbal approval straight from `pending` (`payment:pay_verbal`). Under this design that action belongs to the Accounts Manager: the route requires `accounts_review:approve` as well (C11). In one step, the Accounts Manager records the verbal pay-out decision, enters the deductions and assigns it. The request goes from pending to processing, as CR-01 already does, keeping `paid_on_verbal=1`. The rest of CR-01 is unchanged ("approval to record", reminders). In the review list these requests sort first, under an "Urgent · verbal approval" marker.

### 7.5 Lists and screens

- **Accounts review** (nav item with a count, for `accounts_review:approve` holders):
  - The list of requests waiting, with urgent and verbal ones first, then the oldest.
  - Each row shows the payee, the head, the amount, the approver and how long it has waited.
  - Detail panel: a check-before-you-approve summary, the deduction lines editor, the net amount, and an assignee picker showing each active Accounts user's current open count. Then the actions "Approve & assign" and "Send back".
- **Accounts queue:** a tab **Assigned to me** (today's "reserved by me", relabelled), showing the net amount to transfer and the Accounts Manager's note. An Accounts colleague can no longer take requests from an open pool. The pool only drains the in-flight `approved` rows from before go-live.
- **Status labels:**
  - "Accounts review"
  - "With Accounts — assigned to X by Y"
  - "With Accounts — taken by X" stays for self-reserved in-flight rows
- **Request detail:** shows a deductions block (gross, each deduction, net) once review is done.
- **History:** every step writes an audit row whose summary starts with the actor's name. For example: "Priya Nair approved it for payment with TDS ₹2,000 (194C) and assigned it to Lakshmi Iyer".
- **Reports → Statutory:**
  1. the statutory payments register (category, period, projects, due date, paid date, reference, amount, penalty, status: paid on time / paid late / due / overdue);
  2. the **TDS/TCS comparison** by month (deducted on payments | paid to government | difference), with the deductions drilled down by vendor and project. Both export to CSV.
- **Phones:** every screen works at 390 px, as the rest of the app does.

### 7.6 Permissions, role, notifications

- **New permissions:**
  - `accounts_review:approve` (approve and assign)
  - `accounts_review:return` (send back)
  - `reservation:assign`
  - `request:create_statutory`
  - grants for the statutory category master
- **The admin** gets them all.
- **A new editable starter role, "Accounts Manager":**
  - all of the new permissions above
  - `reservation:reassign` and `reservation:release`
  - `payment:pay_verbal`
  - everything the Accounts role has
- **Accounts colleagues:** the plain Accounts role keeps `payment:process` and loses only the ability to self-reserve new review-stage work. That happens naturally, because nothing new reaches the `approved` pool.
- **Notifications:**
  - Manager approval now notifies Accounts Managers (event `accounts_review_needed`), not the whole Accounts group.
  - Assignment notifies the assignee personally (`request_assigned`).
  - Send-back notifies the approver and the requester.
  - The stale reminder for an assigned request also goes to Accounts Managers.
- **Pinned counts:** update the audit specs' permission and event counts.
- **If no active user holds `accounts_review:approve`,** the admin dashboard shows a warning while review items are waiting.

### 7.7 Data (migration v22, additive only)

- **`payment_requests` gets new columns:** `accounts_reviewed_by`, `accounts_reviewed_at`, `assigned_by`, `assign_note`, `statutory_category`, `statutory_period`, `challan_ref` and `penalty_amount`.
- **New tables:**
  - `request_deductions(request_id, kind, section, rate, amount, note, sort)`
  - `payment_deductions(payment_id, kind, section, amount)`
  - `request_splits(request_id, project_id, head_id, amount)`
  - `statutory_categories(code UNIQUE, name, period_kind, budget_scope, default_authority, active, sort)`, seeded
- **Grants, role and notification rules:** inserted the same way as earlier migrations.
- **Split statutory requests:** when paid, the payment records one allocation per split line, so the grid stays "sum by head". The builder chooses whether these are allocation rows or one payment row per line sharing a reference. Either way, voiding and the payment register must still treat it as one bank payment.
- **Rehearse on a copy of the production database** before deploying, as with v21.

## 8. Edge cases

| Case | Handling |
|---|---|
| The Accounts Manager is also the requester or the approver | The store refuses the review for that request. Another Accounts Manager or an admin must act. A statutory request the Accounts Manager raised is fine to review, because management approved it. |
| The assignee is deactivated, or holds no `payment:process` | They are not offered in the picker, and the store refuses inside the transaction. Deactivating a user who holds assigned requests lists those requests with a prompt to reassign them. |
| The assignee is away | The 24-hour stale reminder goes to the assignee and to the Accounts Managers, who reassign manually. Nothing moves automatically. |
| Deductions entered, then the request is sent back and re-approved | Send-back deletes the deductions (R3), so the next review starts again from the vendor suggestion. |
| A void after payment | The payment's deductions are voided with it, and the budget and comparison drop both. |
| A penalty paid on a statutory request | Counted in the payment and in the budget for employee-related types. The register shows the penalty separately. |
| The period was already paid, and an arrears top-up follows | The duplicate warning appears and can be overridden with a reason. |
| A split line on an inactive head | Refused for new requests, as for any head. |

## 9. Testing and done

- **Test-driven:** store tests first, written as table tests. They cover every new transition, allowed and refused; deduction rules (net > 0, no negatives, read-only for the assignee); split lines adding up to the amount; budget actuals counting the gross amount once; TDS/TCS/GST statutory payments not counting as spend; EPF splits landing on each head; and concurrency (two Accounts Managers approve at once: exactly one wins, and nothing locks up).
- **Migration:** v22 runs twice with the same result, and a v21 database with approved and processing rows upgrades untouched.
- **App tests:** the route permission matrix, each screen variant, and the CSV columns.
- **Playwright** (its own database): manager approves → Accounts Manager deducts TDS and assigns → colleague pays the net amount → the request is completed at the full amount and the variance grid shows the gross amount. Also: a split EPF statutory request from raise to pay; send back; release back to review; and the 390 px phone view. Update the audit suites' pinned counts.
- **Browser check** on desktop and phone. Then a **narrated demo video** (`tests/demo/`) covering the whole flow.
- **Development is done by fresh agents** working from a written plan.

## 10. Open questions for the client's senior accountant (do not block the build)

1. **TCS direction.** When a vendor charges TCS, does the company pay it on top of the invoice (it raises the transfer) or withhold it (like TDS)? The default is withheld, like TDS. If the answer is "on top", the deduction kind gains a sign.
2. **GST as a deduction.** Which GST does the Accounts Manager deduct on payments (for example GST-TDS)? It is recorded but not compared (D8).

## 11. Size

About 12–14 developer days: review stage and assignment (3), deductions on requests and payments plus the grid (2.5), statutory type, split lines and category master (3), reports and comparison (1.5), permissions, role, notifications and migration (1.5), tests, video and browser checks (2–3). Independent pieces for parallel agents are to be identified in the plan.

## 12. Rulings made during review (2026-11-27)

| # | Ruling |
|---|---|
| R1 | **Instalments:** with Accounts review on, an instalment payment returns the request to `accounts_review`. Any exit from `processing` clears `processing_by`, `assigned_by` and `assign_note`. |
| R2 | **Send back:** refused once any non-voided payment exists. The Accounts Manager releases or reassigns instead. |
| R3 | **Draft deductions:** send-back deletes them, so the next review starts again from the vendor suggestion. |
| R4 | **Reassigning:** reassigning Accounts-Manager-assigned work applies the same assignee rules as assigning. It needs `reservation:assign` or `reservation:reassign`, and it updates `assigned_by`. Approve & assign also needs `reservation:assign`. |
| R5 | **Statutory report detail:** totals stay visible to `report:view`. Individual rows, the drill-down and row-level CSV need `payment:view` and are filtered by the viewer's data scope. |
| R6 | **Split rounding:** the remainder goes to the largest line. A share is never negative and never exceeds its line. |
| R7 | **Locked deductions:** no suggested deduction line is shown once the deductions are locked. |
| R8 | **Verbal pay-out:** with review on, `/requests/{id}/pay-verbal` redirects to the review page. |
| R9 | **Roles screen:** it keeps T0's cell placement, with no new matrix rows. |
| R10 | **Display formats:** money uses the app's standard format (₹1,00,000.00), and dates use the app's date helpers. |
| R11 | **Amount limits:** deduction and split lines are capped at `money.MaxAmount` (100 crore = 100,000,000,000 paise) each, and their totals are checked for overflow. |
