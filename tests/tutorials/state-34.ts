import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { expect, type Page } from '@playwright/test';
import * as story from './story';
import * as s34 from './story-34';
import { companyAfter, monthKey, planStoryHeads, postForm, publishMonth, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 34, off camera: the company a few weeks after go-live. Starts from
 * companyAfter(page, 8) (the same as 7: there is no afterVideo8), then,
 * through the app's own screens:
 *   1. reopens last month (locked in video 5, before any spending) and gives
 *      it the same budgets as this month;
 *   2. raises, approves and pays the requests in story-34.ts (requester, their
 *      default approver, Meera in accounts). The app refuses a payment dated
 *      before its approval, so before paying, each request's raised and
 *      approved times (and their audit rows) are moved back to a few days
 *      before the paid date in this port's own recording database: the one
 *      write not made through a screen (as in state-25.ts). This month's spend
 *      is dated early in the month, so it is moved back too;
 *   3. locks last month again, as closed after the month-end review.
 * This month and next month keep their video 5 budgets. Leaves the page
 * signed in as Priya.
 */
export async function companyFor34(page: Page) {
  await companyAfter(page, 8);
  const last = monthKey(-1);

  await page.goto(`/grid?month=${last}`);
  await postForm(page, `/months/${last}/unlock`, [['reason', 'Budgets for the month entered after go-live.']]);
  await planStoryHeads(page, last);
  await page.goto(`/budgets?month=${last}`);
  const fields: [string, string][] = [['month', last]];
  for (const project of story.projects) {
    for (const head of project.heads) {
      const name = await page.getByLabel(`Budget for ${project.name} / ${head.name}`, { exact: true }).getAttribute('name');
      if (!name) throw new Error(`no budget input for ${project.name} / ${head.name}`);
      fields.push([name, String(head.monthlyBudget)]);
    }
  }
  await postForm(page, '/budgets', fields);
  await publishMonth(page, last);

  const raised: { spend: s34.Spend; id: number }[] = [];
  for (const who of [...new Set(s34.spends.map((s) => s.raisedBy))]) {
    await signIn(page, story.person(who).email, story.teamPassword);
    for (const spend of s34.spends.filter((s) => s.raisedBy === who)) raised.push({ spend, id: await raise(page, spend) });
  }
  for (const approverKey of [...new Set(s34.spends.map((s) => story.person(s.raisedBy).approver!))]) {
    await signIn(page, story.person(approverKey).email, story.teamPassword);
    for (const r of raised.filter((x) => story.person(x.spend.raisedBy).approver === approverKey)) {
      await page.goto(`/requests/${r.id}`);
      await page.getByRole('button', { name: /^Approve / }).click();
      const sheet = page.locator('#approve-sheet');
      await expect(sheet).toBeVisible();
      await sheet.getByRole('button', { name: 'Approve request' }).click();
      await expect(page).toHaveURL(/\/approvals$/);
    }
  }
  backdate(page, raised);
  await signIn(page, story.person('meera').email, story.teamPassword);
  for (const r of raised) await pay(page, r.id, r.spend);

  await signIn(page, story.admin.email, story.admin.password);
  await page.goto(`/grid?month=${last}`);
  await postForm(page, `/months/${last}/lock`, [['reason', s34.closeReason]]);
}

/** YYYY-MM-DD for a spend: its day, clipped to its month's length and to today. */
function spendDate(spend: s34.Spend) {
  const now = new Date();
  const base = new Date(now.getFullYear(), now.getMonth() + (spend.month === 'last' ? -1 : 0), 1);
  const lastDay = new Date(base.getFullYear(), base.getMonth() + 1, 0).getDate();
  let day = Math.min(spend.day, lastDay);
  if (spend.month === 'this') day = Math.min(day, now.getDate());
  return `${base.getFullYear()}-${String(base.getMonth() + 1).padStart(2, '0')}-${String(day).padStart(2, '0')}`;
}

async function raise(page: Page, spend: s34.Spend) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(spend.title);
  await page.locator('#project').selectOption({ label: spend.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${spend.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${spend.project} / ${spend.head}` });
  await page.locator('#amount').fill(String(spend.amount));
  await page.locator('#vendor').pressSequentially(spend.vendor.split(' ')[0]);
  await page.locator('#vendor-options .co', { hasText: spend.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(spend.invoice);
  await page.locator('#invoice-date').fill(spendDate(spend));
  await page.locator('#purpose').fill(`${spend.title}.`);
  await page.locator('#attachment').setInputFiles(pdfUpload(`Invoice ${spend.invoice.replace(/\//g, '-')}.pdf`));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${spend.title}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

async function pay(page: Page, id: number, spend: s34.Spend) {
  await page.goto('/accounts-queue?tab=approved');
  const row = page.locator('tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
  await row.getByRole('button', { name: 'Take for processing' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  await page.getByLabel('Amount actually paid').fill(String(spend.amount));
  await page.getByLabel('Paid on').fill(spendDate(spend));
  const vendor = story.vendors.find((v) => v.name === spend.vendor);
  await page.getByLabel('Payment mode').selectOption({ label: vendor?.defaultMode ?? 'NEFT' });
  await page.getByLabel('Transaction / UTR reference').fill(`UTR${spendDate(spend).replace(/-/g, '')}${String(id).padStart(4, '0')}`);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  const settled = sheet.locator('input[name="settlement"][value="settled"][type="radio"]');
  if (await settled.count()) await settled.check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page, `pay ${spend.title}`).toHaveURL(/\/payments\/\d+$/);
}

/** "YYYY-MM-DD HH:MM:SS" in UTC (as the app stores times) for local `date` minus daysBack at hh:mm. */
function utcStamp(date: string, daysBack: number, hh: number, mm: number) {
  const [y, m, d] = date.split('-').map(Number);
  const t = new Date(y, m - 1, d - daysBack, hh, mm, 0);
  const now = new Date();
  return (t > now ? now : t).toISOString().slice(0, 19).replace('T', ' ');
}

/** Moves each request's raise and approval back before its paid date (see companyFor34). */
function backdate(page: Page, raised: { spend: s34.Spend; id: number }[]) {
  const port = new URL(page.url()).port;
  const db = path.resolve(__dirname, `../../output/tutorials/runtime/${port}/fervid.db`);
  const sql: string[] = ['BEGIN;'];
  for (const { spend, id } of raised) {
    const paid = spendDate(spend);
    const submitted = utcStamp(paid, 3, 10, 20 + (id % 30));
    const approved = utcStamp(paid, 1, 16, 5 + (id % 40));
    sql.push(
      `UPDATE payment_requests SET created_at='${submitted}', submitted_at='${submitted}', approved_at='${approved}' WHERE id=${id};`,
      `UPDATE audit_log SET created_at='${submitted}' WHERE entity_type='payment_request' AND entity_id=${id} AND action='submit';`,
      `UPDATE audit_log SET created_at='${approved}' WHERE entity_type='payment_request' AND entity_id=${id} AND action='approve';`
    );
  }
  sql.push('COMMIT;');
  execFileSync('sqlite3', [db, sql.join('\n')]);
}
