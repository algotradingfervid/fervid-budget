# Video 3 — Roles and people

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/03-roles-and-people.spec.ts`
Output: `output/tutorials/videos/03-roles-and-people.*` · Target length: 5–6 minutes · Port 4223 (round 2: 21003)

**Starting state** (`companyAfter(page, 2)`): Priya Sharma alone (password `Priya#Sunrise2026`); the
company rules from video 2 saved, including *Let the employee choose a different approver* off.
The recording window starts signed out, on the sign-in page (under the title card and the roles card).

**Ending state** (what `companyAfter(page, 3)` reproduces; `afterVideo3` already does exactly this):
the seven story people, each with password `Sunrise@Team2026`, active, with their story roles; default
approvers Anita → Rajesh, Farhan → Rajesh, Vikram → Anita, Kavya → Rajesh (set in that order). Nobody
is deactivated. No role is changed.

On camera: Rajesh and Anita are added through **＋ Add user**. Farhan, Vikram, Kavya, Meera and Suresh
are added off camera under the Step 4 transition card ("add the rest the same way"), through the same
form post `afterVideo3` uses, in story order. All four default approvers are set on camera.

Facts checked against the running app (port 4223, 2026-11-30, DOSA build) and the manual:
- Users screen: heading *Users*, sub-line *A person can hold several roles at once.*, button **＋ Add user**;
  columns Name, Email, Roles, Default approver, Status, Edit. The *Add user* panel: Email, Name, Roles
  (a tick box per role with its description), Password, Active, **Add User**. It has no default-approver
  field; that is set afterwards in the Edit panel (*Default approver for their own requests*,
  **Save user**, **Cancel**).
- Role descriptions as the app writes them: Requester — Raise and manage your own payment requests;
  Manager — Review and decide on payment requests; Accounts — Process approved requests and record
  payments; Admin — Full administrative access; Accounts Manager — Review approved requests, record
  deductions and assign them to Accounts; raise statutory payments.
- Roles & permissions: tabs Accounts, Admin, Manager, Requester, Accounts Manager (marked *custom*: a
  starter role you may change; the other four are system roles). Columns View, Create, Edit, Approve,
  Process, Cancel, Export, *Records it can see* (None / Own / Assigned / All). **Copy this role** and
  **＋ New role** at the top right. Nothing is saved in this video.
- The approver list offers only active people who can approve, never the person themselves (hint on
  the Edit panel). With approver choice off (video 2), a requester with no default approver cannot
  submit (manual, *People and accounts*).
- Deactivating: untick *Active*, **Save user**. Accounts are never deleted; history keeps the name.
  If requests are waiting on that person, or other people have them as default approver, a
  confirmation page (*Deactivate <name>?*, *Nothing has been saved yet.*) lists them first, with
  **Deactivate anyway** and **Cancel** (checked on 2026-11-30 by deactivating Anita off camera: it
  listed Vikram under *Default approver for*). Shown only up to the tick box, then **Cancel**:
  nobody is deactivated.
- Edit now opens the sheet by loading `/users?edit=<id>` (a page load, the sheet open on load);
  its Cancel is a link back to Users. The Edit sheet also has *Reset password*. The approver list
  for Anita offered None, Farhan Qureshi, Priya Sharma, Rajesh Iyer.
- The Users screen lists roles in the order Accounts, Admin, Manager, Requester, Accounts Manager
  (so Anita shows *Manager Requester*), and an empty default approver as —.
- Passwords: at least 12 characters with a letter and a number.

Round 2 (the first round-2 take ran 6:43, over the 6:00 limit, so several lines were shortened; the second ran 6:11, so more were, and Anita's password goes in at once).
Round 2 re-check (2026-12-02, app bf70101 + helper fixes, port 21003):
- Roles & permissions opens on the Accounts tab. Accounts: *Vendor bank details* View ticked, Edit
  not ticked. Accounts Manager: Vendor bank details View; *Budgets & variance grid* View partly ticked
  (month:view and budget:view, so Monthly plans and Budgets read-only); Payments Edit and Cancel
  ticked (payment reversal is v54 `payment:reverse` for Admin and Accounts Manager). Role descriptions
  unchanged.
- Edit panel now starts with *Sign-in email* (admins only), hint *Correct a mistyped address here.
  Saving a new one signs them out everywhere; they sign in with the new address.* It also has
  *Reset password*.
- Deactivating Rajesh (untick Active, Save user) opens *Deactivate Rajesh Iyer?* / *Nothing has been
  saved yet.*, a warning *Rajesh Iyer is the default approver for 3 users.*, a table (*Default
  approver for*: Anita, Farhan, Kavya), a required tick *I will give these users a new default
  approver*, **Cancel** (a link back to Users) and **Deactivate anyway**. Kavya has no dependants, so
  she would be deactivated with no warning; Step 5 now uses Rajesh and shows the warning page on
  camera, then Cancel. Nothing is saved.

---

## Title card (narrated)

Bullets: Understand the built-in roles, in plain words · Add Sunrise's team, each with the right roles ·
Choose who approves whom, and know what to do when someone leaves

> Welcome back. Sunrise Infra's rules are set; now it needs its people.
> In this video, you meet the roles, add the team, choose who approves whom, and see what to do when someone leaves.

## Step 1 — Four roles, in plain words

Card: the roles, one lit at a time.

> What a person may do in DOSA comes from their roles. Four are built in.

*Light Requester.*
> A Requester raises requests: asks for money, with the reason and the bill.

*Light Manager.*
> A Manager approves: they decide on the requests sent to them, and approve, send back, or reject.

*Light Accounts.*
> Accounts pays: they take approved requests, pay them, and record how and when.

*Light Admin.*
> And an Admin runs the setup: the rules, the people, the lists, as Priya is doing now.

*Light Accounts Manager.*
> There is also a ready-made fifth role, Accounts Manager, for whoever oversees the accounts team.
> They can look at budgets and monthly plans, and correct or reverse a payment.

*All lit.*
> One person can hold several roles.

## Step 2 — The Roles & permissions screen

Under the transition (off camera): sign in as Priya and open Roles & permissions. Signing in is shown on
camera in videos 1 and 2; doing it here under the card keeps this video inside six minutes (the first
take, with an on-camera sign-in, ran 6:08).

*Ring the tabs.*
> This is Roles & permissions, from the Administration card on Home.
> Each tab is one role. Accounts Manager is marked custom: it is a starting point you may change.

*Ring the grid header.*
> The grid shows what the role may do on each part of the app: view, create, edit, approve, and so on.

*Scroll to and ring the Vendor bank details row (Accounts tab).*
> For example, Accounts may view a vendor’s bank details, to pay the right account, but not change them.

*Ring Records it can see.*
> Records it can see decides whose requests and payments they see: their own, the ones sent to them, or all of them.

*Ring Copy this role.*
> Sunrise keeps the built-in roles. For a different mix, you would copy a role and change the copy.

## Step 3 — Adding your team

Under the transition: open Users.

> People are added on the Users screen. Right now, only Priya is here.
> Start with Rajesh Iyer, the Managing Director. Select Add user.

*Ring Priya's row; click ＋ Add user; type Rajesh's email and name.*
> Rajesh approves requests, so tick Manager.

*Tick Manager.*
> Give him a starting password of at least twelve characters, and hand it to him privately.

*Type the password.*
> Leave Active ticked, and add him.

*Click Add User; ring Rajesh's row.*
> Rajesh is on the list. Next, Anita Desai, the project manager for Pune Metro.

*Add user; type Anita's email and name.*
> Anita raises requests for her project, and approves her site team's. So tick both Requester and Manager.

*Tick both; type the password; Add User; ring Anita's row.*
> Roles add up: Anita can do everything both roles allow.
> Add the rest of the team the same way.

## Step 4 — Who approves whom

Under the transition (off camera): add Farhan, Vikram, Kavya, Meera and Suresh; reload Users.

> Here is the whole team: Farhan, Vikram and Kavya raise requests, Meera works in accounts,
> and Suresh Menon, the finance controller, is the Accounts Manager.

*Ring the Default approver column.*
> The Default approver column is empty, and with approver choice off, nobody can send a request until theirs is set.
> Select Edit on Anita's row.

*Click Edit on Anita; ring Sign-in email.*
> This panel is also where you correct a mistyped sign-in email.

> Anita's requests go to Rajesh. Choose him in Default approver for their own requests.

*Select Rajesh Iyer; ring the hint.*
> Only people who can approve are offered, and never Anita herself. Select Save user.

*Save user.*
> Farhan's requests go to Rajesh too.

*Edit Farhan → Rajesh Iyer → Save user.*
> Vikram's go to Anita, his project manager.

*Edit Vikram → Anita Desai → Save user.*
> And Kavya’s to Rajesh.

*Edit Kavya → Rajesh Iyer → Save user. Ring the Default approver column.*
> Now everyone who raises requests has someone to send them to.

## Step 5 — When someone leaves

> Last, when someone leaves. Let’s try it with Rajesh’s Edit panel.

*Click Edit on Rajesh's row; ring Active.*
> You never delete a person. You untick Active, and select Save user.
> They can no longer sign in, but every request they raised, approved or paid keeps their name.

*Untick Active; Save user → Deactivate Rajesh Iyer?; ring the warning and the table.*
> Nothing is saved yet. The app lists the three people whose requests go to Rajesh, and any requests waiting for him.

*Ring the tick box.*
> To go ahead, you tick that you will give them a new approver, and select Deactivate anyway.

*Ring Cancel.*
> Nobody is leaving Sunrise today, so select Cancel.

*Click Cancel → Users; Rajesh still Active.*

## Recap (closing card, narrated)

Ticks:
- Requester raises, Manager approves, Accounts pays, Admin runs the setup
- Saw Roles & permissions, and left the built-in roles as they are
- Added Sunrise's seven people with their roles
- Gave every requester a default approver
- Know how to switch off someone who leaves

Next: Video 4 — Projects and expense heads

> You met the roles, added Sunrise’s team, and chose who approves whom.
> Next, projects and expense heads, where every rupee is booked. See you there.
