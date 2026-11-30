# Video 34 — Changing budgets during the year

Series: *Using DOSA day to day* (shown as Video 14 of 16) · Spec: `tests/tutorials/34-changing-budgets-during-the-year.spec.ts`
Output: `output/tutorials/videos/34-changing-budgets-during-the-year.*` · Port 4244 · Target length: 5–6 minutes (the first take, 6:04, was cut down: four short lines dropped, unlock reason shortened)
Audience: finance and admin staff. On camera: Priya Sharma (Admin). Setup video 05 covers making the first
budgets; this one only changes them.

The narration says "this month", "next month", "last month" and "the month after next", never a month name.

**Starting state** (`companyFor34` in `state-34.ts`, values in `story-34.ts`): `companyAfter(page, 8)` (the
same as 7: there is no `afterVideo8`), so this month is typed in on Budgets and next month copied from it
with the planner (so next month's heads have budget lines: *Edit lines*); then off camera:
- last month is unlocked, given this month's budgets (₹77,30,000), paid into (cement ₹16,40,000; crane hire
  ₹3,50,000 + ₹3,90,000 = ₹7,40,000 against ₹6,00,000; machinery ₹4,10,000; professional fees ₹95,000),
  and locked again with *Month-end review done. Accounts closed for the month.*;
- video 8's cement request (₹1,85,000) is paid today.
- Last month's requests are raised, approved and paid through the screens; their raised/approved times are
  moved back before the paid date with `sqlite3` on this port's database (as in state-25.ts).

**Ending state** (nothing later depends on it): this month Subcontractor bills ₹18,00,000; new head
*Pune Metro Package 4 / Site safety equipment* (due day 12) budgeted ₹80,000 this month and next month;
*Nashik Highway Widening / Survey and testing* retired, next month's budget released; the month after next
made by copying next month (₹76,10,000); last month's Equipment hire ₹7,50,000, month locked again with
*Correction made. Month closed again.*

Facts checked in the running app (port 4244) and the code:
- Budgets (`budgets.html`): Month + **Open**, **Create budget**, **Edit budget lines**, **View grid**; each box
  labelled *Budget for <project> / <head>*; **Save Budgets**. A save writes one audit row per changed head:
  *Pune Metro Package 4 / Subcontractor bills 2026-12: ₹15,00,000.00 → ₹18,00,000.00* (`store.SetBudgets`).
- A head with budget lines (a month made by copying with the planner) shows *Edit lines* and its box is
  disabled; a new head has a plain box.
- Heads (Masters → Heads): Project, Head name, Due day, Order, Active, **Add Head**; rows have an Active tick
  and **Save**.
- Unticking Active on a head with budgets in unlocked months after this month shows *Deactivate Survey and
  testing?* / *Nothing has been saved yet.* / *This head has budgets in 1 future month, ₹2,00,000.00 in all:
  2027-01 ₹2,00,000.00.* / *They stay in those months' totals until you release them: set each to ₹0 on the
  Budgets screen.* / tick *I understand these budgets stay until I release them* / **Deactivate anyway**
  (`deactivation.go`). Open requests under the head would be listed too; there are none. Locked future months
  are only counted.
- On Budgets, a retired head shows *Retired*; in a future month: *Release this budget (set to ₹0)*; this
  month and earlier: *Retired: kept for history, not editable.* The release is audited with
  *(released: the head is retired)*.
- Create budget → copy: *Copy from* lists months with a plan; *Retired projects and heads are not copied.*;
  copying next month after the changes gives ₹76,10,000.00; after creating: *Budget saved.*
- Locked month on Budgets: *Locked* pill, *This month is locked. Unlock it with a reason before changing
  budgets or payments.*, every box and Save Budgets disabled. `store.SetBudgets`/payments refuse a locked month.
- Grid → Month Close: *Unlock reason* + **Unlock Month** (browser confirm "Unlock <m> and allow changes
  again?"); then *Lock reason* + **Lock Month** ("Lock <m>? Budgets and payments will become read-only.").
  Confirm dialogs are not drawn in the recording.
- Audit log (Admin → Audit log): columns When, Actor, Entity, Action, Summary; budget rows, *Unlocked
  2026-11: <reason>*, *Locked 2026-11: <reason>*.

---

## Title card
Bullets: Change a month's budget, and add a head mid-year · Retire a head and release its future budgets ·
Plan months ahead, and correct a locked month
> Welcome to Using DOSA day to day.
> This video is for finance and admin staff: how to change budgets once the year is under way.

## Step 1 — Changing this month's budget
> Priya Sharma, the finance lead, signs in.
*Sign in.*
> Plans change. This month, the Pune Metro viaduct needs more subcontract work, so its budget must go up.
> Select Budgets, under Budget in the menu.
*Click Budgets; ring Subcontractor bills.*
> It opens on this month. Subcontractor bills has fifteen lakh rupees.
> Type the new amount, eighteen lakh, and select Save Budgets.
*Type 1800000, Save Budgets; ring the box.*

## Step 2 — Adding a head in the middle of the year
> Pune Metro now needs a budget for safety equipment. Heads are kept under Masters.
*Click Heads.*
> Choose the project, type the head's name and its usual payment day, then select Add Head.
*Select project, type name, due day 12, Add Head; ring the new row.*
> A new project is added the same way, on Projects.
> A new head has no budget yet. Open Budgets, and give it eighty thousand rupees for this month.
*Budgets, type 80000 in Site safety equipment, Save Budgets; ring the row.*

## Step 3 — Retiring a head
> The survey work on the Nashik highway is finished.
> Retire its head, so nothing new is charged to it. Untick Active, and select Save.
*Heads; untick Survey and testing's Active, Save; ring the banner.*
> DOSA stops and asks first. Nothing has been saved yet.
> This head still has a budget next month, two lakh rupees. It stays in that month's total until you release it.
*Ring the tick box.*
> Tick the box, and select Deactivate anyway.
*Tick, Deactivate anyway.*

## Step 4 — Next month, and the months ahead
> Now open next month on Budgets.
*Budgets, Month = next month, Open; ring Survey and testing.*
> The survey head shows Retired. Tick Release this budget, to set it to zero.
*Tick the release box.*
> Next month was copied before the safety head existed, so type its eighty thousand here too. Then save.
*Type 80000 in Site safety equipment, Save Budgets.*
> To plan the month after next, select Create budget, and copy next month.
*Create budget, Budget month = month after next, Copy an existing budget, Copy from = next month.*
> Select Continue to amounts, then Review budget.
*Continue, Review; ring the total.*
> Seventy-six lakh ten thousand. The new head is in, and the retired head is left out. Select Create budget.
*Create budget; ring Budget saved.*

## Step 5 — Correcting a locked month
(Under the card: Budgets for last month.)
> Last month is locked after its month-end review. Its budgets cannot be changed, and no payment can be dated in it.
*Ring the lock message and the boxes.*
> But crane hire went over by one lakh forty thousand rupees, and the managing director approved the extra.
> To correct the budget, unlock the month first. Select View grid.
*View grid; scroll to Month Close.*
> At the foot, type why you are unlocking. The reason goes into the audit log.
*Type the unlock reason.*
> Select Unlock Month, and confirm.
*Unlock Month.*
> Now, on Budgets, set last month's Equipment hire to seven lakh fifty thousand, and save.
*Budgets, Month = last month, Open, type 750000, Save Budgets.*
> Then lock the month again, with a reason.
*View grid; type the lock reason; Lock Month; ring the lock line.*
> Locked again, showing who locked it, and why.

## Step 6 — Where the changes show
(Under the card: the variance grid, this month.)
> The variance grid shows this month with the new figures: eighteen lakh for Subcontractor bills, and the new safety head.
*Ring the two rows.*
> Audit log, under Admin, lists every change: who made it, when, and the old and new amounts.
*Click Audit log; ring the newest rows.*
> The unlock and the lock are there too, each with its reason.

## Closing card
Recap: Changed a budget line in this month · Added a head and budgeted it · Retired a head and released its
next-month budget · Planned the month after next by copying · Unlocked, corrected and relocked last month ·
Found every change in the audit log
> You changed a budget line, added a head, retired another, planned ahead, and corrected a locked month.
> Next, what to do when you forget your password. See you there.
