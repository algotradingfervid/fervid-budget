import type { Browser, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, capturePageErrors, createUser, login, today, pickVendor } from './fixtures';

/**
 * R3 QUA-06 · on the real Accounts review approve form, the live net reads a
 * deduction amount the way the server's parseSigned does (money.ParsePaise
 * behind an optional "-"), so the screen never shows a net, or an enabled
 * "Approve & assign", for an amount the server refuses: such an amount counts
 * for nothing in the net, as in the server's own summary, and the button says
 * why it is refused. The same inputs are pinned on the server side by
 * TestSearchDeductionParseMatchesServer (internal/app).
 *
 * Accounts review is one app-wide switch every other spec expects off, so
 * afterAll turns it off again and deactivates the Accounts Manager made here,
 * as accounts-review-client.spec does.
 */
const unreadable = "Enter each deduction's amount in rupees, for example 2,000.";
const refused = [
  '0x10', 'Infinity', '1.005', '2,0,0,0', '1 000', '−5', '0', 'abc',
  '﻿5', '5﻿', '₹﻿5', '₹₹5', '1000000000.01', '1e10',
];
const cases: { typed: string; net: string; why: string }[] = [
  ...refused.map((typed) => ({ typed, net: '₹1,00,000.00', why: unreadable })),
  // Accepted spellings (positive controls).
  { typed: '2,000', net: '₹98,000.00', why: '' },
  { typed: '₹2,000.50', net: '₹97,999.50', why: '' },
  { typed: '1e3', net: '₹99,000.00', why: '' },
  { typed: '12,345', net: '₹87,655.00', why: '' },
  { typed: '\u00855', net: '₹99,995.00', why: '' },
  { typed: '5\u0085', net: '₹99,995.00', why: '' },
  { typed: ' 2,000 ', net: '₹98,000.00', why: '' },
  { typed: '-5', net: '₹1,00,005.00', why: "A deduction can't be negative." },
  { typed: '-\u00855', net: '₹1,00,005.00', why: "A deduction can't be negative." },
];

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

test.describe.serial('R3 QUA-06 · the deduction net on the Accounts review form', () => {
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

  test('the live net reads a deduction exactly as the server does', async ({ browser, adminPage, runId }) => {
    test.setTimeout(120_000);
    const manager = await createUser(adminPage, 'DedMgr', runId, [/^Manager/]);
    const colleague = await createUser(adminPage, 'DedAcc', runId, [/^Accounts —/]);
    const requester = await createUser(adminPage, 'DedReq', runId, [/^Requester/]);
    am = await createUser(adminPage, 'DedAm', runId, [/^Accounts Manager/]);
    await setReviewSwitch(adminPage, true);
    await expect(adminPage.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).toBeChecked();

    const project = `Ded Site ${runId}`;
    const head = `Ded Works ${runId}`;
    const vendor = `Ded Vendor ${runId}`;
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
    await adminPage.getByRole('button', { name: 'Save vendor' }).click();
    await adminPage.waitForURL(url => !url.pathname.endsWith('/vendors/new'));

    const req = await signIn(browser, requester);
    await req.goto('/requests/new?type=vendor_invoice');
    await req.getByLabel('Short title').fill(`Cables ${runId}`);
    await req.locator('#project').selectOption({ label: project });
    await req.locator('#head').selectOption({ label: `${project} / ${head}` });
    await pickVendor(req, vendor);
    await req.getByLabel('Amount').fill('100000');
    await req.getByLabel('Invoice number').fill(`INV-DED-${runId}`);
    await req.getByLabel('Invoice date').fill(today());
    await req.getByLabel('Purpose').fill('Cabling.');
    await req.getByLabel('Approver').selectOption({ label: manager.name });
    await req.getByRole('button', { name: 'Submit request' }).click();
    await expect(req).toHaveURL(/\/requests\/\d+\/submitted$/);
    const id = Number(new URL(req.url()).pathname.split('/')[2]);
    await approveOnSheet(await signIn(browser, manager), id, '100000');

    const amPage = await signIn(browser, am!);
    const errors = capturePageErrors(amPage);
    await amPage.goto(`/requests/${id}/accounts-review`);
    await amPage.getByRole('radio', { name: 'Deduct from this payment' }).check();
    await amPage.locator('.picker label.pk', { hasText: colleague.name }).click();
    const amount = amPage.locator('#ded-rows input[name="ded_amount"]').first();
    const net = amPage.locator('[data-net]');
    const button = amPage.locator('[data-approve-btn]');
    const why = amPage.locator('[data-approve-why]');
    for (const c of cases) {
      await amount.fill(c.typed);
      await expect(net, `net for ${JSON.stringify(c.typed)}`).toHaveText(c.net);
      await expect(why, `reason for ${JSON.stringify(c.typed)}`).toHaveText(c.why);
      if (c.why) await expect(button, `button for ${JSON.stringify(c.typed)}`).toBeDisabled();
      else await expect(button, `button for ${JSON.stringify(c.typed)}`).toBeEnabled();
    }
    expect(errors).toEqual([]);
  });
});
