import type { Browser, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, capturePageErrors, createUser, login, today } from './fixtures';

/**
 * CR-03/05 · the live wording fervid-app.js gives the Accounts screens while
 * someone types (mock-up B2 and D). The server renders neither state; only
 * the script does, so these are its tests:
 *
 *   on the review page, a deduction equal to the approved amount turns the
 *   amount red and says what share it is ("This is 100% …");
 *   on payment entry, a bank amount above the net shows the ✕ banner in the
 *   Wording table's words and hides the "You will be asked…" note.
 *
 * Accounts review is one app-wide switch that every other spec expects off,
 * so afterAll turns it off again, and it deactivates the Accounts Manager it
 * made: accounts-manager.spec's first test needs a database where no active
 * user but an admin holds that role, so the two run in either order.
 */

type Person = { email: string; name: string; password: string };

async function signIn(browser: Browser, who: Person) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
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

test.describe.serial('CR-03/05 · Accounts review client-side wording', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'One app-wide switch.');
  });

  let am: Person | undefined;

  test.afterAll(async ({ browser }) => {
    const context = await browser.newContext();
    try {
      const page = await context.newPage();
      await login(page, admin.email, admin.password);
      await setReviewSwitch(page, false);
      await expect(page.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).not.toBeChecked();
      if (am) {
        await page.goto(`/users?q=${encodeURIComponent(am.email)}`);
        await page.locator('tr', { hasText: am.email }).getByRole('button', { name: 'Edit' }).click();
        const sheet = page.locator('.overlay:not([hidden])');
        await sheet.getByRole('checkbox', { name: 'Active' }).uncheck();
        await sheet.getByRole('button', { name: 'Save user' }).click();
        // A deactivation that strands work asks to be confirmed first.
        const confirm = page.locator('form input[name="confirm"]');
        if (await confirm.count()) {
          await confirm.check();
          await page.getByRole('button', { name: 'Deactivate anyway' }).click();
        }
        await page.goto(`/users?q=${encodeURIComponent(am.email)}`);
        await expect(page.locator('tr', { hasText: am.email }).locator('[data-label="Status"]')).toHaveText('Inactive');
      }
    } finally {
      await context.close();
    }
  });

  test('a deduction equal to the gross and a bank amount over the net are worded live', async ({ browser, adminPage, runId }) => {
    test.setTimeout(120_000);
    const manager = await createUser(adminPage, 'CliMgr', runId, [/^Manager/]);
    const colleague = await createUser(adminPage, 'CliAcc', runId, [/^Accounts —/]);
    const requester = await createUser(adminPage, 'CliReq', runId, [/^Requester/]);
    am = await createUser(adminPage, 'CliAm', runId, [/^Accounts Manager/]);
    await setReviewSwitch(adminPage, true);
    await expect(adminPage.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).toBeChecked();

    const project = `Cli Site ${runId}`;
    const head = `Cli Works ${runId}`;
    const vendor = `Cli Vendor ${runId}`;
    await adminPage.goto('/projects');
    await adminPage.locator('form[action="/projects"]').getByLabel('Project name').fill(project);
    await adminPage.locator('form[action="/projects"]').getByRole('button', { name: 'Add Project' }).click();
    await adminPage.goto('/heads');
    const heads = adminPage.locator('form[action="/heads"]');
    await heads.getByLabel('Project').selectOption({ label: project });
    await heads.getByLabel('Head name').fill(head);
    await heads.getByRole('button', { name: 'Add Head' }).click();
    await adminPage.goto('/vendors/new');
    await adminPage.getByLabel('Vendor name').fill(vendor);
    await adminPage.getByLabel('Type').selectOption('company');
    await adminPage.getByLabel('TDS section').selectOption('194C');
    await adminPage.getByLabel('Default TDS rate').fill('2%');
    await adminPage.getByRole('button', { name: 'Save vendor' }).click();
    await adminPage.waitForURL(url => !url.pathname.endsWith('/vendors/new'));

    const req = await signIn(browser, requester);
    await req.goto('/requests/new?type=vendor_invoice');
    await req.getByLabel('Short title').fill(`Wiring ${runId}`);
    await req.locator('#project').selectOption({ label: project });
    await req.locator('#head').selectOption({ label: `${project} / ${head}` });
    await req.locator('select#vendor').selectOption({ label: vendor });
    await req.getByLabel('Amount').fill('100000');
    await req.getByLabel('Invoice number').fill(`INV-CLI-${runId}`);
    await req.getByLabel('Invoice date').fill(today());
    await req.getByLabel('Purpose').fill('Panel wiring.');
    await req.getByLabel('Approver').selectOption({ label: manager.name });
    await req.getByRole('button', { name: 'Submit request' }).click();
    await expect(req).toHaveURL(/\/requests\/\d+\/submitted$/);
    const id = Number(new URL(req.url()).pathname.split('/')[2]);
    await approveOnSheet(await signIn(browser, manager), id, '100000');

    // B2 · the review page: the deduction equals the gross.
    const amPage = await signIn(browser, am!);
    const amErrors = capturePageErrors(amPage);
    await amPage.goto(`/requests/${id}/accounts-review`);
    const amount = amPage.locator('#ded-rows input[name="ded_amount"]');
    const hint = amPage.locator('[data-line-hint]');
    await expect(hint).toBeHidden();
    await expect(amount).not.toHaveClass(/\bbad\b/);
    await amount.fill('100000');
    await expect(hint).toBeVisible();
    await expect(hint).toHaveText('This is 100% of the approved amount. At 2% it would be ₹2,000.00.');
    await expect(amount).toHaveClass(/\bbad\b/);
    await expect(amount).toHaveAttribute('aria-invalid', 'true');
    await expect(amPage.locator('[data-net]')).toHaveText('₹0.00');
    await expect(amPage.locator('[data-approve-btn]')).toBeDisabled();
    // Back to a real TDS amount: the hint and the red go away.
    await amount.fill('2000');
    await expect(hint).toBeHidden();
    await expect(amount).not.toHaveClass(/\bbad\b/);
    await amPage.getByRole('radio', { name: 'Deduct from this payment' }).check();
    await amPage.locator('.picker label.pk', { hasText: colleague.name }).click();
    await amPage.getByRole('button', { name: /^Approve & assign to / }).click();
    await expect(amPage).toHaveURL(new RegExp(`/accounts-review\\?assigned=${id}$`));
    expect(amErrors).toEqual([]);

    // D · payment entry: the bank amount goes over the net.
    const col = await signIn(browser, colleague);
    const colErrors = capturePageErrors(col);
    await col.goto(`/payments/new?request=${id}`);
    const banner = col.locator('#diff-banner');
    await expect(banner).toHaveClass(/\bgood\b/);
    await col.getByLabel('Amount sent to the bank').fill('99000');
    await expect(col.locator('#diff-text')).toHaveText('₹99,000.00 is more than the net to transfer of ₹98,000.00.');
    await expect(banner).toHaveClass(/\bbad\b/);
    await expect(banner.locator('.b-ico')).toHaveText('✕');
    await expect(col.locator('#diff-note')).toBeHidden();
    // Below the net is the installment path: the note asks about it.
    await col.getByLabel('Amount sent to the bank').fill('90000');
    await expect(banner).toHaveClass(/\bwarn\b/);
    await expect(col.locator('#diff-note')).toHaveText('You will be asked whether this settles the obligation in full or leaves a balance due.');
    // Equal to the net: the tick and the completion line.
    await col.getByLabel('Amount sent to the bank').fill('98000');
    await expect(col.locator('#diff-text')).toHaveText('Matches the net to transfer');
    await expect(banner.locator('.b-ico')).toHaveText('✓');
    await expect(col.locator('#diff-note')).toContainText('The request will complete at ₹1,00,000.00');
    expect(colErrors).toEqual([]);
  });
});
