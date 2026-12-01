import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { companyAfter, monthKey } from './state';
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
      { title: 'Monthly plan', text: 'All the budgets for one month, together.' },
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

async function typeBudgets(t: Tut, which: typeof projects) {
  for (const project of which) {
    for (const head of project.heads) await t.type(budgetBox(t, project.name, head.name), String(head.monthlyBudget));
  }
}

defineTutorial({
  number: 5,
  slug: videos[4].slug,
  title: videos[4].title,
  summary:
    'What a budget, a monthly plan and the variance grid are; typing this month’s budget for every head, copying it into next month, where budget against spending is tracked, and locking a finished month with a reason.',
  bullets: [
    'Understand budgets and monthly plans',
    'Budget this month, and copy it into next month',
    'See budget against spending, and lock a finished month'
  ],
  intro: [
    'Welcome back. In this video, you give each of Sunrise Infra’s heads a monthly budget, and plan next month in a few clicks.',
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
        say('A monthly plan is all the budgets for one month, together.'),
        act((t) => t.showPanel(concepts(2))),
        say('The variance grid sets each budget against what was actually paid.'),
        act((t) => t.showPanel(concepts(3))),
        say('And locking closes a finished month, so nobody can change it.'),
        act((t) => t.showPanel(concepts())),
        say('A budget does not stop anyone spending. It shows you early where spending runs ahead of plan.')
      ]
    },
    {
      title: 'This month’s budget',
      steps: [
        say('Sign in with your own password, as before.'),
        act((t) => signInOnCamera(t)),
        say('Select Budgets, under Budget in the menu.'),
        act(async (t) => {
          await t.click(sideLink(t, '/budgets'));
          await expect(t.page).toHaveURL(/\/budgets$/);
          const month = t.page.locator('form.toolbar input[name="month"]');
          await expect(month).toHaveValue(thisMonth);
          await t.moveTo(month);
          await t.ring(month, 4);
          await t.pause(0.8);
          await t.ring(t.page.locator('form.budget-editor input[name^="budget_"]'), 3);
        }),
        say(
          'It opens on this month, with a box for every head. Type each amount in rupees; no commas needed.',
          'Every box needs an amount. For a head with no budget, type 0.'
        ),
        act(async (t) => {
          await t.unring();
          await typeBudgets(t, projects.slice(0, 1));
        }),
        say('Now the Nashik Highway heads, and the head office.'),
        act(async (t) => {
          await t.scrollTo(budgetBox(t, projects[2].name, projects[2].heads[0].name));
          await typeBudgets(t, projects.slice(1));
        }),
        say('Then select Save Budgets.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Save Budgets' }));
          await expect(budgetBox(t, pune.name, pune.heads[0].name)).toHaveValue('₹25,00,000.00');
          await t.ring(t.page.locator('form.budget-editor td[data-label="Actual"], form.budget-editor td[data-label="Used"]'), 3);
        }),
        say('Saved, and each amount now shows in rupees.', 'Actual and Used fill in as payments are recorded. For now, they are zero.'),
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
          'Every head is copied with its amount, and you could change any of them here.',
          'Select Review budget, check the total, then select Create budget.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: /Review budget/ }).first());
          const total = t.page.locator('.bp-total').filter({ has: t.page.locator('#bp-review-total') });
          await expect(total).toContainText('₹77,30,000.00');
          await t.scrollTo(total);
          await t.ring(total, 4);
          await t.pause(1.2);
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Create budget' }));
          await expect(t.page).toHaveURL(new RegExp(`/budgets/plan\\?month=${nextMonth}&saved=1`));
          await t.ring(t.page.locator('main').getByText('Budget saved.'), 4);
        }),
        say('Next month’s plan is saved.'),
        act((t) => t.unring())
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
          await t.ring(rows, 3);
        }),
        say('Every month with a plan is listed, with its budget, what is paid, and what remains. Both are Open.'),
        act(async (t) => {
          const source = t.page.locator('main table tbody tr').filter({ has: t.page.locator(`a[href="/grid?month=${nextMonth}"]`) }).locator('td[data-label="Source"]');
          await expect(source).toHaveText(thisMonth);
          await t.moveTo(source);
          await t.ring(source, 4);
        }),
        say('Next month names this month as its source. Now select Grid, on this month’s row, to see where the budget is tracked.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator(`main a[href="/grid?month=${thisMonth}"]`));
          await expect(t.page.getByRole('heading', { name: 'Variance grid' })).toBeVisible();
          await t.ring(t.page.locator('#grid-metrics'), 4);
        }),
        say('This is the variance grid. At the top: the budget, what has been paid, what remains, and the share used.'),
        act(async (t) => {
          await t.unring();
          const due = t.page.locator('td.due');
          await t.scrollTo(due.nth(4));
          await t.moveTo(due.first());
          await t.ring(due, 3);
        }),
        say(
          'Each head has a row. Due shows its usual payment day, marked Upcoming until then.',
          'Once that day passes with nothing paid, it is marked Overdue, as a reminder.',
          'In video eight, you will see the first payment land here.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Locking a month',
      before: async (t) => {
        await t.goto(`/grid?month=${thisMonth}`);
      },
      steps: [
        say(
          'Last, locking. Once a month is over, and its payments are recorded and checked, you lock it.',
          'A locked month takes no new payments and no budget changes, but you can still see it, and reports still cover it.'
        ),
        say('This month is still running, so leave it open.'),
        act(async (t) => {
          const warning = t.page.locator('[data-lock-running]');
          await expect(warning).toContainText(`${thisMonth} has not ended.`);
          await t.scrollTo(warning);
          await t.moveTo(warning);
          await t.ring(warning, 4);
        }),
        say(
          'At the foot of the grid, Month Close warns that this month has not ended.',
          'It also counts the approved requests still waiting for payment.'
        ),
        say(
          'But Sunrise did not use DOSA last month, so locking it now stops anyone dating a payment there by mistake.'
        ),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('input[name="month"]').first());
          await setMonth(t, t.page.locator('input[name="month"]').first(), lastMonth);
          await t.click(t.page.getByRole('button', { name: 'Apply' }));
          await expect(t.page.locator(`form[action="/months/${lastMonth}/lock"]`)).toBeAttached();
          // App bug (reported): the filter swap parses Month Close's <noscript> tick as a live
          // input, so Lock Month would be refused with "Tick the box to confirm". Load the
          // same address afresh, as a user arriving at it would.
          await expect(t.page).toHaveURL(new RegExp(`month=${lastMonth}`));
          await t.page.goto(t.page.url());
          await expect(t.page.locator('form[action$="/lock"] input[name="noscript"]')).toHaveCount(0);
          const panel = t.page.locator('div', { has: t.page.getByRole('heading', { name: 'Month Close' }) }).last();
          await t.scrollTo(panel, 'end');
          await t.moveTo(t.page.getByLabel('Lock reason'));
          await t.ring(panel, 4);
        }),
        say('Last month has ended, so there is no such warning here.', 'Type a reason; it goes into the audit log.'),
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
          'In a locked month that has ended, a budgeted head that was never paid reads Not paid, closed.',
          'If it ever needs a correction, unlock it here with a reason, then lock it again.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Learned what a budget, a monthly plan and the variance grid are',
    'Typed this month’s budget for all ten heads',
    'Made next month’s plan by copying this month',
    'Locked last month, with a reason, before go-live'
  ],
  outro: [
    'You budgeted this month, copied it into next month, saw the variance grid, and locked last month.',
    `Next, we add ${series.companyShort}’s vendors and their bank details. See you there.`
  ],
  next: { n: 6, title: videos[5].title }
});
