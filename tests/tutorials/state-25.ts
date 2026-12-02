import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { expect, type Page } from '@playwright/test';
import * as story from './story';
import * as s25 from './story-25';
import { companyAfter, monthKey, planStoryHeads, postForm, publishMonth, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 25, off camera: the company a few weeks after go-live. Starts from
 * companyAfter(page, 8), then, through the app's own screens:
 *   1. reopens last month (locked in video 5, before any spending), gives it
 *      the same budgets as this month, and adds two heads and six vendors;
 *   2. raises, approves and pays the requests in story-25.ts (each by the
 *      story's own people: requester, their default approver, Meera in
 *      accounts), leaving two waiting for Rajesh and one waiting for payment;
 *      The app refuses a payment dated before its approval, so before paying,
 *      each request's raised and approved times (and their audit rows) are
 *      moved back to a few days before its paid date, in this port's own
 *      recording database: the one write not made through a screen;
 *   3. locks last month again, as closed after the month-end review.
 * Leaves the page signed in as Priya.
 */
export async function companyFor25(page: Page) {
  await companyAfter(page, 8);
  const last = monthKey(-1);

  // 1. Last month reopened and budgeted like this month; extra heads and vendors.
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

  for (const h of s25.extraHeads) {
    await page.goto('/heads');
    const projectId = await page.locator('select[name="project_id"]').first().evaluate(
      (s, l) => Array.from((s as HTMLSelectElement).options).find((o) => o.text.trim() === l)?.value ?? '',
      h.project
    );
    if (!projectId) throw new Error(`no project ${h.project} on /heads`);
    await postForm(page, '/heads', [['project_id', projectId], ['name', h.name], ['due_day', h.dueDay], ['sort_order', '9'], ['active', 'on']]);
  }
  for (const v of s25.extraVendors) {
    await page.goto('/vendors/new');
    await postForm(page, '/vendors', [
      ['name', v.name], ['display_name', v.shortName], ['vendor_type', v.type], ['categories', v.categories], ['status', 'active'],
      ['gstin', ''], ['pan', ''], ['msme_udyam', ''], ['tds_section', ''], ['tds_rate', ''],
      ['contact_person', ''], ['phone', ''], ['email', ''], ['address', ''], ['city', ''], ['state', ''], ['state_code', ''],
      ['bank_account_name', ''], ['bank_account_number', ''], ['bank_ifsc', ''], ['bank_name', ''], ['bank_branch', ''], ['upi_id', ''],
      ['default_payment_mode', v.mode], ['payment_terms_days', '15'], ['notes', '']
    ]);
  }

  // 2. Requests: raise (grouped by requester), approve (by approver), pay (Meera).
  const raised: { spend: s25.Spend; id: number }[] = [];
  for (const who of [...new Set(s25.spends.map((s) => s.raisedBy))]) {
    const p = story.person(who);
    await signIn(page, p.email, story.teamPassword);
    for (const spend of s25.spends.filter((s) => s.raisedBy === who)) raised.push({ spend, id: await raise(page, spend) });
  }
  for (const approverKey of [...new Set(s25.spends.map((s) => story.person(s.raisedBy).approver!))]) {
    const a = story.person(approverKey);
    await signIn(page, a.email, story.teamPassword);
    for (const r of raised.filter((x) => story.person(x.spend.raisedBy).approver === approverKey && x.spend.stage !== 'pending')) {
      await page.goto(`/requests/${r.id}`);
      await page.getByRole('button', { name: /^Approve / }).click();
      const sheet = page.locator('#approve-sheet');
      await expect(sheet).toBeVisible();
      await sheet.getByRole('button', { name: 'Approve request' }).click();
      await expect(page).toHaveURL(/\/approvals$/);
    }
  }
  backdate(page, raised);
  const meera = story.person('meera');
  await signIn(page, meera.email, story.teamPassword);
  for (const r of raised.filter((x) => (x.spend.stage ?? 'paid') === 'paid')) await pay(page, r.id, r.spend);

  // 3. Last month closed again.
  await signIn(page, story.admin.email, story.admin.password);
  await page.goto(`/grid?month=${last}`);
  await postForm(page, `/months/${last}/lock`, [['reason', s25.closeReason]]);
}

/** YYYY-MM-DD for a spend: its day, clipped to its month's length and to today. */
export function spendDate(spend: s25.Spend) {
  const now = new Date();
  const base = new Date(now.getFullYear(), now.getMonth() + (spend.month === 'last' ? -1 : 0), 1);
  const lastDay = new Date(base.getFullYear(), base.getMonth() + 1, 0).getDate();
  let day = Math.min(spend.day, lastDay);
  if (spend.month === 'this') day = Math.min(day, now.getDate());
  return `${base.getFullYear()}-${String(base.getMonth() + 1).padStart(2, '0')}-${String(day).padStart(2, '0')}`;
}

async function raise(page: Page, spend: s25.Spend) {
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
  const attach = () => page.locator('#attachment').setInputFiles(pdfUpload(`Invoice ${spend.invoice.replace(/\//g, '-')}.pdf`));
  await attach();
  await page.getByRole('button', { name: 'Submit request' }).click();
  // Kavya raises "Head office rent for the month" for both months within
  // minutes, so the app asks whether the second is a separate request: tick
  // it, choose the invoice again (a refused form keeps no file) and resubmit.
  await page.waitForLoadState('domcontentloaded');
  const repeat = page.locator('#recent-repeat input[name="repeat_confirmed"]');
  if (await repeat.count()) {
    await repeat.check();
    await attach();
    await page.getByRole('button', { name: 'Submit request' }).click();
  }
  await expect(page, `raise ${spend.title}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

async function pay(page: Page, id: number, spend: s25.Spend) {
  await page.goto('/accounts-queue?tab=approved');
  const row = page.locator('tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
  await row.getByRole('button', { name: 'Take for processing' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  await page.getByLabel('Amount actually paid').fill(String(spend.amount));
  await page.getByLabel('Paid on').fill(spendDate(spend));
  await page.getByLabel('Payment mode').selectOption({ label: s25.extraVendors.find((v) => v.name === spend.vendor)?.mode ?? 'NEFT' });
  await page.getByLabel('Transaction / UTR reference').fill(`UTR${spendDate(spend).replace(/-/g, '')}${String(id).padStart(4, '0')}`);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  const settled = sheet.locator('input[name="settlement"][value="settled"][type="radio"]');
  if (await settled.count()) await settled.check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page, `pay ${spend.title}`).toHaveURL(/\/payments\/\d+$/);
}

/** "YYYY-MM-DD HH:MM:SS" in UTC (as the app stores times) for local `date` at hh:mm. */
function utcStamp(date: string, daysBack: number, hh: number, mm: number) {
  const [y, m, d] = date.split('-').map(Number);
  const t = new Date(y, m - 1, d - daysBack, hh, mm, 0);
  const now = new Date();
  const at = t > now ? now : t;
  return at.toISOString().slice(0, 19).replace('T', ' ');
}

/** Moves each paid or approved request's raise and approval back before its paid date (see companyFor25). */
function backdate(page: Page, raised: { spend: s25.Spend; id: number }[]) {
  const port = new URL(page.url()).port;
  const db = path.resolve(__dirname, `../../output/tutorials/runtime/${port}/fervid.db`);
  const sql: string[] = ['BEGIN;'];
  for (const { spend, id } of raised) {
    if (spend.stage === 'pending') continue;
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
