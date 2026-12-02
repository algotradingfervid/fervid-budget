import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { companyAfter, editUser, monthKey, postForm, publishMonth, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 26 — monthly plans and reports. Off camera, on top of companyAfter(8),
 * Sunrise gets two months of real spending to close and report on:
 *
 *   - last month (locked "before go-live" in video 5) is unlocked with a
 *     reason, given a budget copied from this month, and paid in;
 *   - this month gets a few payments too.
 *
 * Every payment goes the normal way: raised by the person who owns the head,
 * approved by their default approver, paid by Meera with the date it left the
 * bank. Last month is left OPEN: video 26 locks it on camera.
 */

export type Spend26 = {
  raisedBy: string;
  project: string;
  head: string;
  vendor: string;
  title: string;
  purpose: string;
  invoiceNo: string;
  amount: number;
  /** months from this one (-1 last month, 0 this month) and the day it was paid. */
  month: -1 | 0;
  day: number;
  mode: 'NEFT' | 'RTGS' | 'UPI' | 'Cheque';
};

export const unlockReason26 = 'Opened to record payments made by bank before the system was in use.';

/** The reason Priya types on camera when she locks last month. */
export const closeReason26 = 'All payments checked against the bank statement. Month closed.';

export const spends26: Spend26[] = [
  { raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', title: 'Cement and TMT bars for piers P-9 to P-12', purpose: 'OPC 53 cement and TMT steel for the P-9 to P-12 pier pours.', invoiceNo: 'DCST/2026/1042', amount: 2240000, month: -1, day: 6, mode: 'RTGS' },
  { raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Equipment hire', vendor: 'Sahyadri Earthmovers', title: 'Crane and excavator hire', purpose: 'Crawler crane and two excavators for the viaduct stretch, one month.', invoiceNo: 'SE/26/318', amount: 655000, month: -1, day: 14, mode: 'RTGS' },
  { raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Machinery hire', vendor: 'Sahyadri Earthmovers', title: 'Graders and rollers hire', purpose: 'Motor grader and two vibratory rollers for the km 12 to 18 stretch.', invoiceNo: 'SE/26/322', amount: 412000, month: -1, day: 16, mode: 'NEFT' },
  { raisedBy: 'kavya', project: 'Head Office', head: 'Professional fees', vendor: 'Kulkarni and Associates', title: 'Quarterly audit and GST filing fees', purpose: 'Statutory audit fieldwork and monthly GST returns.', invoiceNo: 'KA/2026/0911', amount: 118000, month: -1, day: 20, mode: 'NEFT' },
  { raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', title: 'Cement for piers P-13 and P-14', purpose: 'OPC 53 cement for the P-13 and P-14 pier foundations.', invoiceNo: 'DCST/2026/1129', amount: 1275000, month: 0, day: 3, mode: 'RTGS' },
  { raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Machinery hire', vendor: 'Sahyadri Earthmovers', title: 'Roller hire, second fortnight', purpose: 'Two vibratory rollers for the km 18 to 22 stretch.', invoiceNo: 'SE/26/341', amount: 236000, month: 0, day: 5, mode: 'NEFT' }
];

/**
 * Last month's TDS, deposited early this month (due on the 7th): the tax
 * deducted on last month's vendor bills at each vendor's rate (0.1% on
 * Deccan's ₹22,40,000, 1% on Sahyadri's ₹10,67,000, 10% on Kulkarni's
 * ₹1,18,000). Suresh raises it; Rajesh approves; Meera pays.
 */
export const statutory26 = {
  approver: 'rajesh',
  category: 'TDS — tax deducted at source',
  amount: 24710,
  dueDay: 7,
  purpose: 'TDS deducted on vendor bills, deposited for the month.',
  spend: {
    raisedBy: 'suresh', project: '', head: '', vendor: '', title: '', purpose: '', invoiceNo: '', amount: 24710, month: 0, day: 6, mode: 'NEFT'
  } as Spend26
};

async function raiseStatutory26(page: Page) {
  const suresh = story.person('suresh');
  await signIn(page, suresh.email, story.teamPassword);
  await page.goto('/requests/new?type=statutory');
  await page.locator('#st-category').selectOption({ label: statutory26.category });
  await expect(page.locator('#st-period')).toBeVisible();
  await page.locator('#st-period').fill(monthKey(-1));
  // The due date is a calendar date this month, even when it is still ahead.
  await page.locator('#st-due').fill(`${monthKey(0)}-${String(statutory26.dueDay).padStart(2, '0')}`);
  await page.locator('#amount').fill(String(statutory26.amount));
  await page.locator('#purpose').fill(statutory26.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload('TDS challan working.pdf'));
  await page.getByRole('button', { name: /Submit/ }).first().click();
  await expect(page, 'raise the TDS request').toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

/** "YYYY-MM-DD" for day `day` of the month `ahead` months from now, never after today. */
export function dayIn26(ahead: number, day: number) {
  const now = new Date();
  const d = new Date(now.getFullYear(), now.getMonth() + ahead, day);
  const use = d > now ? now : d;
  return `${use.getFullYear()}-${String(use.getMonth() + 1).padStart(2, '0')}-${String(use.getDate()).padStart(2, '0')}`;
}

async function raise26(page: Page, s: Spend26) {
  const who = story.person(s.raisedBy);
  await signIn(page, who.email, story.teamPassword);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(s.title);
  await page.locator('#project').selectOption({ label: s.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${s.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${s.project} / ${s.head}` });
  await page.locator('#amount').fill(String(s.amount));
  await page.locator('#vendor').pressSequentially(s.vendor.split(' ')[0]);
  await page.locator('#vendor-options .co', { hasText: s.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(s.invoiceNo);
  await page.locator('#invoice-date').fill(dayIn26(s.month, Math.max(1, s.day - 2)));
  await page.locator('#purpose').fill(s.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(`Invoice ${s.invoiceNo.replace(/\//g, '-')}.pdf`));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${s.title}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

async function approve26(page: Page, s: Spend26, id: number) {
  const approver = story.person(s.raisedBy === 'suresh' ? statutory26.approver : story.person(s.raisedBy).approver!);
  await signIn(page, approver.email, story.teamPassword);
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve / }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByLabel('Amount approved').fill(String(s.amount));
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, `approve ${s.title}`).toHaveURL(/\/approvals$/);
}

/**
 * The app will not let a payment be dated before its approval, and a request
 * raised today is approved today. Sunrise's earlier payments really were
 * raised and approved before they were paid, so the request's own dates (and
 * their audit entries) are moved back to two days and one day before payment.
 * This is the one thing done outside the app's forms: there is no screen for
 * entering history.
 */
/** The stored (UTC) form of `hour`:00 local time on `day`, never later than a minute ago. */
function stamp26(day: string, hour: number) {
  const [y, m, d] = day.split('-').map(Number);
  const at = new Date(y, m - 1, d, hour);
  const latest = new Date(Date.now() - 60_000);
  return (at > latest ? latest : at).toISOString().slice(0, 19).replace('T', ' ');
}

function backdate26(page: Page, s: Spend26, id: number) {
  const port = new URL(page.url()).port;
  const db = path.resolve(__dirname, '../..', `output/tutorials/runtime/${port}/fervid.db`);
  const raised = stamp26(dayIn26(s.month, Math.max(1, s.day - 2)), 10);
  const approved = stamp26(dayIn26(s.month, Math.max(1, s.day - 1)), 11);
  execFileSync('sqlite3', [db, `PRAGMA busy_timeout=5000; BEGIN;
    UPDATE payment_requests SET created_at='${raised}', submitted_at='${raised}', approved_at='${approved}' WHERE id=${id};
    UPDATE audit_log SET created_at='${raised}' WHERE entity_type='payment_request' AND entity_id=${id} AND action='submit';
    UPDATE audit_log SET created_at='${approved}' WHERE entity_type='payment_request' AND entity_id=${id} AND action='approve';
    COMMIT;`]);
}

async function pay26(page: Page, s: Spend26, id: number, n: number) {
  const meera = story.person('meera');
  await signIn(page, meera.email, story.teamPassword);
  await page.goto('/accounts-queue?tab=approved');
  const row = page.locator('tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
  await row.getByRole('button', { name: 'Take for processing' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  await page.getByLabel('Paid on').fill(dayIn26(s.month, s.day));
  await page.getByLabel('Payment mode').selectOption({ label: s.mode });
  await page.getByLabel('Transaction / UTR reference').fill(`${s.mode === 'RTGS' ? 'HDFCR' : 'HDFCN'}2026${String(4410 + n * 37).padStart(6, '0')}`);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  await sheet.locator('input[name="settlement"][value="settled"]').check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page, `pay ${s.title}`).toHaveURL(/\/payments\/\d+$/);
}

export async function companyFor26(page: Page) {
  await companyAfter(page, 8);
  const last = monthKey(-1);
  const now = monthKey(0);
  // Last month: unlock, budget it like this month, then pay in it.
  await page.goto(`/grid?month=${last}`);
  await postForm(page, `/months/${last}/unlock`, [['reason', unlockReason26]]);
  await page.goto('/budgets/new');
  await page.getByLabel('Budget month').fill(last);
  await page.getByText('Copy an existing budget').click();
  await page.getByLabel('Copy from').selectOption(now);
  await page.getByRole('button', { name: /Continue to amounts/ }).click();
  await page.getByRole('button', { name: /Review budget/ }).first().click();
  await page.getByRole('button', { name: 'Save as draft' }).click();
  await expect(page, `copy ${now} into ${last}`).toHaveURL(new RegExp(`/budgets/plan\\?month=${last}&saved=1`));
  await publishMonth(page, last);

  for (const [n, s] of spends26.entries()) {
    const id = await raise26(page, s);
    await approve26(page, s, id);
    backdate26(page, s, id);
    await pay26(page, s, id, n);
  }
  // Suresh's statutory payments go to Rajesh for approval.
  await signIn(page, story.admin.email, story.admin.password);
  await editUser(page, story.person('suresh').name, async (sheet) => {
    await sheet.getByLabel('Default approver for their own requests').selectOption({ label: story.person(statutory26.approver).name });
  });
  const tds = statutory26.spend;
  const id = await raiseStatutory26(page);
  await approve26(page, tds, id);
  backdate26(page, tds, id);
  await pay26(page, tds, id, spends26.length);
  await signIn(page, story.admin.email, story.admin.password);
}
