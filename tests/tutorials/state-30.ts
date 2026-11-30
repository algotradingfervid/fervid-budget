import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { companyAfter, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 30 (accepting a shortfall) — off camera, Vikram raises two vendor
 * invoices for Pune Metro through the real request form and Anita, his
 * approver, approves both in full. Meera then pays the crane hire short and
 * asks Anita to accept the shortfall. The cement order is left approved and
 * unpaid: Meera pays it short on camera. The values are video 30's own;
 * story.ts is not changed.
 */

export type ShortRequest = {
  key: string;
  raisedBy: string;
  project: string;
  head: string;
  vendor: string;
  /** Typed into the vendor search to find `vendor`. */
  vendorSearch: string;
  shortTitle: string;
  purpose: string;
  invoiceNo: string;
  amount: number;
  invoiceDaysAgo: number;
  neededInDays: number;
  /** What Meera pays, and why it is short. */
  paid: number;
  mode: string;
  utr: string;
  reason: string;
};

/** Raised in this order. */
export const requests: ShortRequest[] = [
  {
    key: 'crane',
    raisedBy: 'vikram',
    project: 'Pune Metro Package 4',
    head: 'Equipment hire',
    vendor: 'Sahyadri Earthmovers',
    vendorSearch: 'Sahyadri',
    shortTitle: 'Crane hire for girder launching, 12 days',
    purpose: 'One 80-tonne crane for 12 days, to launch the girders between piers P-12 and P-15.',
    invoiceNo: 'SE/26-27/0331',
    amount: 180000,
    invoiceDaysAgo: 5,
    neededInDays: 4,
    paid: 150000,
    mode: 'RTGS',
    utr: 'ICICR52026120100217',
    reason: 'The log book shows the crane stood idle for two days. Holding back ₹30,000 for those two days.'
  },
  {
    key: 'cement',
    raisedBy: 'vikram',
    project: 'Pune Metro Package 4',
    head: 'Cement and steel',
    vendor: 'Deccan Cement and Steel Traders',
    vendorSearch: 'Deccan',
    shortTitle: 'OPC cement, 800 bags',
    purpose: '800 bags of OPC 53 grade cement for the deck slabs of spans 12 to 15.',
    invoiceNo: 'DCST/2026/1288',
    amount: 320000,
    invoiceDaysAgo: 3,
    neededInDays: 5,
    paid: 304000,
    mode: 'NEFT',
    utr: 'HDFCN26335203040',
    reason: '40 of 800 bags never came. Deccan sent a credit note for ₹16,000.'
  }
];

export const shortRequest = (key: string) => {
  const q = requests.find((x) => x.key === key);
  if (!q) throw new Error(`state-30: no request "${key}"`);
  return q;
};

/** What Anita writes when she keeps the crane balance payable (on camera). */
export const video30 = {
  keepNote: 'The idle days were our power failure. Please pay ₹30,000 this week.'
};

/** "YYYY-MM-DD", `days` from today, in local time. */
function dayFromToday(days: number) {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

async function raise(page: Page, q: ShortRequest) {
  const who = story.person(q.raisedBy);
  await signIn(page, who.email, story.teamPassword);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(q.shortTitle);
  await page.locator('#project').selectOption({ label: q.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${q.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${q.project} / ${q.head}` });
  await page.locator('#amount').fill(String(q.amount));
  await page.locator('#vendor').fill(q.vendorSearch);
  await page.locator('#vendor-options .co', { hasText: q.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(q.invoiceNo);
  await page.locator('#invoice-date').fill(dayFromToday(-q.invoiceDaysAgo));
  await page.locator('#needed-by').fill(dayFromToday(q.neededInDays));
  await page.locator('#purpose').fill(q.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(`Invoice ${q.invoiceNo.replace(/\//g, '-')}.pdf`));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise "${q.shortTitle}"`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(/\/requests\/(\d+)\//.exec(page.url())![1]);
}

async function approve(page: Page, q: ShortRequest, id: number) {
  const approver = story.person(story.person(q.raisedBy).approver!);
  await signIn(page, approver.email, story.teamPassword);
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve ₹/ }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, `approve "${q.shortTitle}"`).toHaveURL(/\/approvals$/);
}

/** Meera takes the request, pays it short and asks the approver to accept the shortfall. */
async function payShortAndAsk(page: Page, q: ShortRequest) {
  await signIn(page, story.person('meera').email, story.teamPassword);
  await page.goto('/accounts-queue');
  await page.locator('main tbody tr', { hasText: q.vendor }).getByRole('button', { name: 'Take for processing' }).click();
  await expect(page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
  await page.locator('#amount').fill(String(q.paid));
  await page.locator('#payment_mode').selectOption({ label: q.mode });
  await page.locator('#reference_no').fill(q.utr);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  await sheet.locator('input[name="settlement"][value="partial"]').check();
  await sheet.locator('#partial_reason').fill(q.reason);
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page, `pay "${q.shortTitle}" short`).toHaveURL(/\/payments\/\d+$/);
}

/**
 * The company as video 8 leaves it, plus: the crane hire paid ₹1,50,000 of
 * ₹1,80,000 and waiting for Anita's review; the cement order approved and
 * unpaid. Left signed out, on the sign-in page.
 */
export async function companyForVideo30(page: Page) {
  await companyAfter(page, 8);
  const ids: Record<string, number> = {};
  for (const q of requests) {
    ids[q.key] = await raise(page, q);
    await approve(page, q, ids[q.key]);
  }
  await payShortAndAsk(page, shortRequest('crane'));
  await page.context().clearCookies();
  await page.goto('/login');
}
