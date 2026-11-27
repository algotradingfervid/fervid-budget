import fs from 'node:fs';
import path from 'node:path';
import type { Browser, Page } from '@playwright/test';
import { test, expect, capturePageErrors, createUser, login, thisMonth, today } from './fixtures';

/**
 * CR-01 · Paid on verbal approval, driven from the frontend by the three
 * people the in-house process involves:
 *
 *   the employee raises a request, then marks it urgent and records that the
 *   approver gave a verbal OK;
 *   Accounts pays it from the "Urgent · verbal approval" tab;
 *   the approver, back at their desk, records the approval in the app.
 *
 * Every step goes through the real screens. The only direct HTTP calls are the
 * 403 probes, which prove the routes are closed and not merely unlinked.
 *
 * Each test builds its own three people (the e2e server reuses its database
 * between local runs), so the tests do not depend on one another.
 */

const SHOTS = 'output/playwright/cr01';
const PHONE = { width: 390, height: 844 };

type Person = { email: string; name: string; password: string };
type Cast = { employee: Person; approver: Person; accountant: Person };

/** The employee, approver and accountant of one test, made by the admin. */
async function cast(adminPage: Page, runId: string): Promise<Cast> {
  return {
    employee: await createUser(adminPage, 'employee', runId, [/^Requester/]),
    approver: await createUser(adminPage, 'approver', runId, [/^Manager/]),
    accountant: await createUser(adminPage, 'accounts', runId, [/^Accounts —/])
  };
}

/** A signed-in page for `who`, in a browser context of its own. */
async function signIn(browser: Browser, who: Person, viewport = { width: 1280, height: 900 }) {
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  await login(page, who.email, who.password);
  return page;
}

/** Raises a normal (not urgent) reimbursement routed to `approverName`; returns its id and number. */
async function raiseRequest(page: Page, title: string, approverName: string, amount = '12500') {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill(amount);
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill('Generator repair at the site office.');
  await page.getByLabel('Approver').selectOption({ label: approverName });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(page.url()).pathname.split('/')[2]);
  const number = (await page.locator('.rh-no').first().innerText()).trim();
  return { id, number };
}

/**
 * As the requester: opens request `id`, opens the Mark as urgent window and
 * saves it, with or without a verbal approval.
 */
async function markUrgent(page: Page, id: number, opts: { reason: string; verbal?: { how: string; note: string } }) {
  await page.goto(`/requests/${id}`);
  await page.getByRole('link', { name: 'Mark as urgent' }).click();
  const sheet = page.locator('#mark-urgent-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByLabel(/Why is it urgent/).fill(opts.reason);
  // The verbal fields stay hidden until the box is ticked.
  await expect(sheet.getByLabel('How')).toBeHidden();
  if (opts.verbal) {
    await sheet.getByRole('checkbox', { name: /is unavailable and approved this verbally/ }).check();
    await expect(sheet.getByLabel('How')).toBeVisible();
    await sheet.getByLabel('How').selectOption(opts.verbal.how);
    await expect(sheet.getByLabel('Date')).toHaveValue(today()); // defaults to today
    await sheet.getByLabel(/^Note/).fill(opts.verbal.note);
  }
  await sheet.getByRole('button', { name: 'Mark as urgent' }).click();
  await expect(page).toHaveURL(new RegExp(`/requests/${id}$`));
}

/** The request's history entries (newest last or first — callers filter by text). */
const thread = (page: Page) => page.locator('ol.thread > li');

/** Waits until `page`'s notification centre lists something about `number`. */
async function expectNotified(page: Page, number: string, text: RegExp) {
  await expect(async () => {
    await page.goto('/notifications');
    await expect(page.locator('.notif', { hasText: number }).filter({ hasText: text })).not.toHaveCount(0);
  }).toPass({ timeout: 10_000 });
}

/** The hidden CSRF token of the page currently open. */
const csrf = (page: Page) => page.locator('input[name="csrf"]').first().inputValue();

/** Accounts: from the queue's verbal tab to the payment entry, through the confirm window. */
async function payOnVerbalApproval(page: Page, id: number) {
  await page.goto('/accounts-queue?tab=verbal');
  const card = page.locator('.req-card').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
  await card.getByRole('link', { name: 'Pay on verbal approval' }).click();
  await expect(page).toHaveURL(new RegExp(`/requests/${id}/pay-verbal$`));
  const sheet = page.locator('#pay-verbal-sheet');
  await sheet.getByRole('checkbox', { name: /I've checked this verbal approval/ }).check();
  await sheet.getByRole('button', { name: 'Pay on verbal approval' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
}

test.describe('CR-01 · paid on verbal approval', () => {
  // Each test drives its own phone and desktop pages, so one project is enough.
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'Each test sizes its own pages.');
  });

  test('employee marks urgent with a verbal approval, Accounts pays, the approver records it', async ({ adminPage, runId, browser }) => {
    test.setTimeout(120_000);
    const people = await cast(adminPage, runId);
    const employee = await signIn(browser, people.employee);
    const accounts = await signIn(browser, people.accountant);
    const approver = await signIn(browser, people.approver);
    const errors = [employee, accounts, approver].map(capturePageErrors);

    // 1. A normal request.
    const req = await raiseRequest(employee, `Generator ${runId}`, people.approver.name);
    await employee.goto(`/requests/${req.id}`);
    await expect(employee.locator('.rh-status .pill.urgent')).toHaveCount(0);

    // 2. Marked urgent, with the approver's verbal OK by phone today.
    await markUrgent(employee, req.id, {
      reason: 'Generator down at the site',
      verbal: { how: 'phone', note: `Go ahead, ${runId}` }
    });
    await expect(employee.locator('.rh-status .pill.urgent')).toBeVisible();
    const marked = thread(employee).filter({ hasText: /marked .* urgent \(was normal\)/ });
    await expect(marked).toHaveCount(1);
    await expect(marked).toContainText('Generator down at the site');
    await expect(marked).toContainText(`Verbal approval from ${people.approver.name} by phone`);
    await expect(marked.locator('.tl-dot')).toHaveText('!');
    // The window now offers to correct the verbal approval rather than mark it again.
    await expect(employee.getByRole('link', { name: 'Record verbal approval' })).toBeVisible();

    // The approver and Accounts are both told.
    await expectNotified(approver, req.number, /verbal approval/i);
    await expectNotified(accounts, req.number, /verbal approval/i);

    // 3. Accounts: the tab, the card, the confirm window, the payment entry.
    await accounts.goto('/accounts-queue');
    const tab = accounts.getByRole('link', { name: /Urgent · verbal approval/ });
    await expect(tab).toBeVisible();
    await tab.click();
    await expect(accounts).toHaveURL(/tab=verbal/);
    const card = accounts.locator('.req-card').filter({ has: accounts.locator(`a[href="/requests/${req.id}"]`) });
    await expect(card).toContainText(`Verbal approval from ${people.approver.name} by phone`);
    await expect(card).toContainText(`recorded by ${people.employee.name}`);

    await card.getByRole('link', { name: 'Pay on verbal approval' }).click();
    const confirm = accounts.locator('#pay-verbal-sheet');
    await expect(confirm).toContainText(`${people.approver.name} hasn't approved this in the app yet`);
    // The tick is required: without it the browser will not post the form.
    const tick = confirm.getByRole('checkbox', { name: /I've checked this verbal approval/ });
    await expect(tick).toHaveAttribute('required', '');
    await tick.check();
    await confirm.getByRole('button', { name: 'Pay on verbal approval' }).click();
    await expect(accounts).toHaveURL(new RegExp(`/payments/new\\?request=${req.id}$`));
    await expect(accounts.locator('.banner.warn', { hasText: "hasn't recorded their approval in the app yet" })).toContainText(
      `${people.approver.name} hasn't recorded their approval in the app yet`
    );

    await accounts.getByLabel('Amount actually paid').fill('12500');
    await accounts.getByLabel('Paid on').fill(today());
    await accounts.getByLabel('Payment mode').selectOption('neft');
    await accounts.getByLabel('Transaction / UTR reference').fill(`UTR-V-${runId}`);
    await accounts.getByRole('button', { name: /Payment settled/ }).click();
    const settle = accounts.locator('.overlay .sheet');
    await expect(settle).toBeVisible();
    await settle.locator('input[name="settlement"][value="settled"]').check();
    await settle.getByRole('button', { name: 'Confirm and save payment' }).click();
    await expect(accounts).toHaveURL(/\/payments\/\d+$/);
    const paymentPath = new URL(accounts.url()).pathname;

    // 4. The request says what happened.
    await employee.goto(`/requests/${req.id}`);
    await expect(employee.locator('.rh-status')).toContainText('Paid · approval to be recorded');
    await expect(employee.locator('.rh-status')).toContainText('Paid on verbal approval');
    await expect(thread(employee).filter({ hasText: /verbal approval/ }).locator('.tl-dot', { hasText: '◷' })).toHaveCount(1);

    // 5. The approver: Approvals lists it, the page offers only Record approval.
    await approver.goto('/approvals');
    const approvalCard = approver.locator('.req-card').filter({ has: approver.locator(`a[href="/requests/${req.id}"]`) });
    await expect(approvalCard).toContainText('on your verbal approval');
    await approvalCard.getByRole('link', { name: 'Record approval' }).click();
    await expect(approver).toHaveURL(new RegExp(`/requests/${req.id}$`));
    await expect(approver.locator('.banner.warn')).toContainText('on your verbal approval');
    // Record approval joins the approver's normal bar; nothing to decide is offered.
    const bar = approver.locator('.action-bar');
    await expect(bar.getByRole('button', { name: 'Record approval' })).toBeVisible();
    await expect(approver.getByRole('button', { name: /^Approve / })).toHaveCount(0);
    await expect(approver.getByRole('button', { name: 'Return for correction' })).toHaveCount(0);

    await bar.getByRole('button', { name: 'Record approval' }).click();
    const record = approver.locator('#record-approval-sheet');
    await expect(record).toBeVisible();
    await record.getByRole('button', { name: 'Record approval' }).click();
    await expect(approver).toHaveURL(new RegExp(`/requests/${req.id}$`));

    const recorded = thread(approver).filter({ hasText: /recorded their approval/ });
    await expect(recorded).toHaveCount(1);
    await expect(recorded).toContainText('Recorded on the day of payment');
    await expect(recorded).toContainText('verbal approval given');
    await expect(recorded.locator('.tl-dot')).toHaveText('✓');
    await expect(approver.locator('.rh-status')).toContainText('Completed');
    await expect(approver.locator('.rh-status')).toContainText('Paid on verbal approval');
    await expect(approver.locator('.rh-status')).not.toContainText('approval to be recorded');
    await expect(approver.getByRole('button', { name: 'Record approval' })).toHaveCount(0);

    // 6. Ledger filter, payment detail, CSV.
    await accounts.goto(`/payments?month=${thisMonth()}&show=verbal`);
    await expect(accounts.getByLabel('Show')).toHaveValue('verbal');
    const ledgerRow = accounts.locator('tbody tr').filter({ has: accounts.locator(`a[href="${paymentPath}"]`) });
    await expect(ledgerRow).toHaveCount(1);
    await expect(ledgerRow).toContainText(/verbal approval/i);
    // The filter excludes ordinary payments: every row it shows is a verbal one.
    const rows = accounts.locator('tbody tr');
    for (let i = 0; i < (await rows.count()); i++) await expect(rows.nth(i)).toContainText(/verbal approval/i);

    await accounts.goto(paymentPath);
    await expect(accounts.locator('.card-head .pill', { hasText: 'Paid on verbal approval' })).toBeVisible();
    const dl = accounts.locator('dl');
    await expect(dl.locator('div', { has: accounts.locator('dt', { hasText: /^Verbal approval$/ }) })).toContainText(
      `${people.approver.name} · Phone call`
    );
    await expect(dl.locator('div', { has: accounts.locator('dt', { hasText: /^Verbal approval recorded by$/ }) })).toContainText(
      `${people.employee.name} · checked by ${people.accountant.name}`
    );
    await expect(dl.locator('div', { has: accounts.locator('dt', { hasText: /^Approval recorded$/ }) })).toContainText('the same day');

    // A completed request is on the Closed and All tabs, not the default Open one.
    await accounts.goto(`/requests?bucket=all&q=${encodeURIComponent(runId)}`);
    const exported = accounts.waitForEvent('download');
    await accounts.getByRole('link', { name: /Export CSV/ }).first().click();
    const csvPath = await (await exported).path();
    const lines = fs.readFileSync(csvPath, 'utf8').trim().split(/\r?\n/);
    const header = lines[0].split(',');
    for (const column of ['Paid on verbal approval', 'Verbal approver', 'How', 'Verbal approval date', 'Recorded by', 'Checked by', 'Approval recorded', 'Gap (days)', 'Verbal note']) {
      expect(header, `CSV column ${column}`).toContain(column);
    }
    const line = lines.find(l => l.startsWith(req.number));
    expect(line, `CSV row for ${req.number} in:\n${lines.join("\n")}`).toBeTruthy();
    for (const value of [people.approver.name, 'Phone call', today(), people.employee.name, people.accountant.name, `Go ahead, ${runId}`]) {
      expect(line).toContain(value);
    }

    for (const e of errors) expect(e).toEqual([]);
    for (const p of [employee, accounts, approver]) await p.context().close();
  });

  test('without payment:pay_verbal there is no tab, and every verbal route answers 403', async ({ adminPage, runId, browser }) => {
    const people = await cast(adminPage, runId);
    const employee = await signIn(browser, people.employee);
    const approver = await signIn(browser, people.approver);
    const req = await raiseRequest(employee, `Forbidden ${runId}`, people.approver.name);
    await markUrgent(employee, req.id, { reason: 'Supplier will not wait', verbal: { how: 'in_person', note: '' } });

    for (const page of [employee, approver]) {
      // The queue link, wherever it is on screen, never offers the tab.
      await page.goto('/');
      await expect(page.locator('a[href="/accounts-queue?tab=verbal"]')).toHaveCount(0);
      expect((await page.goto('/accounts-queue?tab=verbal'))?.status()).toBe(403);
      expect((await page.goto(`/requests/${req.id}/pay-verbal`))?.status()).toBe(403);
      await page.goto(`/requests/${req.id}`);
      const token = await csrf(page);
      const post = await page.request.post(`/requests/${req.id}/pay-verbal`, { form: { csrf: token, checked: 'on' } });
      expect(post.status()).toBe(403);
    }

    // Nothing moved: the request is still pending and was never paid.
    await employee.goto(`/requests/${req.id}`);
    await expect(employee.locator('.rh-status')).toContainText('Awaiting approval');
    await expect(employee.locator('.rh-status')).not.toContainText('Paid on verbal approval');
    for (const p of [employee, approver]) await p.context().close();
  });

  test('releasing a verbal reservation with no payment sends the request back to Awaiting approval', async ({ adminPage, runId, browser }) => {
    const people = await cast(adminPage, runId);
    const employee = await signIn(browser, people.employee);
    const accounts = await signIn(browser, people.accountant);
    const req = await raiseRequest(employee, `Release ${runId}`, people.approver.name);
    await markUrgent(employee, req.id, { reason: 'Rent due today', verbal: { how: 'message', note: 'OK on WhatsApp' } });

    await payOnVerbalApproval(accounts, req.id);
    await accounts.locator('.rb-actions').getByRole('link', { name: 'Release' }).click();
    await expect(accounts).toHaveURL(new RegExp(`/requests/${req.id}/reservation$`));
    await accounts.getByLabel('Reason').fill('Bank portal is down; leaving it for tomorrow.');
    await accounts.getByRole('checkbox', { name: /I confirm no payment has been initiated/ }).check();
    await accounts.getByRole('button', { name: 'Release reservation' }).click();

    await employee.goto(`/requests/${req.id}`);
    await expect(employee.locator('.rh-status')).toContainText('Awaiting approval');
    await expect(employee.locator('.rh-status .pill.urgent')).toBeVisible();
    await expect(employee.locator('.rh-status')).not.toContainText('Paid on verbal approval');
    // The verbal approval the employee recorded is kept, so it is payable again from the tab.
    await accounts.goto('/accounts-queue?tab=verbal');
    const card = accounts.locator('.req-card').filter({ has: accounts.locator(`a[href="/requests/${req.id}"]`) });
    await expect(card).toContainText(`Verbal approval from ${people.approver.name} by message`);
    await expect(card.getByRole('link', { name: 'Pay on verbal approval' })).toBeVisible();
    for (const p of [employee, accounts]) await p.context().close();
  });

  test('marking urgent without the verbal tick takes only the urgent path', async ({ adminPage, runId, browser }) => {
    const people = await cast(adminPage, runId);
    const employee = await signIn(browser, people.employee);
    const approver = await signIn(browser, people.approver);
    const accounts = await signIn(browser, people.accountant);
    const req = await raiseRequest(employee, `Urgent only ${runId}`, people.approver.name);

    // Saved with the box unticked: the hidden date field is not demanded.
    await markUrgent(employee, req.id, { reason: 'Vendor closes the order tonight' });
    const marked = thread(employee).filter({ hasText: /urgent \(was normal\)/ });
    await expect(marked).toHaveCount(1);
    await expect(marked).not.toContainText('Verbal approval');
    await expect(employee.locator('.rh-status .pill.urgent')).toBeVisible();
    await expect(employee.locator('.rh-status')).toContainText('Awaiting approval');

    // The approver hears it is urgent; Accounts is not told about a verbal approval.
    await expectNotified(approver, req.number, /urgent/i);
    await accounts.goto('/notifications');
    await expect(accounts.locator('.notif', { hasText: req.number })).toHaveCount(0);

    // On the tab it has no verbal approval, and the window asks Accounts for one.
    await accounts.goto('/accounts-queue?tab=verbal');
    const card = accounts.locator('.req-card').filter({ has: accounts.locator(`a[href="/requests/${req.id}"]`) });
    await expect(card).toContainText('No verbal approval recorded yet');
    await card.getByRole('link', { name: 'Pay on verbal approval' }).click();
    await expect(accounts.locator('#pay-verbal-sheet')).toContainText('No verbal approval was recorded');
    await expect(accounts.locator('#pay-verbal-sheet').getByLabel(/^How/)).toBeVisible();

    // The tick is enforced by the server too: a post without it changes nothing.
    const unticked = await accounts.request.post(`/requests/${req.id}/pay-verbal`, {
      form: { csrf: await csrf(accounts), verbal_how: 'phone', verbal_on: today() },
      maxRedirects: 0
    });
    expect(unticked.status()).toBe(400);
    await employee.goto(`/requests/${req.id}`);
    await expect(employee.locator('.rh-status')).toContainText('Awaiting approval');
    for (const p of [employee, approver, accounts]) await p.context().close();
  });

  test('at 390px the Mark as urgent sheet and the pay-verbal window do not scroll sideways', async ({ adminPage, runId, browser }) => {
    fs.mkdirSync(SHOTS, { recursive: true });
    const people = await cast(adminPage, runId);
    const employee = await signIn(browser, people.employee, PHONE);
    const accounts = await signIn(browser, people.accountant, PHONE);
    const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);

    const req = await raiseRequest(employee, `Phone ${runId}`, people.approver.name);
    await employee.goto(`/requests/${req.id}`);
    await employee.getByRole('link', { name: 'Mark as urgent' }).click();
    const sheet = employee.locator('#mark-urgent-sheet');
    await expect(sheet).toBeVisible();
    await sheet.getByLabel(/Why is it urgent/).fill('Generator down');
    await sheet.getByRole('checkbox', { name: /is unavailable and approved this verbally/ }).check();
    await expect(sheet.getByLabel('How')).toBeVisible();
    expect(await overflow(employee), 'Mark as urgent sheet: horizontal overflow in px').toBeLessThanOrEqual(0);
    await employee.screenshot({ path: path.join(SHOTS, 'mark-urgent-390.png') });
    await sheet.getByRole('button', { name: 'Mark as urgent' }).click();
    await expect(employee).toHaveURL(new RegExp(`/requests/${req.id}$`));

    await accounts.goto('/accounts-queue?tab=verbal');
    expect(await overflow(accounts), 'verbal tab: horizontal overflow in px').toBeLessThanOrEqual(0);
    await accounts.screenshot({ path: path.join(SHOTS, 'verbal-tab-390.png'), fullPage: true });
    await accounts.goto(`/requests/${req.id}/pay-verbal`);
    await expect(accounts.locator('#pay-verbal-sheet')).toBeVisible();
    expect(await overflow(accounts), 'pay-verbal window: horizontal overflow in px').toBeLessThanOrEqual(0);
    await accounts.screenshot({ path: path.join(SHOTS, 'pay-verbal-390.png') });
    for (const p of [employee, accounts]) await p.context().close();
  });
});
