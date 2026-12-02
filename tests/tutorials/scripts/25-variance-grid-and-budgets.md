# Video 25 — The variance grid, Home and Budgets

Series: *Using DOSA day to day* (shown as Video 5 of 8) · Spec: `tests/tutorials/25-variance-grid-and-budgets.spec.ts`
Output: `output/tutorials/videos/25-variance-grid-and-budgets.*` · Target length: about 5½ minutes (the first take, 7:34, was cut down) · Port 4235
Audience: managers and directors.

**Starting state** (`companyFor25` in `state-25.ts`, values in `story-25.ts`): `companyAfter(page, 8)` (which
is the same as 7: there is no `afterVideo8`), then off camera:
- last month (locked in video 5 before any spending) is unlocked, given this month's budgets, paid into, and
  locked again with *Month-end review done. Accounts closed for the month.*;
- two heads without a due day: *Pune Metro Package 4 / Site safety equipment* (never budgeted, never paid →
  *No activity* / *No planned spend*) and *Head Office / Legal and registration* (paid ₹45,000 last month with no
  budget → *Unbudgeted spend*);
- six more vendors (Shree Ganesh Civil Contractors, Godavari Bitumen Suppliers, Hotel Shivneri Residency,
  Prabhat Road Estates LLP, Skyline Power and Broadband, Precision Geo Surveys);
- 16 requests raised by Vikram, Anita, Farhan and Kavya with an invoice PDF, approved by their default
  approver, paid by Meera (13 last month, 3 this month incl. video 8's cement request); one approved and
  unpaid; two waiting for Rajesh (bitumen ₹7,80,000 from Farhan, statutory audit ₹1,10,000 from Kavya).
- The app refuses a payment dated before its approval, so before paying, each request's raised/approved
  times and their audit rows are moved back to 1–3 days before the paid date with `sqlite3` on this port's
  recording database (the only write not made through a screen).

Last month on the grid (fixed by the data): Budget ₹77.30 L, Actual ₹70.98 L, Remaining ₹6.32 L, Used 92%;
Cement and steel ₹25,00,000 / ₹26,60,000 / −₹1,60,000 Over budget; Equipment hire ₹6,00,000 paid in full
On track; Subcontractor bills Under; Survey and testing Not paid, Due *Not paid (closed)* (a past locked month); Machinery hire Over;
Office rent On track; legend: No activity 1, Not paid 1, Unbudgeted 1, Under 5, On track 2, Over 2.

**Ending state:** unchanged (nothing is saved on camera).

Facts checked in the running app (port 4235), not just the manual:
- Rajesh (Manager) can see Home, Notifications, All requests, Approvals, **Variance grid**, Reports. Manager has
  `grid:view` and `report:view` but not `payment:view` or `budget:view` (`internal/store/migrations.go`
  systemRoleDefaults). So he sees no *Recent Payments* panel, no *Payments behind these actuals*, no Budgets.
  Those two are shown as Priya (Admin), signed in under a transition card.
- Rajesh's home: tiles *Awaiting my approval*, *Cancellation requests*, *Partial payments to review*, *Budget —
  Variance grid*; area *Awaiting your approval* with *Waiting on you*.
- Grid (`internal/app/templates/grid.html`): heading *Variance grid*, line `<month> · Company total · 12 heads ·
  remaining = budget - actual`; figures Budget, Actual, Remaining, Used; filters Month, Status, Search, Apply;
  columns Project, Head, Due, Budget, Actual, Remaining ₹, Used, Status, Action (no "Remaining %").
  Due pill texts from `dueText` (`internal/app/display_text.go`): Payment recorded, Overdue, Due today,
  Upcoming, Usual day N, No planned spend, Not paid (closed) (past locked month), Locked (a locked month that
  has not ended; not shown: this month stays open). *No planned spend* = no budget, no spend, no due day.
- Statuses (manual `docs/manual/manager/the-variance-grid.html`): On track is spend equal to budget to the
  rupee; Unbudgeted may be a missing budget or a wrong head; approvals are invisible until paid.
- Print button (`[data-print]`) beside the `3 projects` and `Locked` pills.
- Locked month: `Locked` pill and *Month X is locked by Priya Sharma. Reason: …*.
- Project line: a toggle button (`aria-expanded`) folds its heads.
- Status options: All, Unbudgeted spend, Over budget, Under budget, On track, No activity, Not paid.
- Reports → tabs Monthly, Projects, Heads, Statutory; From, To, **Run**; head rows link
  *View budget and payments*; head page *Showing: Pune Metro Package 4 / Cement and steel*; for Priya,
  *Payments behind these actuals* lists 2 payments (₹16,40,000 and ₹10,20,000 to Deccan Cement).
- Budgets (Priya): *Monthly plan / Budgets*, buttons *Create budget*, *Edit budget lines*, Month, *Open*,
  *Month history*, *View grid*; columns Project, Head, Status, Budget, Actual, Used; *Save Budgets*.
- Amounts in lakhs with decimals (₹70.98 L) are not read correctly by `voice.ts`, so the narration rounds:
  "about ₹71 lakh … about ₹77 lakh".

Re-checked 2026-12-02 (round 2, port 21101, app on vid2/base2):
- Grid, last month: Survey and testing's Due reads *Not paid (closed)*; the narration says so. *Locked* (a
  locked month that has not ended) is not shown: this month stays open (video 8 and later pay in it).
- *Print* button on the grid: shown and named, not clicked (it opens the browser's print dialog).
- Phone grid (390 px): heads as cards with the same Due pills and statuses; not shown on camera.
- Budgets: the Budget boxes are only pointed at; nothing is saved (empty is refused, 0 is a real budget).
- Retired heads, *Take for processing* refusal, and *Split across N heads* payments: none in this video's
  data (no retired head, no statutory split), so nothing here claims or shows them.

Re-checked 2026-12-02 (round 5, port 21204, app 19577fa):
- Last month's grid (locked) shows the 12 heads it had when it was locked, with the same figures as above.
- A new month is a Draft: the grid shows "The <month> budget is a draft and is not published yet, so this grid
  shows no budget" until it is published. The starting state publishes every month it makes (`publishMonth`).
- Budgets → *Month history* opens `/audit?entity=budget_month&id=YYYYMM`: the month's *Saved budget plan* (Status
  Not set → Draft) and *Published* rows. It does not list the lock and unlock rows (entity *Month Lock*), so the
  narration claims only saved and published. Pointed at, not clicked (the Published row prints the raw
  "Budget: 773000000").

---

## Title card
Bullets: Read the variance grid: every column and every status · Change the month, filter by status, and
search · Follow one head to the payments and budgets behind it.
> Welcome to Using DOSA day to day.
> This video is for managers and directors: how to read the home screen, the variance grid, and the budgets.

## Step 1 — Signing in as Rajesh Iyer, Managing Director
> Rajesh Iyer, the managing director, signs in with his email and password.
*Type email and password, Login. Ring the Awaiting your approval area.*
> His home screen shows two requests waiting for his approval.
> Remember: approving does not spend the money. The grid counts a rupee only once accounts has paid it.
*Ring the Variance grid tile.*
> This tile opens the Variance grid. It is also in the menu, under Budget.
*Click it.*

## Step 2 — Reading the variance grid (this month)
> The grid opens on the current month: one row for each expense head, grouped by project.
*Ring the four figures.*
> The four figures at the top cover the whole month.
> Actual is the money paid this month. Remaining is budget minus actual. Used is actual as a share of the budget.
*Ring Office rent's Due cell.*
> In each row, Due shows the usual payment day, and whether a payment is recorded, upcoming, or overdue.
*Ring Budget, Actual, Remaining and Used.*
> Then Budget, Actual, and Remaining, in rupees. Office rent has ₹3,50,000 budgeted and ₹3,50,000 paid.
> So nothing remains, and Used shows a full bar: 100%.

## Step 3 — Choosing the month
> To look back at a full month, change the month here.
*Month → last month. Ring Locked and the lock line.*
> Last month is marked Locked. Priya closed it after the month-end review, so nothing in it can change.
> It keeps the heads it had on the day it was locked.
*Ring the figures.*
> About ₹71 lakh was paid, against ₹77 lakh budgeted: 92% used.
*Ring Print.*
> Print gives a paper copy of the grid, for the month-end meeting.

## Step 4 — Projects, and what each status means
> Select a project's name to fold its heads away, and again to open them.
*Fold and unfold Pune Metro Package 4; ring Cement and steel.*
> The Status column says how each head stands.
> Over budget, in red: Cement and steel paid ₹26,60,000 against a budget of ₹25,00,000.
*Equipment hire.* > On track means spend equals the budget exactly, to the rupee.
*Subcontractor bills.* > Under budget, in green, means spend is below the budget: the healthy state.
*Site safety equipment.* > No activity means no budget and no spend, so Due says No planned spend.
*Survey and testing; point at its Due pill.* > Not paid means a budget was set, but nothing was paid. The month is closed now, so Due says Not paid, closed.
*Legal and registration.*
> Unbudgeted spend means money was paid against a head with no budget.
> Perhaps a budget is missing, or a payment went to the wrong head. Ask about it.

## Step 5 — Filtering the grid
*Ring the legend.*
> The legend counts the heads in each status. To see only the two over budget, pick a status.
*Status → Over budget; ring the figures.*
> Now the figures at the top describe just these two heads.
*Status → All; ring Search.*
> Search finds a head or a project by its name.
*Type Nashik (3 heads), then clear it.*

## Step 6 — Following one head in Reports
> To follow one head across months, open Reports, then Heads.
*Reports → Heads; ring From and To.*
> Choose the months in From and To, then select Run.
*From = last month; Run; ring Cement and steel's row.*
> Each row is one head in one month. Select View budget and payments.
*Open it; ring the figures.*
> Rajesh sees this head's budget and spend.
> The payments behind it are shown only to people who handle payments: at Sunrise Infra, the finance team.

## Step 7 — What Priya Sharma in finance sees
Under the card: sign in as Priya, open the same report page. Ring Payments behind these actuals.
> Priya Sharma, the finance lead, sees the same page with the payments behind it: ₹16,40,000 and ₹10,20,000 to Deccan Cement.
> So the overspend is real, not a payment booked to the wrong head.
*Budgets in the menu.*
> Her Budgets screen holds each head's budget for a month, beside what has been spent.
*Ring Create budget.*
> Create budget starts the next month, often by copying the last one.
> A new month is a draft. The grid and reports count it only after Priya publishes it.
*Ring Month history.*
> Month history lists who saved this month's budget and who published it.

## Recap (closing card, next: 26 Monthly plans and reports)
> You read the home screen and the variance grid, learned the six statuses, filtered the grid, and followed one head to its payments.
> Next, monthly plans and reports. See you there.
