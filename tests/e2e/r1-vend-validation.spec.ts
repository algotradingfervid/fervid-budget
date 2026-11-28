import { expect, test } from './fixtures';

/**
 * R1-4 (ADM-04, INP-02): the vendor form refuses malformed statutory and bank
 * values. Each bad field is marked, the summary links to it, and everything
 * typed is still there; correcting the values saves the vendor.
 */
test.describe('vendor field validation', () => {
  test('bad PAN, TDS rate, account number and IFSC are refused field by field', async ({ adminPage, runId }) => {
    const page = adminPage;
    const name = `Validation Supplier ${runId}`;
    await page.goto('/vendors/new');
    await page.getByLabel('Vendor name').fill(name);
    await page.getByLabel('PAN', { exact: true }).fill('garbage');
    await page.getByLabel('Default TDS rate').fill('250');
    await page.getByLabel('Account number').fill('12ab');
    await page.getByLabel('IFSC').fill('HDFC1234567');
    await page.getByRole('button', { name: 'Save vendor' }).click();

    const summary = page.locator('.alert.error', { hasText: 'Correct these fields' });
    await expect(summary).toBeVisible();
    await expect(summary.getByRole('link')).toHaveCount(4);
    await expect(page.getByLabel('PAN', { exact: true })).toHaveAttribute('aria-invalid', 'true');
    await expect(page.getByLabel('PAN', { exact: true })).toHaveValue('garbage');
    await expect(page.locator('#v-pan-error')).toContainText('five letters, four digits and a letter');
    await expect(page.getByLabel('Default TDS rate')).toHaveValue('250');
    await expect(page.locator('#v-rate-error')).toBeVisible();
    await expect(page.locator('#b-acc-error')).toContainText('9 to 18 digits');
    await expect(page.locator('#b-ifsc-error')).toBeVisible();
    await expect(page.getByLabel('Vendor name')).toHaveValue(name);

    // Positive control: corrected values save, PAN and IFSC upper-cased.
    await page.getByLabel('PAN', { exact: true }).fill('aabcs1429b');
    await page.getByLabel('Default TDS rate').fill('2%');
    await page.getByLabel('Account number').fill('50200041294471');
    await page.getByLabel('IFSC').fill('hdfc0000521');
    await page.getByRole('button', { name: 'Save vendor' }).click();
    await expect(page).toHaveURL(/\/vendors\/\d+$/);
    await expect(page.getByLabel('PAN', { exact: true })).toHaveValue('AABCS1429B');
    await expect(page.getByLabel('IFSC')).toHaveValue('HDFC0000521');
  });
});
