# Video 5 — Budgets and monthly plans

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/05-budgets-and-monthly-plans.spec.ts`
Output: `output/tutorials/videos/05-budgets-and-monthly-plans.*` · Port 21005 (re-record 2026-12-02) · Target length: 4–6 minutes

**Starting state** (`companyAfter(page, 4)`): rules, people, the three projects and ten heads. No budgets, no
monthly plans.
**Ending state** (what `afterVideo5` reproduces): this month budgeted on **Budgets** with each head's
`monthlyBudget` (total ₹77,30,000); next month made with **Create budget** → *Copy an existing budget* from this
month (source shows this month); last month locked with `story.lockReason`. This month and next stay **Open**:
video 8 pays today, and a locked month refuses payments.

The narration says "this month", "next month" and "last month", never a month name, so it stays true whenever
the video is recorded (months are worked out at recording time, as in `state.ts`).

Facts checked against the running app (not just `docs/manual/admin/budgets.html` and `monthly-plans-and-locking.html`):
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

Bullets: Understand budgets and monthly plans · Budget this month, and copy it into next month ·
See budget against spending, and lock a finished month

> Welcome back. In this video, you give each of Sunrise Infra's heads a monthly budget, and plan next month in a few clicks.
> You will also see where spending is tracked, and how to lock a finished month.

## Step 1 — Budgets and monthly plans, in plain words

Under the transition: the concept card (Budget · Monthly plan · Variance grid · Locking).

> First, four ideas, in plain words.

*Light Budget.*
> A budget is how much one head may spend in one month, like ₹25,00,000 for Cement and steel, on Pune Metro.

*Light Monthly plan.*
> A monthly plan is all the budgets for one month, together.

*Light Variance grid.*
> The variance grid sets each budget against what was actually paid.

*Light Locking.*
> And locking closes a finished month, so nobody can change it.

*All lit.*
> A budget does not stop anyone spending. It shows you early where spending runs ahead of plan.

## Step 2 — This month's budget

The recording window starts on the sign-in page.

> Sign in with your own password, as before.

*Sign in → Home.*
> Select Budgets, under Budget in the menu.

*Click Budgets; ring the Month box, then the budget boxes.*
> It opens on this month, with a box for every head. Type each amount in rupees; no commas needed.
> Every box needs an amount. For a head with no budget, type 0.

*Type the four Pune Metro amounts (2500000 · 600000 · 1500000 · 150000).*
> Now the Nashik Highway heads, and the head office.

*Type the six others (1800000 · 450000 · 200000 · 350000 · 60000 · 120000).*
> Then select Save Budgets.

*Click Save Budgets; ring Actual and Used.*
> Saved, and each amount now shows in rupees.
> Actual and Used fill in as payments are recorded. For now, they are zero.

## Step 3 — Planning next month

> Most months look alike, so you can copy this one into next month. Select Create budget.

*Click Create budget.*
> In Budget month, choose next month, then Copy an existing budget.

*Set next month; click Copy an existing budget; ring Copy from and its total.*
> Copy from offers this month, with its total. Select Continue to amounts.

*Click Continue to amounts; ring the total (₹77,30,000.00).*
> Every head is copied with its amount, and you could change any of them here.
> Select Review budget, check the total, then select Create budget.

*Click Review budget →, ring the total, click Create budget; ring "Budget saved."*
> Next month's plan is saved.

## Step 4 — Where the budget is tracked

> Select Monthly plans, in the menu.

*Click Monthly plans; ring the two rows.*
> Every month with a plan is listed, with its budget, what is paid, and what remains. Both are Open.

*Ring next month's Source (this month).*
> Next month names this month as its source. Now select Grid, on this month's row, to see where the budget is tracked.

*Click Grid; ring the four boxes.*
> This is the variance grid. At the top: the budget, what has been paid, what remains, and the share used.

*Ring the Due column.*
> Each head has a row. Due shows its usual payment day, marked Upcoming until then.
> Once that day passes with nothing paid, it is marked Overdue, as a reminder.
> In video eight, you will see the first payment land here.

## Step 5 — Locking a month

Under the transition: this month's variance grid.

> Last, locking. Once a month is over, and its payments are recorded and checked, you lock it.
> A locked month takes no new payments and no budget changes, but you can still see it, and reports still cover it.
> This month is still running, so leave it open.

*Scroll to Month Close; ring the "has not ended" warning.*
> At the foot of the grid, Month Close warns that this month has not ended.
> It also counts the approved requests still waiting for payment.

> But Sunrise did not use DOSA last month, so locking it now stops anyone dating a payment there by mistake.

*Scroll up; set Month to last month, Apply (the spec then reloads the same address: after the grid's filter swap,
Month Close's no-JavaScript tick becomes a live field and Lock Month is refused with "Tick the box to confirm";
app bug reported 2026-12-02); scroll to Month Close; ring it.*
> Last month has ended, so there is no such warning here.
> Type a reason; it goes into the audit log.

*Type the reason (`story.lockReason`).*
> Select Lock Month, and confirm.

*Accept the confirm, click Lock Month; ring the locked bar.*
> Last month is locked, showing who locked it and why.
> In a locked month that has ended, a budgeted head that was never paid reads Not paid, closed.
> If it ever needs a correction, unlock it here with a reason, then lock it again.

## Recap (closing card, narrated)

Ticks: Learned what a budget, a monthly plan and the variance grid are · Typed this month's budget for all ten heads ·
Made next month's plan by copying this month · Locked last month, with a reason, before go-live

Next: Video 6 — Vendors and their bank details

> You budgeted this month, copied it into next month, saw the variance grid, and locked last month.
> Next, we add Sunrise Infra's vendors and their bank details. See you there.
