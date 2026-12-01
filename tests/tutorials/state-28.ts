import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 28 — off camera, a few days of ordinary work after go-live, so
 * Anita Desai has real notices, badges, a history and comments to show.
 * Everything goes through the app's own screens, signed in as each person.
 *
 *   1. Video 8's first request: Vikram raises it, Anita approves, Meera pays.
 *      Anita then reads her notices (Mark all read), so only newer ones are unread.
 *   2. Vikram raises a JCB hire bill for Anita and adds a comment to it;
 *      Anita opens the comment's notice (the approval notice stays unread).
 *   3. Anita raises two requests of her own (her approver is Rajesh):
 *      Rajesh approves the binding wire and Meera pays it; Rajesh returns the
 *      lodging bill for correction.
 *
 * Leaves the page signed in as Anita.
 */

export const jcb = {
  shortTitle: 'JCB hire for P-14 excavation',
  project: 'Pune Metro Package 4',
  head: 'Equipment hire',
  vendor: 'Sahyadri Earthmovers',
  vendorSearch: 'Sahyadri',
  invoiceNo: 'SE/2026/0412',
  amount: 48000,
  purpose: 'JCB with operator for 6 days of excavation at pier P-14, as per the quotation.',
  comment: 'Operator charges are included. Diesel is extra, as per the quotation.'
};

export const wire = {
  shortTitle: 'Binding wire for P-15 reinforcement',
  project: 'Pune Metro Package 4',
  head: 'Cement and steel',
  vendor: 'Deccan Cement and Steel Traders',
  vendorSearch: 'Deccan',
  invoiceNo: 'DCST/2026/1203',
  amount: 36500,
  purpose: '500 kg of binding wire for the P-15 pier reinforcement cage.',
  utr: 'HDFCN26334081203'
};

export const lodging = {
  shortTitle: 'Survey team lodging, Nashik',
  project: 'Nashik Highway Widening',
  head: 'Survey and testing',
  vendor: 'Kulkarni and Associates',
  vendorSearch: 'Kulkarni',
  invoiceNo: 'KA/2026/077',
  amount: 21000,
  purpose: 'Survey review fees for the Nashik section, as per the engagement letter.',
  returnReason: 'Please attach the engagement letter, and correct the head: this is a professional fee.'
};

const daysAgo = (n: number) => {
  const d = new Date();
  d.setDate(d.getDate() - n);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
};

type Raise = { shortTitle: string; project: string; head: string; vendor: string; vendorSearch: string; invoiceNo: string; amount: number; purpose: string };

/** Raises a vendor-invoice request on the real form, as whoever is signed in; returns its id. */
async function raise(page: Page, r: Raise, file: string) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(r.shortTitle);
  await page.locator('#project').selectOption({ label: r.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${r.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${r.project} / ${r.head}` });
  await page.locator('#amount').fill(String(r.amount));
  await page.locator('#vendor').pressSequentially(r.vendorSearch);
  await page.locator('#vendor-options .co', { hasText: r.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(r.invoiceNo);
  await page.locator('#invoice-date').fill(daysAgo(2));
  await page.locator('#purpose').fill(r.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(file));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

async function approve(page: Page, id: number) {
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve ₹/ }).click();
  await page.locator('#approve-sheet').getByRole('button', { name: 'Approve request' }).click();
  await expect(page).toHaveURL(/\/approvals$/);
}

async function pay(page: Page, id: number, utr: string) {
  await page.goto('/accounts-queue?tab=approved');
  const row = page.locator('tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
  await row.getByRole('button', { name: 'Take for processing' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  await page.getByLabel('Payment mode').selectOption({ label: 'NEFT' });
  await page.getByLabel('Transaction / UTR reference').fill(utr);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  await sheet.locator('input[name="settlement"][value="settled"]').check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page).toHaveURL(/\/payments\/\d+$/);
}

async function comment(page: Page, id: number, text: string) {
  await page.goto(`/requests/${id}`);
  await page.locator('#cmt').fill(text);
  await page.getByRole('button', { name: 'Post comment' }).click();
  await expect(page.locator('li.is-comment', { hasText: text })).toBeVisible();
}

export async function afterVideo28Setup(page: Page) {
  const pw = story.teamPassword;
  const vikram = story.person('vikram');
  const anita = story.person('anita');
  const rajesh = story.person('rajesh');
  const meera = story.person('meera');
  const f = story.firstRequest;

  // 1. Video 8's first request, end to end.
  await signIn(page, vikram.email, pw);
  const first = await raise(page, { ...f, vendorSearch: 'Deccan' }, f.attachmentName);
  await signIn(page, anita.email, pw);
  await approve(page, first);
  await signIn(page, meera.email, pw);
  await pay(page, first, f.utrReference);
  await signIn(page, anita.email, pw);
  await page.goto('/notifications');
  await page.getByRole('button', { name: 'Mark all read' }).click();

  // 2. A new bill waiting on Anita, with a comment from Vikram.
  await signIn(page, vikram.email, pw);
  const jcbId = await raise(page, jcb, 'Sahyadri invoice SE-2026-0412.pdf');
  await comment(page, jcbId, jcb.comment);
  // A comment now sends Anita a "New comment" notice. She has already read
  // Vikram's note, so only the approval notice for the bill is still unread.
  await signIn(page, anita.email, pw);
  await page.goto('/notifications');
  await page.locator('a.notif.unread', { hasText: 'New comment on' }).click();
  await expect(page.locator('li.is-comment', { hasText: jcb.comment })).toBeVisible();

  // 3. Anita's own requests, decided by Rajesh; one paid by Meera.
  await signIn(page, anita.email, pw);
  const wireId = await raise(page, wire, 'Deccan invoice DCST-2026-1203.pdf');
  const lodgingId = await raise(page, lodging, 'Kulkarni invoice KA-2026-077.pdf');
  await signIn(page, rajesh.email, pw);
  await approve(page, wireId);
  await page.goto(`/requests/${lodgingId}`);
  await page.getByRole('button', { name: 'Return for correction' }).click();
  await page.locator('#rt-reason').fill(lodging.returnReason);
  await page.locator('#return-sheet').getByRole('button', { name: 'Return request' }).click();
  await page.waitForLoadState('domcontentloaded');
  await signIn(page, meera.email, pw);
  await pay(page, wireId, wire.utr);

  await signIn(page, anita.email, pw);
}
