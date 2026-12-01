import { createApprovedRequest, createUser, expect, fixturePassword, login, pickVendor, test } from './fixtures';

/*
 * Round-2 VENDORS fixes, driven in the browser.
 * ADM-08 / R2-19: deactivating a vendor asks first and counts its open
 *   requests; the request screen then says "Vendor inactive".
 * INP-06: a bad GSTIN or email is refused on the form, which keeps what was typed.
 * USR-01 / R2-4: a requester searches vendors by name through the combobox.
 */

async function openVendor(page: import('@playwright/test').Page, name: string) {
  await page.goto(`/vendors?q=${encodeURIComponent(name)}`);
  await page.locator('tbody a', { hasText: name }).first().click();
  await expect(page).toHaveURL(/\/vendors\/\d+$/);
}

test('deactivating a vendor asks first, counts its open requests, and marks them', async ({ adminPage, runId }) => {
  const vendor = `R2 Deactivate ${runId}`;
  const { id, number } = await createApprovedRequest(adminPage, runId, { amount: '1500', payee: vendor });

  await openVendor(adminPage, vendor);
  await adminPage.getByLabel('Status').selectOption('inactive');
  await adminPage.getByRole('button', { name: 'Save vendor' }).click();

  // Nothing is saved yet: the confirmation counts and lists the open request.
  await expect(adminPage.locator('h1')).toHaveText(`Deactivate ${vendor}?`);
  await expect(adminPage.locator('.banner.warn')).toContainText('1 open request names this vendor.');
  await expect(adminPage.locator('.banner.warn')).toContainText('They can still be approved and paid');
  await expect(adminPage.getByRole('link', { name: number })).toBeVisible();
  await adminPage.goto(`/requests/${id}`);
  await expect(adminPage.locator('.dl')).not.toContainText('Vendor inactive');

  // Confirming saves it, and the request screen says so.
  await openVendor(adminPage, vendor);
  await adminPage.getByLabel('Status').selectOption('inactive');
  await adminPage.getByRole('button', { name: 'Save vendor' }).click();
  await adminPage.getByLabel('Deactivate this vendor').check();
  await adminPage.getByRole('button', { name: 'Deactivate anyway' }).click();
  await expect(adminPage).toHaveURL(/\/vendors\/\d+$/);
  await expect(adminPage.locator('.page-banner .sub')).toContainText('Inactive');
  await adminPage.goto(`/requests/${id}`);
  await expect(adminPage.locator('.dl')).toContainText('Vendor inactive');
});

test('a bad GSTIN or email is refused on the vendor form, keeping what was typed', async ({ adminPage, runId }) => {
  const name = `R2 Statutory ${runId}`;
  await adminPage.goto('/vendors/new');
  await adminPage.getByLabel('Vendor name').fill(name);
  await adminPage.getByLabel('GSTIN').fill('ABCDEFGHIJKLMNO');
  // type="email" would stop the browser first; the server check is what this proves.
  await adminPage.locator('#v-email').evaluate((el: HTMLInputElement) => { el.type = 'text'; });
  await adminPage.getByLabel('Email').fill('accounts at example');
  await adminPage.getByRole('button', { name: 'Save vendor' }).click();

  const summary = adminPage.locator('.alert.error');
  await expect(summary).toContainText(/a GSTIN is 15 characters in the form 29AABCS1429B1ZQ/i);
  await expect(summary).toContainText(/enter one email address, such as accounts@example\.com/i);
  await expect(adminPage.getByLabel('Vendor name')).toHaveValue(name);
  await expect(adminPage.getByLabel('GSTIN')).toHaveValue('ABCDEFGHIJKLMNO');

  // Positive control: a real GSTIN and email save.
  await adminPage.getByLabel('GSTIN').fill('29AABCS1429B1ZQ');
  await adminPage.getByLabel('Email').fill('accounts@example.com');
  await adminPage.getByRole('button', { name: 'Save vendor' }).click();
  await expect(adminPage).toHaveURL(/\/vendors\/\d+$/);
});

test('a requester searches vendors by name and sees no other vendor details', async ({ adminPage, browser, runId }) => {
  const vendor = `R2 Search ${runId}`;
  await adminPage.goto('/vendors/new');
  await adminPage.getByLabel('Vendor name').fill(vendor);
  await adminPage.getByLabel('GSTIN').fill('29AACCM7781L1ZR');
  await adminPage.getByLabel('City', { exact: true }).fill('Coimbatore');
  await adminPage.getByRole('button', { name: 'Save vendor' }).click();
  await expect(adminPage).toHaveURL(/\/vendors\/\d+$/);

  const requester = await createUser(adminPage, 'requester', runId, [/^Requester/]);
  const context = await browser.newContext({ viewport: adminPage.viewportSize() ?? undefined });
  const page = await context.newPage();
  try {
    await login(page, requester.email, fixturePassword);
    await page.goto('/requests/new?type=vendor_invoice');
    await page.locator('#vendor').pressSequentially(vendor);
    const option = page.locator('#vendor-options .co', { hasText: vendor }).first();
    await expect(option).toBeVisible();
    await expect(page.locator('#vendor-options')).not.toContainText('29AACCM7781L1ZR');
    await expect(page.locator('#vendor-options')).not.toContainText('Coimbatore');
    await page.locator('#vendor').fill('');
    await pickVendor(page, vendor);
    await expect(page.locator('#vendor')).toHaveValue(vendor);
  } finally {
    await context.close();
  }
});
