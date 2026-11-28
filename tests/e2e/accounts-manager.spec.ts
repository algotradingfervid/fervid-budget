import fs from 'node:fs';
import path from 'node:path';
import type { Browser, Locator, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, capturePageErrors, createUser, login, thisMonth, today } from './fixtures';

/**
 * CR-03 + CR-05 · Accounts review, deductions and statutory payments, driven
 * from the frontend by the people the client's Accounts team involves:
 *
 *   the admin gives the senior accountant the Accounts Manager role and turns
 *   on "Accounts review before payment";
 *   a requester raises an invoice, management approves it;
 *   the Accounts Manager records the TDS, sees the net and assigns it;
 *   the colleague transfers the net and the request completes at the gross;
 *   the Accounts Manager raises statutory payments (EPF split across two
 *   projects, and TDS outside the budget) and the comparison report shows
 *   TDS deducted against TDS paid.
 *
 * The switch is one app-wide setting, and every other spec in this run
 * assumes it is off (approvals go straight to the Accounts queue). So the
 * tests here are serial, share one cast, and afterAll turns it off again.
 *
 * The first test proves the switch refuses to turn on while nobody holds the
 * Accounts Manager role, so it expects a database where no earlier run made
 * one: the freshly seeded server `make test-e2e` starts.
 *
 * Each run builds its own two projects and heads, so the variance-grid and
 * comparison figures are this run's alone.
 */

const SHOTS = 'output/playwright/cr0305';
const PHONE = { width: 390, height: 844 };
const DESKTOP = { width: 1280, height: 900 };

type Person = { email: string; name: string; password: string };

/** A signed-in page for `who`, in a browser context of its own. */
async function signIn(browser: Browser, who: Person, viewport = DESKTOP) {
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  await login(page, who.email, who.password);
  return page;
}

/** The request's history entries. */
const thread = (page: Page) => page.locator('ol.thread > li');

/** How far the page scrolls sideways, in px. */
const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);

/** The "Accounts review before payment" form on /configuration. */
async function setReviewSwitch(page: Page, on: boolean) {
  await page.goto('/configuration');
  const form = page.locator('form[action="/configuration/accounts-review"]');
  const box = form.getByRole('checkbox', { name: 'Accounts review before payment' });
  if (on) await box.check();
  else await box.uncheck();
  await form.getByRole('button', { name: 'Save' }).click();
}

/** Adds a project and one head under it, through /projects and /heads. */
async function addProjectAndHead(page: Page, project: string, head: string) {
  await page.goto('/projects');
  const projectForm = page.locator('form[action="/projects"]');
  await projectForm.getByLabel('Project name').fill(project);
  await projectForm.getByRole('button', { name: 'Add Project' }).click();
  await page.goto('/heads');
  const headForm = page.locator('form[action="/heads"]');
  await headForm.getByLabel('Project').selectOption({ label: project });
  await headForm.getByLabel('Head name').fill(head);
  await headForm.getByRole('button', { name: 'Add Head' }).click();
}

/** A company vendor with TDS 194C at 2% on file. */
async function addTdsVendor(page: Page, name: string) {
  await page.goto('/vendors/new');
  await page.getByLabel('Vendor name').fill(name);
  await page.getByLabel('Type').selectOption('company');
  await page.getByLabel('TDS section').selectOption('194C');
  await page.getByLabel('Default TDS rate').fill('2%');
  await page.getByRole('button', { name: 'Save vendor' }).click();
  await page.waitForURL(url => !url.pathname.endsWith('/vendors/new'));
}

/** As the requester: a vendor invoice for `vendor`, charged to project / head, routed to `approverName`. */
async function raiseInvoice(
  page: Page,
  opts: { title: string; project: string; head: string; vendor: string; amount: string; approverName: string }
) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill(opts.title);
  await page.locator('#project').selectOption({ label: opts.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${opts.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${opts.project} / ${opts.head}` });
  // A Requester holds no vendor:view, so the form offers a plain select rather
  // than the searching combobox.
  await page.locator('select#vendor').selectOption({ label: opts.vendor });
  await page.getByLabel('Amount').fill(opts.amount);
  await page.getByLabel('Invoice number').fill(`INV-${opts.title}`);
  await page.getByLabel('Invoice date').fill(today());
  await page.getByLabel('Purpose').fill('Site works for the month.');
  await page.getByLabel('Approver').selectOption({ label: opts.approverName });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(page.url()).pathname.split('/')[2]);
  const number = (await page.locator('.rh-no').first().innerText()).trim();
  return { id, number };
}

/** The review list's row for request `id`. */
const reviewRow = (page: Page, id: number) =>
  page.locator('tbody tr').filter({ has: page.locator(`a[href="/requests/${id}/accounts-review"]`) });

/** The "Assigned to me" row for request `id`. */
const assignedRow = (page: Page, id: number) =>
  page.locator('tbody tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });

/** CR-06: the review form's required "deductions" choice, by its label. */
const deductionsChoice = { none: 'No deductions — transfer the full amount', deduct: 'Deduct from this payment' };

/** As the Accounts Manager, on the review page: choose `deductions`, pick `who` and approve & assign. */
async function approveAndAssign(page: Page, id: number, who: Person, deductions: 'none' | 'deduct', note = '') {
  if (!new URL(page.url()).pathname.endsWith(`/requests/${id}/accounts-review`)) {
    await page.goto(`/requests/${id}/accounts-review`);
  }
  await page.getByRole('radio', { name: deductionsChoice[deductions] }).check();
  await page.locator('.picker label.pk', { hasText: who.name }).click();
  const first = who.name.split(' ')[0];
  if (note) await page.getByLabel(`Note to ${first}`).fill(note);
  await page.getByRole('button', { name: `Approve & assign to ${first}` }).click();
  await expect(page).toHaveURL(new RegExp(`/accounts-review\\?assigned=${id}$`));
}

/** The Payment settled → confirm window → saved payment, for whatever the entry screen holds. */
async function confirmPayment(page: Page) {
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  const choice = sheet.locator('input[name="settlement"][value="settled"][type="radio"]');
  if (await choice.count()) await choice.check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page).toHaveURL(/\/payments\/\d+$/);
}

/** The grid's Actual cell for the head named `head` this month. */
async function gridActual(page: Page, head: string) {
  await page.goto(`/grid?month=${thisMonth()}`);
  const row = page.locator('table.grid tr.head').filter({ has: page.locator('.hname', { hasText: head }) });
  await expect(row).toHaveCount(1);
  return row.locator('td').nth(4);
}

/** Waits for the statutory form's middle to be re-drawn after `act`. */
async function redraw(page: Page, act: () => Promise<unknown>) {
  const swapped = page.waitForResponse(r => r.url().includes('/requests/new/statutory-fields'));
  await act();
  await swapped;
  // htmx swaps after the response arrives; one frame lets it settle.
  await page.waitForTimeout(100);
}

/** Types `value` into an input that re-draws the statutory form on change. */
async function fillAndCommit(page: Page, field: Locator, value: string) {
  await redraw(page, async () => {
    await field.fill(value);
    await field.dispatchEvent('change');
  });
}

test.describe.serial('CR-03/05 · Accounts review, deductions and statutory payments', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'One app-wide switch; each test sizes its own pages.');
  });

  // Everything the tests share. Filled in by the first test.
  let runId = '';
  let manager: Person, colleague: Person, requester: Person, am: Person;
  let projectA = '', headA = '', projectB = '', headB = '', vendor = '';
  let invoice = { id: 0, number: '' };

  test.afterAll(async ({ browser }) => {
    // Every other spec expects approvals to go straight to Accounts.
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

  test('admin gives the Accounts Manager role and turns Accounts review on, refused while nobody holds it', async ({
    adminPage,
    runId: id
  }) => {
    test.setTimeout(120_000);
    runId = id;

    // 1. Refused while no active user but an admin can review.
    await setReviewSwitch(adminPage, true);
    await expect(adminPage.getByText('Give someone the Accounts Manager role first.')).toBeVisible();
    await adminPage.goto('/configuration');
    await expect(adminPage.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).not.toBeChecked();
    await expect(adminPage.locator('#accounts-review')).toContainText(
      'It can only be turned on once someone other than an admin holds the Accounts Manager role.'
    );

    // 2. The cast. The Accounts Manager is ticked on the Add user sheet like any role.
    manager = await createUser(adminPage, 'Manju', runId, [/^Manager/]);
    colleague = await createUser(adminPage, 'Lakshmi', runId, [/^Accounts —/]);
    requester = await createUser(adminPage, 'Ravi', runId, [/^Requester/]);
    // The Accounts Manager role alone — no Requester role — must be enough to
    // raise the statutory request later in this walk.
    am = await createUser(adminPage, 'Priya', runId, [/^Accounts Manager/]);

    await adminPage.goto(`/users?q=${encodeURIComponent(am.email)}`);
    await expect(adminPage.locator('body')).toContainText('Accounts Manager');

    // 3. Now it turns on.
    await setReviewSwitch(adminPage, true);
    await expect(adminPage).toHaveURL(/\/configuration$/);
    await expect(adminPage.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).toBeChecked();

    // The world the rest of the run needs: two projects of its own, a TDS vendor.
    projectA = `AM Site ${runId}`;
    headA = `Contractors ${runId}`;
    projectB = `AM HQ ${runId}`;
    headB = `Salaries ${runId}`;
    vendor = `Builder ${runId}`;
    await addProjectAndHead(adminPage, projectA, headA);
    await addProjectAndHead(adminPage, projectB, headB);
    await addTdsVendor(adminPage, vendor);
  });

  test('manager approval goes to Accounts review; the Accounts Manager deducts TDS and assigns', async ({ browser }) => {
    test.setTimeout(120_000);
    const req = await signIn(browser, requester);
    const mgr = await signIn(browser, manager);
    const amPage = await signIn(browser, am);
    const errors = [req, mgr, amPage].map(capturePageErrors);

    invoice = await raiseInvoice(req, {
      title: `Slab ${runId}`, project: projectA, head: headA, vendor, amount: '100000', approverName: manager.name
    });
    await approveOnSheet(mgr, invoice.id, '100000');

    // The request now waits on the Accounts Manager.
    await req.goto(`/requests/${invoice.id}`);
    await expect(req.locator('.rh-status')).toContainText('Accounts review');

    // The nav item, the list, the row.
    await amPage.goto('/');
    await amPage.getByRole('link', { name: /Accounts review/ }).first().click();
    await expect(amPage).toHaveURL(/\/accounts-review$/);
    await expect(amPage.locator('h1')).toHaveText('Accounts review');
    const row = reviewRow(amPage, invoice.id);
    await expect(row).toContainText(vendor);
    await expect(row).toContainText(`${projectA} / ${headA}`);
    await expect(row).toContainText('₹1,00,000.00');
    await expect(row).toContainText(manager.name);
    await row.getByRole('link', { name: 'Review' }).click();
    await expect(amPage).toHaveURL(new RegExp(`/requests/${invoice.id}/accounts-review$`));

    // The TDS line is suggested from the vendor master.
    const line = amPage.locator('#ded-rows .ded-row');
    await expect(line).toHaveCount(1);
    await expect(line.getByLabel('Kind')).toHaveValue('tds');
    await expect(line.getByLabel('Section')).toHaveValue('194C');
    await expect(line.getByLabel('Rate')).toHaveValue('2');
    await expect(line.getByLabel('Amount')).toHaveValue(/^2,?000$/);
    await expect(amPage.locator('.ded-hint')).toContainText('Suggested from the vendor master: 194C at 2% of ₹1,00,000.00');
    const net = amPage.locator('[data-net-block]');
    await expect(net).toContainText('Approved (gross)');
    await expect(net).toContainText('TDS 194C at 2%');
    await expect(net).toContainText('− ₹2,000.00');
    await expect(amPage.locator('[data-net]')).toHaveText('₹98,000.00');
    await expect(amPage.getByText('The request completes at ₹1,00,000.00. The budget counts ₹1,00,000.00.')).toBeVisible();

    // A colleague is picked; the button and the note follow.
    await approveAndAssign(amPage, invoice.id, colleague, 'deduct', `Transfer before Friday ${runId}`);
    await expect(amPage.locator('body')).toContainText(`${invoice.number} is approved for payment and assigned to ${colleague.name}.`);
    await expect(reviewRow(amPage, invoice.id)).toHaveCount(0);

    await req.goto(`/requests/${invoice.id}`);
    await expect(req.locator('.rh-status')).not.toContainText('Accounts review');
    const approved = thread(req).filter({ hasText: 'approved it for payment' });
    await expect(approved).toContainText(`${am.name} approved it for payment with TDS ₹2,000.00 (194C) and assigned it to ${colleague.name}`);

    for (const e of errors) expect(e).toEqual([]);
    for (const p of [req, mgr, amPage]) await p.context().close();
  });

  test('the colleague transfers the net; the request completes at the gross and the grid counts the gross', async ({
    browser,
    adminPage
  }) => {
    test.setTimeout(120_000);
    const col = await signIn(browser, colleague);
    const errors = capturePageErrors(col);

    // The queue opens on Assigned to me.
    await col.goto('/accounts-queue');
    await expect(col.getByRole('link', { name: /Assigned to me/ })).toHaveAttribute('aria-current', 'page');
    const row = assignedRow(col, invoice.id);
    await expect(row).toContainText('₹98,000.00');
    await expect(row).toContainText(`“Transfer before Friday ${runId}”`);
    await expect(row).toContainText(am.name);
    await expect(row).toContainText('TDS ₹2,000.00');
    await row.getByRole('link', { name: 'Record payment' }).click();
    await expect(col).toHaveURL(new RegExp(`/payments/new\\?request=${invoice.id}$`));

    // The deductions are read-only for the colleague.
    await expect(col.locator('.reserve-bar')).toContainText(`Assigned to you by ${am.name}`);
    await expect(col.getByLabel('Net to transfer')).toHaveValue('₹98,000.00');
    await expect(col.getByLabel('Net to transfer')).toHaveAttribute('readonly', '');
    await expect(col.locator('input[name="ded_amount"]')).toHaveCount(0);

    await col.getByLabel('Amount sent to the bank').fill('98000');
    await col.getByLabel('Paid on').fill(today());
    await col.getByLabel('Payment mode').selectOption('neft');
    await col.getByLabel('Transaction / UTR reference').fill(`UTR-AM-${runId}`);
    await expect(col.locator('#diff-text')).toHaveText('Matches the net to transfer');
    await col.getByRole('button', { name: /Payment settled/ }).click();
    const sheet = col.locator('.overlay .sheet');
    await expect(sheet).toContainText('Completed at ₹1,00,000.00');
    await expect(sheet).toContainText('Nothing is short, so no reason is needed.');
    await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
    await expect(col).toHaveURL(/\/payments\/\d+$/);

    // The request: completed at ₹1,00,000, with its deductions block and history.
    await col.goto(`/requests/${invoice.id}`);
    await expect(col.locator('.rh-status')).toContainText('Completed');
    const block = col.locator('#deductions-outcome');
    await expect(block).toContainText('Payment outcome');
    await expect(block).toContainText('Settled in full');
    await expect(block).toContainText('Approved (gross)');
    await expect(block).toContainText('TDS 194C at 2%');
    await expect(block).toContainText(`set by ${am.name}`);
    await expect(block.locator('.cmp-row', { hasText: 'Sent to the bank' })).toContainText('₹98,000.00');
    await expect(block.locator('.cmp-row.match')).toContainText('₹1,00,000.00');
    await expect(block).toContainText(`Counts as ₹1,00,000.00 on ${projectA} / ${headA}`);
    await expect(thread(col).filter({ hasText: `${am.name} approved it for payment` })).toHaveCount(1);
    await expect(thread(col).filter({ hasText: `${colleague.name} recorded ₹98,000.00 paid to the bank and completed it at ₹1,00,000.00 (₹98,000.00 bank + ₹2,000.00 TDS)` })).toHaveCount(1);

    // The variance grid: the head carries the gross, not the bank amount.
    await expect(await gridActual(adminPage, headA)).toHaveText('₹1,00,000.00');

    expect(errors).toEqual([]);
    await col.context().close();
  });

  test('send back needs a comment and returns it to the manager; a release returns it to Accounts review', async ({
    browser
  }) => {
    test.setTimeout(150_000);
    const req = await signIn(browser, requester);
    const mgr = await signIn(browser, manager);
    const amPage = await signIn(browser, am);
    const col = await signIn(browser, colleague);
    const errors = [req, mgr, amPage, col].map(capturePageErrors);

    const r = await raiseInvoice(req, {
      title: `Plaster ${runId}`, project: projectA, head: headA, vendor, amount: '50000', approverName: manager.name
    });
    await approveOnSheet(mgr, r.id, '50000');

    // Send back: the comment is required.
    await amPage.goto(`/requests/${r.id}/accounts-review`);
    await amPage.getByRole('button', { name: 'Send back' }).click();
    const sheet = amPage.locator('#send-back-sheet');
    await expect(sheet).toBeVisible();
    await expect(sheet).toContainText(`Send back to ${manager.name}?`);
    const comment = sheet.getByLabel('What needs fixing');
    await expect(comment).toHaveAttribute('required', '');
    await sheet.getByRole('button', { name: 'Send back' }).click();
    // The browser will not post an empty comment: still on the review page, sheet open.
    await expect(amPage).toHaveURL(new RegExp(`/requests/${r.id}/accounts-review$`));
    await expect(sheet).toBeVisible();
    expect(await comment.evaluate(el => (el as HTMLTextAreaElement).validity.valueMissing)).toBe(true);

    const why = `Invoice copy has no GSTIN on it ${runId}`;
    await comment.fill(why);
    await sheet.getByRole('button', { name: 'Send back' }).click();
    await expect(amPage).toHaveURL(new RegExp(`/accounts-review\\?sent_back=${r.id}$`));
    await expect(amPage.locator('body')).toContainText(`${r.number} went back to ${manager.name} for approval.`);

    await mgr.goto(`/requests/${r.id}`);
    await expect(mgr.locator('.rh-status')).toContainText('Awaiting approval');
    await expect(thread(mgr).filter({ hasText: `${am.name} sent it back to ${manager.name}: ${why}` })).toHaveCount(1);

    // The manager approves again; the Accounts Manager assigns; the colleague releases.
    await approveOnSheet(mgr, r.id, '50000');
    await amPage.goto('/accounts-review');
    await expect(reviewRow(amPage, r.id)).toHaveCount(1);
    await approveAndAssign(amPage, r.id, colleague, 'deduct');

    await col.goto('/accounts-queue?tab=mine');
    await assignedRow(col, r.id).getByRole('link', { name: 'Record payment' }).click();
    await expect(col.getByLabel('Net to transfer')).toHaveValue('₹49,000.00');
    await col.getByRole('link', { name: 'Release back to review' }).click();
    await expect(col).toHaveURL(new RegExp(`/requests/${r.id}/reservation$`));
    const reason = `The vendor asked for a different TDS rate ${runId}`;
    await col.getByLabel('Reason').fill(reason);
    await col.getByRole('checkbox', { name: /I confirm no payment has been initiated/ }).check();
    await col.getByRole('button', { name: 'Release reservation' }).click();

    await req.goto(`/requests/${r.id}`);
    await expect(req.locator('.rh-status')).toContainText('Accounts review');
    await expect(thread(req).filter({ hasText: `${colleague.name} released it back to Accounts review: ${reason}` })).toHaveCount(1);
    await amPage.goto('/accounts-review');
    await expect(reviewRow(amPage, r.id)).toHaveCount(1);
    // The deductions are kept as a draft for the next review.
    await amPage.goto(`/requests/${r.id}/accounts-review`);
    await expect(amPage.locator('#ded-rows .ded-row').getByLabel('Amount')).toHaveValue(/^1,?000$/);

    for (const e of errors) expect(e).toEqual([]);
    for (const p of [req, mgr, amPage, col]) await p.context().close();
  });

  test('statutory payments: EPF split across two projects charges each head; TDS stays outside the grid and shows in the comparison', async ({
    browser,
    adminPage
  }) => {
    test.setTimeout(180_000);
    const amPage = await signIn(browser, am);
    const mgr = await signIn(browser, manager);
    const col = await signIn(browser, colleague);
    const errors = [amPage, mgr, col].map(capturePageErrors);

    // The card, then the form.
    await amPage.goto('/requests/new');
    await amPage.getByRole('link', { name: /Statutory payment/ }).click();
    await expect(amPage).toHaveURL(/\/requests\/new\?type=statutory$/);
    await expect(amPage.locator('h1')).toHaveText('Statutory payment');

    await redraw(amPage, () => amPage.getByLabel('Category').selectOption('epf'));
    await expect(amPage.getByLabel('Paid to (authority)')).toHaveValue('EPFO');
    await amPage.getByLabel('Period').fill(thisMonth());
    await amPage.getByLabel('Due by').fill(today());
    await fillAndCommit(amPage, amPage.locator('#amount'), '30000');

    // Line 1: project A, ₹18,000. Line 2: project B, ₹10,000 — ₹2,000 short.
    await redraw(amPage, () => amPage.getByLabel('Project, line 1').selectOption({ label: projectA }));
    await amPage.getByLabel('Head, line 1').selectOption({ label: headA });
    await fillAndCommit(amPage, amPage.getByLabel('Amount, line 1'), '18000');
    await redraw(amPage, () => amPage.getByRole('button', { name: '＋ Add project' }).click());
    await redraw(amPage, () => amPage.getByLabel('Project, line 2').selectOption({ label: projectB }));
    await amPage.getByLabel('Head, line 2').selectOption({ label: headB });
    await fillAndCommit(amPage, amPage.getByLabel('Amount, line 2'), '10000');
    await expect(amPage.locator('.split-total')).toContainText('Lines total ₹28,000.00 of ₹30,000.00');
    await expect(amPage.locator('.split-total')).toContainText('₹2,000.00 not split yet');

    await amPage.getByLabel('Purpose').fill(`EPF for ${thisMonth()} ${runId}`);
    await amPage.getByLabel('Approver').selectOption({ label: manager.name });
    await amPage.getByRole('button', { name: 'Submit for approval' }).click();

    // Refused: the lines do not add up.
    await expect(amPage.locator('.banner.bad')).toContainText('The project lines add up to ₹28,000.00');
    await expect(amPage.locator('.banner.bad')).toContainText('They must equal the amount, ₹30,000.00. Add ₹2,000.00 to a line, or add another project.');

    // The refusal is answered 400, which Chrome logs as a failed resource. That
    // one is expected; anything else is not.
    errors[0].splice(0, errors[0].length, ...errors[0].filter(e => !e.includes('status of 400')));

    // Fixed. (Like the switch refusal, this expects a fresh database: a second
    // EPF request for the same month would meet the duplicate warning.)
    await fillAndCommit(amPage, amPage.getByLabel('Amount, line 2'), '12000');
    await expect(amPage.locator('.split-total')).toContainText('Fully split');
    await amPage.getByRole('button', { name: 'Submit for approval' }).click();
    await expect(amPage).toHaveURL(/\/requests\/\d+\/submitted$/);
    const epfId = Number(new URL(amPage.url()).pathname.split('/')[2]);

    // Management approves; the Accounts Manager assigns; the colleague pays.
    await approveOnSheet(mgr, epfId, '30000');
    await amPage.goto('/accounts-review');
    await expect(reviewRow(amPage, epfId)).toContainText('Statutory · EPF');
    await approveAndAssign(amPage, epfId, colleague, 'none');
    await col.goto('/accounts-queue?tab=mine');
    await expect(assignedRow(col, epfId)).toContainText('₹30,000.00');
    await assignedRow(col, epfId).getByRole('link', { name: 'Record payment' }).click();
    await col.getByLabel('Amount actually paid').fill('30000');
    await col.getByLabel('Paid on').fill(today());
    await col.getByLabel('Payment mode').selectOption('neft');
    await col.getByLabel('Transaction / UTR reference').fill(`EPF-${runId}`);
    await confirmPayment(col);
    await col.goto(`/requests/${epfId}`);
    await expect(col.locator('.rh-status')).toContainText('Completed');

    // Each project's head is charged its share.
    await expect(await gridActual(adminPage, headA)).toHaveText('₹1,18,000.00');
    await expect(await gridActual(adminPage, headB)).toHaveText('₹12,000.00');
    const totalActual = async () => {
      await adminPage.goto(`/grid?month=${thisMonth()}`);
      return (await adminPage.locator('table.grid tfoot tr.total td').nth(3).innerText()).trim();
    };
    const totalBefore = await totalActual();

    // TDS: outside the budget, no project lines.
    await amPage.goto('/requests/new?type=statutory');
    await redraw(amPage, () => amPage.getByLabel('Category').selectOption('tds'));
    await expect(amPage.locator('.lockline')).toContainText('Outside the budget');
    await expect(amPage.getByLabel('Project, line 1')).toHaveCount(0);
    await amPage.getByLabel('Period').fill(thisMonth());
    await amPage.getByLabel('Due by').fill(today());
    await amPage.locator('#amount').fill('1500');
    await amPage.getByLabel('Purpose').fill(`TDS for ${thisMonth()} ${runId}`);
    await amPage.getByLabel('Approver').selectOption({ label: manager.name });
    await amPage.getByRole('button', { name: 'Submit for approval' }).click();
    await expect(amPage).toHaveURL(/\/requests\/\d+\/submitted$/);
    const tdsId = Number(new URL(amPage.url()).pathname.split('/')[2]);

    await approveOnSheet(mgr, tdsId, '1500');
    await amPage.goto('/accounts-review');
    await expect(reviewRow(amPage, tdsId)).toContainText('Outside the budget');
    await approveAndAssign(amPage, tdsId, colleague, 'none');
    await col.goto('/accounts-queue?tab=mine');
    await assignedRow(col, tdsId).getByRole('link', { name: 'Record payment' }).click();
    await col.getByLabel('Amount actually paid').fill('1500');
    await col.getByLabel('Paid on').fill(today());
    await col.getByLabel('Payment mode').selectOption('neft');
    await col.getByLabel('Transaction / UTR reference').fill(`TDS-${runId}`);
    await confirmPayment(col);

    // The grid did not move.
    expect(await totalActual()).toBe(totalBefore);
    await expect(await gridActual(adminPage, headA)).toHaveText('₹1,18,000.00');

    // Reports → Statutory → TDS/TCS comparison: ₹2,000 deducted, ₹1,500 paid.
    await adminPage.goto('/reports/monthly');
    await adminPage.getByRole('link', { name: 'Statutory', exact: true }).click();
    await expect(adminPage).toHaveURL(/\/reports\/statutory/);
    // The register lists both, the EPF one with its projects.
    const epfLine = adminPage.locator('table.st-register tbody tr').filter({ has: adminPage.locator(`a[href="/requests/${epfId}"]`) });
    await expect(epfLine.locator('td[data-label="Projects"]')).toHaveText('2 projects');
    await expect(epfLine.locator('td[data-label="Status"]')).toHaveText('Paid on time');
    await expect(epfLine.locator('td[data-label="Amount"]')).toHaveText('₹30,000.00');
    const tdsLine = adminPage.locator('table.st-register tbody tr').filter({ has: adminPage.locator(`a[href="/requests/${tdsId}"]`) });
    await expect(tdsLine).toContainText('Outside budget');
    await expect(tdsLine.locator('td[data-label="Amount"]')).toHaveText('₹1,500.00');
    await adminPage.getByRole('link', { name: 'TDS/TCS comparison' }).click();
    await expect(adminPage).toHaveURL(/view=comparison/);
    const tdsRow = adminPage.locator('table.st-cmp > tbody > tr').filter({ has: adminPage.locator('td[data-label="Period"]', { hasText: 'TDS' }) }).first();
    await expect(tdsRow.locator('td[data-label="Deducted"]')).toHaveText('₹2,000.00');
    await expect(tdsRow.locator('td[data-label="Paid"]')).toHaveText('₹1,500.00');
    await expect(tdsRow.locator('td[data-label="Difference"]')).toContainText('₹500.00');

    for (const e of errors) expect(e).toEqual([]);
    for (const p of [amPage, mgr, col]) await p.context().close();
  });

  test('a plain requester has no Statutory payment card, and the statutory form is refused', async ({ browser }) => {
    const req = await signIn(browser, requester);
    await req.goto('/requests/new');
    await expect(req.getByRole('link', { name: /Vendor invoice/ }).first()).toBeVisible();
    await expect(req.locator('a[href="/requests/new?type=statutory"]')).toHaveCount(0);
    const refused = await req.goto('/requests/new?type=statutory');
    expect(refused?.status()).toBe(403);
    await expect(req.locator('body')).toContainText('Only an Accounts Manager or an administrator can raise a statutory payment.');
    await req.context().close();
  });

  test('at 390px the review list, review page, Assigned to me, statutory form and report do not scroll sideways', async ({
    browser
  }) => {
    test.setTimeout(120_000);
    fs.mkdirSync(SHOTS, { recursive: true });
    const req = await signIn(browser, requester);
    const mgr = await signIn(browser, manager);
    const amPage = await signIn(browser, am, PHONE);
    const col = await signIn(browser, colleague, PHONE);

    const r = await raiseInvoice(req, {
      title: `Phone ${runId}`, project: projectA, head: headA, vendor, amount: '20000', approverName: manager.name
    });
    await approveOnSheet(mgr, r.id, '20000');

    const check = async (page: Page, name: string) => {
      expect(await overflow(page), `${name}: horizontal overflow in px`).toBeLessThanOrEqual(0);
      await page.screenshot({ path: path.join(SHOTS, `${name}-390.png`), fullPage: true });
    };

    await amPage.goto('/accounts-review');
    await expect(reviewRow(amPage, r.id)).toHaveCount(1);
    await check(amPage, 'review-list');
    await amPage.goto(`/requests/${r.id}/accounts-review`);
    await expect(amPage.locator('[data-net]')).toHaveText('₹19,600.00');
    await check(amPage, 'review-page');
    await approveAndAssign(amPage, r.id, colleague, 'deduct', 'Phone check');

    await col.goto('/accounts-queue?tab=mine');
    await expect(assignedRow(col, r.id)).toContainText('₹19,600.00');
    await check(col, 'assigned-to-me');

    await amPage.goto('/requests/new?type=statutory');
    await redraw(amPage, () => amPage.getByLabel('Category').selectOption('epf'));
    await redraw(amPage, () => amPage.getByRole('button', { name: '＋ Add project' }).click());
    await check(amPage, 'statutory-form');

    await amPage.goto(`/reports/statutory?from=${thisMonth()}&to=${thisMonth()}`);
    await check(amPage, 'statutory-register');
    await amPage.goto(`/reports/statutory?view=comparison&from=${thisMonth()}&to=${thisMonth()}`);
    await check(amPage, 'statutory-comparison');

    for (const p of [req, mgr, amPage, col]) await p.context().close();
  });
});
