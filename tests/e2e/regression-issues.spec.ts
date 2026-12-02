import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';
import type { Page, TestInfo } from '@playwright/test';
import {
  test,
  expect,
  createApprovedRequest,
  createDataEntryUser,
  login,
  openNewUserSheet,
  payerPage,
  settlePayment,
  lastMonth,
  planHeads,
  publishMonthIfDraft,
  thisMonth,
  today,
  validProofPdf
} from './fixtures';

test.beforeEach(async ({}, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'Issue regressions run once; mobile coverage has dedicated smoke tests.');
});

async function csrf(page: import('@playwright/test').Page) {
  return page.locator('input[name="csrf"]').first().inputValue();
}

/**
 * Reserves an approved request and lands on its payment entry screen.
 *
 * fixtures' settlePayment walks the whole journey; the tests below that stop
 * half-way — on the screen itself, before anything is written — take these two
 * steps and no more. Reserving is a POST, so the queue's control is a submit
 * button rather than a link.
 */
async function openPaymentEntry(page: Page, requestId: number) {
  await page.goto('/accounts-queue?tab=approved');
  const row = page.locator('tr').filter({ has: page.locator(`a[href="/requests/${requestId}"]`) });
  await row.getByRole('button', { name: 'Take for processing' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${requestId}$`));
}

/**
 * Fills the five fields the accountant still owns.
 *
 * Project/Head, Payee and Invoice are hidden inputs copied from the approved
 * request — the entry screen has no controls for them, and a payment may not
 * disagree with the request it settles.
 */
async function fillPaymentEntry(
  page: Page,
  values: { amount: string; paidOn: string; mode?: string; reference?: string; note?: string }
) {
  // initMoneyFields stamps data-money-bound on the field once it has taken it
  // over. Filling before that boot lands in an unguarded input, which is a
  // different field from the one a person types into.
  const amount = page.getByLabel('Amount actually paid');
  await expect(amount).toHaveAttribute('data-money-bound', '1');
  await amount.fill(values.amount);
  await page.getByLabel('Paid on').fill(values.paidOn);
  await page.getByLabel('Payment mode').selectOption(values.mode ?? 'neft');
  await page.getByLabel('Transaction / UTR reference').fill(values.reference ?? 'UTR-REGRESSION');
  if (values.note) await page.getByLabel('Processing note').fill(values.note);
}

/**
 * Writes a proof file into this test's own output directory and returns its
 * path, because settlePayment takes a path rather than bytes.
 *
 * Never output/playwright/baseline/ — that is the frozen pre-redesign record.
 * testInfo.outputPath is under outputDir (output/playwright/test-results).
 */
function proofFile(testInfo: TestInfo, name: string, body: string) {
  const path = testInfo.outputPath(name);
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, body);
  return path;
}

async function addProject(page: import('@playwright/test').Page, name: string, active = true) {
  await page.goto('/projects');
  await page.getByLabel('Project name').fill(name);
  const checkbox = page.locator('form.setup-form input[name="active"]');
  if (!active) await checkbox.uncheck();
  await page.getByRole('button', { name: 'Add Project' }).click();
}

async function activeCheckboxFor(
  page: import('@playwright/test').Page,
  fieldName: string,
  value: string
) {
  const formId = await page.locator(`tbody input[name="${fieldName}"]`).evaluateAll(
    (elements, expected) =>
      (elements as HTMLInputElement[]).find(element => element.value === expected)?.getAttribute('form'),
    value
  );
  expect(formId).toBeTruthy();
  return page.locator(`input[form="${formId}"][name="active"]`);
}

test.describe('documented issue regression guards', () => {
  // Saving the budget sheet applies every field it can read and names the
  // ones it could not, so one bad cell never blocks the rest (and an
  // unbudgeted head's ₹0.00 cell is a valid value).
  //
  // The malformed field is refused rather than coerced, the operator's typed
  // text survives the round trip so nothing has to be retyped, the banner says
  // what happened, and the readable row is saved.
  //
  // It restores both values before finishing. It did not need to while nothing
  // persisted; now it does, because ISS-029 reads the same month and a leftover
  // ₹123.45 makes it fail for a reason that has nothing to do with ISS-029.
  test('ISS-001 refuses a malformed budget row, saves the readable ones, and preserves input', async ({
    adminPage
  }) => {
    // Saving never makes a month, and the sheet lists only the month's plan:
    // 2026-07 is planned with two heads first.
    await planHeads(adminPage, '2026-07', [{ project: 'Operations', head: 'Office Rent' }, { project: 'Operations', head: 'Utilities' }]);
    await adminPage.goto('/budgets?month=2026-07');
    const inputs = adminPage.locator('input[name^="budget_"]');
    const originalFirst = await inputs.nth(0).inputValue();
    const originalSecond = await inputs.nth(1).inputValue();

    await inputs.nth(0).fill('123.45');
    await inputs.nth(1).fill('bad-value');
    await adminPage.getByRole('button', { name: 'Save Budgets' }).click();

    await expect(adminPage.getByRole('alert')).toContainText(/invalid budget/i);
    await expect(inputs.nth(0), 'the readable value is echoed back').toHaveValue('123.45');
    await expect(inputs.nth(1), 'and so is the text the server could not read').toHaveValue('bad-value');

    await adminPage.goto('/budgets?month=2026-07');
    const reloaded = adminPage.locator('input[name^="budget_"]');
    // The reloaded field carries formatted money — money.FormatPaise already
    // includes the ₹ — so match the figure, not the exact string. Typing a bare
    // 123.45 and reading back ₹123.45 is the form working, not a mismatch.
    await expect(
      reloaded.nth(0),
      'the readable row was saved — one bad field no longer discards the batch'
    ).toHaveValue(/123\.45/);
    await expect(reloaded.nth(1), 'the unreadable row was left exactly as it was').toHaveValue(originalSecond);

    // Put the month back, so a later test reading 2026-07 sees what it expects.
    await reloaded.nth(0).fill(originalFirst);
    await adminPage.getByRole('button', { name: 'Save Budgets' }).click();
    await adminPage.goto('/budgets?month=2026-07');
    await expect(adminPage.locator('input[name^="budget_"]').nth(0)).toHaveValue(originalFirst);
  });

  test('ISS-002 keeps month-close counts independent of grid filters', async ({ adminPage }) => {
    await adminPage.goto('/grid?month=2026-07');
    const baseline = await adminPage.getByText(/Full month: \d+ budgeted heads? (?:is|are) unpaid.*over budget/i).textContent();
    await adminPage.goto('/grid?month=2026-07&q=does-not-exist');
    await expect(adminPage.getByText(/Full month: \d+ budgeted heads? (?:is|are) unpaid.*over budget/i)).toHaveText(baseline ?? '');
  });

  test('ISS-003 labels spend without a budget as unbudgeted', async ({ adminPage, runId }) => {
    // The seed budgets every head for 2026-06 alone, and a payment can only be
    // dated today, so today's spend on a head no spec budgets this month is
    // spend against no budget at all. Office Supplies, not Office Rent: the
    // grid spec gives Office Rent a budget for this month before this runs.
    const request = await createApprovedRequest(adminPage, runId, { amount: '20.00', head: 'Operations / Office Supplies' });
    await settlePayment(adminPage, request.id, { amount: '20.00', paidOn: today() });
    await adminPage.goto(`/grid?month=${thisMonth()}&status=unbudgeted`);
    await expect(adminPage.locator('.pill.unbudgeted', { hasText: 'Unbudgeted spend' }).first()).toBeVisible();
  });

  // Split from one assertion into three, because the surfaces moved.
  //
  // The store still refuses a locked month — validatePayment returns
  // ErrLockedMonth and RecordPaymentForRequest calls it — but the entry screen
  // cannot warn on load the way the old free-entry form did: the accountant
  // chooses paid_on ON the form, so which month is being written is not known
  // until submit. The refusal therefore has to be met at the confirmation, and
  // it has to be met in words rather than on an error page.
  //
  // A payment made against a request has no edit form at all:
  // /payments/{id}/edit is a 303 back to the payment (it is immutable, locked
  // month or not), so the redirect is what is asserted.
  test('ISS-004 makes locked-month payment surfaces read-only', async ({ adminPage, runId }) => {
    // A payment can only be dated today, so the month under test is this one —
    // the same month every later spec pays into. It is therefore unlocked again
    // at the end, whatever happened in between.
    const month = thisMonth();
    const settled = await createApprovedRequest(adminPage, runId, { amount: '30.00' });
    const blocked = await createApprovedRequest(adminPage, runId, { amount: '40.00' });

    // The e2e server can outlive a run and keep its database, so a month this
    // test locked last time is still locked. Reopen it before recording into it.
    const unlockIfLocked = async () => {
      await adminPage.goto(`/grid?month=${month}`);
      const unlock = adminPage.getByRole('button', { name: 'Unlock Month' });
      if ((await unlock.count()) > 0) {
        await adminPage.getByLabel('Unlock reason').fill('Regression reopen');
        adminPage.once('dialog', dialog => dialog.accept());
        await unlock.click();
        await expect(adminPage).toHaveURL(new RegExp(`month=${month}$`));
      }
    };
    await unlockIfLocked();

    try {
      const paymentPath = await settlePayment(adminPage, settled.id, { amount: '30.00', paidOn: today() });

      // A Draft month cannot be locked; another spec may have budgeted it.
      await publishMonthIfDraft(adminPage, month);
      await adminPage.goto(`/grid?month=${month}`);
      await adminPage.getByLabel('Lock reason').fill('Regression close');
      adminPage.once('dialog', dialog => dialog.accept());
      await adminPage.getByRole('button', { name: 'Lock Month' }).click();
      // Locking a month redirects to /?month=..., the dashboard, which shows
      // nothing about the lock. The lock notice lives on the grid, so read
      // it there rather than wherever the redirect happens to land.
      await adminPage.goto(`/grid?month=${month}`);
      await expect(adminPage.locator('.locked')).toContainText(`Month ${month} is locked`);

      // Detail side, unchanged in spirit: nothing that would alter the payment.
      await adminPage.goto(paymentPath);
      await expect(adminPage.getByRole('link', { name: 'Edit' })).toHaveCount(0);
      await expect(adminPage.getByRole('button', { name: 'Upload' })).toHaveCount(0);
      await adminPage.goto(`${paymentPath}/edit`);
      await expect(adminPage).toHaveURL(new RegExp(`${paymentPath}$`));

      // Recording INTO the locked month is refused where the accountant is
      // standing, with the reason spelled out and nothing saved.
      // The admin raised it, so an accountant records it (ruling R3-5).
      const pay = await payerPage(adminPage);
      await openPaymentEntry(pay, blocked.id);
      await fillPaymentEntry(pay, { amount: '40.00', paidOn: today(), reference: `UTR-${runId}` });
      await pay.getByRole('button', { name: /Payment settled/ }).click();
      const sheet = pay.locator('.overlay .sheet');
      await expect(sheet).toBeVisible();
      await sheet.locator('input[name="settlement"][value="settled"]').check();
      await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
      await expect(pay.getByRole('alert')).toContainText(/month is locked/i);
      await expect(pay.locator('.sheet .banner.bad')).toContainText(/month is locked/i);
      await expect(pay.locator('.error-state')).toHaveCount(0);
      await expect(pay).not.toHaveURL(/\/payments\/\d+$/);
      await pay.context().close();
    } finally {
      await unlockIfLocked();
    }
  });

  // The payment entry screen warns about a locked month as soon as "Paid on"
  // names one: the date field re-asks the server on change and the banner
  // follows it, both ways, without a reload.
  test('F-G-020 warns about a locked month as soon as Paid on names it', async ({ adminPage, runId }) => {
    // Months no other spec writes into: locking one that another test records a
    // payment in (ISS-023 uses 2024-03) would break that test, not this one.
    const locked = '2023-02';
    const open = '2023-05';
    const request = await createApprovedRequest(adminPage, runId, { amount: '45.00' });

    // Same leftover-database caution as ISS-004: lock the one month, and make
    // sure the other is not still locked from an earlier run. The grid already
    // sits on ?month=, so the URL cannot tell that the POST has landed; the
    // button the reloaded grid offers instead can.
    for (const month of [locked, open]) {
      await adminPage.goto(`/grid?month=${month}`);
      const lock = adminPage.getByRole('button', { name: 'Lock Month', exact: true });
      const unlock = adminPage.getByRole('button', { name: 'Unlock Month' });
      if (month === open && (await unlock.count()) > 0) {
        await adminPage.getByLabel('Unlock reason').fill('Regression reopen');
        adminPage.once('dialog', dialog => dialog.accept());
        await unlock.click();
        await expect(lock).toBeVisible();
      }
      if (month === locked && (await unlock.count()) === 0) {
        await adminPage.getByLabel('Lock reason').fill('Regression close');
        adminPage.once('dialog', dialog => dialog.accept());
        await lock.click();
        await expect(unlock).toBeVisible();
      }
    }

    // The admin raised it, so an accountant records it (ruling R3-5).
    const pay = await payerPage(adminPage);
    await openPaymentEntry(pay, request.id);
    const banner = pay.locator('#lock-banner');
    await expect(banner).toHaveCount(1);
    const url = pay.url();

    await pay.getByLabel('Paid on').fill(`${locked}-12`);
    await expect(banner.locator('.locked')).toContainText(`${locked} is locked`);
    await expect(banner.locator('.locked')).toBeInViewport();

    await pay.getByLabel('Paid on').fill(`${open}-12`);
    await expect(banner.locator('.locked')).toHaveCount(0);
    await expect(banner).toHaveCount(1);
    // Nothing navigated: the fields the accountant owns are still as typed.
    expect(pay.url()).toBe(url);
    await expect(pay.getByLabel('Paid on')).toHaveValue(`${open}-12`);
    await pay.context().close();
  });

  // A payment made against a request is immutable, so the one moment it can be
  // given its proof is while it is being recorded.
  test('ISS-005 stores an attachment selected while the payment is recorded', async ({ adminPage, runId }, testInfo) => {
    const request = await createApprovedRequest(adminPage, runId, { amount: '50.00' });
    const proof = proofFile(testInfo, 'recorded-proof.pdf', validProofPdf);
    await settlePayment(adminPage, request.id, {
      amount: '50.00',
      paidOn: today(),
      attachment: proof
    });
    const file = adminPage.locator('.file-row', { hasText: 'recorded-proof.pdf' });
    await expect(file).toBeVisible();
    await expect(file.getByRole('link', { name: 'Download' })).toBeVisible();
  });

  // The list of fields shrank, deliberately. Project/Head, Payee and Invoice
  // are hidden inputs copied from the approved request, so asserting they
  // "survive" would assert nothing a person typed. What is left is the five
  // fields the entry screen still owns.
  //
  // 'abc' is no longer a way in either: #amount sits in a .money-field and
  // fervid-app.js strips everything but digits as it is typed, so a malformed
  // amount cannot leave this screen. Paying more than was approved can — the
  // client only warns, the store refuses a payment above the approved amount —
  // and that is the rejection this drives. core-workflows covers the same refusal from the journey's side;
  // this one is the documented issue's own guard: what was typed comes back.
  test('ISS-006 retains every payment field after a rejected amount', async ({ adminPage: admin, runId }) => {
    const request = await createApprovedRequest(admin, runId, { amount: '5000.00' });
    // The admin raised it, so an accountant records it (ruling R3-5).
    const adminPage = await payerPage(admin);
    const paidOn = today();
    await openPaymentEntry(adminPage, request.id);
    await fillPaymentEntry(adminPage, {
      amount: '6000.00',
      paidOn,
      mode: 'neft',
      reference: `REF-${runId}`,
      note: `Remark ${runId}`
    });
    await expect(adminPage.locator('#diff-banner')).toHaveClass(/bad/);
    await adminPage.getByRole('button', { name: /Payment settled/ }).click();
    await expect(adminPage.locator('.overlay.open')).toHaveCount(0);
    await expect(adminPage.locator('.client-error-summary')).toContainText('remaining approved balance');
    // Preflight now rejects the amount before opening confirmation; every
    // original entry remains available for correction in the same form.
    await expect(adminPage.getByRole('textbox', { name: 'Amount actually paid', exact: true })).toHaveValue(/^6,?000\.00$/);
    await expect(adminPage.getByRole('textbox', { name: 'Paid on', exact: true })).toHaveValue(paidOn);
    await expect(adminPage.getByRole('combobox', { name: 'Payment mode', exact: true })).toHaveValue('neft');
    await expect(adminPage.getByRole('textbox', { name: 'Transaction / UTR reference', exact: true })).toHaveValue(`REF-${runId}`);
    await expect(adminPage.getByRole('textbox', { name: 'Processing note', exact: true })).toHaveValue(`Remark ${runId}`);
    await adminPage.getByRole('textbox', { name: 'Amount actually paid', exact: true }).fill('5000.00');
    await adminPage.getByRole('button', { name: /Payment settled/ }).click();
    await expect(adminPage.locator('.overlay .sheet')).toBeVisible();
    await adminPage.getByRole('button', { name: 'Confirm and save payment', exact: true }).click();
    await expect(adminPage).toHaveURL(/\/payments\/\d+$/);
    await expect(adminPage.locator('main')).toContainText(`REF-${runId}`);
  });

  test('ISS-007 hides administrator navigation and payment mutations from data entry', async ({ page, runId }) => {
    await login(page, 'admin@fervid.local', 'TestAdmin12345');
    const account = await createDataEntryUser(page, runId);
    await login(page, account.email, account.password);
    await expect(page.locator('.side-nav a[href="/users"]')).toHaveCount(0);
    await expect(page.locator('.side-nav a[href="/budgets"]')).toHaveCount(0);
    const response = await page.goto('/users');
    expect(response?.status()).toBe(403);
  });

  test('ISS-008 respects unchecked Active when creating setup records', async ({ adminPage, runId }) => {
    const project = `Inactive ${runId}`;
    await addProject(adminPage, project, false);
    await expect(await activeCheckboxFor(adminPage, 'name', project)).not.toBeChecked();

    await adminPage.goto('/users');
    const email = `inactive-${runId}@example.test`;
    await openNewUserSheet(adminPage);
    const sheet = adminPage.locator('#user-new');
    await sheet.getByLabel('Email').fill(email);
    await sheet.getByLabel('Name').fill(`Inactive User ${runId}`);
    await sheet.getByRole('checkbox', { name: /^Requester/ }).check();
    await sheet.getByLabel('Password').fill('InactivePassword42');
    await sheet.locator('form.setup-form input[name="active"]').uncheck();
    await sheet.getByRole('button', { name: 'Add User' }).click();
    await expect(adminPage).toHaveURL(/\/users$/);
    // The users table restacked into t-cards, so the state reads off the row's
    // Status cell rather than an inline per-row checkbox. The list is paged,
    // so the row is found by searching for it.
    await adminPage.goto('/users?q=' + encodeURIComponent(email));
    await expect(
      adminPage.locator('tr', { hasText: email }).locator('td[data-label="Status"]')
    ).toHaveText('Inactive');
  });

  test('ISS-009 rejects trivially weak account passwords', async ({ adminPage, runId }) => {
    await adminPage.goto('/users');
    const response = await adminPage.request.post('/users', {
      form: {
        csrf: await csrf(adminPage),
        email: `weak-${runId}@example.test`,
        name: 'Weak Password',
        role: 'data_entry',
        password: 'x',
        active: 'on'
      }
    });
    expect(response.status()).toBe(400);
    expect((await response.text()).toLowerCase()).toContain('password must be at least');
  });

  // Re-scoped by the 2026-09-27 security review. Locking the account after five
  // wrong passwords let anyone who knew an email keep its owner — including the
  // only administrator — signed out for good, and the "too many attempts"
  // wording told them which emails were real. Failed sign-ins are now throttled
  // per source address (a limit this test server raises out of reach) and every
  // failure gets the same generic answer, so a wrong-password storm neither
  // locks the account nor gives the attacker anything to read.
  test('ISS-010 repeated failed sign-ins get one generic answer and never lock the account', async ({ page, runId }) => {
    await login(page, 'admin@fervid.local', 'TestAdmin12345');
    const email = `lock-${runId}@example.test`;
    await page.goto('/users');
    await openNewUserSheet(page);
    const sheet = page.locator('#user-new');
    await sheet.getByLabel('Email').fill(email);
    await sheet.getByLabel('Name').fill(`Lock Test ${runId}`);
    await sheet.getByRole('checkbox', { name: /^Admin/ }).check();
    await sheet.getByLabel('Password').fill('LockPassword42');
    await sheet.getByRole('button', { name: 'Add User' }).click();
    for (let attempt = 0; attempt < 5; attempt += 1) {
      await page.goto('/login');
      await page.getByLabel('Email').fill(email);
      await page.getByLabel('Password').fill('WrongPassword42');
      await page.getByRole('button', { name: 'Login' }).click();
      await expect(page.getByRole('alert')).toContainText('Invalid email or password');
      await expect(page.getByRole('alert')).not.toContainText(/too many/i);
    }
    await page.goto('/login');
    await page.getByLabel('Email').fill(email);
    await page.getByLabel('Password').fill('LockPassword42');
    await page.getByRole('button', { name: 'Login' }).click();
    await expect(page).toHaveURL(/\/$/);
  });

  test('ISS-011 records failed sign-ins in the audit log', async ({ page }) => {
    await page.goto('/login');
    await page.getByLabel('Email').fill('unknown-audit@example.test');
    await page.getByLabel('Password').fill('Incorrect42');
    await page.getByRole('button', { name: 'Login' }).click();
    await login(page, 'admin@fervid.local', 'TestAdmin12345');
    await page.goto('/audit?action=login_failed');
    await expect(page.getByText('Failed login attempt').first()).toBeVisible();
  });

  test('ISS-012 audits new setup records as Created', async ({ adminPage, runId }) => {
    const project = `Audit Project ${runId}`;
    await addProject(adminPage, project);
    await adminPage.goto('/audit?entity=project&action=create');
    await expect(adminPage.getByText(`Created project ${project}`)).toBeVisible();
  });

  test('ISS-013 exposes filters for every recorded entity and action', async ({ adminPage }) => {
    await adminPage.goto('/audit');
    for (const value of ['payment', 'budget', 'budget_month', 'month_lock', 'project', 'head', 'user', 'report', 'backup']) {
      await expect(adminPage.locator(`select[name="entity"] option[value="${value}"]`)).toHaveCount(1);
    }
    for (const value of ['create', 'attach', 'update', 'void', 'lock', 'unlock', 'export', 'login', 'login_failed', 'logout']) {
      await expect(adminPage.locator(`select[name="action"] option[value="${value}"]`)).toHaveCount(1);
    }
  });

  test('ISS-014 normalizes malformed month parameters consistently', async ({ adminPage }) => {
    for (const path of ['/grid?month=bad', '/payments?month=bad', '/budgets?month=bad']) {
      await adminPage.goto(path);
      await expect(adminPage.getByLabel('Month')).toHaveValue(/^\d{4}-\d{2}$/);
    }
  });

  test('ISS-015 normalizes reversed report ranges in output and controls', async ({ adminPage }) => {
    await adminPage.goto('/reports/heads?from=2026-12&to=2026-01');
    await expect(adminPage.getByLabel('From')).toHaveValue('2026-01');
    await expect(adminPage.getByLabel('To')).toHaveValue('2026-12');
    await expect(adminPage.locator('.page-banner .sub')).toContainText('2026-01 to 2026-12');
  });

  test('ISS-016 exports the selected report range', async ({ adminPage }) => {
    await adminPage.goto('/reports/heads?from=2026-05&to=2026-06');
    const pending = adminPage.waitForEvent('download');
    await adminPage.getByRole('link', { name: 'Export CSV' }).click();
    const download = await pending;
    expect(download.suggestedFilename()).toBe('report-2026-05-to-2026-06.csv');
  });

  test('ISS-017 scopes recent payments to the selected month', async ({ adminPage, runId }) => {
    // A payment can only be dated today, so the two months to tell apart are
    // this one, which holds the payments, and last month, which must not.
    const first = await createApprovedRequest(adminPage, runId, { amount: '11.11' });
    const second = await createApprovedRequest(adminPage, runId, { amount: '22.22' });
    const firstPath = await settlePayment(adminPage, first.id, { amount: '11.11', paidOn: today() });
    const secondPath = await settlePayment(adminPage, second.id, { amount: '22.22', paidOn: today() });
    // Keyed on each payment's own link: both payments share this run's payee,
    // so the link is the one handle that tells them apart from everything else.
    await adminPage.goto(`/grid?month=${thisMonth()}`);
    await expect(adminPage.locator(`a[href="${firstPath}"]`)).toBeVisible();
    await expect(adminPage.locator(`a[href="${secondPath}"]`)).toBeVisible();
    await adminPage.goto(`/grid?month=${lastMonth()}`);
    await expect(adminPage.locator(`a[href="${firstPath}"]`)).toHaveCount(0);
    await expect(adminPage.locator(`a[href="${secondPath}"]`)).toHaveCount(0);
  });

  test('ISS-018 renders empty future head reports without all-zero rows', async ({ adminPage }) => {
    await adminPage.goto('/reports/heads?from=2099-01&to=2099-01');
    // The guard is the row count: one empty-state row, never a page of
    // all-zero rows.
    await expect(adminPage.locator('td.empty')).toContainText('No report rows');
    await expect(adminPage.locator('tbody tr')).toHaveCount(1);
  });

  test('ISS-019 rejects copying from a nonexistent source month', async ({ adminPage }) => {
    await adminPage.goto('/months');
    // The guided creator offers only existing source plans. Keep the server
    // guard covered independently of that UI restriction: a stale or tampered
    // legacy request must still refuse an absent source without creating a plan.
    const target = adminPage.locator('a[href="/budgets?month=2030-02"]');
    await expect(target).toHaveCount(0);
    const response = await adminPage.request.post('/months', {
      form: {
        csrf: await csrf(adminPage),
        target_month: '2030-02',
        source_mode: 'copy',
        source_month: '2030-01'
      }
    });
    expect(response.status()).toBe(400);
    expect(await response.text()).toMatch(/source month has no budgets/i);
    await adminPage.reload();
    await expect(target, 'invalid copying must not create the target plan').toHaveCount(0);
  });

  test('ISS-020 validates due days in HTML and on the server', async ({ adminPage, runId }) => {
    await adminPage.goto('/heads');
    const due = adminPage.getByLabel('Due day').first();
    await expect(due).toHaveAttribute('min', '1');
    await expect(due).toHaveAttribute('max', '31');
    const project = await adminPage.locator('select[name="project_id"] option').first().getAttribute('value');
    const response = await adminPage.request.post('/heads', {
      form: {
        csrf: await csrf(adminPage),
        project_id: project ?? '1',
        name: `Bad Due ${runId}`,
        due_day: '32',
        active: 'on',
        sort_order: '0'
      }
    });
    expect(response.status()).toBe(400);
  });

  test('ISS-021 rejects case-only duplicate project names', async ({ adminPage, runId }) => {
    const name = `Case Project ${runId}`;
    await addProject(adminPage, name);
    const response = await adminPage.request.post('/projects', {
      form: { csrf: await csrf(adminPage), name: name.toLowerCase(), active: 'on', sort_order: '0' }
    });
    expect(response.status()).toBe(400);
    expect(await response.text()).toContain('already exists');
  });

  test('ISS-022 rejects whitespace-only user names', async ({ adminPage, runId }) => {
    await adminPage.goto('/users');
    const response = await adminPage.request.post('/users', {
      form: {
        csrf: await csrf(adminPage),
        email: `blank-${runId}@example.test`,
        name: '   ',
        role: 'data_entry',
        password: 'BlankPassword42',
        active: 'on'
      }
    });
    expect(response.status()).toBe(400);
  });

  test('ISS-023 downloads authenticated attachment bytes', async ({ adminPage, runId }, testInfo) => {
    const request = await createApprovedRequest(adminPage, runId, { amount: '10.00' });
    const proof = proofFile(testInfo, 'download-proof.pdf', validProofPdf);
    await settlePayment(adminPage, request.id, {
      amount: '10.00',
      paidOn: today(),
      attachment: proof
    });
    // The proof list is .file-row with its own Download link; the old detail
    // screen's bare filename link belongs to a payment with no request behind
    // it, and this product no longer creates one.
    const file = adminPage.locator('.file-row', { hasText: 'download-proof.pdf' });
    await expect(file).toBeVisible();
    const pending = adminPage.waitForEvent('download');
    await file.getByRole('link', { name: 'Download' }).click();
    expect((await pending).suggestedFilename()).toBe('download-proof.pdf');
  });

  // The upload moved with the rest of payment entry: a linked payment is
  // immutable, so its detail screen offers no upload form, and the advice is
  // attached while the payment is being recorded instead. What ISS-024 actually
  // guards — that attaching a file is written into the trail and not silently
  // absorbed — is unchanged, and is asserted on the trail that now spans the
  // request and the payment together.
  test('ISS-024 includes attachment uploads in the payment trail', async ({ adminPage, runId }, testInfo) => {
    const request = await createApprovedRequest(adminPage, runId, { amount: '10.00' });
    const proof = proofFile(testInfo, 'timeline-proof.pdf', validProofPdf);
    await settlePayment(adminPage, request.id, {
      amount: '10.00',
      paidOn: today(),
      attachment: proof
    });
    const trail = adminPage.locator('ol.thread');
    await expect(trail).toContainText('Uploaded attachment timeline-proof.pdf');
    await expect(trail).toContainText('attached proof of payment');
  });

  // No mutation control is offered where mutation is refused. A payment made
  // against a request cannot be voided (voiding would leave the request
  // completed with nothing paid), and nothing can create a payment without a
  // request (POST /payments answers 400 without a request_id), so the rule is
  // asserted on the payment that does exist, screen and route alike.
  test('ISS-025 offers no attachment or void mutation on a payment that cannot be mutated', async ({ adminPage, runId }) => {
    const request = await createApprovedRequest(adminPage, runId, { amount: '60.00' });
    const paymentPath = await settlePayment(adminPage, request.id, { amount: '60.00', paidOn: today() });

    await expect(adminPage.locator('.card-head .pill', { hasText: 'Read-only' })).toBeVisible();
    await expect(adminPage.getByRole('button', { name: 'Upload' })).toHaveCount(0);
    await expect(adminPage.getByRole('button', { name: 'Void' })).toHaveCount(0);
    await expect(adminPage.getByRole('link', { name: 'Edit' })).toHaveCount(0);
    await expect(adminPage.locator('input[name="attachment"]')).toHaveCount(0);

    // The ledger row agrees: View, and no Remove disclosure to open.
    await adminPage.goto(`/payments?month=${thisMonth()}`);
    const row = adminPage.locator('tr').filter({ has: adminPage.locator(`a[href="${paymentPath}"]`) });
    await expect(row.getByRole('link', { name: 'View' })).toBeVisible();
    await expect(row.getByRole('link', { name: 'Edit' })).toHaveCount(0);
    await expect(row.locator('details.inline-danger')).toHaveCount(0);

    // And the route itself, in case a control is ever put back by accident. The
    // CSRF token is read from its cookie because this screen carries no form to
    // read it from — that is the whole point of the test.
    const token = (await adminPage.context().cookies()).find(cookie => cookie.name === 'fervid_csrf')?.value ?? '';
    expect(token).not.toBe('');
    const refused = await adminPage.request.post(`${paymentPath}/void`, {
      form: { csrf: token, reason: 'Regression void' }
    });
    expect(refused.status()).toBe(400);
    expect(await refused.text()).toContain('cannot be voided');
  });

  test('ISS-026 treats percent and underscore as literal search characters', async ({ adminPage, runId }) => {
    const month = thisMonth();
    const literal = `Literal%_${runId}`;
    // The payee is the request's, not the payment's — it is a hidden input
    // copied from the approved request, and a vendor request stores it as
    // vendor_id. That snapshot column is empty on every payment this journey
    // produces, so the same literal is also given to the reference, which the
    // ledger does carry and does search. Both halves exercise the same
    // escaping: SearchVendors finds the vendor by its literal name, and
    // ListPayments must match "%_" as two characters.
    const marked = await createApprovedRequest(adminPage, runId, { amount: '10.00', payee: literal });
    const plain = await createApprovedRequest(adminPage, runId, { amount: '10.00' });
    const markedPath = await settlePayment(adminPage, marked.id, {
      amount: '10.00',
      paidOn: today(),
      reference: literal
    });
    const plainPath = await settlePayment(adminPage, plain.id, {
      amount: '10.00',
      paidOn: today(),
      reference: `REF-${runId}`
    });
    await adminPage.goto(`/payments?month=${month}&q=%25_`);
    // A ledger row links to its payment twice — the Project / Head cell and the
    // View button — so assert on the row, not on the href.
    const markedRow = adminPage.locator('tr').filter({ has: adminPage.locator(`a[href="${markedPath}"]`) });
    await expect(markedRow).toHaveCount(1);
    await expect(markedRow).toBeVisible();
    await expect(adminPage.getByText(literal).first()).toBeVisible();
    // The row without the literal is what proves the escaping: unescaped, "%_"
    // is a wildcard that matches every payment in the month, including this one.
    await expect(adminPage.locator(`a[href="${plainPath}"]`)).toHaveCount(0);
  });

  test('ISS-027 contains wide tables without page-level mobile overflow', async ({ adminPage }) => {
    await adminPage.setViewportSize({ width: 390, height: 844 });
    for (const path of ['/months', '/projects', '/heads', '/users', '/audit', '/reports/heads?from=2026-07&to=2026-07', '/backups']) {
      await adminPage.goto(path);
      const sizes = await adminPage.evaluate(() => ({
        document: document.documentElement.scrollWidth,
        viewport: window.innerWidth
      }));
      expect(sizes.document).toBeLessThanOrEqual(sizes.viewport);
      await expect(adminPage.locator('.table-wrap')).toBeVisible();
    }
  });

  test('ISS-028 renders human-readable payment mode labels', async ({ adminPage, runId }) => {
    const request = await createApprovedRequest(adminPage, runId, { amount: '10.00' });
    await settlePayment(adminPage, request.id, {
      amount: '10.00',
      paidOn: today(),
      mode: 'neft'
    });
    await expect(adminPage.locator('dd', { hasText: 'NEFT' }).first()).toBeVisible();
  });

  test('ISS-029 gives project subtotal bars their utilization status', async ({ adminPage, runId }) => {
    // A project's subtotal is unbudgeted only when none of its heads has a
    // budget in the month. Every payment is dated today and the grid spec has
    // already budgeted Operations for this month, so the spend goes to People,
    // which no spec budgets.
    const request = await createApprovedRequest(adminPage, runId, { amount: '10.00', head: 'People / Staff Welfare' });
    await settlePayment(adminPage, request.id, { amount: '10.00', paidOn: today() });
    await adminPage.goto(`/grid?month=${thisMonth()}`);
    await expect(adminPage.locator('tr.project-row .vbar.is-unbudgeted').first()).toBeVisible();
  });

  // Proof of absence: there is no "Save and add another". A payment exists only
  // against the approved request it settles, one request takes exactly one
  // payment, and the request leaves the queue the moment it is paid, so there
  // is nothing to add another of.
  test('ISS-030 no longer offers Save and add another, because one request takes one payment', async ({ adminPage: admin, runId }) => {
    const request = await createApprovedRequest(admin, runId, { amount: '10.00' });
    // The admin raised it, so an accountant records it (ruling R3-5).
    const adminPage = await payerPage(admin);
    await openPaymentEntry(adminPage, request.id);
    await expect(adminPage.getByRole('button', { name: 'Save and add another' })).toHaveCount(0);
    await expect(adminPage.getByRole('button', { name: 'Save Payment' })).toHaveCount(0);
    // What the screen offers instead: one confirmation, and nothing written
    // before it.
    await expect(adminPage.getByRole('button', { name: /Payment settled/ })).toBeVisible();

    // The other way in is the picker, which is a list of approved requests
    // rather than a form, so there is nothing to save twice there either.
    await adminPage.goto('/payments/new');
    await expect(adminPage.getByRole('heading', { name: 'Which approved request is this for?' })).toBeVisible();
    await expect(adminPage.getByRole('button', { name: 'Save and add another' })).toHaveCount(0);
  });

  test('ISS-031 lists backup history newest first', async ({ adminPage }) => {
    await adminPage.goto('/backups');
    adminPage.on('dialog', dialog => dialog.accept());
    await adminPage.getByRole('button', { name: 'Create Backup' }).click();
    await adminPage.getByRole('button', { name: 'Create Backup' }).click();
    const names = await adminPage.locator('tbody tr td:first-child').allTextContents();
    expect(names).toEqual([...names].sort().reverse());
  });

  test('ISS-032 exposes login errors through an assertive alert', async ({ page }) => {
    await page.goto('/login');
    await page.getByLabel('Email').fill('bad@example.test');
    await page.getByLabel('Password').fill('BadPassword42');
    await page.getByRole('button', { name: 'Login' }).click();
    const alert = page.getByRole('alert');
    await expect(alert).toBeVisible();
    await expect(alert).toHaveAttribute('aria-live', 'assertive');
  });

  test('ISS-033 does not publish default administrator credentials', async ({ page }) => {
    await page.goto('/login');
    await expect(page.locator('body')).not.toContainText('TestAdmin12345');
    await expect(page.getByLabel('Email')).toHaveValue('');
  });

  test('ISS-034 aligns sticky grid columns without clipping due badges', async ({ adminPage }) => {
    for (const width of [1440, 390]) {
      await adminPage.setViewportSize({ width, height: 1000 });
      await adminPage.goto('/grid?month=2026-07');
      const geometry = await adminPage.locator('table.matrix').evaluate(table => {
        const rect = (selector: string) =>
          (table.querySelector(selector) as HTMLElement).getBoundingClientRect();
        const project = rect('th.project-col');
        const head = rect('th.head-col');
        const due = rect('tbody td.due');
        const pillsContained = [...table.querySelectorAll<HTMLElement>('tbody td.due')].every(cell => {
          const cellRect = cell.getBoundingClientRect();
          const pillRect = cell.querySelector<HTMLElement>('.duepill')!.getBoundingClientRect();
          return pillRect.left >= cellRect.left && pillRect.right <= cellRect.right;
        });
        return {
          projectToHeadGap: head.left - project.right,
          headDueOverlap: head.right - due.left,
          pillsContained
        };
      });
      expect(Math.abs(geometry.projectToHeadGap), `${width}px Project/Head boundary`).toBeLessThanOrEqual(1);
      expect(Math.abs(geometry.headDueOverlap), `${width}px Head/Due boundary`).toBeLessThanOrEqual(1);
      expect(geometry.pillsContained, `${width}px Due badge containment`).toBe(true);
    }
  });
});

test.describe('responsive and visual smoke', () => {
  test('core pages render at desktop and mobile dimensions', async ({ adminPage }, testInfo) => {
    for (const [name, size] of Object.entries({ desktop: { width: 1440, height: 1000 }, mobile: { width: 390, height: 844 } })) {
      await adminPage.setViewportSize(size);
      await adminPage.goto('/grid?month=2026-07');
      await expect(adminPage.getByRole('heading', { name: 'Variance grid' })).toBeVisible();
      await adminPage.screenshot({ path: testInfo.outputPath(`grid-${name}.png`), fullPage: true });
    }
  });

  test('payment upload control accepts a file and retains visual evidence', async ({ adminPage: admin, runId }, testInfo) => {
    const request = await createApprovedRequest(admin, runId, { amount: '10.00' });
    // The admin raised it, so an accountant records it (ruling R3-5).
    const adminPage = await payerPage(admin);
    await openPaymentEntry(adminPage, request.id);
    await fillPaymentEntry(adminPage, { amount: '10.00', paidOn: '2024-09-15', reference: `UTR-${runId}` });
    // The uploader is a hidden <input type="file"> inside <label class="uploader">
    // with no accessible name at all, so getByLabel('Attachment') finds nothing
    // on this screen. setInputFiles works on a hidden input.
    const file = adminPage.locator('input[name="attachment"]');
    await file.setInputFiles({
      name: 'receipt.pdf',
      mimeType: 'application/pdf',
      buffer: Buffer.from('%PDF-1.4\nreceipt\n%%EOF')
    });
    await expect(file).toHaveValue(/receipt\.pdf$/);
    await adminPage.screenshot({ path: testInfo.outputPath('payment-upload-form.png'), fullPage: true });
  });
});
