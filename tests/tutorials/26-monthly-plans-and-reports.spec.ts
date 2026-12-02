import fs from 'node:fs';
import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { monthKey } from './state';
import { admin, person, projects } from './story';
import { closeReason26, companyFor26, spends26 } from './state-26';

/** Video 26 — the script with its reasons is scripts/26-monthly-plans-and-reports.md. */

const lastMonth = monthKey(-1);
const thisMonth = monthKey(0);
const nextMonth = monthKey(1);
const [pune] = projects;
const suresh = person('suresh');

const rupees = (n: number) => '₹' + n.toLocaleString('en-IN');
const monthBudget = projects.flatMap((p) => p.heads).reduce((a, h) => a + h.monthlyBudget, 0);
const lastSpent = spends26.filter((s) => s.month === -1).reduce((a, s) => a + s.amount, 0);
const overHead = pune.heads[1]; // Equipment hire
const overSpend = spends26.find((s) => s.month === -1 && s.head === overHead.name)!;

const routine = (active?: number) =>
  listCard({
    eyebrow: 'Every month',
    heading: 'The month-end routine',
    columns: 2,
    active,
    items: [
      { title: 'Check', text: 'Every payment recorded; nothing unexpected on the variance grid.' },
      { title: 'Lock', text: 'Close the month, with a reason, so its figures cannot change.' },
      { title: 'Report', text: 'Budget against actual, by month, by project or by head.' },
      { title: 'Download', text: 'A CSV file of any report, ready for Excel.' }
    ]
  });

async function signInOnCamera(t: Tut) {
  await t.type(t.page.getByLabel('Email'), admin.email);
  await t.type(t.page.getByLabel('Password'), admin.password);
  await t.click(t.page.getByRole('button', { name: 'Login' }));
  await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
}

const sideLink = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const planRow = (t: Tut, month: string) => t.page.locator('main table tbody tr').filter({ has: t.page.locator(`a[href="/grid?month=${month}"]`) });
const gridRow = (t: Tut, head: string) => t.page.locator('tr.head', { has: t.page.locator('.hname', { hasText: head }) });

async function ripple(t: Tut) {
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
}

/** Clicks a month box and sets it (a month picker cannot be typed into reliably). */
async function setMonth(t: Tut, box: ReturnType<Tut['page']['locator']>, month: string) {
  await t.moveTo(box);
  await ripple(t);
  await box.fill(month);
  await t.pause(0.6);
}

/** The downloaded file, as a card: its name, its columns and its rows, as they are in the file. */
function fileCard(name: string, csv: string) {
  const [header, ...rows] = csv.replace(/^﻿/, '').trim().split(/\r?\n/);
  return listCard({
    eyebrow: 'Downloaded',
    heading: name,
    items: [
      { tag: '⤓', title: 'Columns', text: header.split(',').join(' · ') },
      ...rows.map((r) => {
        const [period, , , budget, actual, remaining, used] = r.split(',');
        return { tag: '✓', title: period, text: `Budget ${budget} · Actual ${actual} · Remaining ${remaining} · Used ${used}` };
      })
    ]
  });
}

defineTutorial({
  number: 26,
  series: 'using',
  slug: '26-monthly-plans-and-reports',
  title: 'Monthly plans and reports',
  summary:
    'The month-end routine for finance: check last month on the variance grid, lock it with a reason, then run reports by month, project and head, follow a figure down to its payments, download a report as a CSV file, and read the statutory register.',
  bullets: [
    'Check a finished month, and lock it',
    'Run reports by month, project and head',
    'Download a report, and see statutory payments'
  ],
  intro: [
    'Welcome. In this video, you close a finished month, and get its figures out of DOSA.',
    'You will check last month before you lock it, then run reports, and download one for Excel.'
  ],
  setup: (page) => companyFor26(page),
  scenes: [
    {
      title: 'The month-end routine',
      before: (t) => t.overlay({ panel: routine() }, 0, true),
      steps: [
        say('At the end of every month, finance does the same four things.'),
        act((t) => t.showPanel(routine(0))),
        say('First, check the month: every payment recorded, and nothing unexpected.'),
        act((t) => t.showPanel(routine(1))),
        say('Then lock it, so its figures cannot change.'),
        act((t) => t.showPanel(routine(2))),
        say('Then report: budget against actual, by month, by project, or by head.'),
        act((t) => t.showPanel(routine(3))),
        say('And download what you need, for Excel, or for your auditor.'),
        act((t) => t.showPanel(routine())),
        say(
          `Monthly plans and locking are for administrators, so we sign in as ${admin.name}.`,
          `${suresh.name}, the Accounts Manager, can view Monthly plans, but cannot lock a month.`
        )
      ]
    },
    {
      title: 'Monthly plans',
      steps: [
        say('Sign in with your own password.'),
        act((t) => signInOnCamera(t)),
        say('Select Monthly plans, under Budget in the menu.'),
        act(async (t) => {
          await t.click(sideLink(t, '/months'));
          await expect(t.page.getByRole('heading', { name: 'Monthly Plans' })).toBeVisible();
          const rows = t.page.locator('main table tbody tr');
          await expect(rows).toHaveCount(3);
          for (const m of [lastMonth, thisMonth, nextMonth]) await expect(planRow(t, m)).toHaveCount(1);
          await expect(planRow(t, lastMonth).locator('td[data-label="Actual"]')).toHaveText(rupees(lastSpent) + '.00');
          await t.moveTo(planRow(t, lastMonth).locator('td').first());
          await t.ring(rows, 3);
        }),
        say(
          'Each month with a budget has a row, with its budget, what was paid, what remains, and the share used.'
        ),
        act(async (t) => {
          const status = t.page.locator('main table tbody td[data-label="Status"]');
          await expect(status.filter({ hasText: 'Published' })).toHaveCount(3);
          await expect(status.filter({ hasText: 'Draft' })).toHaveCount(0);
          await t.moveTo(status.first());
          await t.ring(status, 3);
        }),
        say(
          'All three are Published, so they count everywhere.',
          'A new month starts as a Draft. Only administrators see a draft, and it counts nowhere until someone selects Publish.'
        ),
        act(async (t) => {
          await t.unring();
          await t.moveTo(sideLink(t, '/months'));
          await t.ring(sideLink(t, '/months'), 3);
        }),
        say('The number beside Monthly plans, in the menu, counts the months not yet locked.'),
        act(async (t) => {
          await t.unring();
          await t.moveTo(planRow(t, lastMonth).getByRole('link', { name: 'Grid' }));
          await t.ring(planRow(t, lastMonth), 3);
        }),
        say('Last month is over. Select Grid, on its row.'),
        act(async (t) => {
          await t.unring();
          await t.click(planRow(t, lastMonth).getByRole('link', { name: 'Grid' }));
          await expect(t.page.getByRole('heading', { name: 'Variance grid' })).toBeVisible();
          await expect(t.page).toHaveURL(new RegExp(`/grid\\?month=${lastMonth}$`));
          await t.ring(t.page.locator('#grid-metrics'), 4);
        })
      ]
    },
    {
      title: 'Check the month before you close it',
      steps: [
        say(`This is last month’s variance grid. Sunrise spent ${rupees(lastSpent)} of its ${rupees(monthBudget)} budget.`),
        act(async (t) => {
          await t.unring();
          const row = gridRow(t, overHead.name);
          await expect(row.locator('.pill', { hasText: 'Over budget' })).toBeVisible();
          await t.scrollTo(row);
          await t.moveTo(row.locator('.hname'));
          await t.ring(row);
        }),
        say(
          `Equipment hire, on Pune Metro, went over budget: ${rupees(overSpend.amount)} against ${rupees(overHead.monthlyBudget)}.`
        ),
        act(async (t) => {
          await t.unring();
          const summary = t.page.locator('p.muted', { hasText: 'Review before closing.' });
          await expect(summary).toContainText('6 budgeted heads are unpaid');
          await expect(summary).toContainText('1 is over budget');
          await t.scrollTo(summary);
          await t.moveTo(summary);
          await t.ring(summary, 4);
        }),
        say(
          'At the foot of the grid, Month Close sums it up: six heads with nothing paid, and one over budget.',
          'If a payment was made but not recorded, record it now. Once the month is locked, you cannot.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Lock the month',
      before: async (t) => {
        await t.page.getByLabel('Lock reason').evaluate((el) => el.scrollIntoView({ block: 'center' }));
      },
      steps: [
        say('When everything is checked, type a reason. It is saved with the lock, and in the audit log.'),
        act((t) => t.type(t.page.getByLabel('Lock reason'), closeReason26)),
        say('Select Lock Month, and confirm.'),
        act(async (t) => {
          t.page.once('dialog', (d) => void d.accept());
          await t.click(t.page.getByRole('button', { name: 'Lock Month' }));
          const bar = t.page.locator('main .locked', { hasText: `Month ${lastMonth} is locked by ${admin.name}` });
          await expect(bar).toBeVisible();
          await t.scrollTo(bar);
          await t.moveTo(bar);
          await t.ring(bar.or(t.page.locator('.head-actions .pill', { hasText: 'Locked' })), 4);
        }),
        say(
          'Last month is now locked, showing who locked it, and why.',
          'No payment can be dated in it, and nobody can change its budget or its payments. Reports still include it.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(sideLink(t, '/months'));
          const status = planRow(t, lastMonth).locator('td[data-label="Status"]');
          await expect(status).toContainText('Locked');
          await t.moveTo(status);
          await t.ring(status.or(sideLink(t, '/months')), 3);
        }),
        say(
          'On Monthly plans, it now shows Locked, with the date, and the number in the menu drops to two.',
          'If a correction is ever needed, an administrator unlocks it on the grid, again with a reason.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Reports',
      steps: [
        say('Now the figures. Select Reports, in the menu.'),
        act(async (t) => {
          await t.click(sideLink(t, '/reports/monthly'));
          await expect(t.page.getByRole('heading', { name: 'Reports' })).toBeVisible();
          await t.ring(t.page.locator('form.toolbar'), 4);
        }),
        say('It opens on this month. Choose a range with From and To: here, last month to this month. Then select Run.'),
        act(async (t) => {
          await t.unring();
          await setMonth(t, t.page.getByLabel('From'), lastMonth);
          await setMonth(t, t.page.getByLabel('To'), thisMonth);
          await t.click(t.page.getByRole('button', { name: 'Run' }));
          const rows = t.page.locator('main table tbody tr');
          await expect(rows).toHaveCount(2);
          await t.ring(rows.or(t.page.locator('.metric-strip')), 3);
        }),
        say('The Monthly tab gives one row for each month. The boxes at the top add up the whole range.'),
        act(async (t) => {
          await t.unring();
          const print = t.page.getByRole('button', { name: 'Print' });
          await expect(print).toBeVisible();
          await t.moveTo(print);
          await t.ring(print, 4);
        }),
        say('Print prints the report, or saves it as a PDF.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.tabs a', { hasText: 'Projects' }));
          const rows = t.page.locator('main table tbody tr');
          await expect(rows).toHaveCount(6);
          await t.ring(rows, 3);
        }),
        say('The Projects tab splits each month by project.'),
        act(async (t) => {
          await t.unring();
          const row = t.page.locator('main table tbody tr').filter({ hasText: lastMonth }).filter({ hasText: pune.name });
          await t.moveTo(row.getByRole('link', { name: 'View heads' }));
          await t.ring(row, 3);
        }),
        say('To see what is behind a figure, follow its link. Select View heads, on Pune Metro for last month.'),
        act(async (t) => {
          await t.unring();
          const row = t.page.locator('main table tbody tr').filter({ hasText: lastMonth }).filter({ hasText: pune.name });
          await t.click(row.getByRole('link', { name: 'View heads' }));
          const head = t.page.locator('main table tbody tr').filter({ hasText: overHead.name });
          await expect(head).toHaveCount(1);
          await t.moveTo(head.getByRole('link', { name: 'View budget and payments' }));
          await t.ring(head, 3);
        }),
        say('These are Pune Metro’s heads for last month. Select View budget and payments, on Equipment hire.'),
        act(async (t) => {
          await t.unring();
          const head = t.page.locator('main table tbody tr').filter({ hasText: overHead.name });
          await t.click(head.getByRole('link', { name: 'View budget and payments' }));
          const section = t.page.locator('section.report-payments');
          await expect(section.locator('tbody tr')).toHaveCount(1);
          await expect(section).toContainText(overSpend.vendor);
          await t.scrollTo(section);
          await t.moveTo(section.locator('tbody tr').first());
          await t.ring(section, 4);
        }),
        say(`Below are the payments behind the actual, each linked to its record: ${rupees(overSpend.amount)}, paid to ${overSpend.vendor}.`),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Downloads, and statutory payments',
      before: async (t) => {
        await t.goto(`/reports/monthly?from=${lastMonth}&to=${thisMonth}`);
      },
      steps: [
        say('To take a report into Excel, open it, and select Export CSV.'),
        act(async (t) => {
          const link = t.page.getByRole('link', { name: 'Export CSV' });
          await t.moveTo(link);
          await t.ring(link, 4);
          await t.pause(0.4);
          const [download] = await Promise.all([t.page.waitForEvent('download'), t.click(link)]);
          const file = await download.path();
          expect(download.suggestedFilename()).toBe(`report-${lastMonth}-to-${thisMonth}.csv`);
          await t.unring();
          await t.showPanel(fileCard(download.suggestedFilename(), fs.readFileSync(file, 'utf8')));
        }),
        say(
          'The file lands in your downloads, named for its range.',
          'It has the same columns as the screen. Each download is noted in the audit log.'
        ),
        act((t) => t.hidePanel()),
        say('Last, select the Statutory tab.'),
        act(async (t) => {
          await t.click(t.page.locator('.tabs a', { hasText: 'Statutory' }));
          await expect(t.page.locator('.page-banner .sub')).toContainText(/^Apr \d{4} to /);
          const row = t.page.locator('main table tbody tr').filter({ hasText: 'TDS' });
          await expect(row).toHaveCount(1);
          await t.moveTo(row.locator('td').first());
          await t.ring(row, 3);
        }),
        say(
          'It lists tax payments, such as TDS and GST, raised by the Accounts Manager.',
          'It opens on the financial year so far. Each row shows the period, the due date, when it was paid, and the amount.'
        ),
        act(async (t) => {
          await t.unring();
          const status = t.page.locator('main table tbody tr').filter({ hasText: 'TDS' }).getByText('Paid on time');
          await expect(status).toBeVisible();
          await t.moveTo(status);
          await t.ring(status, 4);
        }),
        say('Last month’s TDS was paid before its due date, so it shows Paid on time.'),
        act(async (t) => {
          await t.unring();
          const link = t.page.getByRole('link', { name: 'Export register CSV' });
          await t.moveTo(link);
          await t.ring(link, 4);
        }),
        say('Export register CSV downloads this list, for your auditor.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Checked last month on the variance grid',
    'Locked last month, with a reason',
    'Ran reports by month, project and head, down to the payments',
    'Downloaded a report, and read the statutory register'
  ],
  outro: [
    'You checked last month, locked it, and turned its figures into reports, ready for Excel.',
    'Do this every month, and your books stay closed and clean. See you in the next video.'
  ],
  next: { n: 27, title: 'Recoverables' }
});
