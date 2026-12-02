# Video 5 — Budgets and monthly plans

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/05-budgets-and-monthly-plans.spec.ts`
Output: `output/tutorials/videos/05-budgets-and-monthly-plans.*` · Port 21201 (re-record round 5, 2026-12-02, app 19577fa); take 4 passed check-video at 344.9 s · Target length: 4–6 minutes

**Starting state** (`companyAfter(page, 4)`): rules, people, the three projects and ten heads. No budgets, no
monthly plans.
**Ending state** (what `afterVideo5` reproduces): this month budgeted with each head's `monthlyBudget`
(total ₹77,30,000) and **published**; next month made with **Create budget** → *Copy an existing budget* from this
month, saved as a draft and **published** (source shows this month); last month locked with `story.lockReason`.
On camera, Pune Metro's four heads are built in the planner (one line each, "Monthly allocation"); the other six
heads join the draft off camera at ₹0 (`planStoryHeads`) and get their amounts on **Budgets**. The result is the
same as `afterVideo5`, so `state.ts` is unchanged. This month and next stay **Open**:
video 8 pays today, and a locked month refuses payments.

The narration says "this month", "next month" and "last month", never a month name, so it stays true whenever
the video is recorded (months are worked out at recording time, as in `state.ts`).

Round 5 (19577fa) facts, checked in the running app 2026-12-02:
- A month with no plan: **Budgets** shows "There is no budget for <Month YYYY>." and no boxes; Home's **Budget events** tile shows "<Month YYYY> has no budget · Create this month's budget" (link `/budgets/new?month=…`).
- The blank planner needs a project, a head and a line per head: **＋ Add project** / **＋ Add expense head** open a dialog ("Choose an existing project/expense head", button **Add project** / **Add head**); new items arrive collapsed; **＋ Add line** gives "Line 1 description" and "Amount (₹)". Step 3's button for a new month is **Save as draft** ("This saves <Month> as a draft. Nobody else sees it until you publish it."); after it: "Draft saved. Publish it when it is ready." and the draft panel.
- Draft panel "Draft — not published": "Until it is published, the grid, reports, Home and approvers see no budget for <Month>. You can edit or delete a draft. Once published, the budget can be edited, but not deleted." Buttons **Publish**, **Delete draft**. Home then shows "<Month> is a draft · Publish it so it counts" (link `/budgets?month=…`). A draft month's **Budgets** has a box per head and **Save Budgets**.
- Publish sheet: "Publish the <Month> budget? · It goes live in the grid, reports and Home.", "Once published, the budget can be edited, but not deleted.", a list of projects/heads created in the draft with amounts (none here: video 4 made them all; "A head at ₹0 still goes live, as a ₹0 line."), tick "Yes, publish the <Month> budget", **Not yet** / **Publish budget**. Then "The <Month> budget is published. It can be edited, but not deleted."
- Delete draft sheet: removes the amounts and lines, and projects/heads created only for that draft (template checked; not used on camera).
- Monthly plans Status after publishing: *Published* (was *Open*).

Older facts checked against the running app (not just `docs/manual/admin/budgets.html` and `monthly-plans-and-locking.html`):
- Menu **Budget** group: **Variance grid**, **Budgets**, **Monthly plans**.
- **Budgets** opens on the current month; columns Project, Head, Status (*Active*), Budget, Actual, Used. Each active
  head has a box labelled "Budget for <project> / <head>", prefilled ₹0.00; **Save Budgets** at the foot. Plain digits
  (2500000) are accepted; after saving they show as ₹25,00,000.00 (a clean save just redraws the page, no banner).
  Saving also opens the month on **Monthly plans** (Source: Manual). Re-checked 2026-12-02 on bf70101:
  an emptied box is refused ("Not saved. Enter an amount, or 0 to clear this budget."), the others save and are
  marked *Saved*, and the banner counts only changed boxes ("9 budget changes were saved. 1 invalid budget amount was
  not saved; …"). A page opened before someone else changed the month's budgets is refused as stale (not shown).
- Planner (re-checked 2026-12-02): **Copy from** lists months by name ("December 2026") with "₹77,30,000.00 in the
  original month"; step 2 shows projects collapsed with head counts and "10 of 10 expense heads have a budget"; a locked
  month is refused at step 1 ("November 2026 is locked, so a budget cannot be saved for it. …"; not shown on camera).
- **Create budget** → *Create a monthly budget*: **Budget month**, *Start with a blank budget* / **Copy an existing
  budget**, **Copy from** (only months with a plan), **Continue to amounts →**, **Review budget →**, **Create budget**.
  After creating, the planner reopens with "Budget saved." The copied month's Source on Monthly plans is this month.
- **Monthly plans** row actions: **Grid**, **Budget**, **Payments**, **Report**. Status *Open* / *Locked*.
- **Variance grid**: top boxes Budget, Actual, Remaining, Used; columns Project, Head, Due, Budget, Actual, Remaining ₹, Used, Status, Action (no Remaining %, fits without sideways scroll; checked 2026-11-30). Due column (re-checked
  2026-12-02): a budgeted, unpaid head shows a pill *Upcoming* / *Due today* / *Overdue* with the day number under it,
  Status *Not paid*; a head with no budget shows "Usual day N", Status *No activity*. In a locked month that has ended,
  a budgeted head never paid reads *Not paid (closed)*; in a locked running month it reads *Locked*.
- Month Close on a month that has not ended shows a second warning: "<m> has not ended. N approved requests are still
  waiting for payment. Locking it stops Accounts recording payments dated <m> until it is unlocked." The confirm adds
  the same. Last month (ended) has neither. Month Close panel at the foot: **Lock reason** + **Lock Month**, which asks
  "Lock <month>? Budgets and payments will become read-only." (a browser confirm, not drawn in the recording).
  After locking: a *Locked* pill and "Month <m> is locked by Priya Sharma. Reason: …"; the panel offers **Unlock Month**
  with an **Unlock reason**.
- A locked month refuses budget changes and payments dated in it; reading and reports are untouched. Budgets do not
  block requests or payments (manual, budgets).
- Locking a month that has no plan opens it and locks it ("Locked only" on Monthly plans) — tried.

---

## Title card (narrated)

Bullets: Understand budgets, drafts and monthly plans · Budget this month, publish it, and copy it into next month ·
See budget against spending, and lock a finished month

> Welcome back. In this video, you budget Sunrise Infra's heads, publish the budget, and copy it into next month.
> You will also see where spending is tracked, and how to lock a finished month.

## Step 1 — Budgets and monthly plans, in plain words

Concept card (Budget · Monthly plan "All the budgets for one month. A draft until you publish it." · Variance grid · Locking).

> First, four ideas, in plain words.
> A budget is how much one head may spend in one month, like ₹25,00,000 for Cement and steel, on Pune Metro.
> A monthly plan is all of one month's budgets. It starts as a draft, and counts once you publish it.
> The variance grid sets each budget against what was actually paid.
> And locking closes a finished month, so nobody can change it.

## Step 2 — This month's budget, as a draft

The recording window starts on the sign-in page (the on-camera browser is a new, signed-out context, so
`startUrl: '/'` cannot skip it: take 3 failed on that).

> Sign in as before.

*Sign in → Home; ring the Budget events line "<month> has no budget".*
> Home reminds you that this month has no budget. Select Create this month's budget.

*Click it; ring Budget month and the start choice.*
> The planner opens on this month. Keep Start with a blank budget, and select Continue to amounts.
> A budget is made of projects, their heads, and lines. Select Add project, and choose Pune Metro.

*Add project dialog → Pune Metro Package 4 → Add project; open the project.*
> Under the project, select Add expense head, and choose Cement and steel. Then open it, and select Add line.
> Describe the line, and type its amount in rupees; no commas needed.

*"Monthly allocation", 2500000; ring the total ₹25,00,000.00.*
> The total adds up as you type. Add every other head the same way. Then select Review budget, and Save as draft.

*Review; Save as draft; ring the draft panel.*
> Saved, as a draft. Nobody else sees it, and it counts nowhere, until you publish it.

## Step 3 — Publishing the budget

Under the transition (off camera): the other nine heads join the draft with their `monthlyBudget` (planStoryHeads,
then a Budgets save, as `afterVideo5`); Home. (Round 5 take 1 ran 526 s with three more heads built in the planner
and six amounts typed on Budgets; take 2 ran 411 s; both cut.)

*Ring the Budget events line "<month> is a draft".*
> To save time, the other nine heads are already added. On Home, the reminder now says this month is a draft. Select it.

*Budgets; ring the draft panel.*
> Until you publish it, the grid, reports, Home and approvers see no budget for this month.

*Ring Delete draft (not pressed).*
> Delete draft would throw it away, with any project or head made inside it. Select Publish instead.

*The Publish sheet opens; ring "Once published…".*
> Once published, a budget can be edited, but not deleted.
> Tick the box, and select Publish budget.

*Tick, Publish budget; ring the published banner.*
> Published. It now counts everywhere.

## Step 4 — Planning next month

> Most months look alike, so you can copy this one into next month. Select Create budget.
> In Budget month, choose next month, then Copy an existing budget.
> Copy from offers this month, with its total. Select Continue to amounts.

*Ring the total (₹77,30,000.00).*
> Every head is copied with its amount, ready to change. Select Review budget, then Save as draft.

*Review, Save as draft; ring the draft panel.*
> Next month is saved as a draft. Publish it the same way.

*Publish → tick → Publish budget; ring the banner.*

## Step 5 — Where the budget is tracked

> Select Monthly plans, in the menu.
> Every month with a plan is listed, with its budget, what is paid, and what remains. Both are Published. Select Grid, on this month's row.
> This is the variance grid. At the top: the budget, what has been paid, what remains, and the share used.

## Step 6 — Locking a month

Under the transition: last month's variance grid, loaded directly (this also avoids the earlier filter-swap
`noscript` bug; the running-month warning is no longer shown, for length).

> Last, locking. A locked month takes no new payments or budget changes, but reports still cover it.
> Sunrise did not use DOSA last month, so lock it now, and nobody can date a payment there by mistake.

*Scroll to Month Close; ring it.*
> At the foot, under Month Close, type a reason; it goes into the audit log.

*Type `story.lockReason`.*
> Select Lock Month, and confirm.

*Accept the confirm; ring the locked bar.*
> Last month is locked, showing who locked it and why.
> If it ever needs a correction, unlock it here with a reason, then lock it again.

## Recap (closing card, narrated)

Ticks: Learned what a budget, a monthly plan and the variance grid are · Built this month's budget as a draft, then published it ·
Made next month's plan by copying this month · Locked last month, with a reason, before go-live

Next: Video 6 — Vendors and their bank details

> You budgeted and published this month, copied it into next month, and locked last month.
> Next, we add Sunrise Infra's vendors and their bank details. See you there.
