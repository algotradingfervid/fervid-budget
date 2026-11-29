import { createApproverUser, createUser, ensureVendor, expect, fixturePassword, login, test } from './fixtures';

/*
 * Round-1 UX fixes on the request forms, driven in the browser.
 * USR-09: the statutory footer never reads "Goes to Choose an approver…".
 * USR-07: a requester's vendor select is required before the form is sent.
 *   Since R2-4 a requester gets the searching combobox like everyone else, so
 *   the select is the no-JavaScript control, and this is driven with scripting off.
 */

test('the statutory footer names the chosen approver, and falls back to the routing text for none', async ({ adminPage, runId }) => {
  const approver = await createApproverUser(adminPage, runId);
  await adminPage.goto('/requests/new?type=statutory');
  const note = adminPage.locator('[data-follows-select="approver"]');
  const select = adminPage.locator('#approver');

  await select.selectOption('');
  await expect(note).toHaveText(/^Goes to your approver for approval, then to Accounts( review)?\.$/);
  await expect(note).not.toContainText('Choose an approver');

  // Positive control: a named approver is still followed.
  await select.selectOption({ label: approver.name });
  await expect(note).toHaveText(new RegExp(`^Goes to ${approver.name} for approval`));

  await select.selectOption('');
  await expect(note).toHaveText(/^Goes to your approver for approval/);
});

test('on an edit screen a blank approver choice names nobody, not the saved approver', async ({ adminPage, runId }) => {
  const approver = await createApproverUser(adminPage, runId);
  await adminPage.goto('/requests/new?type=reimbursement');
  await adminPage.getByLabel('Short title').fill(`Taxi ${runId}`);
  await adminPage.locator('#project').selectOption({ label: 'Operations' });
  await expect(adminPage.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await adminPage.locator('#head').selectOption({ index: 1 });
  await adminPage.getByLabel('Amount').fill('450');
  await adminPage.getByLabel('Expense date').fill('2026-07-18');
  await adminPage.getByLabel('Purpose').fill(`Site visit ${runId}.`);
  await adminPage.getByLabel('Approver').selectOption({ label: approver.name });
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(adminPage.url()).pathname.split('/')[2]);

  await adminPage.goto(`/requests/${id}/edit`);
  const save = adminPage.locator('button[data-follows-select="apr"]');
  await expect(save).toHaveText(`Save and notify ${approver.name}`);
  // The edit select offers no placeholder today, but a blank choice (the
  // statutory edit screen has one) must not keep naming the saved approver.
  await adminPage.locator('#apr').evaluate((el: HTMLSelectElement) => {
    el.add(new Option('Choose an approver', ''), 0);
    el.value = '';
    el.dispatchEvent(new Event('change'));
  });
  await expect(save).toHaveText('Save and notify your approver');
  await expect(adminPage.locator('b[data-follows-select="apr"]')).toHaveText('Editing tells your approver again');
});

test('a requester cannot send a vendor invoice without choosing a vendor', async ({ adminPage, browser, runId }) => {
  await ensureVendor(adminPage, `R1 UX Vendor ${runId}`);
  const requester = await createUser(adminPage, 'requester', runId, [/^Requester/]);
  const context = await browser.newContext({ viewport: adminPage.viewportSize() ?? undefined, javaScriptEnabled: false });
  const page = await context.newPage();
  try {
    await login(page, requester.email, fixturePassword);
    await page.goto('/requests/new?type=vendor_invoice');
    const vendor = page.locator('select#vendor-plain');
    await expect(vendor).toHaveAttribute('required', '');
    expect(await vendor.evaluate((el: HTMLSelectElement) => el.validity.valueMissing)).toBe(true);

    // Positive control: choosing a vendor satisfies it. The GET search box
    // finds it however many vendors the master holds.
    await page.getByLabel('Not listed? Search vendors').fill(`R1 UX Vendor ${runId}`);
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(page).toHaveURL(/vendor_q=/);
    await vendor.selectOption({ label: `R1 UX Vendor ${runId}` });
    expect(await vendor.evaluate((el: HTMLSelectElement) => el.validity.valid)).toBe(true);
  } finally {
    await context.close();
  }
});
