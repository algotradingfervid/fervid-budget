import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { expect, type Page } from '@playwright/test';
import { pdfUpload } from '../e2e/fixtures';
import { REPO } from './voice';
import * as story from './story';
import { companyAfter, signIn } from './state';
import { paidRecoverables, siteReturnedEarlier, type Recoverable27 } from './story-27';

/**
 * Video 27, off camera: the company as video 8's setup left it, plus four
 * recoverables raised by their people, approved by their default approvers
 * and paid by Meera, all through the real screens. One EMD and the site
 * deposit are made overdue the way the repo does it: raised with a future
 * expected-return date, then backdated in the database (the form refuses a
 * past date). Shinde Agro Farms has already returned part of the site deposit.
 *
 * Leaves the page signed in as Priya.
 */
export async function companyFor27(page: Page) {
  await companyAfter(page, 8);
  const ids: Record<string, number> = {};
  const numbers: Record<string, string> = {};
  for (const r of paidRecoverables) [ids[r.key], numbers[r.key]] = await raise27(page, r);
  for (const r of paidRecoverables) await approve27(page, r, ids[r.key]);
  for (const r of paidRecoverables) await pay27(page, r, numbers[r.key]);
  for (const r of paidRecoverables) if (r.returnInDays < 0) backdate27(ids[r.key], day27(r.returnInDays));
  await recordReturn27(page, ids.site);
  await signIn(page, story.admin.email, story.admin.password);
}

/** YYYY-MM-DD, `days` from today, in local time. */
export function day27(days: number) {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

function backdate27(id: number, date: string) {
  const port = process.env.FERVID_TUTORIAL_PORT ?? '4221';
  const db = path.join(REPO, 'output/tutorials/runtime', port, 'fervid.db');
  execFileSync('sqlite3', ['-cmd', '.timeout 5000', db, `UPDATE payment_requests SET expected_return_date='${date}' WHERE id=${Number(id)}`]);
}

async function raise27(page: Page, r: Recoverable27) {
  const who = story.person(r.raisedBy);
  await signIn(page, who.email, story.teamPassword);
  await page.goto(r.kind === 'employee_advance' ? '/requests/new?type=employee_advance' : '/requests/new?type=recoverable');
  await page.locator('#short-title').fill(r.shortTitle);
  if (r.kind === 'employee_advance') {
    await page.locator('input[name="treatment"][value="recoverable"]').check();
    await page.locator('#expected-return').waitFor();
  } else {
    await page.locator('#rcategory').selectOption({ label: r.category });
    await expect(page.locator('#rcategory option:checked')).toHaveText(r.category);
    await expect(page.locator('#rcategory option', { hasText: r.category })).toHaveAttribute('selected', '');
    await page.locator('#payee').fill(r.payee!);
  }
  if (r.project) await page.locator('#rproject').selectOption({ label: r.project });
  if (r.counterparty) await page.locator('#counterparty').fill(r.counterparty);
  await page.locator('#expected-return').fill(day27(r.returnInDays < 0 ? 20 : r.returnInDays));
  await page.locator('#terms').fill(r.terms);
  if (r.advanceFor) await page.getByLabel('What the money is for').fill(r.advanceFor);
  await page.locator('#amount').fill(String(r.amount));
  await page.locator('#purpose').fill(r.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(r.attachmentName));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${r.key}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  const number = (await page.locator('.rh-no').first().innerText()).trim();
  return [Number(new URL(page.url()).pathname.split('/')[2]), number] as const;
}

async function approve27(page: Page, r: Recoverable27, id: number) {
  const approver = story.person(story.person(r.raisedBy).approver!);
  await signIn(page, approver.email, story.teamPassword);
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve / }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, `approve ${r.key}`).toHaveURL(/\/approvals$/);
}

async function pay27(page: Page, r: Recoverable27, number: string) {
  const meera = story.person('meera');
  await signIn(page, meera.email, story.teamPassword);
  await page.goto('/accounts-queue');
  const row = page.locator('tbody tr', { hasText: number });
  await row.getByRole('button', { name: 'Take for processing' }).click();
  await expect(page.getByText('Reserved by you')).toBeVisible();
  await page.getByLabel('Payment mode').selectOption({ label: 'NEFT' });
  await page.getByLabel('Transaction / UTR reference').fill(r.utr);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page, `pay ${r.key} (${number})`).toHaveURL(/\/payments\/\d+$/);
}

/** Meera records the part of the site deposit that has already come back. */
async function recordReturn27(page: Page, id: number) {
  await signIn(page, story.person('meera').email, story.teamPassword);
  await page.goto(`/recoverables/${id}`);
  await page.locator('#recovery-kind').selectOption('return');
  await page.locator('#recovery-amount').fill(String(siteReturnedEarlier.amount));
  await page.locator('#recovery-ref').fill(siteReturnedEarlier.reference);
  await page.locator('#recovery-note').fill(siteReturnedEarlier.note);
  page.once('dialog', (d) => d.accept());
  await page.getByRole('button', { name: 'Record recovery' }).click();
  await expect(page.getByText('Recovery recorded.')).toBeVisible();
}
