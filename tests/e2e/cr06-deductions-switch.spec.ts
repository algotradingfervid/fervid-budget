import type { Browser, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, capturePageErrors, createUser, login, today } from './fixtures';

/**
 * CR-06 · the "deductions applicable" switch on Accounts review, driven in the
 * browser on desktop and phone:
 *
 *   a TDS vendor opens on "Deduct" with the suggestion; "No deductions" hides
 *   the editor and shows net = gross, and switching back keeps the line;
 *   approving on "No deductions" transfers the full amount;
 *   a vendor with no TDS opens on "No deductions"; "Deduct" with only a blank
 *   row is refused on the field (D3) with the first Amount focused.
 *
 * Accounts review is one app-wide switch that every other spec expects off,
 * so afterAll turns it off and deactivates the Accounts Manager it made
 * (accounts-manager.spec's first test needs no active non-admin holder).
 */

type Person = { email: string; name: string; password: string };

const NONE = 'No deductions — transfer the full amount';
const DEDUCT = 'Deduct from this payment';

/** Setup pages work at desktop width; `device` keeps the project's own. */
async function signIn(browser: Browser, who: Person, device = false) {
  const context = await browser.newContext(device ? {} : { viewport: { width: 1280, height: 900 } });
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

async function addVendor(page: Page, name: string, tds: boolean) {
  await page.goto('/vendors/new');
  await page.getByLabel('Vendor name').fill(name);
  await page.getByLabel('Type').selectOption('company');
  if (tds) {
    await page.getByLabel('TDS section').selectOption('194C');
    await page.getByLabel('Default TDS rate').fill('2%');
  }
  await page.getByRole('button', { name: 'Save vendor' }).click();
  await page.waitForURL(url => !url.pathname.endsWith('/vendors/new'));
}

async function raiseInvoice(page: Page, o: { title: string; project: string; head: string; vendor: string; approver: string; invoice: string }) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill(o.title);
  await page.locator('#project').selectOption({ label: o.project });
  await page.locator('#head').selectOption({ label: `${o.project} / ${o.head}` });
  await page.locator('select#vendor').selectOption({ label: o.vendor });
  await page.getByLabel('Amount').fill('100000');
  await page.getByLabel('Invoice number').fill(o.invoice);
  await page.getByLabel('Invoice date').fill(today());
  await page.getByLabel('Purpose').fill('Works for the month.');
  await page.getByLabel('Approver').selectOption({ label: o.approver });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

test.describe.serial('CR-06 · the deductions switch on Accounts review', () => {
  let am: Person | undefined;

  test.afterAll(async ({ browser }) => {
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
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

  test('the switch hides the editor, keeps typed lines, approves at the full amount and refuses a blank "Deduct"', async ({
    browser,
    adminPage,
    runId
  }, testInfo) => {
    test.setTimeout(180_000);
    const tag = `${runId}${testInfo.project.name === 'chromium' ? 'd' : 'm'}`;
    const manager = await createUser(adminPage, 'SwMgr', tag, [/^Manager/]);
    const colleague = await createUser(adminPage, 'SwAcc', tag, [/^Accounts —/]);
    const requester = await createUser(adminPage, 'SwReq', tag, [/^Requester/]);
    am = await createUser(adminPage, 'SwAm', tag, [/^Accounts Manager/]);
    await setReviewSwitch(adminPage, true);
    await expect(adminPage.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).toBeChecked();

    const project = `Sw Site ${tag}`;
    const head = `Sw Works ${tag}`;
    await adminPage.goto('/projects');
    await adminPage.locator('form[action="/projects"]').getByLabel('Project name').fill(project);
    await adminPage.locator('form[action="/projects"]').getByRole('button', { name: 'Add Project' }).click();
    await adminPage.goto('/heads');
    const heads = adminPage.locator('form[action="/heads"]');
    await heads.getByLabel('Project').selectOption({ label: project });
    await heads.getByLabel('Head name').fill(head);
    await heads.getByRole('button', { name: 'Add Head' }).click();
    const tdsVendor = `Sw TDS Vendor ${tag}`;
    const plainVendor = `Sw Plain Vendor ${tag}`;
    await addVendor(adminPage, tdsVendor, true);
    await addVendor(adminPage, plainVendor, false);

    const req = await signIn(browser, requester);
    const mgr = await signIn(browser, manager);
    const withTds = await raiseInvoice(req, { title: `Wiring ${tag}`, project, head, vendor: tdsVendor, approver: manager.name, invoice: `INV-SW1-${tag}` });
    const plain = await raiseInvoice(req, { title: `Chairs ${tag}`, project, head, vendor: plainVendor, approver: manager.name, invoice: `INV-SW2-${tag}` });
    await approveOnSheet(mgr, withTds, '100000');
    await approveOnSheet(mgr, plain, '100000');

    const amPage = await signIn(browser, am, true);
    if (testInfo.project.name !== 'chromium') {
      expect(await amPage.evaluate(() => window.innerWidth)).toBeLessThan(500);
    }
    const errors = capturePageErrors(amPage);
    const none = amPage.getByRole('radio', { name: NONE });
    const deduct = amPage.getByRole('radio', { name: DEDUCT });
    const editor = amPage.locator('[data-deductions-editor]');
    const amount = amPage.locator('#ded-rows .ded-row').first().getByLabel('Amount');
    const net = amPage.locator('[data-net]');

    // D1: the TDS vendor opens on "Deduct" with the suggested line.
    await amPage.goto(`/requests/${withTds}/accounts-review`);
    await expect(deduct).toBeChecked();
    await expect(editor).toBeVisible();
    await expect(amount).toHaveValue(/^2,?000$/);
    await expect(net).toHaveText('₹98,000.00');

    // "No deductions": the editor is hidden, the net is the gross.
    await none.check();
    await expect(editor).toBeHidden();
    await expect(editor).toHaveAttribute('aria-hidden', 'true');
    await expect(net).toHaveText('₹1,00,000.00');
    await expect(amPage.locator('[data-ded-summary] .cmp-row')).toHaveCount(0);
    await expect(none).toBeFocused();

    // Back to "Deduct": the line is still there and counts again.
    await deduct.check();
    await expect(editor).toBeVisible();
    await expect(editor).not.toHaveAttribute('aria-hidden', /.*/);
    await expect(amount).toHaveValue(/^2,?000$/);
    await expect(net).toHaveText('₹98,000.00');

    // Approve on "No deductions": the full amount, no deduction saved.
    await none.check();
    await amPage.locator('.picker label.pk', { hasText: colleague.name }).click();
    await amPage.getByRole('button', { name: `Approve & assign to ${colleague.name.split(' ')[0]}` }).click();
    await expect(amPage).toHaveURL(new RegExp(`/accounts-review\\?assigned=${withTds}$`));
    await amPage.goto(`/requests/${withTds}`);
    const thread = amPage.locator('body');
    await expect(thread).toContainText(`${am.name} approved it for payment and assigned it to ${colleague.name}`);
    await expect(thread).not.toContainText('approved it for payment with TDS');

    // D1: a vendor with no TDS opens on "No deductions".
    await amPage.goto(`/requests/${plain}/accounts-review`);
    await expect(none).toBeChecked();
    await expect(editor).toBeHidden();
    await expect(net).toHaveText('₹1,00,000.00');

    // D3: "Deduct" with only the blank row is refused on the field.
    await deduct.check();
    await expect(editor).toBeVisible();
    await expect(amPage.locator('#ded-rows .ded-row')).toHaveCount(1);
    await expect(amount).toHaveValue('');
    await amPage.locator('.picker label.pk', { hasText: colleague.name }).click();
    await amPage.getByRole('button', { name: `Approve & assign to ${colleague.name.split(' ')[0]}` }).click();
    await expect(amPage).toHaveURL(new RegExp(`/requests/${plain}/accounts-approve$`));
    const fieldError = amPage.locator('#ded-error');
    await expect(fieldError).toHaveText('Add a deduction, or choose No deductions.');
    await expect(amPage.locator('.banner.bad')).toContainText('You chose to deduct from this payment, but every deduction line is blank. Nothing was saved.');
    await expect(deduct).toBeChecked();
    await expect(editor).toBeVisible();
    await expect(amount).toBeFocused();
    await expect(amount).toHaveAttribute('aria-invalid', 'true');
    await expect(amount).toHaveAttribute('aria-describedby', 'ded-error');
    await expect(amPage.getByRole('button', { name: /^Approve & assign/ })).toBeEnabled();

    // Typing a line clears the message; the net follows it.
    await amount.fill('500');
    await expect(fieldError).toHaveCount(0);
    await expect(amount).not.toHaveAttribute('aria-invalid', /.*/);
    await expect(net).toHaveText('₹99,500.00');
    await amPage.getByRole('button', { name: `Approve & assign to ${colleague.name.split(' ')[0]}` }).click();
    await expect(amPage).toHaveURL(new RegExp(`/accounts-review\\?assigned=${plain}$`));

    // The refusal is answered 400, which Chrome logs as a failed resource.
    expect(errors.filter(e => !e.includes('status of 400'))).toEqual([]);
    for (const p of [req, mgr, amPage]) await p.context().close();
  });
});
