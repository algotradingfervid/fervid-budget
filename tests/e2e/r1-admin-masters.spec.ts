import type { Page } from '@playwright/test';
import { test, expect, createApprovedRequest } from './fixtures';

/**
 * Bug-hunt round 1, ADMIN (ruling R1-8, ADM-07): retiring a project with open
 * requests stops on a confirm page that counts and lists them, and a refused
 * project name keeps what was typed with the reason beside the field.
 */

async function addProject(page: Page, name: string) {
  await page.goto('/projects');
  const add = page.locator('form.setup-form');
  await add.getByLabel('Project name').fill(name);
  await add.getByRole('button', { name: 'Add Project' }).click();
}

function projectRow(page: Page, name: string) {
  return page.locator('tbody tr').filter({ has: page.locator(`input[name="name"][value="${name}"]`) });
}

test.describe('R1 ADMIN · project and head masters', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'Form behaviour, not layout.');
  });

  test('retiring a project with an open request asks first, and saves only once confirmed', async ({ adminPage: page, runId }) => {
    test.setTimeout(90_000);
    const project = `Retire ${runId}`;
    await addProject(page, project);
    await expect(page).toHaveURL(/\/projects$/);
    await page.goto('/heads');
    const addHead = page.locator('form.heads-setup-form');
    await addHead.locator('select[name="project_id"]').selectOption({ label: project });
    await addHead.getByLabel('Head name').fill('Rent');
    await addHead.getByRole('button', { name: 'Add Head' }).click();
    await expect(page).toHaveURL(/\/heads$/);

    const request = await createApprovedRequest(page, runId, { amount: '1500', head: `${project} / Rent` });

    await page.goto('/projects');
    const row = projectRow(page, project);
    await row.locator('input[name="active"]').uncheck();
    await row.getByRole('button', { name: 'Save' }).click();

    await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Deactivate ${project}?`);
    await expect(page.getByText('1 unfinished request is still filed under this project.')).toBeVisible();
    await expect(page.getByRole('link', { name: request.number })).toBeVisible();

    // Cancel changes nothing.
    await page.getByRole('link', { name: 'Cancel' }).click();
    await expect(projectRow(page, project).locator('input[name="active"]')).toBeChecked();

    // Confirming retires it.
    await projectRow(page, project).locator('input[name="active"]').uncheck();
    await projectRow(page, project).getByRole('button', { name: 'Save' }).click();
    await page.getByRole('checkbox', { name: /cannot be paid until the project is active again/ }).check();
    await page.getByRole('button', { name: 'Deactivate anyway' }).click();
    await expect(page).toHaveURL(/\/projects$/);
    await expect(projectRow(page, project).locator('input[name="active"]')).not.toBeChecked();
  });

  test('a duplicate project name keeps the form and says why; names are capped at 120 characters', async ({ adminPage: page, runId }) => {
    const project = `Dup ${runId}`;
    await addProject(page, project);
    await expect(page).toHaveURL(/\/projects$/);

    const add = page.locator('form.setup-form');
    await expect(add.getByLabel('Project name')).toHaveAttribute('maxlength', '120');
    await add.getByLabel('Project name').fill(project);
    await add.getByLabel('Order').fill('7');
    await add.getByRole('button', { name: 'Add Project' }).click();

    await expect(add.getByLabel('Project name')).toHaveValue(project);
    await expect(add.getByLabel('Order')).toHaveValue('7');
    await expect(add.getByLabel('Project name')).toHaveAttribute('aria-invalid', 'true');
    await expect(add.locator('.field-error-message')).toHaveText('A project with this name already exists. Choose a different name.');
  });
});
