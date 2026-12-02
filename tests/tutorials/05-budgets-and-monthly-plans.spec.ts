import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { companyAfter, monthKey, planStoryHeads, postForm } from './state';
import { admin, lockReason, projects, series, videos } from './story';

/** Video 5 — the script with its reasons is scripts/05-budgets-and-monthly-plans.md. */

const thisMonth = monthKey(0);
const nextMonth = monthKey(1);
const lastMonth = monthKey(-1);
const [pune] = projects;

const rupees = (n: number) => '₹' + n.toLocaleString('en-IN');

const concepts = (active?: number) =>
  listCard({
    eyebrow: 'In plain words',
    heading: 'A budget for every head, every month',
    columns: 2,
    active,
    items: [
      { title: 'Budget', text: 'How much one expense head may spend in one month.' },
      { title: 'Monthly plan', text: 'All the budgets for one month. A draft until you publish it.' },
      { title: 'Variance grid', text: 'Each budget against what was actually paid.' },
      { title: 'Locking', text: 'Closes a finished month, so nothing in it changes.' }
    ]
  });

async function signInOnCamera(t: Tut) {
  await t.type(t.page.getByLabel('Email'), admin.email);
  await t.type(t.page.getByLabel('Password'), admin.password);
  await t.click(t.page.getByRole('button', { name: 'Login' }));
  await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
}

const sideLink = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const budgetBox = (t: Tut, project: string, head: string) => t.page.getByLabel(`Budget for ${project} / ${head}`, { exact: true });

/** Clicks a month box and sets it (a month picker cannot be typed into reliably). */
async function setMonth(t: Tut, box: ReturnType<Tut['page']['locator']>, month: string) {
  await t.moveTo(box);
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
  await box.fill(month);
  await t.pause(0.6);
}

/** Off camera: every story head in this month's draft, with its monthly budget (as afterVideo5 saves it). */
async function budgetTheRest(t: Tut) {
  await planStoryHeads(t.page, thisMonth);
  await t.page.goto(`/budgets?month=${thisMonth}`);
  const fields: [string, string][] = [['month', thisMonth]];
  for (const project of projects) {
    for (const head of project.heads) {
      const name = await budgetBox(t, project.name, head.name).getAttribute('name');
      if (!name) throw new Error(`no budget input for ${project.name} / ${head.name}`);
      fields.push([name, String(head.monthlyBudget)]);
    }
  }
  await postForm(t.page, '/budgets', fields);
}

const lineText = 'Monthly allocation';
const summaryOf = (t: Tut, kind: 'project' | 'head', name: string) =>
  t.page.locator(`details.bp-${kind}`).filter({ has: t.page.locator('summary b').getByText(name, { exact: true }) }).first().locator('summary').first();

/** In the planner: picks an existing item in the Add project / Add expense head dialog. */
async function pickInDialog(t: Tut, label: string) {
  const dialog = t.page.locator('#bp-item-dialog');
  await expect(dialog).toBeVisible();
  await t.select(dialog.locator('#bp-existing'), label);
  await t.click(dialog.locator('#bp-item-save'));
  await expect(dialog).toBeHidden();
}

defineTutorial({
  number: 5,
  slug: videos[4].slug,
  title: videos[4].title,
  summary:
    'What a budget, a monthly plan and the variance grid are; building this month’s budget as a draft, publishing it, copying it into next month, where budget against spending is tracked, and locking a finished month with a reason.',
  bullets: [
    'Understand budgets, drafts and monthly plans',
    'Budget this month, publish it, and copy it into next month',
    'See budget against spending, and lock a finished month'
  ],
  intro: [
    'Welcome back. In this video, you budget Sunrise Infra’s heads, publish the budget, and copy it into next month.',
    'You will also see where spending is tracked, and how to lock a finished month.'
  ],
  setup: (page) => companyAfter(page, 4),
  scenes: [
    {
      title: 'Budgets and monthly plans, in plain words',
      before: (t) => t.overlay({ panel: concepts() }, 0, true),
      steps: [
        say('First, four ideas, in plain words.'),
        act((t) => t.showPanel(concepts(0))),
        say(`A budget is how much one head may spend in one month, like ${rupees(pune.heads[0].monthlyBudget)} for ${pune.heads[0].name}, on Pune Metro.`),
        act((t) => t.showPanel(concepts(1))),
        say('A monthly plan is all of one month’s budgets. It starts as a draft, and counts once you publish it.'),
        act((t) => t.showPanel(concepts(2))),
        say('The variance grid sets each budget against what was actually paid.'),
        act((t) => t.showPanel(concepts(3))),
        say('And locking closes a finished month, so nobody can change it.'),
        act((t) => t.showPanel(concepts()))
      ]
    },
    {
      title: 'This month’s budget, as a draft',
      steps: [
        say('Sign in as before.'),
        act(async (t) => {
          await signInOnCamera(t);
          const event = t.page.locator(`main a[href="/budgets/new?month=${thisMonth}"]`);
          await expect(event).toContainText('has no budget');
          await t.moveTo(event);
          await t.ring(event, 4);
        }),
        say('Home reminds you that this month has no budget. Select Create this month’s budget.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator(`main a[href="/budgets/new?month=${thisMonth}"]`));
          await expect(t.page.getByRole('heading', { name: 'Which month are you planning?' })).toBeVisible();
          const month = t.page.getByLabel('Budget month');
          await expect(month).toHaveValue(thisMonth);
          await t.moveTo(month);
          await t.ring(t.page.locator('label[for="bp-month"], fieldset.bp-start'), 4);
        }),
        say('The planner opens on this month. Keep Start with a blank budget, and select Continue to amounts.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: /Continue to amounts/ }));
          await expect(t.page.getByRole('heading', { name: 'Set your planned spending' })).toBeVisible();
        }),
        say('A budget is made of projects, their heads, and lines. Select Add project, and choose Pune Metro.'),
        act(async (t) => {
          await t.click(t.page.locator('#bp-add-project'));
          await pickInDialog(t, pune.name);
          await t.click(summaryOf(t, 'project', pune.name));
        }),
        say(`Under the project, select Add expense head, and choose ${pune.heads[0].name}. Then open it, and select Add line.`),
        act(async (t) => {
          const h = pune.heads[0];
          await t.click(t.page.getByRole('button', { name: `Add head to ${pune.name}`, exact: true }));
          await pickInDialog(t, h.name);
          await t.click(summaryOf(t, 'head', h.name));
          await t.click(t.page.getByRole('button', { name: `Add line to ${pune.name} / ${h.name}`, exact: true }));
        }),
        say('Describe the line, and type its amount in rupees; no commas needed.'),
        act(async (t) => {
          const h = pune.heads[0];
          await t.type(t.page.getByLabel(`Line 1 description for ${pune.name} / ${h.name}`, { exact: true }), lineText);
          await t.type(t.page.getByLabel(`Line 1 amount for ${pune.name} / ${h.name}`, { exact: true }), String(h.monthlyBudget));
          const total = t.page.locator('.bp-total').filter({ has: t.page.locator('#bp-live-total') });
          await expect(total).toContainText(rupees(pune.heads[0].monthlyBudget) + '.00');
          await t.scrollTo(total);
          await t.ring(total, 4);
        }),
        say('The total adds up as you type. Add every other head the same way. Then select Review budget, and Save as draft.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: /Review budget/ }).first());
          const save = t.page.locator('#bp-save');
          await expect(save).toHaveText('Save as draft');
          await t.click(save);
          await expect(t.page).toHaveURL(new RegExp(`/budgets/plan\\?month=${thisMonth}&saved=1`));
          await t.ring(t.page.locator('[data-month-draft]'), 4);
        }),
        say('Saved, as a draft. Nobody else sees it, and it counts nowhere, until you publish it.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Publishing the budget',
      before: async (t) => {
        // Off camera, the other nine heads join the draft with their amounts, added the same way.
        await budgetTheRest(t);
        await t.goto('/');
      },
      steps: [
                act(async (t) => {
          const event = t.page.locator(`main a[href="/budgets?month=${thisMonth}"]`);
          await expect(event).toContainText('is a draft');
          await t.moveTo(event);
          await t.ring(event, 4);
        }),
        say('To save time, the other nine heads are already added. On Home, the reminder now says this month is a draft. Select it.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator(`main a[href="/budgets?month=${thisMonth}"]`));
          await expect(t.page).toHaveURL(new RegExp(`/budgets\\?month=${thisMonth}$`));
          await t.ring(t.page.locator('[data-month-draft]'), 4);
        }),
        say(
          'Until you publish it, the grid, reports, Home and approvers see no budget for this month.'
        ),
        act(async (t) => {
          await t.unring();
          await expect(budgetBox(t, projects[2].name, projects[2].heads[2].name)).toHaveValue('₹1,20,000.00');
          const del = t.page.getByRole('button', { name: 'Delete draft' });
          await t.moveTo(del);
          await t.ring(del, 4);
        }),
        say('Delete draft would throw it away, with any project or head made inside it. Select Publish instead.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Publish', exact: true }));
          const sheet = t.page.locator('#publish-sheet');
          await expect(sheet).toBeVisible();
          await t.ring(sheet.locator('.sh-body p').first(), 4);
        }),
        say(
          'Once published, a budget can be edited, but not deleted.',
          'Tick the box, and select Publish budget.'
        ),
        act(async (t) => {
          await t.unring();
          const sheet = t.page.locator('#publish-sheet');
          await t.click(sheet.locator('input[name="confirm"]'));
          await t.click(sheet.getByRole('button', { name: 'Publish budget' }));
          await expect(t.page).toHaveURL(new RegExp(`/budgets\\?month=${thisMonth}&published=1`));
          await t.ring(t.page.getByText(/budget is published\. It can be edited, but not deleted\./), 4);
        }),
        say('Published. It now counts everywhere.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Planning next month',
      before: async (t) => {
        await t.goto(`/budgets?month=${thisMonth}`);
      },
      steps: [
        say('Most months look alike, so you can copy this one into next month. Select Create budget.'),
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: 'Create budget' }).or(t.page.getByRole('button', { name: 'Create budget' })).first());
          await expect(t.page.getByRole('heading', { name: 'Which month are you planning?' })).toBeVisible();
        }),
        say('In Budget month, choose next month, then Copy an existing budget.'),
        act(async (t) => {
          await setMonth(t, t.page.getByLabel('Budget month'), nextMonth);
          await t.click(t.page.locator('main').getByText('Copy an existing budget'));
          const from = t.page.getByLabel('Copy from');
          await expect(from).toHaveValue(thisMonth);
          await t.moveTo(from);
          await t.ring(t.page.locator('label[for="bp-source-month"], #bp-source-preview'), 4);
        }),
        say('Copy from offers this month, with its total. Select Continue to amounts.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: /Continue to amounts/ }));
          const total = t.page.locator('.bp-total').filter({ has: t.page.locator('#bp-live-total') });
          await expect(total).toContainText('₹77,30,000.00');
          await t.scrollTo(total);
          await t.ring(total, 4);
        }),
        say(
          'Every head is copied with its amount, ready to change. Select Review budget, then Save as draft.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: /Review budget/ }).first());
          const total = t.page.locator('.bp-total').filter({ has: t.page.locator('#bp-review-total') });
          await expect(total).toContainText('₹77,30,000.00');
          await t.scrollTo(total);
          await t.click(t.page.getByRole('button', { name: 'Save as draft' }));
          await expect(t.page).toHaveURL(new RegExp(`/budgets/plan\\?month=${nextMonth}&saved=1`));
          await t.moveTo(t.page.getByRole('button', { name: 'Publish', exact: true }));
          await t.ring(t.page.locator('[data-month-draft]'), 4);
        }),
        say('Next month is saved as a draft. Publish it the same way.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Publish', exact: true }));
          const sheet = t.page.locator('#publish-sheet');
          await expect(sheet).toBeVisible();
          await t.click(sheet.locator('input[name="confirm"]'));
          await t.click(sheet.getByRole('button', { name: 'Publish budget' }));
          await expect(t.page).toHaveURL(new RegExp(`/budgets\\?month=${nextMonth}&published=1`));
          await t.ring(t.page.getByText(/budget is published\. It can be edited, but not deleted\./), 4);
          await t.pause(1.5);
          await t.unring();
        })
      ]
    },
    {
      title: 'Where the budget is tracked',
      steps: [
        say('Select Monthly plans, in the menu.'),
        act(async (t) => {
          await t.click(sideLink(t, '/months'));
          const rows = t.page.locator('main table tbody tr');
          await expect(rows).toHaveCount(2);
          await expect(rows.locator('td[data-label="Status"]').filter({ hasText: 'Published' })).toHaveCount(2);
          await t.ring(rows, 3);
        }),
        say('Every month with a plan is listed, with its budget, what is paid, and what remains. Both are Published. Select Grid, on this month’s row.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator(`main a[href="/grid?month=${thisMonth}"]`));
          await expect(t.page.getByRole('heading', { name: 'Variance grid' })).toBeVisible();
          await t.ring(t.page.locator('#grid-metrics'), 4);
        }),
        say('This is the variance grid. At the top: the budget, what has been paid, what remains, and the share used.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Locking a month',
      before: async (t) => {
        await t.goto(`/grid?month=${lastMonth}`);
      },
      steps: [
        say(
          'Last, locking. A locked month takes no new payments or budget changes, but reports still cover it.',
          'Sunrise did not use DOSA last month, so lock it now, and nobody can date a payment there by mistake.'
        ),
        act(async (t) => {
          await expect(t.page.locator('input[name="month"]').first()).toHaveValue(lastMonth);
          await expect(t.page.locator('form[action$="/lock"] input[name="noscript"]')).toHaveCount(0);
          const panel = t.page.locator('div', { has: t.page.getByRole('heading', { name: 'Month Close' }) }).last();
          await t.scrollTo(panel, 'end');
          await t.moveTo(t.page.getByLabel('Lock reason'));
          await t.ring(panel, 4);
        }),
        say('At the foot, under Month Close, type a reason; it goes into the audit log.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.getByLabel('Lock reason'), lockReason);
        }),
        say('Select Lock Month, and confirm.'),
        act(async (t) => {
          t.page.once('dialog', (d) => void d.accept());
          await t.click(t.page.getByRole('button', { name: 'Lock Month' }));
          const bar = t.page.locator('main').getByText(`Month ${lastMonth} is locked by`);
          await expect(bar).toBeVisible();
          await t.scrollTo(bar);
          await t.ring(bar, 4);
        }),
        say(
          'Last month is locked, showing who locked it and why.',
          'If it ever needs a correction, unlock it here with a reason, then lock it again.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Learned what a budget, a monthly plan and the variance grid are',
    'Built this month’s budget as a draft, then published it',
    'Made next month’s plan by copying this month',
    'Locked last month, with a reason, before go-live'
  ],
  outro: [
    'You budgeted and published this month, copied it into next month, and locked last month.',
    `Next, we add ${series.companyShort}’s vendors and their bank details. See you there.`
  ],
  next: { n: 6, title: videos[5].title }
});
