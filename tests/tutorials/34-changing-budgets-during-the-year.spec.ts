import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { admin } from './story';
import { monthKey } from './state';
import { companyFor34 } from './state-34';
import { correction, newHead, retired, revision } from './story-34';

/** Video 34 — the script with its reasons is scripts/34-changing-budgets-during-the-year.md. */

const thisMonth = monthKey(0);
const nextMonth = monthKey(1);
const afterNext = monthKey(2);
const lastMonth = monthKey(-1);

/** The new head's one budget line (scene 2). */
const safetyLine = 'Helmets, harnesses and safety nets';

const sideLink = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const budgetBox = (t: Tut, project: string, head: string) => t.page.getByLabel(`Budget for ${project} / ${head}`, { exact: true });
const budgetRow = (t: Tut, head: string) => t.page.locator('form.budget-editor tbody tr', { has: t.page.locator(`td[data-label="Head"]:text-is("${head}")`) });
const headName = (t: Tut, head: string) => t.page.getByLabel(`Head name for ${head}`, { exact: true });

async function ripple(t: Tut) {
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
}

/** Points at the Budgets month box, sets it (a month picker cannot be typed into reliably), and selects Open. */
async function openMonth(t: Tut, month: string) {
  const box = t.page.locator('form.toolbar input[name="month"]');
  await t.moveTo(box);
  await ripple(t);
  await box.fill(month);
  await t.pause(0.6);
  await t.click(t.page.locator('form.toolbar').getByRole('button', { name: 'Open', exact: true }));
  await expect(t.page).toHaveURL(new RegExp(`/budgets\\?month=${month}$`));
}

async function saveBudgets(t: Tut) {
  await t.click(t.page.getByRole('button', { name: 'Save Budgets' }));
}

/** The Month Close panel at the foot of the grid. */
const closePanel = (t: Tut) => t.page.locator('div', { has: t.page.getByRole('heading', { name: 'Month Close' }) }).last();

defineTutorial({
  number: 34,
  series: 'using',
  slug: '34-changing-budgets-during-the-year',
  title: 'Changing budgets during the year',
  summary:
    'For finance and admin staff: changing a month’s budget line, adding a head mid-year and budgeting it, retiring a head and releasing its future budgets, planning a month ahead by copying and publishing it, correcting a locked month with a reason, and finding every change in the audit log.',
  bullets: [
    'Change a month’s budget, and add a head mid-year',
    'Retire a head and release its future budgets',
    'Plan months ahead, and correct a locked month'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for finance and admin staff: how to change budgets once the year is under way.'
  ],
  setup: (page) => companyFor34(page),
  startUrl: '/login',
  scenes: [
    {
      title: 'Changing this month’s budget',
      // Signed in under the card, so the video starts on Home without a sign-in on camera.
      before: async (t) => {
        await t.page.getByLabel('Email').fill(admin.email);
        await t.page.getByLabel('Password').fill(admin.password);
        await t.page.getByRole('button', { name: 'Login' }).click();
        await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
      },
      steps: [
        say(
          `${admin.name}, the finance lead, is signed in. This month, the Pune Metro viaduct needs more subcontract work, so its budget must go up.`,
          'Select Budgets, in the menu.'
        ),
        act(async (t) => {
          await t.click(sideLink(t, '/budgets'));
          await expect(t.page.locator('form.toolbar input[name="month"]')).toHaveValue(thisMonth);
          await t.moveTo(budgetBox(t, revision.project, revision.head));
          await t.ring(budgetRow(t, revision.head), 3);
        }),
        say(
          'Subcontractor bills has ₹15,00,000 this month.',
          'Type the new amount, ₹18,00,000, and select Save Budgets.'
        ),
        act(async (t) => {
          await t.unring();
          await t.type(budgetBox(t, revision.project, revision.head), String(revision.to));
          await saveBudgets(t);
          const box = budgetBox(t, revision.project, revision.head);
          await expect(box).toHaveValue('₹18,00,000.00');
          await t.scrollTo(box);
          await t.ring(box, 4);
          await t.pause(0.3);
          await t.unring();
        })
      ]
    },
    {
      title: 'Adding a head in the middle of the year',
      steps: [
        say('Pune Metro now needs a budget for safety equipment. A new head joins a month’s plan from Add projects or heads.'),
        act(async (t) => {
          const add = t.page.locator('main').getByRole('link', { name: 'Add projects or heads' });
          await t.scrollTo(add);
          await t.click(add);
          await expect(t.page).toHaveURL(new RegExp(`/budgets/plan\\?month=${thisMonth}$`));
          await expect(t.page.locator('#bp-step-2')).toBeVisible();
          const project = t.page.locator('details.bp-project', { has: t.page.locator(`summary b:text-is("${newHead.project}")`) });
          await t.click(project.locator(':scope > summary'));
          const addHead = t.page.getByRole('button', { name: `Add head to ${newHead.project}` });
          await t.scrollTo(addHead);
          await t.ring(addHead, 3);
        }),
        say('Under Pune Metro, select Add expense head. Type the new head’s name, and select Add head.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: `Add head to ${newHead.project}` }));
          const dialog = t.page.locator('#bp-item-dialog');
          await expect(dialog).toBeVisible();
          await expect(dialog.locator('#bp-existing')).toHaveValue('new');
          await t.type(dialog.locator('#bp-name'), newHead.name);
          await t.click(dialog.getByRole('button', { name: 'Add head' }));
          const head = t.page.locator('details.bp-head', { has: t.page.locator(`summary b:text-is("${newHead.name}")`) });
          await expect(head).toBeVisible();
          await t.click(head.locator(':scope > summary'));
          await t.click(t.page.getByRole('button', { name: `Add line to ${newHead.project} / ${newHead.name}` }));
          await t.ring(head, 3);
        }),
        say('A budget is made of lines. Describe this one, give it ₹80,000, then review and save.'),
        act(async (t) => {
          await t.unring();
          const where = `${newHead.project} / ${newHead.name}`;
          await t.type(t.page.getByLabel(`Line 1 description for ${where}`, { exact: true }), safetyLine);
          await t.type(t.page.getByLabel(`Line 1 amount for ${where}`, { exact: true }), String(newHead.budget));
          await t.click(t.page.getByRole('button', { name: /Review budget/ }).first());
          await expect(t.page.locator('#bp-review-total')).toBeVisible();
          await t.pause(0.6);
          await t.click(t.page.locator('#bp-save'));
          await expect(t.page).toHaveURL(new RegExp(`/budgets/plan\\?month=${thisMonth}&saved=1`));
          const notice = t.page.getByText('Budget saved.', { exact: false }).first();
          await expect(notice).toBeVisible();
          await t.ring(notice, 3);
          await t.pause(0.3);
          await t.unring();
        })
      ]
    },
    {
      title: 'Retiring a head',
      steps: [
        say('The survey work on the Nashik highway is finished.', 'Retire its head under Masters, Heads, so nothing new is charged to it. Untick Active, and select Save.'),
        act(async (t) => {
          await t.click(sideLink(t, '/heads'));
          const name = headName(t, retired.head);
          const form = await name.getAttribute('form');
          await t.scrollTo(name);
          await t.click(t.page.locator(`input[form="${form}"][name="active"]`));
          await expect(t.page.locator(`input[form="${form}"][name="active"]`)).not.toBeChecked();
          await t.click(t.page.locator(`button[form="${form}"]`));
          await expect(t.page.getByRole('heading', { name: `Deactivate ${retired.head}?` })).toBeVisible();
          const banner = t.page.locator('.banner.warn');
          await expect(banner).toContainText(`a budget in 1 future month, ₹2,00,000.00 in all: ${nextMonth} ₹2,00,000.00`);
          await t.moveTo(banner.locator('b'));
          await t.ring(banner, 4);
        }),
        say(
          'DOSA asks first. This head still has a budget next month, ₹2,00,000. It stays in that month’s total until you release it.',
          'Tick the box, and select Deactivate anyway.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('input[name="confirm"]'));
          await t.click(t.page.getByRole('button', { name: 'Deactivate anyway' }));
          await expect(t.page).toHaveURL(/\/heads$/);
          const name = headName(t, retired.head);
          const active = t.page.locator(`input[form="${await name.getAttribute('form')}"][name="active"]`);
          await expect(active).not.toBeChecked();
          await t.scrollTo(name);
          await t.ring(t.page.locator('tr', { has: name }), 3);
          await t.pause(0.3);
          await t.unring();
        })
      ]
    },
    {
      title: 'Next month, and the months ahead',
      steps: [
        say('Now open Budgets.'),
        act(async (t) => {
          await t.click(sideLink(t, '/budgets'));
          await expect(t.page.locator('form.toolbar input[name="month"]')).toHaveValue(thisMonth);
          const row = budgetRow(t, retired.head);
          await t.scrollTo(row);
          await t.moveTo(row.locator('.pill'));
          await t.ring(row, 3);
        }),
        say('The survey head shows Retired. Nothing was paid against it this month, so its budget can be released. Tick Release this budget, and save.'),
        act(async (t) => {
          await t.click(t.page.getByLabel(`Release ${retired.project} / ${retired.head}: set its budget to ₹0`));
          await t.unring();
          await saveBudgets(t);
          const row = budgetRow(t, retired.head);
          await expect(row).toContainText('kept for history');
          await expect(budgetBox(t, retired.project, retired.head)).toHaveValue('₹0.00');
          await t.scrollTo(row);
          await t.ring(row, 3);
          await t.pause(0.3);
          await t.unring();
        }),
        say('Then open next month, release its budget the same way, and save.'),
        act(async (t) => {
          await openMonth(t, nextMonth);
          const row = budgetRow(t, retired.head);
          await t.scrollTo(row);
          await t.click(t.page.getByLabel(`Release ${retired.project} / ${retired.head}: set its budget to ₹0`));
          await t.pause(0.4);
          await saveBudgets(t);
          await expect(budgetRow(t, retired.head)).toContainText('kept for history');
          await t.scrollTo(budgetRow(t, retired.head));
          await t.ring(budgetRow(t, retired.head), 3);
          await t.pause(0.3);
          await t.unring();
          await t.page.evaluate(() => window.scrollTo({ top: 0, behavior: 'smooth' }));
          await t.pause(0.5);
        }),
        say('To plan the month after next, select Create budget, and copy this month, so the new head comes along. Then continue, and review.'),
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: 'Create budget' }).first());
          await expect(t.page.getByRole('heading', { name: 'Which month are you planning?' })).toBeVisible();
          const month = t.page.getByLabel('Budget month');
          await t.moveTo(month);
          await ripple(t);
          await month.fill(afterNext);
          await t.pause(0.6);
          await t.click(t.page.locator('main').getByText('Copy an existing budget'));
          await t.select(t.page.getByLabel('Copy from'), new Date(`${thisMonth}-01T00:00:00`).toLocaleString('en-GB', { month: 'long', year: 'numeric' }));
          await expect(t.page.getByLabel('Copy from')).toHaveValue(thisMonth);
          await t.click(t.page.getByRole('button', { name: /Continue to amounts/ }));
          await expect(t.page.locator('#bp-live-total')).toBeVisible();
          await t.pause(0.5);
          await t.click(t.page.getByRole('button', { name: /Review budget/ }).first());
          const total = t.page.locator('.bp-total').filter({ has: t.page.locator('#bp-review-total') });
          await expect(total).toContainText('₹79,10,000.00');
          await t.scrollTo(total);
          await t.ring(total, 4);
        }),
        say('₹79,10,000, with the new head in and the retired head left out. Select Save as draft.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Save as draft' }));
          await expect(t.page).toHaveURL(new RegExp(`/budgets/plan\\?month=${afterNext}&saved=1`));
          const panel = t.page.locator('section.draft-panel');
          await expect(panel).toContainText('Draft — not published');
          await t.moveTo(t.page.locator('#draft-panel-heading'));
          await t.ring(panel, 4);
        }),
        say(
          'A new month starts as a draft. Until it is published, the grid, reports and approvers see no budget for it.',
          'Select Publish.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('section.draft-panel').getByRole('button', { name: 'Publish', exact: true }));
          const sheet = t.page.locator('#publish-sheet');
          await expect(sheet).toBeVisible();
          await t.ring(sheet.getByText('Once published, the budget can be edited, but not deleted.'), 4);
        }),
        say('Once published, it can be edited, but not deleted. Tick the box, and select Publish budget.'),
        act(async (t) => {
          await t.unring();
          const sheet = t.page.locator('#publish-sheet');
          await t.click(sheet.locator('input[name="confirm"]'));
          await t.click(sheet.getByRole('button', { name: 'Publish budget' }));
          await expect(t.page).toHaveURL(new RegExp(`/budgets\\?month=${afterNext}&published=1$`));
          const notice = t.page.getByText(/budget is published\. It can be edited, but not deleted\./);
          await expect(notice).toBeVisible();
          await t.ring(notice, 4);
          await t.pause(0.3);
          await t.unring();
        })
      ]
    },
    {
      title: 'Correcting a locked month',
      before: async (t) => {
        await t.goto(`/budgets?month=${lastMonth}`);
      },
      steps: [
        act(async (t) => {
          await expect(t.page.locator('div.locked')).toBeVisible();
          await t.moveTo(t.page.locator('div.locked'));
          await t.ring(t.page.locator('div.locked, section.page-banner .pill.warn'), 4);
        }),
        say('Last month is locked after its month-end review. Its budgets cannot be changed, and no payment can be dated in it.'),
        act(async (t) => {
          const row = budgetRow(t, correction.head);
          await expect(budgetBox(t, correction.project, correction.head)).toBeDisabled();
          await t.moveTo(row.locator('td[data-label="Actual"]'));
          await t.ring(row, 3);
        }),
        say(
          'But crane hire went over by ₹1,40,000, and the managing director approved the extra.',
          'To correct it, unlock the month first. Select View grid.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('link', { name: 'View grid' }));
          await expect(t.page.getByRole('heading', { name: 'Variance grid' })).toBeVisible();
          await t.scrollTo(closePanel(t), 'end');
          await t.moveTo(t.page.getByLabel('Unlock reason'));
          await t.ring(closePanel(t), 4);
        }),
        say('At the foot, type why you are unlocking, then select Unlock Month, and confirm.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.getByLabel('Unlock reason'), correction.unlockReason);
          t.page.once('dialog', (d) => void d.accept());
          await t.click(t.page.getByRole('button', { name: 'Unlock Month' }));
          await expect(t.page.getByLabel('Lock reason')).toBeVisible();
          await t.page.evaluate(() => window.scrollTo({ top: 0, behavior: 'smooth' }));
          await t.pause(0.5);
        }),
        say('Now, on Budgets, set last month’s Equipment hire to ₹7,50,000, and save.'),
        act(async (t) => {
          await t.click(sideLink(t, '/budgets'));
          await openMonth(t, lastMonth);
          await t.type(budgetBox(t, correction.project, correction.head), String(correction.to));
          await saveBudgets(t);
          await expect(budgetBox(t, correction.project, correction.head)).toHaveValue('₹7,50,000.00');
          await t.ring(budgetRow(t, correction.head), 3);
          await t.pause(1.0);
          await t.unring();
        }),
        say('Then lock the month again, with a reason.'),
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: 'View grid' }));
          await t.scrollTo(closePanel(t), 'end');
          await t.type(t.page.getByLabel('Lock reason'), correction.relockReason);
          t.page.once('dialog', (d) => void d.accept());
          await t.click(t.page.getByRole('button', { name: 'Lock Month' }));
          const bar = t.page.locator('div.locked');
          await expect(bar).toContainText(correction.relockReason);
          await t.scrollTo(bar);
          await t.ring(bar, 4);
          await t.pause(1.2);
          await t.unring();
          await t.click(sideLink(t, '/audit'));
          await expect(t.page.getByRole('heading', { name: 'Audit Log' })).toBeVisible();
          const rows = t.page.locator('main table tbody > tr');
          await expect(rows.first()).toContainText(correction.relockReason);
          await t.moveTo(rows.nth(1).locator('td[data-label="Summary"]'));
          await t.ring(t.page.locator('main table tbody > tr:nth-child(-n+5)'), 2);
        }),
        say('Audit log, under Admin, lists every change: who made it, when, and the old and new amounts.', 'The unlock and the lock are there too, with their reasons.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Changed this month’s budget for one head',
    'Added a head mid-year and gave it a budget',
    'Retired a head and released its unspent budgets',
    'Planned the month after next by copying, and published it',
    'Unlocked, corrected and locked last month again, with reasons',
    'Found every change in the audit log'
  ],
  outro: [
    'You changed a budget line, added a head, retired another, planned ahead, and corrected a locked month.',
    'Next, what to do when you forget your password. See you there.'
  ],
  next: { n: 35, title: 'Forgot your password' }
});
