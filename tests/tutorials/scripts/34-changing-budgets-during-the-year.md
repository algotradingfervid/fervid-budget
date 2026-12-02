# Video 34 — Changing budgets during the year

Series: *Using DOSA day to day* (shown as Video 14 of 16) · Spec: `tests/tutorials/34-changing-budgets-during-the-year.spec.ts`
Output: `output/tutorials/videos/34-changing-budgets-during-the-year.*` · Port 4244 (round 2: 21110; round 5: 21209) · Target length: 5–6 minutes (the first take, 6:04, was cut down: four short lines dropped, unlock reason shortened)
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
*Pune Metro Package 4 / Site safety equipment*, added to this month's plan in the planner with one line
(*Helmets, harnesses and safety nets*, ₹80,000);
*Nashik Highway Widening / Survey and testing* retired, this month's (nothing paid) and next month's budgets released; the month after next
made by copying this month (₹79,10,000), saved as a draft and published; last month's Equipment hire ₹7,50,000, month locked again with
*Correction made. Month closed again.*

Facts checked in the running app (port 4244) and the code:
- Budgets (`budgets.html`): Month + **Open**, **Create budget**, **Edit budget lines**, **View grid**; each box
  labelled *Budget for <project> / <head>*; **Save Budgets**. A save writes one audit row per changed head:
  *Pune Metro Package 4 / Subcontractor bills 2026-12: ₹15,00,000.00 → ₹18,00,000.00* (`store.SetBudgets`).
- Round 2 (2026-12-02, port 21110): next month's boxes are all plain and editable after the off-camera copy
  (no *Edit lines* shown); a head shows *Edit lines* and a disabled box only when it has detailed lines.
- Deactivate page wording changed: *This head has a budget in 1 future month, ₹2,00,000.00 in all: <next>
  ₹2,00,000.00.* / *It stays in that month's total until you release it: set it to ₹0 on the Budgets screen.* /
  tick *I understand this budget stays until I release it*.
- Retiring a head with a request in flight (checked off camera on Machinery hire): the page lists it (*1 unfinished
  request is still filed under this head.* … *cannot be paid while the head is inactive. Reactivate the head to pay
  it.*); the approver sees *This request charges something that was retired … It can still be approved, but Accounts
  cannot take it for processing or pay it until an administrator reactivates it.* and can approve; the Accounts
  queue shows *Retired head* and no Take for processing (*Its head was retired; an administrator must reactivate it
  first*).
- A retired head's budget THIS month can now be released too when nothing was paid against it: *Release this
  budget (set to ₹0)* / *Retired, with nothing paid against it this month: its budget can only be released.*
  (`IsReleaseMonth`, `SetBudgets`). Once released: *Retired: kept for history, not editable.*
- Locking the running month adds *<month> has not ended. N approved requests are still waiting for payment…*
  on the grid; this video locks last month, so it does not appear. Admin Home has a *Budget events* tile listing
  the latest locks and unlocks (seen at sign-in, not narrated).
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

- Round 5 (2026-12-02, app 19577fa, port 21209):
  - The Budgets sheet is the month's plan alone: a head added under Masters → Heads does NOT appear on it
    (`BudgetsGrid`, "heads join it in the planner"). So the new head is added from **Add projects or heads**
    (planner, *Edit monthly budget*): open the project, **＋ Add expense head** (aria *Add head to <project>*),
    the dialog offers *＋ Create a new expense head* (preselected when every head is already in), *Expense head
    name*, **Add head**; then **＋ Add line**, *Line 1 description* / *Amount (₹)*, **Review budget →**,
    **Save budget changes** → *Budget saved. Your budget lines and totals are now available in the grid and reports.*
  - The planner's last button for a new month is **Save as draft** (*This saves <month> as a draft. Nobody else
    sees it until you publish it.*) → *Draft saved. Publish it when it is ready.* and the panel *Draft — not
    published*: *Until it is published, the grid, reports, Home and approvers see no budget for <month>. You can
    edit or delete a draft. Once published, the budget can be edited, but not deleted.* with **Publish** and
    **Delete draft**.
  - Publish sheet: *Publish the <month> budget?* / *Once published, the budget can be edited, but not deleted.* /
    tick *Yes, publish the <month> budget* / **Publish budget** → `/budgets?month=…&published=1` with *The <month>
    budget is published. It can be edited, but not deleted.* No *Goes live with it* list here: nothing was created
    inside this draft.
  - Admin Home *Budget events* tile now also lists *Published the <month> budget: ₹… across N heads*.
  - `serve.sh` needed the shared fix every round-5 agent applied: `heads`/`projects` now have never-delete
    triggers, so the empty-company clean-up lifts and restores them.

---

## Title card
Bullets: Change a month's budget, and add a head mid-year · Retire a head and release its future budgets ·
Plan months ahead, and correct a locked month
> Welcome to Using DOSA day to day.
> This video is for finance and admin staff: how to change budgets once the year is under way.

## Step 1 — Changing this month's budget
(Starts on Home, signed in off camera: round 5 dropped the on-camera sign-in to stay under 6 minutes.)
> Priya Sharma, the finance lead, is signed in. This month, the Pune Metro viaduct needs more subcontract work, so its budget must go up.
> Select Budgets, in the menu.
*Click Budgets; ring Subcontractor bills.*
> Subcontractor bills has fifteen lakh rupees this month.
> Type the new amount, eighteen lakh, and select Save Budgets.
*Type 1800000, Save Budgets; ring the box.*

## Step 2 — Adding a head in the middle of the year
> Pune Metro now needs a budget for safety equipment. A new head joins a month's plan from Add projects or heads.
*Add projects or heads; open Pune Metro; ring Add expense head.*
> Under Pune Metro, select Add expense head. Type the new head's name, and select Add head.
*Add expense head, type Site safety equipment, Add head; open it, Add line.*
> A budget is made of lines. Describe this one, give it eighty thousand rupees, then review and save.
*Type the line and 80000, Review budget, Save budget changes; ring Budget saved.*

## Step 3 — Retiring a head
> The survey work on the Nashik highway is finished.
> Retire its head under Masters, Heads, so nothing new is charged to it. Untick Active, and select Save.
*Heads; untick Survey and testing's Active, Save; ring the banner.*
> DOSA asks first. This head still has a budget next month, two lakh rupees. It stays in that month's total until you release it.
> Tick the box, and select Deactivate anyway.
*Tick, Deactivate anyway.*

## Step 4 — Next month, and the months ahead
> Now open Budgets.
*Budgets (this month); ring Survey and testing.*
> The survey head shows Retired. Nothing was paid against it this month, so its budget can be released. Tick Release this budget, and save.
*Tick the release box, Save Budgets; ring the row (kept for history).*
> Then open next month, release its budget the same way, and save.
*Month = next month, Open, tick the release box, Save Budgets.*
> To plan the month after next, select Create budget, and copy this month, so the new head comes along. Then continue, and review.
*Create budget, Budget month = month after next, Copy an existing budget, Copy from = this month; Continue, Review; ring the total.*
> Seventy-nine lakh ten thousand, with the new head in and the retired head left out. Select Save as draft.
*Save as draft; ring the Draft panel.*
> A new month starts as a draft. Until it is published, the grid, reports and approvers see no budget for it.
> Select Publish.
*Publish; ring "Once published…".*
> Once published, it can be edited, but not deleted. Tick the box, and select Publish budget.
*Tick, Publish budget; ring the published notice.*

## Step 5 — Correcting a locked month
(Under the card: Budgets for last month.)
> Last month is locked after its month-end review. Its budgets cannot be changed, and no payment can be dated in it.
*Ring the lock message and the boxes.*
> But crane hire went over by one lakh forty thousand rupees, and the managing director approved the extra.
> To correct it, unlock the month first. Select View grid.
*View grid; scroll to Month Close.*
> At the foot, type why you are unlocking, then select Unlock Month, and confirm.
*Type the unlock reason; Unlock Month.*
> Now, on Budgets, set last month's Equipment hire to seven lakh fifty thousand, and save.
*Budgets, Month = last month, Open, type 750000, Save Budgets.*
> Then lock the month again, with a reason.
*View grid; type the lock reason; Lock Month; ring the lock line; click Audit log; ring the newest rows.*
> Audit log, under Admin, lists every change: who made it, when, and the old and new amounts.
> The unlock and the lock are there too, with their reasons.

(Round 5 folded the old Step 6, the variance-grid look, into this ending to stay under 6 minutes.)

## Closing card
Recap: Changed a budget line in this month · Added a head and budgeted it · Retired a head and released its
unspent budgets · Planned the month after next by copying, and published it · Unlocked, corrected and relocked last month ·
Found every change in the audit log
> You changed a budget line, added a head, retired another, planned ahead, and corrected a locked month.
> Next, what to do when you forget your password. See you there.
