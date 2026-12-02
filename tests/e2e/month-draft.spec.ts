import type { Page } from '@playwright/test';
import { test, expect } from './fixtures';

/**
 * A new month is a Draft until it is published (feat/month-draft). This walks
 * the user's own path through the Create budget wizard: the review says it
 * saves a draft, Review's check clears once the plan changes, the saved month
 * shows the Draft banner, Publish and Delete draft confirm in the page (not a
 * browser dialog), and a deleted draft is gone: Budgets shows no sheet.
 */

const monthName = (month: string) =>
  new Intl.DateTimeFormat('en-IN', { month: 'long', year: 'numeric', timeZone: 'UTC' }).format(new Date(month + '-01T12:00:00Z'));

/** A month in 2029 nobody has created yet (the e2e database can outlive a run). */
async function freeMonth(page: Page): Promise<string> {
  for (let m = 1; m <= 12; m++) {
    const month = `2029-${String(m).padStart(2, '0')}`;
    await page.goto(`/budgets?month=${month}`);
    if ((await page.locator('[data-no-budget]').count()) > 0) return month;
  }
  throw new Error('no free month left in 2029; reset the e2e database');
}

/** Builds a one-line plan in the wizard for month and stops on step 3. */
async function planOneLine(page: Page, month: string) {
  await page.locator('[data-no-budget]').getByRole('link', { name: 'Create budget' }).click();
  await expect(page).toHaveURL(new RegExp(`/budgets/new\\?month=${month}`));
  await expect(page.locator('#bp-month')).toHaveValue(month);
  await page.locator('#bp-continue').click();

  // Review with nothing entered names the problem; it goes once the plan changes.
  await page.locator('#bp-review').click();
  const problem = page.locator('#bp-error');
  await expect(problem).toHaveText('Add a project, an expense head, and a budget line before saving.');
  await page.locator('#bp-add-project').click();
  await page.locator('#bp-existing').selectOption({ label: 'Operations' });
  await page.locator('#bp-item-save').click();
  await expect(problem, 'the check clears once a project is added').toBeHidden();

  await page.locator('#bp-expand').click();
  await page.locator('[data-add-head]').first().click();
  await page.locator('#bp-existing').selectOption({ label: 'Office Rent' });
  await page.locator('#bp-item-save').click();
  await page.locator('#bp-expand').click();
  if ((await page.locator('[data-description]').count()) === 0) await page.locator('[data-add-line]').first().click();
  await page.locator('[data-description]').first().fill('Office rent');
  await page.locator('[data-amount]').first().fill('45000');
  await page.locator('#bp-review').click();
}

test('the wizard saves a Draft, Publish confirms in the page, and a published month cannot be deleted', async ({ adminPage }) => {
  const page = adminPage;
  let dialogs = 0;
  page.on('dialog', dialog => { dialogs++; void dialog.dismiss(); });
  const month = await freeMonth(page);
  const name = monthName(month);

  await expect(page.getByText(`There is no budget for ${name}.`)).toBeVisible();
  await expect(page.locator('input[name^="budget_"]')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Save Budgets' })).toHaveCount(0);

  await planOneLine(page, month);
  await expect(page.locator('#bp-save-hint')).toHaveText(`This saves ${name} as a draft. Nobody else sees it until you publish it.`);
  await page.getByRole('button', { name: 'Save as draft' }).click();
  await expect(page).toHaveURL(new RegExp(`/budgets/plan\\?month=${month}&saved=1`));
  await expect(page.getByText('Draft saved. Publish it when it is ready.')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Draft — not published' })).toBeVisible();

  await page.goto(`/budgets?month=${month}`);
  await expect(page.getByText(`The ${name} budget is a draft.`)).toBeVisible();
  await page.getByRole('button', { name: 'Publish', exact: true }).click();
  const sheet = page.locator('#publish-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('checkbox').check();
  await sheet.getByRole('button', { name: 'Publish budget' }).click();
  await expect(page).toHaveURL(/published=1/);
  await expect(page.getByText(`The ${name} budget is published. It can be edited, but not deleted.`)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Delete draft' })).toHaveCount(0);
  expect(dialogs, 'no browser dialog was used').toBe(0);
});

test('Delete draft confirms in the page and the month is gone everywhere', async ({ adminPage }) => {
  const page = adminPage;
  let dialogs = 0;
  page.on('dialog', dialog => { dialogs++; void dialog.dismiss(); });
  const month = await freeMonth(page);
  const name = monthName(month);
  await planOneLine(page, month);
  await page.getByRole('button', { name: 'Save as draft' }).click();
  await expect(page).toHaveURL(new RegExp(`saved=1`));

  await page.goto(`/budgets?month=${month}`);
  await page.getByRole('button', { name: 'Delete draft' }).click();
  const sheet = page.locator('#delete-draft-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('checkbox').check();
  await sheet.getByRole('button', { name: 'Delete draft' }).click();
  await expect(page).toHaveURL(new RegExp(`/months\\?deleted=${month}`));
  await expect(page.getByText(`The draft ${name} budget was deleted.`)).toBeVisible();
  await expect(page.locator(`a[href="/grid?month=${month}"]`)).toHaveCount(0);

  await page.goto(`/budgets?month=${month}`);
  await expect(page.getByText(`There is no budget for ${name}.`)).toBeVisible();
  await expect(page.locator('input[name^="budget_"]')).toHaveCount(0);
  expect(dialogs, 'no browser dialog was used').toBe(0);
});
