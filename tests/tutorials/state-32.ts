import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { expect, type Page } from '@playwright/test';
import * as story from './story';
import * as s32 from './story-32';
import { companyAfter, editUser, monthKey, postForm, publishMonth, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 32 — raising statutory payments. Off camera, on top of
 * companyAfter(8), Sunrise gets a month of vendor payments with TDS kept back,
 * so there is TDS to deposit, and one GST payment that went in late:
 *
 *   - Priya opens last month again (locked "before go-live" in video 5) with a
 *     reason, budgets it by copying this month, turns on Accounts review,
 *     gives Suresh Rajesh as his default approver, and adds a staff-cost head
 *     to each project (for EPF on camera);
 *   - four vendor bills are raised, approved, reviewed by Suresh (he keeps the
 *     TDS suggested from each vendor's record and assigns Meera), and paid by
 *     Meera on their days last month;
 *   - Suresh raises the GST of the month before last (due the 20th of last
 *     month), Rajesh approves it, Suresh assigns it to Meera, and Meera pays
 *     it today: it shows as paid late.
 *
 * Everything goes through the app's own screens, except moving the four
 * bills' raise and approval dates back to before their bank dates (there is
 * no screen for entering history; the app refuses a payment dated before its
 * approval). The page is left signed in as Priya.
 */

const pdf32 = (name: string) => pdfUpload(name);

/** "YYYY-MM-DD" for `day` of the month `ahead` months from now. */
export function day32(ahead: number, day: number) {
  const now = new Date();
  const d = new Date(now.getFullYear(), now.getMonth() + ahead, day);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

export function today32() {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

export async function signInAs32(page: Page, key: string) {
  await signIn(page, story.person(key).email, story.teamPassword);
}

async function raiseBill32(page: Page, b: s32.VendorBill32) {
  await signInAs32(page, b.raisedBy);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(b.title);
  await page.locator('#project').selectOption({ label: b.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${b.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${b.project} / ${b.head}` });
  await page.locator('#amount').fill(String(b.amount));
  await page.locator('#vendor').fill(b.vendorSearch);
  await page.locator('#vendor-options .co', { hasText: b.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(b.invoiceNo);
  await page.locator('#invoice-date').fill(day32(-1, b.paidDay - 3));
  await page.locator('#purpose').fill(b.purpose);
  await page.locator('#attachment').setInputFiles(pdf32(`Invoice ${b.invoiceNo.replace(/\//g, '-')}.pdf`));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${b.title}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

export async function approve32(page: Page, approverKey: string, id: number) {
  await signInAs32(page, approverKey);
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve / }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, `approve request ${id}`).toHaveURL(/\/approvals$/);
}

/** Suresh keeps the suggested deductions (or none) and assigns the request to Meera. */
export async function review32(page: Page, id: number) {
  await signInAs32(page, 'suresh');
  await page.goto(`/requests/${id}/accounts-review`);
  await expect(page.getByRole('heading', { name: 'Check before you approve' })).toBeVisible();
  await page.locator('.picker label.pk', { hasText: story.person('meera').name }).click();
  await page.getByRole('button', { name: /^Approve & assign to Meera/ }).click();
  await expect(page.locator('.alert.success'), `review request ${id}`).toContainText('assigned to Meera Nair');
}

export async function pay32(page: Page, id: number, paidOn: string, mode: string, utr: string) {
  await signInAs32(page, 'meera');
  await page.goto(`/payments/new?request=${id}`);
  await page.getByLabel('Paid on').fill(paidOn);
  await page.getByLabel('Payment mode').selectOption({ label: mode });
  await page.getByLabel('Transaction / UTR reference').fill(utr);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  const settled = sheet.locator('input[name="settlement"][value="settled"]');
  if (await settled.count() && (await settled.getAttribute('type')) === 'radio') await settled.check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page, `pay request ${id}`).toHaveURL(/\/payments\/\d+$/);
}

/** The stored (UTC) form of `hour`:00 local time on `day`. */
function stamp32(day: string, hour: number) {
  const [y, m, d] = day.split('-').map(Number);
  return new Date(y, m - 1, d, hour).toISOString().slice(0, 19).replace('T', ' ');
}

/** Moves a request's raise and approval back to two days and one day before its bank date. */
function backdate32(page: Page, id: number, paidDay: number) {
  const port = new URL(page.url()).port;
  const db = path.resolve(__dirname, '../..', `output/tutorials/runtime/${port}/fervid.db`);
  const raised = stamp32(day32(-1, paidDay - 2), 10);
  const approved = stamp32(day32(-1, paidDay - 1), 11);
  execFileSync('sqlite3', [db, `PRAGMA busy_timeout=5000; BEGIN;
    UPDATE payment_requests SET created_at='${raised}', submitted_at='${raised}', approved_at='${approved}' WHERE id=${id};
    UPDATE audit_log SET created_at='${raised}' WHERE entity_type='payment_request' AND entity_id=${id} AND action='submit';
    UPDATE audit_log SET created_at='${approved}' WHERE entity_type='payment_request' AND entity_id=${id} AND action='approve';
    COMMIT;`]);
}

async function raiseLateGst32(page: Page) {
  const g = s32.lateGst;
  await signInAs32(page, 'suresh');
  await page.goto('/requests/new?type=statutory');
  const swapped = page.waitForResponse((r) => r.url().includes('/requests/new/statutory-fields'));
  await page.locator('#st-category').selectOption(g.categoryValue);
  await swapped;
  await page.waitForTimeout(200);
  await page.locator('#st-period').fill(monthKey(-2));
  await page.locator('#st-due').fill(day32(-1, g.dueDay));
  await page.locator('#amount').fill(String(g.amount));
  await page.locator('#st-penalty').fill(String(g.interest));
  await page.locator('#purpose').fill(g.purpose);
  await page.locator('#attachment').setInputFiles(pdf32(g.attachmentName));
  await page.getByRole('button', { name: 'Submit for approval' }).click();
  await expect(page, 'raise the late GST').toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

export async function companyFor32(page: Page) {
  await companyAfter(page, 8);
  const last = monthKey(-1);
  const now = monthKey(0);

  // Priya: last month open again and budgeted, Accounts review on, Suresh's approver, staff-cost heads.
  await page.goto(`/grid?month=${last}`);
  await postForm(page, `/months/${last}/unlock`, [['reason', s32.unlockReason32]]);
  await page.goto('/budgets/new');
  await page.getByLabel('Budget month').fill(last);
  await page.getByText('Copy an existing budget').click();
  await page.getByLabel('Copy from').selectOption(now);
  await page.getByRole('button', { name: /Continue to amounts/ }).click();
  await page.getByRole('button', { name: /Review budget/ }).first().click();
  await page.getByRole('button', { name: 'Create budget' }).click();
  await expect(page, `copy ${now} into ${last}`).toHaveURL(new RegExp(`/budgets/plan\\?month=${last}&saved=1`));
  await publishMonth(page, last);
  await page.goto('/configuration');
  await postForm(page, '/configuration/accounts-review', [['enabled', 'on']]);
  await editUser(page, story.person('suresh').name, async (sheet) => {
    await sheet.getByLabel('Default approver for their own requests').selectOption({ label: story.person(s32.sureshApprover).name });
  });
  for (const project of s32.staffHeadProjects) {
    await page.goto('/heads');
    const projectId = await page.locator('select[name="project_id"]').first().evaluate(
      (s, l) => Array.from((s as HTMLSelectElement).options).find((o) => o.text.trim() === l)?.value ?? '',
      project
    );
    if (!projectId) throw new Error(`state-32: no project ${project}`);
    const heads = story.projects.find((p) => p.name === project)!.heads.length;
    await postForm(page, '/heads', [['project_id', projectId], ['name', s32.staffHead], ['due_day', '15'], ['sort_order', String(heads + 1)], ['active', 'on']]);
  }

  // Last month's vendor bills, with TDS kept back at review, paid by Meera.
  for (const b of s32.lastMonthBills) {
    const id = await raiseBill32(page, b);
    await approve32(page, story.person(b.raisedBy).approver!, id);
    backdate32(page, id, b.paidDay);
    await review32(page, id);
    await pay32(page, id, day32(-1, b.paidDay), b.mode, b.utr);
  }

  // The month-before-last's GST, paid late today.
  const gst = await raiseLateGst32(page);
  await approve32(page, s32.sureshApprover, gst);
  await review32(page, gst);
  await pay32(page, gst, today32(), s32.lateGst.mode, s32.lateGst.utr);

  await signIn(page, story.admin.email, story.admin.password);
}
