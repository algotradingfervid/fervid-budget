import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { admin, series, videos } from './story';

/** Video 1 — the script with its reasons is scripts/01-welcome.md. */

const explainer = (active?: number) =>
  listCard({
    eyebrow: 'What DOSA does',
    heading: 'Every rupee goes through four steps',
    columns: 2,
    active,
    items: [
      { title: 'Raise', text: 'Someone asks for money, with the reason and the bill.' },
      { title: 'Approve', text: 'Their manager says yes, sends it back, or says no.' },
      { title: 'Pay', text: 'Accounts pays it and records how and when.' },
      { title: 'Track', text: 'The spend is counted against the month’s budget.' }
    ]
  });

const roadmap = (active?: number) =>
  listCard({
    eyebrow: series.title,
    heading: 'Your setup roadmap',
    columns: 2,
    active,
    items: [
      { tag: '2', title: 'Company rules', text: 'Request numbers, attachments, urgency, reminders.' },
      { tag: '3', title: 'Roles and people', text: 'Who can do what, and who approves whom.' },
      { tag: '4', title: 'Projects and expense heads', text: 'Where every rupee is booked.' },
      { tag: '5', title: 'Budgets and monthly plans', text: 'How much each head may spend each month.' },
      { tag: '6', title: 'Vendors and bank details', text: 'Who you pay, and where the money goes.' },
      { tag: '7', title: 'Recoverables and notifications', text: 'Money that comes back; who is told what.' },
      { tag: '8', title: 'Go-live check', text: 'A first request raised, approved and paid.' }
    ]
  });

const sidebarGroup = (t: Tut, name: string) => t.page.locator(`aside.sidebar div.sgroup:text-is("${name}") + nav.side-nav`);

async function signInOnCamera(t: Tut, password: string) {
  await t.type(t.page.getByLabel('Email'), admin.email);
  await t.type(t.page.getByLabel('Password'), password);
}

defineTutorial({
  number: 1,
  slug: videos[0].slug,
  title: videos[0].title,
  summary:
    'What DOSA does for the company, how the first administrator signs in and changes the first password, a tour of the home screen and menu, and the order of the remaining setup steps.',
  bullets: [
    'Understand what DOSA does for your company',
    'Sign in for the first time and make the password your own',
    'Find your way around, and see the setup plan'
  ],
  intro: [
    `Welcome to ${series.title}.`,
    `We will follow one company, ${series.company}, from an empty system to its first paid request.`,
    'In this video, you sign in, make the password your own, find your way around, and see the plan for the rest of the setup.'
  ],
  scenes: [
    {
      title: 'What DOSA does',
      before: (t) => t.overlay({ panel: explainer() }, 0, true),
      steps: [
        say('First, here is what DOSA does, in one minute.', 'Every rupee the company spends goes through four steps.'),
        act((t) => t.showPanel(explainer(0))),
        say('First, someone raises a request. For example, a site engineer asks for ₹1,85,000 for cement.'),
        act((t) => t.showPanel(explainer(1))),
        say('Next, their manager approves it. Nobody can approve their own request.'),
        act((t) => t.showPanel(explainer(2))),
        say('Then the accounts team pays it, and records the payment.'),
        act((t) => t.showPanel(explainer(3))),
        say('Finally, the payment is counted against that month’s budget, so you always know what is spent, and what is left.'),
        act((t) => t.showPanel(explainer())),
        say('And every step is recorded with a name and a time.')
      ]
    },
    {
      title: 'Signing in for the first time',
      steps: [
        say(
          'Whoever installed DOSA will send you its address, and a first password.',
          'Open the address in your browser to see the DOSA sign-in page.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.getByRole('link', { name: "Can't sign in?" }));
          await t.ring(t.page.getByRole('link', { name: "Can't sign in?" }));
        }),
        say('Stuck here? Can’t sign in shows whom to ask.'),
        act(async (t) => {
          await t.unring();
          await t.ring(t.page.locator('form[action="/login"] label').filter({ has: t.page.locator('input') }), 4);
        }),
        say('Type your email address, then the password you were given.'),
        act(async (t) => {
          await signInOnCamera(t, admin.firstPassword);
          await t.unring();
        }),
        say('Now select Login.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
          await t.ring(t.page.getByRole('heading', { name: `Good day, ${admin.name}` }));
        }),
        say(`You are in. The app greets you by name: here, ${admin.name}, who runs finance and administration at Sunrise Infra.`),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Make the password your own',
      steps: [
        say(
          'Someone else chose that first password, so it is not really a secret. Let us change it.',
          'You do this on the Users screen, where you will later manage everyone else.'
        ),
        act((t) => t.click(t.page.locator('.work-areas a[href="/users"]'))),
        say('Right now, you are the only person here. Select Edit on your row.'),
        act(async (t) => {
          await t.click(t.page.locator('tr', { hasText: admin.name }).getByRole('button', { name: 'Edit' }));
          await expect(t.page.getByLabel('Reset password')).toBeVisible();
          await t.ring(t.page.getByLabel('Reset password'));
        }),
        say('Type a new password in Reset password: at least twelve characters, with a letter and a number.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Reset password'), admin.password);
          await t.unring();
        }),
        say('Then select Save user.'),
        act(async (t) => {
          await t.click(t.page.locator('.overlay:not([hidden])').getByRole('button', { name: 'Save user' }));
          // Changing your own password keeps this browser signed in.
          await expect(t.page).toHaveURL(/\/users$/);
          await expect(t.page.getByRole('heading', { name: 'Users' })).toBeVisible();
        }),
        say(
          'You stay signed in here. Any other browser still using the old password is signed out.',
          'Done. Now only you know your password.'
        )
      ]
    },
    {
      title: 'Your home screen',
      before: async (t) => {
        // Sign-in may have returned to Users; the scene starts on Home.
        await t.goto('/');
      },
      steps: [
        say('This is your home screen. You land here every time you sign in.'),
        act((t) => t.ring(t.page.locator('.metric-strip'), 8)),
        say(
          'These tiles count work waiting for someone, such as requests to approve, or to pay.',
          'They are all zero, because Sunrise Infra has not raised a request yet.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('.pb-actions a', { hasText: 'New request' }));
          await t.ring(t.page.locator('.pb-actions a', { hasText: 'New request' }));
        }),
        say('The + New request button is how your team will ask for money, once the setup is done.'),
        act(async (t) => {
          const card = t.page.locator('.work-areas section.area', { hasText: 'Budget events' });
          await t.moveTo(card.locator('.a-head'));
          await t.ring(card, 6);
        }),
        say('Budget events lists budget matters to look at, such as a month with no budget yet.'),
        act(async (t) => {
          await t.unring();
          const card = t.page.locator('.work-areas section.area', { hasText: 'Administration' });
          await t.moveTo(card.locator('.a-head'));
          await t.ring(card, 6);
        }),
        say('The Administration card, which only administrators see, has shortcuts to Configuration, Roles & permissions, Users, and Vendors.', 'The last one, Help videos, brings you back to these videos, and to short videos on everyday tasks.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Finding your way: the menu',
      steps: [
        say('On the left is the menu, grouped by the kind of work.'),
        act(async (t) => {
          await t.moveTo(sidebarGroup(t, 'Requests'), { dx: 150 });
          await t.ring(sidebarGroup(t, 'Requests'), 4);
        }),
        say('Requests is where requests are raised, approved, and lined up for payment.'),
        act(async (t) => {
          await t.ring(t.page.locator('aside.sidebar div.sgroup:text-is("Payments") + nav.side-nav, aside.sidebar div.sgroup:text-is("Budget") + nav.side-nav'), 4);
          await t.moveTo(sidebarGroup(t, 'Budget'), { dx: 150 });
        }),
        say('Payments records everything paid. Budget holds the budgets, the monthly plans, and the variance grid: budget against actual spend.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(sidebarGroup(t, 'Admin'));
          await t.moveTo(sidebarGroup(t, 'Masters'), { dx: 150 });
          await t.ring(sidebarGroup(t, 'Masters'), 4);
        }),
        say('Masters holds your lists: vendors, projects, and expense heads.'),
        act(async (t) => {
          await t.moveTo(sidebarGroup(t, 'Admin'), { dx: 150 });
          await t.ring(sidebarGroup(t, 'Admin'), 4);
        }),
        say('Admin holds the company-wide settings: users, roles, configuration, notification rules, the audit log, and backups.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('aside.sidebar .side-logout'), 'end');
          await t.moveTo(t.page.locator('aside.sidebar .side-user'));
          await t.ring(t.page.locator('aside.sidebar .side-user, aside.sidebar a[href="/account/password"], aside.sidebar .side-logout'), 4);
        }),
        say(
          'At the bottom are your name, your role, Change password, and Log out.',
          'Other people see a shorter menu: only what their role allows.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Your setup roadmap',
      before: (t) => t.overlay({ panel: roadmap() }, 0, true),
      steps: [
        say('Here is the plan for the rest of the setup. The order matters.'),
        act((t) => t.showPanel(roadmap(0))),
        say('First, the company rules. Set them before the first request, so every request number has the same shape.'),
        act((t) => t.showPanel(roadmap(1))),
        say('Next, people, each with someone to approve their requests.'),
        act((t) => t.showPanel(roadmap(2))),
        say('Then projects and expense heads: where spending is booked, like Pune Metro, and Cement and steel.'),
        act((t) => t.showPanel(roadmap(3))),
        say('Then a budget for each head, for each month.'),
        act((t) => t.showPanel(roadmap(4))),
        say('Then vendors and their bank details, so accounts knows whom to pay.'),
        act((t) => t.showPanel(roadmap(5))),
        say('Then recoverable categories, for money that comes back, like deposits. And notification rules: who is told what, and when.'),
        act((t) => t.showPanel(roadmap(6))),
        say('Finally, the go-live check: one real request, approved, paid, and counted against the budget.'),
        act((t) => t.showPanel(roadmap())),
        say('Each step needs the one before it, so follow the videos in order.')
      ]
    }
  ],
  recap: [
    'Signed in with the address and first password you were given',
    'Changed the first password to your own',
    'Toured the home screen, the Administration card and the menu',
    'Saw the seven setup steps, and why they go in this order'
  ],
  outro: [
    'In this video, you signed in, made the password your own, toured the home screen and the menu, and saw the setup plan.',
    'Next, we set the company rules on the Configuration screen. See you there.'
  ],
  next: { n: 2, title: videos[1].title }
});
