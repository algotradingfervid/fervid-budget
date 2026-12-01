# Video 4 — Projects and expense heads

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/04-projects-and-heads.spec.ts`
Output: `output/tutorials/videos/04-projects-and-expense-heads.*` · Port 21004 (round 2) · Target length: 4–6 minutes

**Starting state** (`companyAfter(page, 3)`): Priya's own password, the company rules, the roles and the
seven people. No projects, no heads.
**Ending state** (what `afterVideo4` reproduces): the three story projects (order 1, 2, 3) and their ten heads
(due days from `story.ts`, order 1, 2, 3… within each project), all active. On camera the first project is
added as `story.projectFirstName` ("Pune Metro") and renamed to "Pune Metro Package 4" once its heads exist;
`story.headSwitchedOff` ("Survey and testing") is switched off and straight back on.

Facts checked against the running app (not just `docs/manual/admin/projects.html` and `expense-heads.html`):
- Menu: **Masters** group holds **Vendors**, **Projects**, **Heads** (the screen is titled *Heads*, not "Expense heads").
- Projects form: **Project name**, **Order** (defaults to 0), **Active** (ticked), **Add Project**. Empty list reads
  "No projects yet. Add the first one above." Rows are edited in place, each with its own **Save**.
- Heads form: **Project** (select, active projects only), **Head name**, **Due day** (1–31 or blank), **Order**,
  **Active**, **Add Head**. After adding, the Project select goes back to the first project, so it is chosen again
  for Nashik and Head Office heads.
- Renaming keeps the project's identity: the heads' Project selects show the new name straight away (tried).
- There is no delete for projects or heads. Unticking **Active** and saving retires a head; the row's status then reads
  **Inactive** (elsewhere the app marks requests on it with a *Retired head* pill). With no unfinished requests and no
  budgets in future months it saves straight away; otherwise a *Deactivate <name>?* page ("Nothing has been saved yet.")
  lists what it affects and asks for a tick before saving (`deactivation.go`). Retired heads are not offered for new
  requests; history stays.
- Due day: "05" is saved as "5" (`store.UpsertHeadAtRevision`); on camera only plain numbers are typed.
- Each row carries a revision: a save from a tab opened before the row changed is refused ("changed since you opened
  it. Reload"). Renaming a project does not change its heads' revisions, and every save on camera reloads the page, so
  the flow never hits it.
- Order: lower first; ties sort alphabetically.
- The due day drives the variance grid's *Overdue* marker; it blocks nothing (manual, expense-heads).

Rhythm: say what we're about to do → do it → say what changed. Nothing moves while the narrator talks.

---

## Title card (narrated)

Bullets: Understand projects and expense heads · Add Sunrise Infra's three projects and their heads ·
Rename a project, and switch a head off and back on

> Welcome back. In this video, you add Sunrise Infra's projects, and the expense heads inside each one.
> You will also rename a project, and switch a head off without losing its history.

## Step 1 — Projects and expense heads, in plain words

Under the transition: the concept card (Project · Expense head · Requests and payments · Budgets).

> First, two words you will see everywhere.

*Light Project.*
> A project is a job, a site, or a part of the business that spends money.

*Light Expense head.*
> An expense head is a budget line inside a project: what the money is for.

*Light Requests and payments.*
> Every request and every payment names one project and one head, so you always know where each rupee went.

*Light Budgets.*
> And each head gets a budget for each month. That is the next video.

*Swap to the Sunrise card: three projects, each with its heads listed.*
> Sunrise Infra has three projects: two construction sites, and the head office, each with a few clear heads.

## Step 2 — Adding the projects

The recording window starts on the sign-in page (only the off-camera setup is signed in).

> Sign in with your own password, as before.

*Type email and password, Login → Home.*
> Projects are under Masters, in the menu. Select Projects.

*Scroll the menu to Masters, click Projects; ring the add form.*
> Type the first project's name. We will call it Pune Metro, for now.

*Type "Pune Metro".*
> Order sets where it sits in every list. Lower comes first, so type one.

*Type 1.*
> Leave Active ticked, and select Add Project.

*Click Add Project; ring the new row.*
> Now add the other two the same way: Nashik Highway Widening as two, and Head Office as three.

*Add both; ring the list.*
> Three projects. Next, the heads inside them.

## Step 3 — Adding the expense heads

> Select Heads, just below Projects.

*Click Heads; ring Project, Head name and Due day.*
> Choose the project, type the head name, and the due day: the day of the month this spending is usually paid.
> The due day blocks nothing; it helps the variance grid flag a head still unpaid after that day.

*Add Cement and steel (due 10, order 1); ring its row.*
> Cement and steel is in. Now the other three Pune Metro heads.

*Add Equipment hire (15, 2), Subcontractor bills (20, 3), Site travel and lodging (25, 4).*
> For Nashik Highway Widening, choose it in Project first, so its heads land in the right place.

*Choose Nashik Highway Widening, add Bitumen and aggregates (10, 1); ring its row.*
> The rest go in the same way.

## Step 4 — Renaming, and switching a head off

Under the transition (an edit cut, said aloud just before it): the remaining five heads are added through the same
form with the same values — Machinery hire (15, 2), Survey and testing (22, 3), Office rent (5, 1), Electricity and
internet (10, 2), Professional fees (18, 3) — and the Heads list is reloaded. Five more identical adds on camera
would cost about 50 seconds and push the video past six minutes.

*Scroll to the foot of the list; ring it.*
> Here are all ten heads, each under its project, with its own due day.
> Names change. Sunrise has bid for another Pune Metro package, so Pune Metro alone will soon be confusing.
> To rename it, open Projects, type over the name, and select Save on its row.

*Open Projects from the menu; type "Pune Metro Package 4" over the name; click the row's Save; ring the row.*
> Renaming is safe: everything filed under the project follows the new name.

*Open Heads; ring the four Project boxes that now read Pune Metro Package 4.*
> Its four heads already show it.

*Scroll to Survey and testing; ring its row.*
> Now suppose the survey work on the highway is done.
> There is no delete button, on purpose: deleting a head would wipe out the record of everything paid against it.
> Instead, untick Active, and select Save.

*Untick, Save; ring the row (Inactive).*
> The head is now inactive. Nobody can choose it for a new request, but its history stays in the reports.
> It saved straight away, because nothing uses it yet. Once a head has requests or future budgets, DOSA first lists them and asks you to confirm.
> Sunrise still needs it for now, so tick Active again, and select Save.

*Tick, Save; ring the row (Active).*
> It is back, with nothing lost.

## Recap (closing card, narrated)

Ticks: Learned what a project and an expense head are · Added three projects, in the order they should appear ·
Added ten expense heads, each with its usual payment day · Renamed a project, and switched a head off and back on

Next: Video 5 — Budgets and monthly plans

> In this video, you added three projects and ten expense heads, renamed a project, and switched a head off and back on.
> Next, we give each head a budget for each month. See you there.
