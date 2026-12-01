import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 33 — work left with people who are away, built off camera on top of
 * companyAfter(page, 8). Vikram (approver Anita) raises three requests
 * through the real form:
 *   - waiting1, waiting2: still waiting on Anita, who is now on leave; Priya
 *     moves both to Rajesh on camera;
 *   - reserved: Anita approves it, then Meera reserves it for payment (Record
 *     payment on the request) and is away; Suresh takes it over on camera.
 * Kavya raises leaverRequest and Rajesh returns it for correction; Priya
 * deactivates Kavya and rejects it on camera.
 * Values for this video only; the story company is story.ts.
 */

export type Raise33 = {
  project: string;
  head: string;
  vendorSearch: string;
  vendor: string;
  shortTitle: string;
  purpose: string;
  invoiceNo: string;
  invoiceDaysAgo: number;
  amount: number;
  attachmentName: string;
};

const pune = story.projects[0].name;

export const waiting1: Raise33 = {
  project: pune,
  head: 'Cement and steel',
  vendorSearch: 'Deccan',
  vendor: 'Deccan Cement and Steel Traders',
  shortTitle: 'Binding wire for pier P-17',
  purpose: '600 kg of binding wire and cover blocks for the P-17 pier cage.',
  invoiceNo: 'DCST/2026/1221',
  invoiceDaysAgo: 2,
  amount: 46500,
  attachmentName: 'Deccan invoice DCST-2026-1221.pdf'
};

export const waiting2: Raise33 = {
  project: pune,
  head: 'Equipment hire',
  vendorSearch: 'Sahyadri',
  vendor: 'Sahyadri Earthmovers',
  shortTitle: 'Dewatering pump for P-18',
  purpose: 'Two dewatering pumps for ten days at the P-18 pile cap.',
  invoiceNo: 'SE/26/0431',
  invoiceDaysAgo: 1,
  amount: 54000,
  attachmentName: 'Sahyadri invoice SE-26-0431.pdf'
};

export const reserved: Raise33 = {
  project: pune,
  head: 'Equipment hire',
  vendorSearch: 'Sahyadri',
  vendor: 'Sahyadri Earthmovers',
  shortTitle: 'Crane hire for girder lifting',
  purpose: 'A 100-tonne crane for two days to lift the P-15 to P-16 girders.',
  invoiceNo: 'SE/26/0427',
  invoiceDaysAgo: 3,
  amount: 115000,
  attachmentName: 'Sahyadri invoice SE-26-0427.pdf'
};

/**
 * Kavya's own request, returned to her for correction before she leaves:
 * once she is inactive, Priya rejects it on camera.
 */
export const leaverRequest: Raise33 = {
  project: 'Head Office',
  head: 'Professional fees',
  vendorSearch: 'Kulkarni',
  vendor: 'Kulkarni and Associates',
  shortTitle: 'Internal audit fees, first half-year',
  purpose: 'Internal audit of the first half-year, as per the engagement letter.',
  invoiceNo: 'KA/2026/207',
  invoiceDaysAgo: 4,
  amount: 59000,
  attachmentName: 'Kulkarni invoice KA-2026-207.pdf'
};

/** What Rajesh asked Kavya to correct (off camera). */
export const leaverReturnNote = 'Please attach the signed engagement letter.';

/** Why Priya rejects Kavya's returned request (typed on camera). */
export const leaverRejectReason = 'Kavya has left Sunrise.';

/** Why Priya moves Anita's approvals (typed on camera). */
export const leaveReason = 'Anita is on leave until 14 December.';

/** Why Suresh takes over Meera's reservation (typed on camera). */
export const reservationReason = 'Meera is away this week. I will pay it.';

function dayAgo(days: number) {
  const d = new Date();
  d.setDate(d.getDate() - days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/** Raises one request through the form, signed in as its requester; returns its page path. */
async function raise33(page: Page, r: Raise33) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(r.shortTitle);
  await page.locator('#project').selectOption({ label: r.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${r.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${r.project} / ${r.head}` });
  await page.locator('#amount').fill(String(r.amount));
  await page.locator('#vendor').fill(r.vendorSearch);
  await page.locator('#vendor-options .co', { hasText: r.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(r.invoiceNo);
  await page.locator('#invoice-date').fill(dayAgo(r.invoiceDaysAgo));
  await page.locator('#purpose').fill(r.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(r.attachmentName));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${r.shortTitle}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return new URL(page.url()).pathname.replace(/\/submitted$/, '');
}

export async function afterState33(page: Page) {
  await signIn(page, story.person('vikram').email, story.teamPassword);
  await raise33(page, waiting1);
  await raise33(page, waiting2);
  const crane = await raise33(page, reserved);

  // Anita approves the crane hire before her leave.
  await signIn(page, story.person('anita').email, story.teamPassword);
  await page.goto(crane);
  await page.getByRole('button', { name: /^Approve ₹/ }).click();
  await page.locator('#approve-sheet').getByRole('button', { name: 'Approve request' }).click();
  await expect(page).toHaveURL(/\/approvals$/);

  // Meera reserves it for payment, then is away.
  await signIn(page, story.person('meera').email, story.teamPassword);
  await page.goto(crane);
  await page.getByRole('button', { name: 'Record payment' }).click();
  await expect(page.getByText('Reserved by you')).toBeVisible();

  // Kavya raises a request; Rajesh returns it for correction, and she leaves
  // before correcting it.
  await signIn(page, story.person('kavya').email, story.teamPassword);
  const audit = await raise33(page, leaverRequest);
  await signIn(page, story.person('rajesh').email, story.teamPassword);
  await page.goto(audit);
  await page.getByRole('button', { name: 'Return for correction' }).click();
  await page.locator('#return-sheet #rt-reason').fill(leaverReturnNote);
  await page.locator('#return-sheet').getByRole('button', { name: 'Return request' }).click();
  await page.waitForLoadState('domcontentloaded');
  await page.goto(audit);
  await expect(page.getByText('Returned', { exact: false }).first()).toBeVisible();
}
