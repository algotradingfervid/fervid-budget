import { expect, test } from './fixtures';

/**
 * Leak fix d-L08: "+ Add a new vendor" in the request form's vendor picker
 * opens the vendor form with the typed name, and saving brings the person back
 * to the request form with the new vendor chosen and what they had typed put
 * back. No request exists until they submit it.
 */
test('adding a vendor from the request form returns to it with the vendor chosen', async ({ adminPage: page, runId }) => {
  const vendor = `Zeta Works ${runId}`;
  const title = `Inline vendor ${runId}`;
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(title);
  await page.locator('#amount').fill('777');
  const project = page.locator('#project');
  const projectValue = await project.locator('option:not([value=""])').first().getAttribute('value');
  await project.selectOption(projectValue!);
  const head = page.locator('#head option:not([value=""])').first();
  await expect(head).toBeAttached();
  const headValue = await head.getAttribute('value');
  await page.locator('#head').selectOption(headValue!);

  await page.locator('#vendor').pressSequentially(vendor);
  const add = page.locator('#vendor-options a.co-add');
  await expect(add).toHaveAttribute('href', /return=%2Frequests%2Fnew%3Ftype%3Dvendor_invoice/);
  await add.click();

  await expect(page).toHaveURL(/\/vendors\/new\?/);
  await expect(page.getByLabel('Vendor name')).toHaveValue(vendor);
  await page.getByLabel('Type').selectOption('company');
  await page.getByRole('button', { name: 'Save and return to the request' }).click();

  await expect(page).toHaveURL(/\/requests\/new\?type=vendor_invoice&vendor_id=\d+$/);
  await expect(page.locator('#vendor')).toHaveValue(vendor);
  await expect(page.locator('#vendor-id')).not.toHaveValue('0');
  await expect(page.locator('#short-title')).toHaveValue(title);
  await expect(page.locator('#amount')).toHaveValue(/^777/);
  await expect(page.locator('#project')).toHaveValue(projectValue!);
  await expect(page.locator('#head')).toHaveValue(headValue!);

  // Nothing was raised: the request list does not have it.
  await page.goto(`/requests?tab=all&q=${encodeURIComponent(title)}`);
  await expect(page.locator('main')).not.toContainText(title);
});
