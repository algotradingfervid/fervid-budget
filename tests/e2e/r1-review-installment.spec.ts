import type { Browser, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, capturePageErrors, createUser, login, today } from './fixtures';

/**
 * Bug-hunt round 1, review side, driven from the frontend:
 *
 *   USR-01 (ruling R1-10): after an installment the request is back in
 *   Accounts review. The review works from the unpaid balance, shows the
 *   deductions already taken as history, and a deduction entered now reaches
 *   the next payment instead of being shown and then dropped.
 *
 *   DAT-08 (ruling R1-9): a verbal pay-out released back to awaiting approval
 *   loses the deductions the pay-out set, so the next review starts again
 *   from the vendor master and the payment carries only what it set.
 *
 * Accounts review is one app-wide switch that every other spec expects off,
 * so the tests are serial and afterAll turns it off again. This spec runs
 * after accounts-manager.spec.ts, which needs a database with no Accounts
 * Manager yet.
 */

type Person = { email: string; name: string; password: string };
const DESKTOP = { width: 1280, height: 900 };

async function signIn(browser: Browser, who: Person) {
  const context = await browser.newContext({ viewport: DESKTOP });
  const page = await context.newPage();
  await login(page, who.email, who.password);
  return page;
}

async function setReviewSwitch(page: Page, on: boolean) {
  await page.goto('/configuration');
  const form = page.locator('form[action="/configuration/accounts-review"]');
  const box = form.getByRole('checkbox', { name: 'Accounts review before payment' });
  if (on) await box.check();
  else await box.uncheck();
  await form.getByRole('button', { name: 'Save' }).click();
}

const thread = (page: Page) => page.locator('ol.thread > li');

const assignedRow = (page: Page, id: number) =>
  page.locator('tbody tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });

async function raiseInvoice(page: Page, o: { title: string; project: string; head: string; vendor: string; amount: string; approverName: string }) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill(o.title);
  await page.locator('#project').selectOption({ label: o.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${o.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${o.project} / ${o.head}` });
  await page.locator('select#vendor').selectOption({ label: o.vendor });
  await page.getByLabel('Amount').fill(o.amount);
  await page.getByLabel('Invoice number').fill(`INV-${o.title}`);
  await page.getByLabel('Invoice date').fill(today());
  await page.getByLabel('Purpose').fill('Site works for the month.');
  await page.getByLabel('Approver').selectOption({ label: o.approverName });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

/** CR-06: the review form's required "deductions" choice, by its label. */
const deductionsChoice = { none: 'No deductions — transfer the full amount', deduct: 'Deduct from this payment' };

/** As the Accounts Manager on the review page: choose `deductions`, pick `who` and approve & assign. */
async function approveAndAssign(page: Page, id: number, who: Person, deductions: 'none' | 'deduct') {
  await page.getByRole('radio', { name: deductionsChoice[deductions] }).check();
  await page.locator('.picker label.pk', { hasText: who.name }).click();
  await page.getByRole('button', { name: `Approve & assign to ${who.name.split(' ')[0]}` }).click();
  await expect(page).toHaveURL(new RegExp(`/accounts-review\\?assigned=${id}$`));
}

/** As the assignee: opens the payment entry from "Assigned to me" and fills the bank transfer. */
async function enterPayment(page: Page, id: number, bank: string, utr: string) {
  await page.goto('/accounts-queue?tab=mine');
  await assignedRow(page, id).getByRole('link', { name: 'Record payment' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  await page.getByLabel('Amount sent to the bank').fill(bank);
  await page.getByLabel('Paid on').fill(today());
  await page.getByLabel('Payment mode').selectOption('neft');
  await page.getByLabel('Transaction / UTR reference').fill(utr);
}

test.describe.serial('Round 1 · re-review after an installment, and a released verbal pay-out', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'One app-wide switch; each test sizes its own pages.');
  });

  let runId = '';
  let manager: Person, colleague: Person, requester: Person, am: Person;
  let project = '', head = '', vendor = '';

  test.afterAll(async ({ browser }) => {
    const context = await browser.newContext();
    try {
      const page = await context.newPage();
      await login(page, admin.email, admin.password);
      await setReviewSwitch(page, false);
      await expect(page.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).not.toBeChecked();
    } finally {
      await context.close();
    }
  });

  test('set up: the cast, Accounts review on, a project and a TDS vendor', async ({ adminPage, runId: id }) => {
    test.setTimeout(120_000);
    runId = `r1rv-${id}`;
    manager = await createUser(adminPage, 'Mohan', runId, [/^Manager/]);
    colleague = await createUser(adminPage, 'Leela', runId, [/^Accounts —/]);
    requester = await createUser(adminPage, 'Rohit', runId, [/^Requester/]);
    am = await createUser(adminPage, 'Padma', runId, [/^Accounts Manager/]);
    await setReviewSwitch(adminPage, true);
    await expect(adminPage.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).toBeChecked();

    project = `R1 Site ${runId}`;
    head = `Civil ${runId}`;
    vendor = `Contractor ${runId}`;
    await adminPage.goto('/projects');
    await adminPage.locator('form[action="/projects"]').getByLabel('Project name').fill(project);
    await adminPage.locator('form[action="/projects"]').getByRole('button', { name: 'Add Project' }).click();
    await adminPage.goto('/heads');
    const headForm = adminPage.locator('form[action="/heads"]');
    await headForm.getByLabel('Project').selectOption({ label: project });
    await headForm.getByLabel('Head name').fill(head);
    await headForm.getByRole('button', { name: 'Add Head' }).click();
    await adminPage.goto('/vendors/new');
    await adminPage.getByLabel('Vendor name').fill(vendor);
    await adminPage.getByLabel('Type').selectOption('company');
    await adminPage.getByLabel('TDS section').selectOption('194C');
    await adminPage.getByLabel('Default TDS rate').fill('2%');
    await adminPage.getByRole('button', { name: 'Save vendor' }).click();
    await adminPage.waitForURL(url => !url.pathname.endsWith('/vendors/new'));
  });

  test('USR-01: the re-review after an installment nets the unpaid balance and the new TDS reaches the next payment', async ({ browser }) => {
    test.setTimeout(150_000);
    const req = await signIn(browser, requester);
    const mgr = await signIn(browser, manager);
    const amPage = await signIn(browser, am);
    const col = await signIn(browser, colleague);
    const errors = [req, mgr, amPage, col].map(capturePageErrors);

    const id = await raiseInvoice(req, { title: `Footing ${runId}`, project, head, vendor, amount: '106200', approverName: manager.name });
    await approveOnSheet(mgr, id, '106200');

    // First review: TDS 2% suggested on ₹1,06,200.
    await amPage.goto(`/requests/${id}/accounts-review`);
    await expect(amPage.locator('#ded-rows .ded-row').getByLabel('Amount')).toHaveValue(/^2,?124$/);
    await expect(amPage.locator('[data-net]')).toHaveText('₹1,04,076.00');
    await approveAndAssign(amPage, id, colleague, 'deduct');

    // The colleague sends ₹47,876 now: ₹50,000 settled with the ₹2,124 TDS.
    await enterPayment(col, id, '47876', `UTR-I1-${runId}`);
    await col.getByRole('button', { name: /Payment settled/ }).click();
    const sheet = col.locator('.overlay .sheet');
    await expect(sheet).toBeVisible();
    await sheet.locator('input[name="settlement"][value="installment"]').check();
    await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
    await expect(col).toHaveURL(/\/payments\/\d+$/);

    // Back in Accounts review: the balance, the history, no suggestion.
    await amPage.goto(`/requests/${id}/accounts-review`);
    const net = amPage.locator('[data-net-block]');
    await expect(net).toContainText('Paid earlier');
    await expect(net.locator('.cmp-row', { hasText: 'Unpaid balance (gross)' })).toContainText('₹56,200.00');
    await expect(amPage.locator('[data-net]')).toHaveText('₹56,200.00');
    const applied = amPage.locator('[data-applied-deductions]');
    await expect(applied).toContainText("Already deducted on earlier payments. These can't be changed.");
    await expect(applied).toContainText('TDS 194C at 2% · paid');
    await expect(applied).toContainText('₹2,124.00');
    await expect(applied).toContainText('come off the ₹56,200.00 unpaid balance');
    await expect(amPage.locator('.ded-hint')).toHaveCount(0); // no suggestion once locked (spec R7)
    const line = amPage.locator('#ded-rows .ded-row');
    await expect(line).toHaveCount(1);
    await expect(line.getByLabel('Amount')).toHaveValue('');
    await expect(amPage.getByText('The request completes at ₹1,06,200.00.')).toBeVisible();

    // A new TDS line on the balance: the net follows it live.
    await amPage.getByRole('radio', { name: deductionsChoice.deduct }).check();
    await line.getByLabel('Section').fill('194C');
    await line.getByLabel('Rate').fill('2');
    await line.getByLabel('Amount').fill('1124');
    await expect(amPage.locator('[data-net]')).toHaveText('₹55,076.00');
    await approveAndAssign(amPage, id, colleague, 'deduct');

    // The colleague sees the new net and pays it.
    await col.goto('/accounts-queue?tab=mine');
    const row = assignedRow(col, id);
    await expect(row).toContainText('₹55,076.00');
    await expect(row).toContainText('of ₹56,200.00 · TDS ₹1,124.00');
    await enterPayment(col, id, '55076', `UTR-I2-${runId}`);
    await expect(col.getByLabel('Net to transfer')).toHaveValue('₹55,076.00');
    await expect(col.locator('#diff-text')).toHaveText('Matches the net to transfer');
    await col.getByRole('button', { name: /Payment settled/ }).click();
    await expect(sheet).toContainText('Completed at ₹1,06,200.00');
    await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
    await expect(col).toHaveURL(/\/payments\/\d+$/);

    await col.goto(`/requests/${id}`);
    await expect(col.locator('.rh-status')).toContainText('Completed');
    const block = col.locator('#deductions-outcome');
    await expect(block).toContainText('₹2,124.00');
    await expect(block).toContainText('₹1,124.00');
    await expect(block.locator('.cmp-row', { hasText: 'Sent to the bank' })).toContainText('₹1,02,952.00');
    await expect(block.locator('.cmp-row.match')).toContainText('₹1,06,200.00');
    await expect(thread(col).filter({ hasText: `${am.name} approved it for payment with TDS ₹1,124.00 (194C)` })).toHaveCount(1);

    for (const e of errors) expect(e).toEqual([]);
    for (const p of [req, mgr, amPage, col]) await p.context().close();
  });

  test('DAT-08: a verbal pay-out released to awaiting approval starts its next review afresh and pays', async ({ browser }) => {
    test.setTimeout(150_000);
    const req = await signIn(browser, requester);
    const mgr = await signIn(browser, manager);
    const amPage = await signIn(browser, am);
    const col = await signIn(browser, colleague);
    const errors = [req, mgr, amPage, col].map(capturePageErrors);

    const id = await raiseInvoice(req, { title: `Pump ${runId}`, project, head, vendor, amount: '20000', approverName: manager.name });
    // Marked urgent with the approver's verbal OK.
    await req.goto(`/requests/${id}`);
    await req.getByRole('link', { name: 'Mark as urgent' }).click();
    const urgent = req.locator('#mark-urgent-sheet');
    await urgent.getByLabel(/Why is it urgent/).fill('Pump failed on site');
    await urgent.getByRole('checkbox', { name: /is unavailable and approved this verbally/ }).check();
    await urgent.getByLabel('How').selectOption('phone');
    await urgent.getByLabel(/^Note/).fill('approved on call');
    await urgent.getByRole('button', { name: 'Mark as urgent' }).click();
    await expect(req).toHaveURL(new RegExp(`/requests/${id}$`));

    // The Accounts Manager takes the verbal pay-out with a TDS of their own.
    await amPage.goto(`/requests/${id}/accounts-review`);
    const line = amPage.locator('#ded-rows .ded-row');
    await amPage.getByRole('radio', { name: deductionsChoice.deduct }).check();
    await line.getByLabel('Amount').fill('300');
    await amPage.getByRole('checkbox', { name: /I've checked this verbal approval/ }).check();
    await approveAndAssign(amPage, id, colleague, 'deduct');

    // The colleague releases it; with no recorded approval it goes back to awaiting approval.
    await col.goto(`/requests/${id}/reservation`);
    await col.getByLabel('Reason').fill(`Approver wants to see the quote ${runId}`);
    await col.getByRole('checkbox', { name: /I confirm no payment has been initiated/ }).check();
    await col.getByRole('button', { name: 'Release reservation' }).click();
    await req.goto(`/requests/${id}`);
    await expect(req.locator('.rh-status')).toContainText('Awaiting approval');

    // Approved in the app: the review starts again from the vendor master.
    await approveOnSheet(mgr, id, '20000');
    await amPage.goto(`/requests/${id}/accounts-review`);
    await expect(amPage.locator('.ded-hint')).toContainText('Suggested from the vendor master: 194C at 2% of ₹20,000.00');
    await expect(amPage.locator('#ded-rows .ded-row').getByLabel('Amount')).toHaveValue('400');
    await expect(amPage.locator('[data-net]')).toHaveText('₹19,600.00');
    await approveAndAssign(amPage, id, colleague, 'deduct');

    // The payment carries only this review's TDS and completes the request.
    await enterPayment(col, id, '19600', `UTR-V-${runId}`);
    await expect(col.getByLabel('Net to transfer')).toHaveValue('₹19,600.00');
    await col.getByRole('button', { name: /Payment settled/ }).click();
    const sheet = col.locator('.overlay .sheet');
    await expect(sheet).toContainText('Completed at ₹20,000.00');
    await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
    await expect(col).toHaveURL(/\/payments\/\d+$/);
    await col.goto(`/requests/${id}`);
    await expect(col.locator('.rh-status')).toContainText('Completed');
    const block = col.locator('#deductions-outcome');
    await expect(block).toContainText('₹400.00');
    await expect(block).not.toContainText('₹300.00');

    for (const e of errors) expect(e).toEqual([]);
    for (const p of [req, mgr, amPage, col]) await p.context().close();
  });
});
