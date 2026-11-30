import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { companyAfter, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 21 starts where video 8 left the company: its first request (story.firstRequest)
 * raised by Vikram, approved by Anita and paid by Meera, done through the same
 * screens as video 8 does on camera. state.ts has no afterVideo8, so it is here.
 * Leaves the page signed in as Priya.
 */
export async function companyBefore21(page: Page) {
  await companyAfter(page, 8);
  await firstRequestPaid(page);
  await signIn(page, story.admin.email, story.admin.password);
}

function isoDate(daysFromToday: number) {
  const d = new Date();
  d.setDate(d.getDate() + daysFromToday);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

async function firstRequestPaid(page: Page) {
  const r = story.firstRequest;
  const vikram = story.person(r.raisedBy);
  const anita = story.person(r.approvedBy);
  const meera = story.person(r.paidBy);

  await signIn(page, vikram.email, story.teamPassword);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(r.shortTitle);
  await page.locator('#project').selectOption({ label: r.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${r.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${r.project} / ${r.head}` });
  await page.locator('#amount').fill(String(r.amount));
  await page.locator('#vendor').fill('Deccan');
  await page.locator('#vendor-options .co', { hasText: r.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(r.invoiceNo);
  await page.locator('#invoice-date').fill(isoDate(-r.invoiceDaysAgo));
  await page.locator('#purpose').fill(r.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(r.attachmentName));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);

  await signIn(page, anita.email, story.teamPassword);
  await page.goto('/approvals');
  await page.locator('a.req-card').first().click();
  await page.getByRole('button', { name: /^Approve ₹/ }).click();
  await page.locator('#approve-sheet').getByRole('button', { name: 'Approve request' }).click();
  await expect(page).toHaveURL(/\/approvals$/);

  await signIn(page, meera.email, story.teamPassword);
  await page.goto('/accounts-queue');
  await page.getByRole('button', { name: 'Take for processing' }).click();
  await expect(page.getByText('Reserved by you')).toBeVisible();
  await page.getByLabel('Payment mode').selectOption({ label: r.paymentMode });
  await page.getByLabel('Transaction / UTR reference').fill(r.utrReference);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  await page.locator('.overlay .sheet').getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page.getByText('Payment saved. The request is completed.')).toBeVisible();
}
