import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { companyAfter, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 24 (paying requests) — off camera, three vendor invoices are raised
 * through the real request form and approved in full by each requester's
 * default approver, so Meera's Accounts queue has work waiting. Nothing is
 * paid. The values are video 24's own; story.ts is not changed.
 */

export type QueuedRequest = {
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
  /** Days from recording day; the invoice is dated a few days back, needed-by a few days ahead. */
  invoiceDaysAgo: number;
  neededInDays: number;
};

/** Raised in this order, so the queue (oldest approval first) lists them the same way. */
export const queued: QueuedRequest[] = [
  {
    key: 'steel',
    raisedBy: 'vikram',
    project: 'Pune Metro Package 4',
    head: 'Cement and steel',
    vendor: 'Deccan Cement and Steel Traders',
    vendorSearch: 'Deccan',
    shortTitle: 'TMT steel bars for pier P-15',
    purpose: '12 tonnes of Fe 500D TMT bars for the P-15 pier cage.',
    invoiceNo: 'DCST/2026/1242',
    amount: 472000,
    invoiceDaysAgo: 4,
    neededInDays: 3
  },
  {
    key: 'excavator',
    raisedBy: 'farhan',
    project: 'Nashik Highway Widening',
    head: 'Machinery hire',
    vendor: 'Sahyadri Earthmovers',
    vendorSearch: 'Sahyadri',
    shortTitle: 'Excavator hire, chainage 12 to 14 km',
    purpose: 'Two excavators for 20 days, for the cutting between chainage 12 and 14 km.',
    invoiceNo: 'SE/26-27/0318',
    amount: 360000,
    invoiceDaysAgo: 3,
    neededInDays: 5
  },
  {
    key: 'audit',
    raisedBy: 'kavya',
    project: 'Head Office',
    head: 'Professional fees',
    vendor: 'Kulkarni and Associates',
    vendorSearch: 'Kulkarni',
    shortTitle: 'Internal audit fees, first half-year',
    purpose: 'Internal audit of the first half-year, as per the engagement letter.',
    invoiceNo: 'KA/2026/207',
    amount: 59000,
    invoiceDaysAgo: 2,
    neededInDays: 7
  }
];

export const queuedRequest = (key: string) => {
  const q = queued.find((x) => x.key === key);
  if (!q) throw new Error(`state-24: no request "${key}"`);
  return q;
};

/** What Meera does on camera, kept here so the script and the spec agree. */
export const video24 = {
  /** Paid in full, by NEFT. */
  full: { key: 'steel', mode: 'NEFT', utr: 'HDFCN26334104720' },
  /** Paid in part, by RTGS: an installment now, the balance later. */
  part: { key: 'excavator', mode: 'RTGS', utr: 'ICICR52026113000418', amount: 200000 }
};

/** "YYYY-MM-DD", `days` from today, in local time. */
export function dayFromToday(days: number) {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

async function raise(page: Page, q: QueuedRequest) {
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

async function approve(page: Page, q: QueuedRequest, id: number) {
  const approver = story.person(story.person(q.raisedBy).approver!);
  await signIn(page, approver.email, story.teamPassword);
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve ₹/ }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, `approve "${q.shortTitle}"`).toHaveURL(/\/approvals$/);
}

/** The company as video 8 leaves it, plus the three approved requests. Left signed in as Priya. */
export async function companyForVideo24(page: Page) {
  await companyAfter(page, 8);
  for (const q of queued) await approve(page, q, await raise(page, q));
  await signIn(page, story.admin.email, story.admin.password);
}
