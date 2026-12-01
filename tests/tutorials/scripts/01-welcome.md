# Video 1 — Welcome, first sign-in and the setup roadmap

Series: *Setting up DOSA for a new company* · Spec: `tests/tutorials/01-welcome.spec.ts`
Output: `output/tutorials/videos/01-welcome-and-first-sign-in.*` · Target length: 4–5 minutes

**Starting state:** serve.sh's empty company. Only the first administrator, Priya Sharma
(`priya.sharma@sunriseinfra.example`), exists, with the first password she was handed
(`Sunrise@Start2026`). No off-camera setup.
**Ending state** (what `companyAfter(page, 1)` reproduces): Priya's password is `Priya#Sunrise2026`.

Facts checked against the app (not just the manual), re-checked 2026-11-30 on the DOSA screens, and again 2026-12-02 on bf70101:
- The sign-in page shows the full DOSA logo ("Crispy finance.") above the heading **Sign in**, then Email,
  Password, the **Login** button and a **Can't sign in?** link. With email off, that page says email reset is not
  enabled and names the administrator to contact (Priya Sharma). A wrong password shows "Invalid email or password";
  the sign-in limits count wrong passwords only (not shown on camera).
- Email is off unless an allowed mail server is set up, so the roadmap says "who is told what", not "who gets an email".
- Every user now has **Change password** (/account/password) under the name block in the sidebar. The video still
  uses Users → Edit → **Reset password** → **Save user** (it introduces the Users screen); saving your own new
  password now keeps this browser signed in and stays on Users (tried on the running app; `users.go` re-issues the
  session), and every other session of that user ends.
- The password rule (12+ characters, a letter and a number) is from `docs/manual/admin/people.html`.
- Home shows a **Budget events** card for an admin; on the empty company it lists "<this month> has no budget".
- Home tiles, the **Administration** card and its five links (Configuration, Roles & permissions, Users,
  Vendors, Help videos), and the menu groups (Requests, Payments, Budget, Reports, Masters, Admin, Help, Coming soon) are as the running
  app draws them for an Admin. The first menu entry under Requests is **All requests**. The name block at the
  bottom is followed by **Change password** and **Log out**. The Help videos page (/help/tutorials) is titled
  "Help videos"; on a server without the videos folder it says "No help videos yet" (not shown on camera).
- No amounts are typed in this video, so the amount-field change (refusing "2e5") does not apply.
- Numbering changes affect new requests only (`docs/manual/admin/configuration.html`), which is why the
  company rules come first.

Rhythm: say what we're about to do → do it → say what changed. Nothing moves while the narrator talks.

---

## Title card (narrated)

Card: series name · "Video 1 of 8" · title · bullets:
- Understand what DOSA does for your company
- Sign in for the first time and make the password your own
- Find your way around, and see the setup plan

> Welcome to Setting up DOSA for a new company.
> We will follow one company, Sunrise Infra Projects Pvt Ltd, from an empty system to its first paid request.
> In this video, you sign in, make the password your own, find your way around, and see the plan for the rest of the setup.

## Step 1 — What DOSA does

Under the transition: a four-step explainer card replaces the title card (Raise · Approve · Pay · Track).

> First, here is what DOSA does, in one minute.
> Every rupee the company spends goes through four steps.

*Light step 1, Raise.*
> First, someone raises a request. For example, a site engineer asks for ₹1,85,000 for cement.

*Light step 2, Approve.*
> Next, their manager approves it. Nobody can approve their own request.

*Light step 3, Pay.*
> Then the accounts team pays it, and records the payment.

*Light step 4, Track.*
> Finally, the payment is counted against that month's budget, so you always know what is spent, and what is left.

*All steps lit again.*
> And every step is recorded with a name and a time.

## Step 2 — Signing in for the first time

Under the transition: the explainer card is removed; the sign-in page is on screen.

> Whoever installed DOSA will send you its address, and a first password.
> Open the address in your browser to see the DOSA sign-in page.

*Ring the **Can't sign in?** link.*
> Stuck here? Can't sign in shows whom to ask.

*Ring the Email and Password fields.*
> Type your email address, then the password you were given.

*Type `priya.sharma@sunriseinfra.example`, then the first password, at a human pace.*
> Now select Login.

*Click Login → Home. Ring the greeting.*
> You are in. The app greets you by name: here, Priya Sharma, who runs finance and administration at Sunrise Infra.

## Step 3 — Make the password your own

> Someone else chose that first password, so it is not really a secret. Let us change it.
> You do this on the Users screen, where you will later manage everyone else.

*Click **Users** on the Administration card.*
> Right now, you are the only person here. Select Edit on your row.

*Click Edit on Priya Sharma's row → the edit panel opens. Ring Reset password.*
> Type a new password in Reset password: at least twelve characters, with a letter and a number.

*Type the new password.*
> Then select Save user.

*Click Save user → still signed in, back on Users.*
> You stay signed in here. Any other browser still using the old password is signed out.
> Done. Now only you know your password.

## Step 4 — Your home screen

Under the transition: open Home.

> This is your home screen. You land here every time you sign in.

*Ring the tiles.*
> These tiles count work waiting for someone, such as requests to approve, or to pay.
> They are all zero, because Sunrise Infra has not raised a request yet.

*Glide to and ring **+ New request**.*
> The + New request button is how your team will ask for money, once the setup is done.

*Glide to and ring the Budget events card.*
> Budget events lists budget matters to look at, such as a month with no budget yet.

*Glide to and ring the Administration card.*
> The Administration card, which only administrators see, has shortcuts to Configuration, Roles & permissions, Users, and Vendors.
> The last one, Help videos, brings you back to these videos, and to short videos on everyday tasks.

## Step 5 — Finding your way: the menu

> On the left is the menu, grouped by the kind of work.

*Ring the Requests group.*
> Requests is where requests are raised, approved, and lined up for payment.

*Ring Payments and Budget.*
> Payments records everything paid. Budget holds the budgets, the monthly plans, and the variance grid: budget against actual spend.

*Scroll the menu; ring Masters.*
> Masters holds your lists: vendors, projects, and expense heads.

*Ring Admin.*
> Admin holds the company-wide settings: users, roles, configuration, notification rules, the audit log, and backups.

*Scroll to the bottom; ring the name block, Change password and Log out.*
> At the bottom are your name, your role, Change password, and Log out.
> Other people see a shorter menu: only what their role allows.

## Step 6 — Your setup roadmap

Under the transition: the roadmap card (videos 2–8).

> Here is the plan for the rest of the setup. The order matters.

*Light 2 — Company rules.*
> First, the company rules. Set them before the first request, so every request number has the same shape.

*Light 3 — Roles and people.*
> Next, people, each with someone to approve their requests.

*Light 4 — Projects and expense heads.*
> Then projects and expense heads: where spending is booked, like Pune Metro, and Cement and steel.

*Light 5 — Budgets and monthly plans.*
> Then a budget for each head, for each month.

*Light 6 — Vendors.*
> Then vendors and their bank details, so accounts knows whom to pay.

*Light 7 — Recoverables and notifications.*
> Then recoverable categories, for money that comes back, like deposits. And notification rules: who is told what, and when.

*Light 8 — Go-live check.*
> Finally, the go-live check: one real request, approved, paid, and counted against the budget.

*All lit.*
> Each step needs the one before it, so follow the videos in order.

## Recap (closing card, narrated)

Card ticks:
- Signed in with the address and first password you were given
- Changed the first password to your own
- Toured the home screen, the Administration card and the menu
- Saw the seven setup steps, and why they go in this order

Next: Video 2 — Company rules

> In this video, you signed in, made the password your own, toured the home screen and the menu, and saw the setup plan.
> Next, we set the company rules on the Configuration screen. See you there.
