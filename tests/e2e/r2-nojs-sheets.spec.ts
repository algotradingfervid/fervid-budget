import type { Browser, Page } from '@playwright/test';
import {
  admin,
  approverFor,
  createApprovedRequest,
  createUser,
  expect,
  login,
  settlePayment,
  test,
  today
} from './fixtures';

/*
 * R2-18 (USR-10): every action that lives in a sheet works with JavaScript off.
 *
 * The data each test needs is set up through the ordinary pages with
 * JavaScript on (adminPage and its helpers). Every action under test is then
 * taken in a browser context of its own with javaScriptEnabled: false, from
 * the button that opens the sheet to the result of submitting it.
 */

type Person = { email: string; name: string; password: string };

const DESKTOP = { width: 1280, height: 900 };

/** A signed-in page for `who` in a context with JavaScript switched off. */
async function r2NojsSignIn(browser: Browser, who: { email: string; password: string }, viewport = DESKTOP) {
  const context = await browser.newContext({ viewport, javaScriptEnabled: false });
  const page = await context.newPage();
  await login(page, who.email, who.password);
  return page;
}

/** A JavaScript-on page for `who`, for set-up steps. */
async function r2NojsSignInWithJs(browser: Browser, who: { email: string; password: string }) {
  const context = await browser.newContext({ viewport: DESKTOP });
  const page = await context.newPage();
  await login(page, who.email, who.password);
  return page;
}

/** A JavaScript-on page for a new Requester, who raises the requests whose
 *  holds and reservations the admin then keeps (ruling R5-1: never the
 *  person who raised it). */
async function r2NojsRaiser(adminPage: Page, browser: Browser, prefix: string, runId: string) {
  return r2NojsSignInWithJs(browser, await createUser(adminPage, prefix, runId, [/^Requester/]));
}

/** Raises a pending reimbursement routed to `approverName`; returns its id. */
async function r2NojsRaise(page: Page, title: string, approverName: string, amount = '1500') {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill(amount);
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill(`No-JS check ${title}.`);
  await page.getByLabel('Approver').selectOption({ label: approverName });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

/** The request's history entries that contain `text`. */
const r2NojsHistory = (page: Page, text: string) => page.locator('ol.thread > li').filter({ hasText: text });

test.describe('R2-18 · sheets without JavaScript', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'Each test sizes its own pages.');
  });

  test('the approver approves, returns and rejects', async ({ adminPage, browser, runId }) => {
    test.setTimeout(120_000);
    const approver = await createUser(adminPage, 'NojsMgr', runId, [/^Manager/]);
    const toApprove = await r2NojsRaise(adminPage, `Approve ${runId}`, approver.name);
    const toReturn = await r2NojsRaise(adminPage, `Return ${runId}`, approver.name);
    const toReject = await r2NojsRaise(adminPage, `Reject ${runId}`, approver.name);
    const page = await r2NojsSignIn(browser, approver);
    try {
      // Opening and cancelling a sheet.
      await page.goto(`/requests/${toApprove}`);
      const approve = page.locator('#approve-sheet');
      await expect(approve).toBeHidden();
      await page.getByRole('button', { name: /^Approve / }).click();
      await expect(approve).toBeVisible();
      await approve.getByRole('button', { name: 'Cancel' }).click();
      await expect(approve).toBeHidden();
      // The ✕ in the head closes it too.
      await page.getByRole('button', { name: /^Approve / }).click();
      await expect(approve).toBeVisible();
      await approve.getByRole('button', { name: 'Close' }).click();
      await expect(approve).toBeHidden();

      // A refused approval comes back open, with what was typed; Cancel closes it.
      await page.getByRole('button', { name: /^Approve / }).click();
      await approve.getByLabel('Amount approved').fill('999999');
      await approve.getByRole('button', { name: 'Approve request' }).click();
      await expect(approve).toBeVisible();
      await expect(approve.locator('#ap-error')).toBeVisible();
      await expect(approve.getByLabel('Amount approved')).toHaveValue('999999');
      await approve.getByRole('link', { name: 'Cancel' }).click();
      await expect(page).toHaveURL(new RegExp(`/requests/${toApprove}$`));
      await expect(approve).toBeHidden();

      await page.getByRole('button', { name: /^Approve / }).click();
      await approve.getByLabel('Amount approved').fill('1500');
      await approve.getByRole('button', { name: 'Approve request' }).click();
      await expect(page).toHaveURL(/\/approvals$/);
      await page.goto(`/requests/${toApprove}`);
      await expect(page.locator('.rh-status')).toContainText('Approved');

      await page.goto(`/requests/${toReturn}`);
      await page.getByRole('button', { name: 'Return for correction' }).click();
      const back = page.locator('#return-sheet');
      await expect(back).toBeVisible();
      await back.getByLabel('What needs correcting').fill(`Add the bill ${runId}`);
      await back.getByRole('button', { name: 'Return request' }).click();
      await page.goto(`/requests/${toReturn}`);
      await expect(r2NojsHistory(page, `Add the bill ${runId}`)).toHaveCount(1);

      await page.goto(`/requests/${toReject}`);
      await page.getByRole('button', { name: 'Reject' }).click();
      const reject = page.locator('#reject-sheet');
      await expect(reject).toBeVisible();
      await reject.getByLabel('Reason for rejection').fill(`Not ours ${runId}`);
      await reject.getByRole('button', { name: 'Reject permanently' }).click();
      await page.goto(`/requests/${toReject}`);
      await expect(page.locator('.rh-status')).toContainText('Rejected');
    } finally {
      await page.context().close();
    }
  });

  test('approval is reassigned, a request put on hold and one cancelled outright', async ({ adminPage, browser, runId }) => {
    test.setTimeout(150_000);
    const first = await createUser(adminPage, 'NojsFirst', runId, [/^Manager/]);
    const second = await createUser(adminPage, 'NojsSecond', runId, [/^Manager/]);
    const pending = await r2NojsRaise(adminPage, `Reassign ${runId}`, first.name);
    const raiser = await r2NojsRaiser(adminPage, browser, 'NojsHoldRaiser', runId);
    const toHold = await createApprovedRequest(adminPage, runId, { amount: '700.00', raiseAs: raiser });
    await raiser.context().close();
    const toCancel = await createApprovedRequest(adminPage, runId, { amount: '800.00' });

    const page = await r2NojsSignIn(browser, admin);
    try {
      await page.goto(`/requests/${pending}`);
      await page.getByRole('button', { name: 'Reassign approval' }).click();
      const reassign = page.locator('#reassign-approver-sheet');
      await expect(reassign).toBeVisible();
      await reassign.getByLabel('Send it to').selectOption({ label: second.name });
      await reassign.getByLabel('Why').fill(`On leave ${runId}`);
      await reassign.getByRole('button', { name: 'Reassign' }).click();
      await page.goto(`/requests/${pending}`);
      await expect(r2NojsHistory(page, `On leave ${runId}`)).toHaveCount(1);

      await page.goto(`/requests/${toHold.id}`);
      await page.getByRole('button', { name: 'Put on hold' }).click();
      const hold = page.locator('#hold-sheet');
      await expect(hold).toBeVisible();
      await hold.getByLabel('What do you need from the requester').fill(`Send the GST number ${runId}`);
      await hold.getByRole('button', { name: 'Put on hold' }).click();
      await page.goto(`/requests/${toHold.id}`);
      await expect(page.getByRole('button', { name: 'Release hold' })).toBeVisible();
    } finally {
      await page.context().close();
    }

    const approver = await r2NojsSignIn(browser, approverFor(runId));
    try {
      await approver.goto(`/requests/${toCancel.id}/cancellation`);
      await approver.getByRole('button', { name: 'Cancel with reason' }).click();
      const outright = approver.locator('#outright-sheet');
      await expect(outright).toBeVisible();
      await outright.getByLabel('Reason').fill(`Order withdrawn ${runId}`);
      await outright.getByRole('button', { name: 'Cancel request' }).click();
      await approver.goto(`/requests/${toCancel.id}`);
      await expect(approver.locator('.rh-status')).toContainText('Cancelled');
    } finally {
      await approver.context().close();
    }
  });

  test('the approver accepts one cancellation and declines another', async ({ adminPage, browser, runId }) => {
    test.setTimeout(150_000);
    const accept = await createApprovedRequest(adminPage, runId, { amount: '610.00' });
    const decline = await createApprovedRequest(adminPage, runId, { amount: '620.00' });
    for (const id of [accept.id, decline.id]) {
      await adminPage.goto(`/requests/${id}/cancel`);
      await adminPage.getByLabel('Reason').fill(`Trip is off ${runId}`);
      await adminPage.getByRole('button', { name: 'Send cancellation request' }).click();
    }

    const page = await r2NojsSignIn(browser, approverFor(runId));
    try {
      await page.goto(`/requests/${accept.id}/cancellation`);
      await page.getByRole('button', { name: 'Cancel the request' }).click();
      const yes = page.locator('#accept-sheet');
      await expect(yes).toBeVisible();
      await yes.getByRole('button', { name: 'Cancel request' }).click();
      await page.goto(`/requests/${accept.id}`);
      await expect(page.locator('.rh-status')).toContainText('Cancelled');

      await page.goto(`/requests/${decline.id}/cancellation`);
      await page.getByRole('button', { name: 'Decline — keep it live' }).click();
      const no = page.locator('#decline-sheet');
      await expect(no).toBeVisible();
      await no.getByLabel('Why it should still be paid').fill(`Still needed ${runId}`);
      await no.getByRole('button', { name: 'Decline and unfreeze' }).click();
      await page.goto(`/requests/${decline.id}`);
      await expect(r2NojsHistory(page, `Still needed ${runId}`)).toHaveCount(1);
    } finally {
      await page.context().close();
    }
  });

  test('the approver accepts a shortfall on one partial payment and raises a concern on another', async ({
    adminPage,
    browser,
    runId
  }) => {
    test.setTimeout(180_000);
    const close = await createApprovedRequest(adminPage, runId, { amount: '900.00' });
    const concern = await createApprovedRequest(adminPage, runId, { amount: '950.00' });
    for (const id of [close.id, concern.id]) {
      await settlePayment(adminPage, id, {
        amount: '500.00',
        paidOn: today(),
        reference: `UTR-NOJS-${id}`,
        settlement: 'partial',
        partialReason: `Short ${runId}`
      });
    }

    const page = await r2NojsSignIn(browser, approverFor(runId));
    try {
      await page.goto(`/requests/${close.id}/partial-review`);
      await page.getByRole('button', { name: 'Accept and close' }).click();
      const sheet = page.locator('#close-sheet');
      await expect(sheet).toBeVisible();
      await sheet.getByRole('button', { name: 'Accept and close' }).click();
      await page.goto(`/requests/${close.id}`);
      await expect(page.locator('.rh-status')).toContainText('Completed — partly paid');

      await page.goto(`/requests/${concern.id}/partial-review`);
      await page.getByRole('button', { name: 'Raise a concern' }).click();
      const raise = page.locator('#concern-sheet');
      await expect(raise).toBeVisible();
      await raise.getByLabel('What is wrong').fill(`Retention not agreed ${runId}`);
      await raise.getByRole('button', { name: 'Raise concern' }).click();
      await expect(page).toHaveURL(new RegExp(`/requests/${concern.id}/partial-review$`));
      await expect(r2NojsHistory(page, `Retention not agreed ${runId}`)).toHaveCount(1);
    } finally {
      await page.context().close();
    }
  });

  test('the requester marks a request urgent and the approver records a verbal approval', async ({
    adminPage,
    browser,
    runId
  }) => {
    test.setTimeout(180_000);
    const employee = await createUser(adminPage, 'NojsEmp', runId, [/^Requester/]);
    const approver = await createUser(adminPage, 'NojsVerbal', runId, [/^Manager/]);
    const accountant = await createUser(adminPage, 'NojsAcc', runId, [/^Accounts —/]);
    const setup = await r2NojsSignInWithJs(browser, employee);
    const id = await r2NojsRaise(setup, `Verbal ${runId}`, approver.name, '1200');
    await setup.context().close();

    // The requester, without JavaScript: the Mark as urgent link serves the
    // window open; Go back closes it, and saving it records the verbal OK.
    const requester = await r2NojsSignIn(browser, employee);
    try {
      await requester.goto(`/requests/${id}`);
      await requester.getByRole('link', { name: 'Mark as urgent' }).click();
      const urgent = requester.locator('#mark-urgent-sheet');
      await expect(urgent).toBeVisible();
      await urgent.getByRole('link', { name: 'Go back' }).click();
      await expect(requester).toHaveURL(new RegExp(`/requests/${id}$`));
      await expect(urgent).toBeHidden();
      await requester.getByRole('link', { name: 'Mark as urgent' }).click();
      await urgent.getByLabel(/Why is it urgent/).fill('Generator down');
      // How and Date show only once the box is ticked, with JavaScript off too.
      await expect(urgent.getByLabel('How')).toBeHidden();
      await urgent.getByRole('checkbox', { name: /approved this verbally/ }).check();
      await expect(urgent.getByLabel('How')).toBeVisible();
      await urgent.getByLabel('How').selectOption('phone');
      // Ticked with no date: refused on the open window, with what was typed kept.
      await urgent.getByLabel('Date').fill('');
      await urgent.getByRole('button', { name: 'Mark as urgent' }).click();
      await expect(urgent).toBeVisible();
      await expect(urgent.getByRole('alert')).toContainText(/enter the date of the verbal approval/i);
      await expect(urgent.getByLabel(/Why is it urgent/)).toHaveValue('Generator down');
      await expect(urgent.getByRole('checkbox', { name: /approved this verbally/ })).toBeChecked();
      await expect(urgent.getByLabel('How')).toHaveValue('phone');
      await urgent.getByLabel('Date').fill(today());
      await urgent.getByRole('button', { name: 'Mark as urgent' }).click();
      await expect(requester).toHaveURL(new RegExp(`/requests/${id}$`));
      await expect(requester.locator('.rh-status .pill.urgent')).toBeVisible();
    } finally {
      await requester.context().close();
    }

    // Accounts pays on the verbal approval (JavaScript on; not under test).
    const accounts = await r2NojsSignInWithJs(browser, accountant);
    try {
      await accounts.goto(`/requests/${id}/pay-verbal`);
      const confirm = accounts.locator('#pay-verbal-sheet');
      await confirm.getByRole('checkbox', { name: /I've checked this verbal approval/ }).check();
      await confirm.getByRole('button', { name: 'Pay on verbal approval' }).click();
      await expect(accounts).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
      await accounts.getByLabel('Amount actually paid').fill('1200');
      await accounts.getByLabel('Paid on').fill(today());
      await accounts.getByLabel('Payment mode').selectOption('neft');
      await accounts.getByLabel('Transaction / UTR reference').fill(`UTR-NV-${runId}`);
      await accounts.getByRole('button', { name: /Payment settled/ }).click();
      const settle = accounts.locator('.overlay .sheet');
      await settle.locator('input[name="settlement"][value="settled"]').check();
      await settle.getByRole('button', { name: 'Confirm and save payment' }).click();
      await expect(accounts).toHaveURL(/\/payments\/\d+$/);
    } finally {
      await accounts.context().close();
    }

    const page = await r2NojsSignIn(browser, approver);
    try {
      await page.goto(`/requests/${id}`);
      await page.locator('.action-bar').getByRole('button', { name: 'Record approval' }).click();
      const record = page.locator('#record-approval-sheet');
      await expect(record).toBeVisible();
      await record.getByRole('button', { name: 'Record approval' }).click();
      await expect(page).toHaveURL(new RegExp(`/requests/${id}$`));
      await expect(r2NojsHistory(page, 'recorded their approval')).toHaveCount(1);
    } finally {
      await page.context().close();
    }
  });

  test('users: add one, and edit one without losing the default approver', async ({ adminPage, browser, runId }) => {
    test.setTimeout(120_000);
    const approver = await createUser(adminPage, 'NojsApr', runId, [/^Manager/]);
    const page = await r2NojsSignIn(browser, admin);
    const email = `nojs-new-${runId}@example.test`.toLowerCase();
    const name = `NojsNew ${runId}`;
    // The users list is paged (PERF-08), so each row is found by searching for it.
    const userRow = async (who: string) => {
      await page.goto(`/users?q=${encodeURIComponent(who)}`);
      return page.locator('tr', { hasText: who });
    };
    try {
      await page.goto('/users');
      await page.locator('.pb-actions').getByRole('button', { name: 'Add user' }).click();
      const add = page.locator('#user-new');
      await expect(add).toBeVisible();
      await add.getByLabel('Email').fill(email);
      await add.getByLabel('Name').fill(name);
      await add.getByRole('checkbox', { name: /^Requester/ }).check();
      await add.getByLabel('Password').fill('StrongTestPassword!42');
      await add.getByRole('button', { name: 'Add User' }).click();
      await expect(page).toHaveURL(/\/users$/);
      const row = await userRow(email);
      await expect(row).toHaveCount(1);

      // Edit offers every eligible approver, and saving keeps the choice.
      await row.getByRole('button', { name: 'Edit' }).click();
      const sheet = page.locator('.overlay', { has: page.locator(`input[name="email"][value="${email}"]`) });
      await expect(sheet).toBeVisible();
      await sheet.getByLabel('Default approver for their own requests').selectOption({ label: approver.name });
      await sheet.getByRole('button', { name: 'Save user' }).click();
      await expect(page).toHaveURL(/\/users$/);
      await expect((await userRow(email)).locator('[data-label="Default approver"]')).toHaveText(approver.name);

      // A second save that changes only the name keeps the default approver.
      await page.locator('tr', { hasText: email }).getByRole('button', { name: 'Edit' }).click();
      await expect(sheet).toBeVisible();
      await expect(sheet.getByLabel('Default approver for their own requests')).toHaveValue(/^[1-9]\d*$/);
      await sheet.getByLabel('Name').fill(`${name} renamed`);
      await sheet.getByRole('button', { name: 'Save user' }).click();
      await expect(page).toHaveURL(/\/users$/);
      const saved = await userRow(email);
      await expect(saved.locator('[data-label="Name"]')).toHaveText(`${name} renamed`);
      await expect(saved.locator('[data-label="Default approver"]')).toHaveText(approver.name);

      // Cancel closes the sheet without saving.
      await saved.getByRole('button', { name: 'Edit' }).click();
      await expect(sheet).toBeVisible();
      await sheet.getByRole('link', { name: 'Cancel' }).click();
      // Cancel goes back to the list the sheet was opened from.
      await expect(page).toHaveURL(/\/users\?q=/);
      await expect(sheet).toBeHidden();

      // The approver loses the Manager role: the saved choice is shown, marked,
      // and a save is refused on the sheet with nothing cleared.
      const aprSheet = page.locator('.overlay', { has: page.locator(`input[name="email"][value="${approver.email}"]`) });
      await (await userRow(approver.email)).getByRole('button', { name: 'Edit' }).click();
      await aprSheet.getByRole('checkbox', { name: /^Manager/ }).uncheck();
      await aprSheet.getByRole('checkbox', { name: /^Requester/ }).check();
      await aprSheet.getByRole('button', { name: 'Save user' }).click();
      // They are still someone's default approver, so the change asks first (ruling R3-13).
      await page.getByRole('checkbox', { name: /give these users a new default approver/ }).check();
      await page.getByRole('button', { name: 'Save anyway' }).click();
      await expect(page).toHaveURL(/\/users$/);

      await (await userRow(email)).getByRole('button', { name: 'Edit' }).click();
      const select = sheet.getByLabel('Default approver for their own requests');
      await expect(select.locator('option:checked')).toHaveText(`${approver.name} (can't approve now)`);
      await sheet.getByRole('button', { name: 'Save user' }).click();
      await expect(sheet).toBeVisible();
      await expect(sheet.getByRole('alert')).toContainText(/choose an active default approver/i);
      await expect(select.locator('option:checked')).toHaveText(`${approver.name} (can't approve now)`);
      await expect(page.locator('tr', { hasText: email }).locator('[data-label="Default approver"]')).toContainText(approver.name);
      await select.selectOption('0');
      await sheet.getByRole('button', { name: 'Save user' }).click();
      await expect(page).toHaveURL(/\/users$/);
      await expect((await userRow(email)).locator('[data-label="Default approver"]')).toHaveText('—');
    } finally {
      await page.context().close();
    }
  });

  test('with JavaScript on, an approver who can no longer approve stays chosen and marked', async ({
    adminPage,
    browser,
    runId
  }) => {
    const approver = await createUser(adminPage, 'NojsGone', runId, [/^Manager/]);
    const subject = await createUser(adminPage, 'NojsWho', runId, [/^Requester/]);
    const page = await r2NojsSignIn(browser, admin);
    const edit = async (who: { email: string }) => {
      await page.goto(`/users?q=${encodeURIComponent(who.email)}`);
      await page.locator('tr', { hasText: who.email }).getByRole('button', { name: 'Edit' }).click();
      return page.locator('.overlay', { has: page.locator(`input[name="email"][value="${who.email}"]`) });
    };
    try {
      let sheet = await edit(subject);
      await sheet.getByLabel('Default approver for their own requests').selectOption({ label: approver.name });
      await sheet.getByRole('button', { name: 'Save user' }).click();
      sheet = await edit(approver);
      await sheet.getByRole('checkbox', { name: /^Manager/ }).uncheck();
      await sheet.getByRole('checkbox', { name: /^Requester/ }).check();
      await sheet.getByRole('button', { name: 'Save user' }).click();
      // They are still someone's default approver, so the change asks first (ruling R3-13).
      await page.getByRole('checkbox', { name: /give these users a new default approver/ }).check();
      await page.getByRole('button', { name: 'Save anyway' }).click();
      await expect(page).toHaveURL(/\/users$/);
    } finally {
      await page.context().close();
    }

    // The server draws the sheet's approver list, with the stale choice kept and marked.
    await adminPage.goto(`/users?q=${encodeURIComponent(subject.email)}`);
    await adminPage.locator('tr', { hasText: subject.email }).getByRole('button', { name: 'Edit' }).click();
    const sheet = adminPage.locator('.overlay:not([hidden])');
    const select = sheet.getByLabel('Default approver for their own requests');
    await expect(select.locator('option:checked')).toHaveText(`${approver.name} (can't approve now)`);
    await sheet.getByRole('button', { name: 'Save user' }).click();
    await expect(adminPage.locator('.overlay:not([hidden])').getByRole('alert')).toContainText(/choose an active default approver/i);
    await adminPage.locator('.overlay:not([hidden])').getByRole('link', { name: 'Cancel' }).click();
    await expect(adminPage.locator('.overlay:not([hidden])')).toHaveCount(0);

    // Closing a sheet served open by ?edit= takes it out of the address.
    const id = await adminPage.locator('tr', { hasText: subject.email }).locator('input[name="edit"]').inputValue();
    await adminPage.goto(`/users?edit=${id}`);
    await expect(adminPage.locator('.overlay:not([hidden])')).toHaveCount(1);
    await adminPage.locator('.overlay:not([hidden])').getByRole('link', { name: 'Close' }).click();
    await expect(adminPage.locator('.overlay:not([hidden])')).toHaveCount(0);
    await expect(adminPage).toHaveURL(/\/users$/);
  });

  test('accounts reassigns a reservation', async ({ adminPage, browser, runId }) => {
    test.setTimeout(120_000);
    // A requester raises it, since its raiser may not hand on its reservation
    // (ruling R5-1); an accountant takes it and the admin, who may reassign
    // anyone else's reservation, hands it on.
    const raiser = await r2NojsRaiser(adminPage, browser, 'NojsReassignRaiser', runId);
    const request = await createApprovedRequest(adminPage, runId, { amount: '730.00', raiseAs: raiser });
    await raiser.context().close();
    const colleague = await createUser(adminPage, 'NojsPeer', runId, [/^Accounts —/]);
    const taker = await createUser(adminPage, 'NojsTaker', runId, [/^Accounts —/]);
    const takerPage = await r2NojsSignIn(browser, taker);
    const page = await r2NojsSignIn(browser, admin);
    try {
      await takerPage.goto('/accounts-queue?tab=approved');
      const row = takerPage.locator('tr').filter({ has: takerPage.locator(`a[href="/requests/${request.id}"]`) });
      await row.getByRole('button', { name: 'Take for processing' }).click();
      await expect(takerPage).toHaveURL(new RegExp(`/payments/new\\?request=${request.id}$`));
      await page.goto(`/requests/${request.id}/reservation`);
      const target = page.locator('#to_user_id');
      await expect(target).toBeHidden();
      await expect(page.getByRole('button', { name: 'Reassign' })).toBeHidden();
      await page.getByRole('radio', { name: /Reassign to someone else/ }).check();
      await expect(target).toBeVisible();
      await expect(page.getByRole('button', { name: 'Release reservation' })).toBeHidden();
      await target.selectOption({ label: colleague.name });
      await page.getByLabel('Reason').fill(`Going on leave ${runId}`);
      await page.getByRole('checkbox', { name: /I confirm no payment has been initiated/ }).check();
      await page.getByRole('button', { name: 'Reassign' }).click();
      await page.goto(`/requests/${request.id}`);
      await expect(r2NojsHistory(page, `Going on leave ${runId}`)).toHaveCount(1);
    } finally {
      await page.context().close();
      await takerPage.context().close();
    }
  });

  test('roles: create, copy and delete', async ({ browser, runId }) => {
    const page = await r2NojsSignIn(browser, admin);
    const role = `NojsRole ${runId}`;
    try {
      await page.goto('/roles');
      await page.getByRole('button', { name: 'New role' }).click();
      const add = page.locator('#role-new');
      await expect(add).toBeVisible();
      await add.getByLabel('Role name').fill(role);
      await add.getByRole('button', { name: 'Create role' }).click();
      await expect(page.locator('h1, h2').filter({ hasText: role }).first()).toBeVisible();

      await page.getByRole('button', { name: 'Copy this role' }).click();
      const copy = page.locator('#role-copy');
      await expect(copy).toBeVisible();
      await copy.getByLabel('New role name').fill(`${role} copy`);
      await copy.getByRole('button', { name: 'Copy role' }).click();
      await expect(page.locator('h1, h2').filter({ hasText: `${role} copy` }).first()).toBeVisible();

      // Both are deleted again: the roles matrix grows a column per role.
      const tab = (name: string) => page.locator('.segmented a').filter({ hasText: new RegExp(`^${name} custom$`) });
      for (const name of [`${role} copy`, role]) {
        if (name === role) await tab(role).click();
        await expect(page.locator('.card-head h2')).toHaveText(name);
        await page.getByRole('button', { name: 'Delete role' }).click();
        const del = page.locator('#role-delete');
        await expect(del).toBeVisible();
        await del.getByRole('button', { name: 'Delete role' }).click();
        await expect(page).toHaveURL(/\/roles$/);
        await expect(tab(name)).toHaveCount(0);
      }
    } finally {
      await page.context().close();
    }
  });

  test('a notification rule is edited, and a refused one can be closed', async ({ browser }) => {
    const page = await r2NojsSignIn(browser, admin);
    try {
      await page.goto('/admin/notifications');
      const row = page.locator('tbody tr').filter({ has: page.getByRole('button', { name: 'Edit' }) }).first();
      await row.getByRole('button', { name: 'Edit' }).click();
      const sheet = page.locator('.overlay').filter({ has: page.getByRole('button', { name: 'Save rule' }) }).filter({ visible: true });
      await expect(sheet).toHaveCount(1);

      // Refused: the sheet comes back open with the reason and what was typed.
      await sheet.getByLabel('Always copy (Cc)').fill('not an address');
      await sheet.getByRole('button', { name: 'Save rule' }).click();
      await expect(sheet).toHaveCount(1);
      await expect(sheet.getByRole('alert')).toContainText('That did not save');
      await expect(sheet.getByLabel('Always copy (Cc)')).toHaveValue('not an address');
      await sheet.getByRole('link', { name: 'Cancel' }).click();
      await expect(page).toHaveURL(/\/admin\/notifications$/);
      await expect(sheet).toHaveCount(0);

      // Saved unchanged: the positive control.
      await row.getByRole('button', { name: 'Edit' }).click();
      await expect(sheet).toHaveCount(1);
      await sheet.getByRole('button', { name: 'Save rule' }).click();
      await expect(page).toHaveURL(/\/admin\/notifications$/);
      await expect(sheet).toHaveCount(0);
    } finally {
      await page.context().close();
    }
  });
});

test.describe('R2-18 · phone filters without JavaScript', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'mobile-chrome', 'The filter sheet is the phone layout.');
  });

  test('the filter sheet opens and applies its filters', async ({ browser }) => {
    const page = await r2NojsSignIn(browser, admin, { width: 390, height: 844 });
    try {
      await page.goto('/requests?scope=all&bucket=all');
      await page.getByRole('button', { name: 'Filters' }).click();
      const sheet = page.locator('#filter-sheet');
      await expect(sheet).toBeVisible();
      await sheet.getByLabel('Treatment').selectOption('recoverable');
      await sheet.getByRole('button', { name: 'Show requests' }).click();
      await expect(page).toHaveURL(/treatment=recoverable/);
      await expect(page).toHaveURL(/bucket=all/);
    } finally {
      await page.context().close();
    }
  });
});

/*
 * Accounts review is one app-wide switch that every other spec expects off, so
 * this runs alone, and afterAll turns it off and deactivates its Accounts
 * Manager (accounts-manager.spec's first test needs nobody else holding it).
 */
test.describe.serial('R2-18 · send back without JavaScript', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'One app-wide switch.');
  });

  let am: Person | undefined;

  test.afterAll(async ({ browser }) => {
    const page = await r2NojsSignInWithJs(browser, admin);
    try {
      await page.goto('/configuration');
      const form = page.locator('form[action="/configuration/accounts-review"]');
      await form.getByRole('checkbox', { name: 'Accounts review before payment' }).uncheck();
      await form.getByRole('button', { name: 'Save' }).click();
      if (am) {
        await page.goto(`/users?q=${encodeURIComponent(am.email)}`);
        await page.locator('tr', { hasText: am.email }).getByRole('button', { name: 'Edit' }).click();
        const sheet = page.locator('.overlay:not([hidden])');
        await sheet.getByRole('checkbox', { name: 'Active' }).uncheck();
        await sheet.getByRole('button', { name: 'Save user' }).click();
        const confirm = page.locator('form input[name="confirm"]');
        if (await confirm.count()) {
          await confirm.check();
          await page.getByRole('button', { name: 'Deactivate anyway' }).click();
        }
      }
    } finally {
      await page.context().close();
    }
  });

  test('the Accounts Manager sends a request back', async ({ adminPage, browser, runId }) => {
    test.setTimeout(150_000);
    const manager = await createUser(adminPage, 'NojsSbMgr', runId, [/^Manager/]);
    am = await createUser(adminPage, 'NojsSbAm', runId, [/^Accounts Manager/]);
    await adminPage.goto('/configuration');
    const form = adminPage.locator('form[action="/configuration/accounts-review"]');
    await form.getByRole('checkbox', { name: 'Accounts review before payment' }).check();
    await form.getByRole('button', { name: 'Save' }).click();
    await expect(form.getByRole('checkbox')).toBeChecked();

    const id = await r2NojsRaise(adminPage, `Send back ${runId}`, manager.name, '1300');
    const approverPage = await r2NojsSignInWithJs(browser, manager);
    await approverPage.goto(`/requests/${id}`);
    await approverPage.getByRole('button', { name: /^Approve / }).click();
    await approverPage.locator('#approve-sheet').getByRole('button', { name: 'Approve request' }).click();
    await expect(approverPage).toHaveURL(/\/approvals$/);
    await approverPage.context().close();

    const page = await r2NojsSignIn(browser, am);
    try {
      await page.goto(`/requests/${id}/accounts-review`);
      await page.getByRole('button', { name: 'Send back' }).click();
      const sheet = page.locator('#send-back-sheet');
      await expect(sheet).toBeVisible();
      await sheet.getByLabel('What needs fixing').fill(`Wrong GST number ${runId}`);
      await sheet.getByRole('button', { name: 'Send back' }).click();
      await page.goto(`/requests/${id}`);
      await expect(r2NojsHistory(page, `Wrong GST number ${runId}`)).toHaveCount(1);
    } finally {
      await page.context().close();
    }
  });

  test('deduction lines are added and removed, and a statutory payment is split', async ({
    adminPage,
    browser,
    runId
  }) => {
    test.setTimeout(150_000);
    if (!am) throw new Error('the send-back test makes the Accounts Manager');
    const manager = await createUser(adminPage, 'NojsDedMgr', runId, [/^Manager/]);
    const id = await r2NojsRaise(adminPage, `Deduct ${runId}`, manager.name, '1300');
    const approverPage = await r2NojsSignInWithJs(browser, manager);
    await approverPage.goto(`/requests/${id}`);
    await approverPage.getByRole('button', { name: /^Approve / }).click();
    await approverPage.locator('#approve-sheet').getByRole('button', { name: 'Approve request' }).click();
    await expect(approverPage).toHaveURL(/\/approvals$/);
    await approverPage.context().close();

    const page = await r2NojsSignIn(browser, am);
    try {
      await page.goto(`/requests/${id}/accounts-review`);
      const rows = page.locator('.ded-row');
      const net = page.locator('[data-net]');
      await page.getByRole('radio', { name: 'Deduct from this payment' }).check();
      await rows.nth(0).getByLabel('Amount').fill('100');
      await page.getByRole('button', { name: '＋ Add a deduction' }).click();
      await expect(rows).toHaveCount(2);
      await expect(rows.nth(0).getByLabel('Amount')).toHaveValue('100');
      await expect(page.getByRole('radio', { name: 'Deduct from this payment' })).toBeChecked();
      await expect(net).toHaveText('₹1,200.00');

      await rows.nth(1).getByLabel('Kind').selectOption('gst');
      await rows.nth(1).getByLabel('Amount').fill('50');
      await page.getByRole('button', { name: 'Update the net' }).click();
      await expect(net).toHaveText('₹1,150.00');

      await rows.nth(0).getByRole('button', { name: 'Remove this deduction' }).click();
      await expect(rows).toHaveCount(1);
      await expect(rows.nth(0).getByLabel('Amount')).toHaveValue('50');
      await expect(rows.nth(0).getByLabel('Kind')).toHaveValue('gst');
      await expect(net).toHaveText('₹1,250.00');

      // Enter in a field approves: the line buttons are not the form's default.
      await page.locator('.picker label.pk').first().click();
      await rows.nth(0).getByLabel('Amount').press('Enter');
      await expect(page).toHaveURL(new RegExp(`/accounts-review\\?assigned=${id}$`));
    } finally {
      await page.context().close();
    }

    // A statutory payment split across projects. The admin raises it: this
    // Accounts Manager is deactivated after the run, and an inactive
    // requester's initials on /requests fail ux.spec's contrast check.
    const page2 = await r2NojsSignIn(browser, admin);
    try {
      const page = page2;
      await page.goto('/requests/new?type=statutory');
      await page.getByLabel('Category').selectOption('epf');
      await page.getByRole('button', { name: 'Update the form' }).click();
      await expect(page.locator('#sp-project-0')).toBeVisible();
      await page.getByLabel('Period').fill('2026-10');
      await page.getByLabel('Due by').fill(today());
      await page.locator('#amount').fill('1000');
      await page.locator('#sp-project-0').selectOption({ label: 'Operations' });
      await page.locator('#sp-amount-0').fill('600');
      await page.getByRole('button', { name: '＋ Add project' }).click();
      await expect(page.locator('select[name="split_project_id"]')).toHaveCount(2);
      await expect(page.locator('#sp-amount-0')).toHaveValue('600.00');
      await expect(page.getByText('₹400.00 not split yet')).toBeVisible();
      await page.getByRole('button', { name: 'Remove line 2' }).click();
      await expect(page.locator('select[name="split_project_id"]')).toHaveCount(1);
      await page.locator('#sp-head-0').selectOption({ index: 1 });
      await page.locator('#sp-amount-0').fill('1000');
      await page.getByLabel('Purpose').fill(`EPF no-JS ${runId}`);
      await page.getByLabel('Approver').selectOption({ label: manager.name });
      await page.getByRole('button', { name: 'Submit for approval' }).click();
      // A database reused from an earlier local run already holds this period.
      if (await page.locator('#duplicate-reason').count()) {
        await page.locator('#duplicate-reason').fill('Another no-JS check run.');
        await page.getByRole('button', { name: 'Submit for approval' }).click();
      }
      await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
    } finally {
      await page.context().close();
    }
  });
});
