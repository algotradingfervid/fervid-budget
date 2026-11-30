import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { companyAfter, monthKey, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 36 — the audit log and backups. Off camera, on top of companyAfter(8),
 * Sunrise has a little real activity for Priya to look up on camera:
 *
 *   - Priya changes Sahyadri Earthmovers' bank account (the vendor's letter
 *     gave a new account at another bank);
 *   - Priya raises this month's Equipment hire budget on Pune Metro;
 *   - the first request runs end to end, as in video 8: Vikram raises it,
 *     Anita approves it, Meera pays it today.
 *
 * Then the backup folder gets last night's automatic backup (see
 * nightlyBackup36). Everything else goes through the app's own forms.
 */

const sahyadri = story.vendors[1];

/** Sahyadri's new bank account, from the vendor's letter. Made up, but passes the app's checks. */
export const newBank36 = { accountNumber: '922020045678123', ifsc: 'UTIB0000412', bankName: 'Axis Bank', branch: 'Nashik Road' };

/** This month's Equipment hire budget on Pune Metro, raised from the story's ₹6,00,000. */
export const budgetChange36 = { project: story.projects[0].name, head: story.projects[0].heads[1].name, from: story.projects[0].heads[1].monthlyBudget, to: 750000 };

async function changeBank36(page: Page) {
  await page.goto(`/vendors?q=${encodeURIComponent(sahyadri.shortName)}`);
  await page.locator('main td a[href^="/vendors/"]', { hasText: sahyadri.shortName }).first().click();
  await expect(page.locator('#b-acc')).toHaveValue(sahyadri.bank.accountNumber);
  await page.locator('#b-acc').fill(newBank36.accountNumber);
  await page.locator('#b-ifsc').fill(newBank36.ifsc);
  await page.locator('#b-bank').fill(newBank36.bankName);
  await page.locator('#b-branch').fill(newBank36.branch);
  await page.getByRole('button', { name: 'Save vendor' }).click();
  await expect(page, 'save Sahyadri’s new bank details').toHaveURL(/\/vendors\/\d+$/);
  await expect(page.locator('#b-acc')).toHaveValue(newBank36.accountNumber);
}

async function changeBudget36(page: Page) {
  const b = budgetChange36;
  await page.goto(`/budgets?month=${monthKey(0)}`);
  await page.getByLabel(`Budget for ${b.project} / ${b.head}`, { exact: true }).fill(String(b.to));
  await page.getByRole('button', { name: 'Save Budgets' }).click();
  await expect(page.getByLabel(`Budget for ${b.project} / ${b.head}`, { exact: true })).toHaveValue(/7,50,000/);
}

/** The first request, as video 8 runs it on camera: raised, approved and paid today. */
async function firstRequest36(page: Page) {
  const r = story.firstRequest;
  const d = new Date();
  d.setDate(d.getDate() - r.invoiceDaysAgo);
  const invoiceDate = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

  await signIn(page, story.person(r.raisedBy).email, story.teamPassword);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(r.shortTitle);
  await page.locator('#project').selectOption({ label: r.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${r.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${r.project} / ${r.head}` });
  await page.locator('#amount').fill(String(r.amount));
  await page.locator('#vendor').pressSequentially('Deccan');
  await page.locator('#vendor-options .co', { hasText: r.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(r.invoiceNo);
  await page.locator('#invoice-date').fill(invoiceDate);
  await page.locator('#purpose').fill(r.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(r.attachmentName));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, 'raise the first request').toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(page.url()).pathname.split('/')[2]);

  await signIn(page, story.person(r.approvedBy).email, story.teamPassword);
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve / }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, 'approve the first request').toHaveURL(/\/approvals$/);

  await signIn(page, story.person(r.paidBy).email, story.teamPassword);
  await page.goto('/accounts-queue?tab=approved');
  await page.locator('tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) }).getByRole('button', { name: 'Take for processing' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  await page.getByLabel('Payment mode').selectOption({ label: r.paymentMode });
  await page.getByLabel('Transaction / UTR reference').fill(r.utrReference);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const confirm = page.locator('.overlay .sheet');
  await expect(confirm).toBeVisible();
  await confirm.locator('input[name="settlement"][value="settled"]').check();
  await confirm.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page, 'pay the first request').toHaveURL(/\/payments\/\d+$/);
  return id;
}

/**
 * Last night's automatic backup. The recording server sets the daily backup
 * hour late (serve.sh) so none appears mid-recording; here the app's own
 * `--backup` command makes one, exactly as the nightly job does, and it is
 * stamped 2 a.m. (the default hour), today or, before 2 a.m., yesterday.
 */
function nightlyBackup36(page: Page) {
  const port = new URL(page.url()).port;
  const repo = path.resolve(__dirname, '../..');
  const runtime = path.join(repo, `output/tutorials/runtime/${port}`);
  const backups = path.join(runtime, 'backups');
  const before = new Set(fs.readdirSync(backups));
  execFileSync(path.join(repo, `output/tutorials/bin/fervid-server-${port}`), ['--backup'], {
    env: { ...process.env, FERVID_DB: path.join(runtime, 'fervid.db'), FERVID_ATTACHMENT_DIR: path.join(runtime, 'attachments'), FERVID_BACKUP_DIR: backups },
    stdio: 'ignore'
  });
  const made = fs.readdirSync(backups).filter((n) => n.startsWith('backup-') && !before.has(n));
  if (made.length !== 1) throw new Error(`nightlyBackup36: expected one new backup, found ${made.join(', ') || 'none'}`);
  const at = new Date();
  if (at.getHours() < 2) at.setDate(at.getDate() - 1);
  at.setHours(2, 0, 4, 0);
  const pad = (n: number) => String(n).padStart(2, '0');
  const name = `backup-${at.getFullYear()}${pad(at.getMonth() + 1)}${pad(at.getDate())}-${pad(at.getHours())}${pad(at.getMinutes())}${pad(at.getSeconds())}`;
  const dir = path.join(backups, name);
  fs.renameSync(path.join(backups, made[0]), dir);
  const manifest = JSON.parse(fs.readFileSync(path.join(dir, 'manifest.json'), 'utf8'));
  manifest.created_at = at.toISOString().replace(/\.\d{3}Z$/, 'Z');
  fs.writeFileSync(path.join(dir, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
}

export async function companyFor36(page: Page) {
  await companyAfter(page, 8);
  await changeBank36(page);
  await changeBudget36(page);
  await firstRequest36(page);
  await signIn(page, story.admin.email, story.admin.password);
  nightlyBackup36(page);
}
