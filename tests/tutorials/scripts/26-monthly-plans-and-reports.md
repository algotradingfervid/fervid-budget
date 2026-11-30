# Video 26 — Monthly plans and reports

Series: *Using DOSA day to day* (shown as video 6 of 8) · Spec: `tests/tutorials/26-monthly-plans-and-reports.spec.ts`
Output: `output/tutorials/videos/26-monthly-plans-and-reports.*` · Port 4236 · Target length: 4–6 minutes

**Starting state** (`companyFor26` in `state-26.ts`, on top of `companyAfter(page, 8)`, which is the company as
video 7 left it): off camera, last month (locked "before go-live" in video 5) is unlocked with a reason and given a
budget copied from this month (₹77,30,000); then six vendor bills go the normal way (raised by Vikram, Farhan or
Kavya with the invoice attached, approved by their default approver, paid by Meera):

| Month | Head | Vendor | Amount |
|---|---|---|---|
| last | Pune Metro / Cement and steel | Deccan Cement | ₹22,40,000 |
| last | Pune Metro / Equipment hire | Sahyadri | ₹6,55,000 (over its ₹6,00,000) |
| last | Nashik / Machinery hire | Sahyadri | ₹4,12,000 |
| last | Head Office / Professional fees | Kulkarni | ₹1,18,000 |
| this | Pune Metro / Cement and steel | Deccan Cement | ₹12,75,000 |
| this | Nashik / Machinery hire | Sahyadri | ₹2,36,000 |

Plus last month's TDS (₹24,710: 0.1% of Deccan's, 1% of Sahyadri's, 10% of Kulkarni's bills), raised by Suresh as a
statutory request (Suresh's default approver is set to Rajesh for it), approved by Rajesh, paid by Meera before the
7th. The app refuses a payment dated before its approval, so each request's raised/approved times (and their audit
rows) are moved back to two days and one day before its payment, directly in this port's own runtime database;
everything else goes through the app's screens.

**Ending state:** last month locked by Priya with `closeReason26`. Nothing later depends on it.

Narration says "last month", "this month", never a month name. Amounts come from `state-26.ts` and `story.ts`.

## Facts checked in the running app (and code)

- Who: Suresh (Accounts Manager) has Reports (view and export) but no Monthly plans or Budgets in his menu, and
  `/months` answers 403 for him; `/export.csv` (grid export) 403 too. Monthly plans, Month Close and locking need
  `month:view` / `month:lock`, which only Admin holds out of the box. So Priya signs in on camera.
- Menu: Budget → **Variance grid**, **Budgets**, **Monthly plans** (with a count badge = open months,
  `open_months`); Reports → **Reports** (`/reports/monthly`).
- **Monthly Plans** (heading "Monthly Plans"): columns Month, Status, Source, Budget, Actual, Remaining, Used,
  Created, Actions; row actions **Grid**, **Budget**, **Payments**, **Report**. Status pill *Open* / *Locked*, a locked
  row shows the lock date under the pill. Badge 3 → 2 after locking.
- **Variance grid**: metrics Budget/Actual/Remaining/Used; Equipment hire shows *Over budget*, −₹55,000, 109%.
  Month Close (admins only): "Full month: 6 budgeted heads are unpaid, 0 have unbudgeted spend, and 1 is over budget.
  … Review before closing." **Lock reason** + **Lock Month**, browser confirm "Lock <m>? Budgets and payments will
  become read-only." After: *Locked* pill, "Month <m> is locked by Priya Sharma. Reason: …", **Unlock reason** +
  **Unlock Month**.
- What locking blocks (store code): budget saves and budget copies into the month (`budgets.go`), new payments dated
  in it, editing or voiding its payments, new attachments on its payments (`payments.go`), recoveries dated in it
  (`recovery_events.go`). Reading and reports are not blocked. Lock and unlock both need a reason and are audited.
- **Reports**: tabs **Monthly**, **Projects**, **Heads**, **Statutory**; **From**, **To**, **Run**, **Current month**;
  opens on the current month. Links **View projects** / **View heads** / **View budget and payments**; a head's view
  has "Payments behind these actuals". **Export CSV** (becomes "Export full … report CSV" when drilled down).
- Export CSV downloads `report-<from>-to-<to>.csv` (UTF-8 BOM; columns Period, Project, Head, Budget, Actual,
  Variance, Variance %), covering every row of the range; every export is written to the audit log
  (`reports.go`, `statutory_reports.go`). Playwright catches the download; the video shows the file as a card built
  from the real file.
- There is **no PDF export** anywhere in the app; exports are CSV only. The narration does not mention PDF.
- **Statutory**: default range is April (financial year start) to this month; tabs **Register** /
  **TDS/TCS comparison**; statuses Overdue, Due, Paid late, Paid on time; **Export register CSV**.

---

## Title card (narrated)

Bullets: Check a finished month, and lock it · Run reports by month, project and head · Download a report, and see
statutory payments

> Welcome. In this video, you close a finished month, and get its figures out of DOSA.
> You will check last month before you lock it, then run reports, and download one for Excel.

## Step 1 — The month-end routine

Card: Check · Lock · Report · Download, lit one by one.

> At the end of every month, finance does the same four things.
> First, check the month: every payment recorded, and nothing unexpected.
> Then lock it, so its figures cannot change.
> Then report: budget against actual, by month, by project, or by head.
> And download what you need, for Excel, or for your auditor.
> Monthly plans and locking are for administrators, so we sign in as Priya Sharma.
> Suresh Menon and Meera Nair, in accounts, can open Reports, but not Monthly plans.

## Step 2 — Monthly plans

> Sign in with your own password.

*Sign in as Priya.*
> Select Monthly plans, under Budget in the menu.

*Click Monthly plans; ring the three rows.*
> Each month with a budget has a row: last month, this month, and next month.
> You see its budget, what was actually paid, what remains, and the share used.

*Ring the Status cells and the menu link with its badge.*
> All three are still Open. The number beside Monthly plans, in the menu, counts the open months.

*Ring last month's row.*
> Last month is over, so it is time to close it. Select Grid, on last month's row.

*Click Grid; ring the four boxes.*

## Step 3 — Check the month before you close it

> This is last month's variance grid. Sunrise spent ₹34,25,000 of its ₹77,30,000 budget.

*Ring the Equipment hire row (Over budget).*
> Look for anything unusual. Equipment hire, on Pune Metro, went over budget: ₹6,55,000 against ₹6,00,000.

*Scroll to Month Close; ring its summary.*
> At the foot of the grid, Month Close sums it up: six heads with nothing paid, and one over budget.
> If a payment was made but not recorded, record it now. Once the month is locked, you cannot.

## Step 4 — Lock the month

> When everything is checked, type a reason. It is saved with the lock, and in the audit log.

*Type `closeReason26`.*
> Select Lock Month, and confirm.

*Accept the confirm; click Lock Month; ring the locked bar and pill.*
> Last month is now locked, showing who locked it, and why.
> No payment can be dated in it, and nobody can change its budget or its payments.
> You can still open it, and every report still includes it.

*Click Monthly plans; ring last month's Status and the menu badge.*
> On Monthly plans, it now shows Locked, with the date, and the count of open months drops to two.
> If a correction is ever needed, an administrator unlocks it on the grid, again with a reason.

## Step 5 — Reports

> Now the figures. Select Reports, in the menu.

*Click Reports; ring the From/To bar.*
> It opens on this month. Choose a range with From and To: here, last month to this month. Then select Run.

*Set From and To; Run; ring the rows and the boxes.*
> The Monthly tab gives one row for each month. The boxes at the top add up the whole range.

*Click Projects; ring the six rows.*
> The Projects tab splits each month by project.

*Ring Pune Metro's row for last month.*
> To see what is behind a figure, follow its link. Select View heads, on Pune Metro for last month.

*Click View heads; ring Equipment hire.*
> These are Pune Metro's heads for last month. Select View budget and payments, on Equipment hire.

*Click; scroll to "Payments behind these actuals"; ring it.*
> Below are the payments behind the actual, each linked to its record: ₹6,55,000, paid to Sahyadri Earthmovers.

## Step 6 — Downloads, and statutory payments

Under the card: Reports, Monthly tab, last month to this month.

> To take a report into Excel, open it, and select Export CSV.

*Click Export CSV; Playwright catches the download; the card shows its real file name, columns and rows (Budget, Actual, Variance as in the file).*
> The file arrives in your downloads folder, named for its range, and opens in Excel.
> It holds every row of the range, not just the ones on screen. Each download is noted in the audit log.

*Card away.*
> Last, select the Statutory tab.

*Click Statutory; ring the TDS row.*
> It lists tax and other government payments, such as TDS, GST and provident fund, raised by the Accounts Manager.
> Each row shows the period, the due date, when it was paid, and the amount.

*Ring "Paid on time".*
> Last month's TDS was paid before its due date (the 7th of this month), so it shows Paid on time.

*Ring Export register CSV.*
> Export register CSV downloads this list, for your auditor.

## Recap (closing card, narrated)

Ticks: Checked last month on the variance grid · Locked last month, with a reason · Ran reports by month, project and
head, down to the payments · Downloaded a report, and read the statutory register

Next: Video 27 — Recoverables

> You checked last month, locked it, and turned its figures into reports, ready for Excel.
> Do this every month, and your books stay closed and clean. See you in the next video.
