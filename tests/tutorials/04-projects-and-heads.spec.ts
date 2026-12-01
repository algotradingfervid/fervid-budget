import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { companyAfter } from './state';
import { admin, headSwitchedOff, projectFirstName, projects, series, videos, type Head } from './story';

/** Video 4 — the script with its reasons is scripts/04-projects-and-heads.md. */

const [pune, nashik, office] = projects;

const concepts = (active?: number) =>
  listCard({
    eyebrow: 'In plain words',
    heading: 'Where every rupee is booked',
    columns: 2,
    active,
    items: [
      { title: 'Project', text: 'A job, a site, or a part of the business that spends money.' },
      { title: 'Expense head', text: 'A budget line inside a project: what the money is for.' },
      { title: 'Requests and payments', text: 'Each one names one project and one head.' },
      { title: 'Budgets', text: 'Each head gets an amount for each month (next video).' }
    ]
  });

const sunrise = (active?: number) =>
  listCard({
    eyebrow: `${series.companyShort}: projects and heads`,
    heading: 'Three projects, ten expense heads',
    active,
    items: projects.map((p) => ({ title: p.name, text: p.heads.map((h) => h.name).join(' · ') }))
  });

const sidebarGroup = (t: Tut, name: string) => t.page.locator(`aside.sidebar div.sgroup:text-is("${name}") + nav.side-nav`);
async function signInOnCamera(t: Tut) {
  await t.type(t.page.getByLabel('Email'), admin.email);
  await t.type(t.page.getByLabel('Password'), admin.password);
  await t.click(t.page.getByRole('button', { name: 'Login' }));
  await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
}

const sideLink = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);

/** Opens a Masters screen from the menu (the admin's menu is taller than the window). */
async function openFromMenu(t: Tut, href: string) {
  await t.scrollTo(sidebarGroup(t, 'Masters'));
  await t.click(sideLink(t, href));
  await expect(t.page).toHaveURL(new RegExp(`${href}$`));
}

const addForm = (t: Tut, action: string) => t.page.locator(`form.setup-form[action="${action}"]`);

async function addProject(t: Tut, name: string, order: number) {
  const form = addForm(t, '/projects');
  await t.type(form.locator('input[name="name"]'), name);
  await t.type(form.locator('input[name="sort_order"]'), String(order));
  await t.click(form.getByRole('button', { name: 'Add Project' }));
  await expect(t.page.getByLabel(`Name for ${name}`, { exact: true })).toBeVisible();
}

async function addHead(t: Tut, project: string | null, head: Head, order: number) {
  const form = addForm(t, '/heads');
  if (project) await t.select(form.locator('select[name="project_id"]'), project);
  await t.type(form.locator('input[name="name"]'), head.name);
  await t.type(form.locator('input[name="due_day"]'), String(head.dueDay));
  await t.type(form.locator('input[name="sort_order"]'), String(order));
  await t.click(form.getByRole('button', { name: 'Add Head' }));
  await expect(t.page.getByLabel(`Head name for ${head.name}`, { exact: true })).toBeVisible();
}

/** The add form's Project select resets to the first project after each add. */
async function addHeads(t: Tut, project: string, heads: Head[], from = 0) {
  for (const [j, head] of heads.entries()) {
    if (j < from) continue;
    await addHead(t, project === projectFirstName ? null : project, head, j + 1);
  }
}

/**
 * Under a transition card: the heads the viewer has just seen added "the same
 * way", filled in without the cursor (same form, same values).
 */
async function addHeadsUnderCard(t: Tut, project: string, heads: Head[], from: number) {
  for (const [j, head] of heads.entries()) {
    if (j < from) continue;
    const form = addForm(t, '/heads');
    await form.locator('select[name="project_id"]').selectOption({ label: project });
    await form.locator('input[name="name"]').fill(head.name);
    await form.locator('input[name="due_day"]').fill(String(head.dueDay));
    await form.locator('input[name="sort_order"]').fill(String(j + 1));
    await form.getByRole('button', { name: 'Add Head' }).click();
    await expect(t.page.getByLabel(`Head name for ${head.name}`, { exact: true })).toBeVisible();
  }
}

/** The whole row of a head on Heads. */
const headRow = (t: Tut, name: string) => t.page.locator('tr').filter({ has: t.page.getByLabel(`Head name for ${name}`, { exact: true }) });

async function switchHead(t: Tut, on: boolean) {
  const row = headRow(t, headSwitchedOff);
  await t.click(row.locator('input[name="active"]'));
  await expect(row.locator('input[name="active"]')).toBeChecked({ checked: on });
  await t.click(row.getByRole('button', { name: 'Save' }));
  const saved = headRow(t, headSwitchedOff);
  await expect(saved.locator('input[name="active"]')).toBeChecked({ checked: on });
  await t.scrollTo(saved);
  await t.ring(saved, 4);
}

defineTutorial({
  number: 4,
  slug: videos[3].slug,
  title: videos[3].title,
  summary:
    'What a project and an expense head are, adding Sunrise Infra’s three projects and ten heads with their usual payment days, renaming a project, and switching a head off without losing its history.',
  bullets: [
    'Understand projects and expense heads',
    'Add Sunrise Infra’s three projects and their heads',
    'Rename a project, and switch a head off and back on'
  ],
  intro: [
    'Welcome back. In this video, you add Sunrise Infra’s projects, and the expense heads inside each one.',
    'You will also rename a project, and switch a head off without losing its history.'
  ],
  setup: (page) => companyAfter(page, 3),
  scenes: [
    {
      title: 'Projects and expense heads, in plain words',
      before: (t) => t.overlay({ panel: concepts() }, 0, true),
      steps: [
        say('First, two words you will see everywhere.'),
        act((t) => t.showPanel(concepts(0))),
        say('A project is a job, a site, or a part of the business that spends money.'),
        act((t) => t.showPanel(concepts(1))),
        say('An expense head is a budget line inside a project: what the money is for.'),
        act((t) => t.showPanel(concepts(2))),
        say('Every request and every payment names one project and one head, so you always know where each rupee went.'),
        act((t) => t.showPanel(concepts(3))),
        say('And each head gets a budget for each month. That is the next video.'),
        act((t) => t.showPanel(sunrise())),
        say('Sunrise Infra has three projects: two construction sites, and the head office, each with a few clear heads.')
      ]
    },
    {
      title: 'Adding the projects',
      steps: [
        say('Sign in with your own password, as before.'),
        act((t) => signInOnCamera(t)),
        say('Projects are under Masters, in the menu. Select Projects.'),
        act(async (t) => {
          await openFromMenu(t, '/projects');
          await t.ring(addForm(t, '/projects'), 4);
        }),
        say(`Type the first project’s name. We will call it ${projectFirstName}, for now.`),
        act(async (t) => {
          await t.unring();
          await t.type(addForm(t, '/projects').locator('input[name="name"]'), projectFirstName);
        }),
        say('Order sets where it sits in every list. Lower comes first, so type one.'),
        act((t) => t.type(addForm(t, '/projects').locator('input[name="sort_order"]'), '1')),
        say('Leave Active ticked, and select Add Project.'),
        act(async (t) => {
          await t.click(addForm(t, '/projects').getByRole('button', { name: 'Add Project' }));
          const row = t.page.locator('tr').filter({ has: t.page.getByLabel(`Name for ${projectFirstName}`, { exact: true }) });
          await expect(row).toBeVisible();
          await t.ring(row, 4);
        }),
        say(`Now add the other two the same way: ${nashik.name} as two, and ${office.name} as three.`),
        act(async (t) => {
          await t.unring();
          await addProject(t, nashik.name, 2);
          await addProject(t, office.name, 3);
          await t.ring(t.page.locator('table tbody'), 4);
        }),
        say('Three projects. Next, the heads inside them.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Adding the expense heads',
      steps: [
        say('Select Heads, just below Projects.'),
        act(async (t) => {
          await openFromMenu(t, '/heads');
          await t.ring(addForm(t, '/heads').locator('select[name="project_id"], input[name="name"], input[name="due_day"]'), 4);
        }),
        say(
          'Choose the project, type the head name, and the due day: the day of the month this spending is usually paid.',
          'The due day blocks nothing; it helps the variance grid flag a head still unpaid after that day.'
        ),
        act(async (t) => {
          await t.unring();
          await addHead(t, null, pune.heads[0], 1);
          await t.ring(headRow(t, pune.heads[0].name), 4);
        }),
        say(`${pune.heads[0].name} is in. Now the other three ${projectFirstName} heads.`),
        act(async (t) => {
          await t.unring();
          await addHeads(t, projectFirstName, pune.heads, 1);
        }),
        say(`For ${nashik.name}, choose it in Project first, so its heads land in the right place.`),
        act(async (t) => {
          await addHead(t, nashik.name, nashik.heads[0], 1);
          await t.ring(headRow(t, nashik.heads[0].name), 4);
        }),
        say('The rest go in the same way.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Renaming, and switching a head off',
      before: async (t) => {
        await addHeadsUnderCard(t, nashik.name, nashik.heads, 1);
        await addHeadsUnderCard(t, office.name, office.heads, 0);
        await t.goto('/heads');
      },
      steps: [
        act(async (t) => {
          await t.scrollTo(headRow(t, office.heads[2].name));
          await t.ring(t.page.locator('table tbody'), 4);
        }),
        say('Here are all ten heads, each under its project, with its own due day.'),
        act((t) => t.unring()),
        say(
          `Names change. Sunrise has bid for another Pune Metro package, so ${projectFirstName} alone will soon be confusing.`,
          'To rename it, open Projects, type over the name, and select Save on its row.'
        ),
        act(async (t) => {
          await openFromMenu(t, '/projects');
          const name = t.page.getByLabel(`Name for ${projectFirstName}`, { exact: true });
          const row = t.page.locator('tr').filter({ has: name });
          await t.type(name, pune.name);
          await t.click(row.getByRole('button', { name: 'Save' }));
          const renamed = t.page.locator('tr').filter({ has: t.page.getByLabel(`Name for ${pune.name}`, { exact: true }) });
          await expect(renamed).toBeVisible();
          await t.ring(renamed, 4);
        }),
        say('Renaming is safe: everything filed under the project follows the new name.'),
        act(async (t) => {
          await t.unring();
          await openFromMenu(t, '/heads');
          const selects = t.page.locator(`tbody select[name="project_id"][title="${pune.name}"]`);
          await expect(selects).toHaveCount(pune.heads.length);
          await t.moveTo(selects.first());
          await t.ring(selects, 4);
        }),
        say('Its four heads already show it.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(headRow(t, headSwitchedOff));
          await t.moveTo(headRow(t, headSwitchedOff).locator('input[name="active"]'));
          await t.ring(headRow(t, headSwitchedOff), 4);
        }),
        say(
          'Now suppose the survey work on the highway is done.',
          'There is no delete button, on purpose: deleting a head would wipe out the record of everything paid against it.',
          'Instead, untick Active, and select Save.'
        ),
        act(async (t) => {
          await t.unring();
          await switchHead(t, false);
        }),
        say(
          'The head is now inactive. Nobody can choose it for a new request, but its history stays in the reports.',
          'It saved straight away, because nothing uses it yet. Once a head has requests or future budgets, DOSA first lists them and asks you to confirm.',
          'Sunrise still needs it for now, so tick Active again, and select Save.'
        ),
        act(async (t) => {
          await t.unring();
          await switchHead(t, true);
        }),
        say('It is back, with nothing lost.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Learned what a project and an expense head are',
    'Added three projects, in the order they should appear',
    'Added ten expense heads, each with its usual payment day',
    'Renamed a project, and switched a head off and back on'
  ],
  outro: [
    'In this video, you added three projects and ten expense heads, renamed a project, and switched a head off and back on.',
    'Next, we give each head a budget for each month. See you there.'
  ],
  next: { n: 5, title: videos[4].title }
});
