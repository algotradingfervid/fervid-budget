import {
  capturePageErrors,
  createApproverUser,
  ensureVendor,
  expect,
  login,
  pdfUpload,
  test
} from './fixtures';

// R1-7: a request is re-raised once, and the re-raise carries its documents.
// Two tabs on the same rejected request both press "Raise it again"; both land
// on the one new request, which lists the original's attachment.
test('a rejected request re-raised from two tabs makes one request with its attachment', async ({
  adminPage,
  browser,
  runId
}) => {
  const page = adminPage;
  const approver = await createApproverUser(page, runId);
  const payee = await ensureVendor(page, `Payee ${runId}`);

  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill(`Reraise ${runId}`);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: 'Operations / Office Rent' });
  await page.locator('#vendor').pressSequentially(payee);
  await page.locator('#vendor-options .co', { hasText: payee }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.getByLabel('Amount').fill('1500');
  await page.getByLabel('Invoice number').fill(`INV-RR-${runId}`);
  await page.getByLabel('Invoice date').fill('2026-07-18');
  await page.getByLabel('Purpose').fill(`Materials for ${runId}.`);
  await page.locator('#attachment').setInputFiles(pdfUpload(`bill-${runId}.pdf`));
  await page.getByLabel('Approver').selectOption({ label: approver.name });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(page.url()).pathname.split('/')[2]);

  const approverCtx = await browser.newContext();
  try {
    const ap = await approverCtx.newPage();
    await login(ap, approver.email, approver.password);
    await ap.goto(`/requests/${id}`);
    await ap.getByRole('button', { name: 'Reject', exact: true }).click();
    await ap.locator('#rj-reason').fill('Wrong quarter.');
    await ap.getByRole('button', { name: 'Reject permanently' }).click();
    await expect(ap).toHaveURL(/\/approvals$/);
  } finally {
    await approverCtx.close();
  }

  // Two tabs, both showing the rejected request with its button.
  const tabA = page;
  const tabB = await page.context().newPage();
  const failures = capturePageErrors(tabB);
  try {
    await tabA.goto(`/requests/${id}`);
    await tabB.goto(`/requests/${id}`);
    await tabA.getByRole('button', { name: 'Raise it again' }).click();
    await expect(tabA).toHaveURL(/\/requests\/\d+\/submitted$/);
    const first = new URL(tabA.url()).pathname.split('/')[2];
    expect(Number(first)).not.toBe(id);

    await tabB.getByRole('button', { name: 'Raise it again' }).click();
    await expect(tabB).toHaveURL(/\/requests\/\d+\/submitted$/);
    expect(new URL(tabB.url()).pathname.split('/')[2], 'the second tab gets the same new request').toBe(first);
    expect(failures, failures.join('\n')).toEqual([]);

    await tabA.goto(`/requests/${first}`);
    await expect(tabA.getByText(`bill-${runId}.pdf`, { exact: true })).toBeVisible();
    const download = await tabA.request.get(
      (await tabA.locator('a', { hasText: 'Download' }).first().getAttribute('href')) ?? ''
    );
    expect(download.status()).toBe(200);
  } finally {
    await tabB.close();
  }
});
