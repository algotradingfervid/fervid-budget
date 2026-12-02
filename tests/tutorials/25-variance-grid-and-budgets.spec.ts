import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { admin, person, teamPassword } from './story';
import { monthKey, signIn } from './state';
import { companyFor25 } from './state-25';
import { closeReason } from './story-25';

/** Video 25 — the script with its reasons is scripts/25-variance-grid-and-budgets.md. */

const rajesh = person('rajesh');
const last = monthKey(-1);

const headRow = (t: Tut, head: string) => t.page.locator('tr.head', { has: t.page.locator(`.hname:text-is("${head}")`) });
const toggle = (t: Tut, project: string) => t.page.locator('button[data-project-toggle]', { hasText: project });

async function ripple(t: Tut) {
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
}

/** Rings a head's row and points at its name. */
async function showRow(t: Tut, head: string) {
  await t.unring();
  await t.scrollTo(headRow(t, head));
  await t.moveTo(headRow(t, head).locator('.hname'));
  await t.ring(headRow(t, head), 2);
}

/** The report page Rajesh drills into, opened again for Priya. */
let drillUrl = '';

defineTutorial({
  number: 25,
  series: 'using',
  slug: '25-variance-grid-and-budgets',
  title: 'The variance grid, Home and Budgets',
  summary:
    'For managers and directors: what the home screen shows, how to read every column and colour of the variance grid, how to change the month and filter the rows, how to follow one head in Reports, and where the payments and the budgets behind the figures are kept.',
  bullets: [
    'Read the variance grid: every column and every status',
    'Change the month, filter by status, and search',
    'Follow one head to the payments and budgets behind it'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for managers and directors: how to read the home screen, the variance grid, and the budgets.'
  ],
  setup: (page) => companyFor25(page),
  startUrl: '/login',
  scenes: [
    {
      title: `Signing in as ${rajesh.name}, ${rajesh.title}`,
      steps: [
        say(`${rajesh.name}, the managing director, signs in with his email and password.`),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), rajesh.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${rajesh.name}` })).toBeVisible();
          const area = t.page.locator('section.area', { hasText: 'Awaiting your approval' });
          await t.moveTo(area.locator('.a-head'));
          await t.ring(area);
        }),
        say(
          'His home screen shows two requests waiting for his approval.',
          'Remember: approving does not spend the money. The grid counts a rupee only once accounts has paid it.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('a.metric[href="/grid"]'));
          await t.ring(t.page.locator('a.metric[href="/grid"]'));
        }),
        say('This tile opens the Variance grid. It is also in the menu, under Budget.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('a.metric[href="/grid"]'));
          await expect(t.page.getByRole('heading', { name: 'Variance grid' })).toBeVisible();
        })
      ]
    },
    {
      title: 'Reading the variance grid',
      steps: [
        say('The grid opens on the current month: one row for each expense head, grouped by project.'),
        act(async (t) => {
          await t.moveTo(t.page.locator('#grid-metrics .metric').first());
          await t.ring(t.page.locator('#grid-metrics'), 6);
        }),
        say(
          'The four figures at the top cover the whole month.',
          'Actual is the money paid this month. Remaining is budget minus actual. Used is actual as a share of the budget.'
        ),
        act(async (t) => {
          await showRow(t, 'Office rent');
          await t.moveTo(headRow(t, 'Office rent').locator('td.due'));
          await t.ring(headRow(t, 'Office rent').locator('td.due'), 4);
        }),
        say('In each row, Due shows the usual payment day, and whether a payment is recorded, upcoming, or overdue.'),
        act(async (t) => {
          const row = headRow(t, 'Office rent');
          await t.moveTo(row.locator('td.num').nth(1));
          await t.ring(row.locator('td.num, .usedcell'), 4);
        }),
        say(
          'Then Budget, Actual, and Remaining, in rupees. Office rent has ₹3,50,000 budgeted and ₹3,50,000 paid.',
          'So nothing remains, and Used shows a full bar: 100%.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Choosing the month',
      before: async (t) => {
        await t.page.evaluate(() => window.scrollTo(0, 0));
      },
      steps: [
        say('To look back at a full month, change the month here.'),
        act(async (t) => {
          const month = t.page.locator('form.toolbar input[name="month"]');
          await t.moveTo(month);
          await ripple(t);
          await month.fill(last);
          await expect(t.page.locator('#grid-summary p.sub')).toContainText(last);
          await expect(t.page.locator('div.locked')).toContainText(closeReason);
          await t.pause(0.6);
          await t.moveTo(t.page.locator('#grid-summary .pill.warn'));
          await t.ring(t.page.locator('#grid-summary .pill.warn, div.locked'), 4);
        }),
        say(
          'Last month is marked Locked. Priya closed it after the month-end review, so nothing in it can change.',
          'It keeps the heads it had on the day it was locked.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('#grid-metrics .metric').nth(1));
          await t.ring(t.page.locator('#grid-metrics'), 6);
        }),
        say('About ₹71 lakh was paid, against ₹77 lakh budgeted: 92% used.'),
        act(async (t) => {
          const print = t.page.locator('[data-print]');
          await t.unring();
          await t.moveTo(print);
          await t.ring(print, 4);
        }),
        say('Print gives a paper copy of the grid, for the month-end meeting.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Projects, and what each status means',
      steps: [
        say('Select a project’s name to fold its heads away, and again to open them.'),
        act(async (t) => {
          await t.scrollTo(toggle(t, 'Pune Metro Package 4'), 'start');
          await t.click(toggle(t, 'Pune Metro Package 4'));
          await expect(toggle(t, 'Pune Metro Package 4')).toHaveAttribute('aria-expanded', 'false');
          await t.pause(1.0);
          await t.click(toggle(t, 'Pune Metro Package 4'));
          await expect(toggle(t, 'Pune Metro Package 4')).toHaveAttribute('aria-expanded', 'true');
          await showRow(t, 'Cement and steel');
          await t.moveTo(headRow(t, 'Cement and steel').locator('.pill'));
        }),
        say(
          'The Status column says how each head stands.',
          'Over budget, in red: Cement and steel paid ₹26,60,000 against a budget of ₹25,00,000.'
        ),
        act((t) => showRow(t, 'Equipment hire')),
        say('On track means spend equals the budget exactly, to the rupee.'),
        act((t) => showRow(t, 'Subcontractor bills')),
        say('Under budget, in green, means spend is below the budget: the healthy state.'),
        act((t) => showRow(t, 'Site safety equipment')),
        say('No activity means no budget and no spend, so Due says No planned spend.'),
        act((t) => showRow(t, 'Survey and testing')),
        act(async (t) => {
          await t.moveTo(headRow(t, 'Survey and testing').locator('td.due .duepill'));
          await expect(headRow(t, 'Survey and testing').locator('td.due .duepill')).toHaveText('Not paid (closed)');
        }),
        say('Not paid means a budget was set, but nothing was paid.', 'The month is closed now, so Due says Not paid, closed.'),
        act((t) => showRow(t, 'Legal and registration')),
        say(
          'Unbudgeted spend means money was paid against a head with no budget.',
          'Perhaps a budget is missing, or a payment went to the wrong head. Ask about it.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Filtering the grid',
      before: async (t) => {
        await t.page.evaluate(() => window.scrollTo(0, 0));
      },
      steps: [
        act(async (t) => {
          await t.moveTo(t.page.locator('#grid-legend'));
          await t.ring(t.page.locator('#grid-legend'), 6);
        }),
        say('The legend counts the heads in each status. To see only the two over budget, pick a status.'),
        act(async (t) => {
          await t.unring();
          await t.select(t.page.locator('select[name="status"]'), 'Over budget');
          await expect(t.page.locator('#grid-body tr.head')).toHaveCount(2);
          await t.pause(0.6);
          await t.ring(t.page.locator('#grid-metrics'), 6);
        }),
        say('Now the figures at the top describe just these two heads.'),
        act(async (t) => {
          await t.unring();
          await t.select(t.page.locator('select[name="status"]'), 'All');
          await expect(t.page.locator('#grid-body tr.head')).toHaveCount(12);
          await t.ring(t.page.locator('form.toolbar input[name="q"]'), 4);
        }),
        say('Search finds a head or a project by its name.'),
        act(async (t) => {
          await t.type(t.page.locator('form.toolbar input[name="q"]'), 'Nashik');
          await expect(t.page.locator('#grid-body tr.head')).toHaveCount(3);
          await t.unring();
          await t.pause(1.5);
          await t.page.locator('form.toolbar input[name="q"]').fill('');
          await expect(t.page.locator('#grid-body tr.head')).toHaveCount(12);
          await t.pause(0.6);
        })
      ]
    },
    {
      title: 'Following one head in Reports',
      steps: [
        say('To follow one head across months, open Reports, then Heads.'),
        act(async (t) => {
          await t.click(t.page.locator('aside.sidebar a[href^="/reports"]'));
          await t.click(t.page.locator('.tabs a.tab', { hasText: 'Heads' }));
          await expect(t.page.locator('.tabs a.tab.is-active')).toHaveText('Heads');
          await t.ring(t.page.locator('input[name="from"], input[name="to"]'), 4);
        }),
        say('Choose the months in From and To, then select Run.'),
        act(async (t) => {
          const from = t.page.locator('input[name="from"]');
          await t.moveTo(from);
          await ripple(t);
          await from.fill(last);
          await t.pause(0.4);
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Run' }));
          const row = t.page.locator('tbody tr', { hasText: 'Cement and steel' }).first();
          await expect(row).toContainText(last);
          await t.moveTo(row.getByRole('link', { name: 'View budget and payments' }));
          await t.ring(row, 2);
        }),
        say('Each row is one head in one month. Select View budget and payments.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('tbody tr', { hasText: 'Cement and steel' }).first().getByRole('link', { name: 'View budget and payments' }));
          await expect(t.page.getByText('Showing: Pune Metro Package 4 / Cement and steel')).toBeVisible();
          drillUrl = new URL(t.page.url()).pathname + new URL(t.page.url()).search;
          await t.ring(t.page.locator('.metric-strip').first(), 6);
        }),
        say(
          'Rajesh sees this head’s budget and spend.',
          'The payments behind it are shown only to people who handle payments: at Sunrise Infra, the finance team.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: `What ${admin.name} in finance sees`,
      before: async (t) => {
        await signIn(t.page, admin.email, admin.password);
        await t.goto(drillUrl);
      },
      steps: [
        act(async (t) => {
          const section = t.page.locator('section.report-payments');
          await expect(section.locator('tbody tr')).toHaveCount(2);
          await t.scrollTo(section);
          await t.moveTo(section.locator('h2'));
          await t.ring(section, 6);
        }),
        say(
          `${admin.name}, the finance lead, sees the same page with the payments behind it: ₹16,40,000 and ₹10,20,000 to Deccan Cement.`,
          'So the overspend is real, not a payment booked to the wrong head.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a[href="/budgets"]'));
          await expect(t.page.getByRole('heading', { name: 'Budgets' })).toBeVisible();
          await t.ring(t.page.locator('table td input').first(), 4);
        }),
        say('Her Budgets screen holds each head’s budget for a month, beside what has been spent.'),
        act(async (t) => {
          const create = t.page.getByRole('link', { name: 'Create budget' }).or(t.page.getByRole('button', { name: 'Create budget' })).first();
          await t.unring();
          await t.moveTo(create);
          await t.ring(create, 4);
        }),
        say(
          'Create budget starts the next month, often by copying the last one.',
          'A new month is a draft. The grid and reports count it only after Priya publishes it.'
        ),
        act(async (t) => {
          const history = t.page.getByRole('link', { name: 'Month history' });
          await t.unring();
          await t.moveTo(history);
          await t.ring(history, 4);
        }),
        say('Month history lists who saved this month’s budget and who published it.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Home shows what waits on you; approving is not spending',
    'The grid compares budget and actual for every head, month by month',
    'Six statuses: Over, On track, Under, Not paid, Unbudgeted, No activity',
    'Filter by month, status or name; follow a head in Reports',
    'Finance sees the payments and the budgets behind each figure'
  ],
  outro: [
    'You read the home screen and the variance grid, learned the six statuses, filtered the grid, and followed one head to its payments.',
    'Next, monthly plans and reports. See you there.'
  ],
  next: { n: 26, title: 'Monthly plans and reports' }
});
