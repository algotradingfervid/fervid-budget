import type { Page } from '@playwright/test';
import { test, expect, createUser, login, today } from './fixtures';

/**
 * CR-02 · the approver sees who raised each request without opening it: the
 * name block (initials circle + name) leads every request card, the
 * Approvals queue and the home dashboard rows, and "You" marks the viewer's
 * own requests. Screenshots land in output/playwright/cr02/.
 */

const SHOTS = 'output/playwright/cr02';

async function raise(page: Page, title: string, approverName: string) {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill('12500');
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill('Printer cartridges for head office.');
  await page.getByLabel('Approver').selectOption({ label: approverName });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

test.describe('CR-02 · requester name on request cards', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'Sizes its own pages.');
  });

  test('the approver sees who raised each request on every list, at desktop and phone width', async ({ adminPage, runId, browser }) => {
    test.setTimeout(90_000);
    const employee = await createUser(adminPage, 'Tauseef', runId, [/^Requester/]);
    const approver = await createUser(adminPage, 'Kavita', runId, [/^Manager/]);

    const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const page = await context.newPage();
    await login(page, employee.email, employee.password);
    const id = await raise(page, `Cartridges ${runId}`, approver.name);

    // The employee's own list says "You".
    await page.goto('/requests');
    const own = page.locator(`a.req-card[href="/requests/${id}"]`);
    await expect(own.locator('.who.is-you')).toHaveText(/You/);

    // The approver: All requests, Approvals and the dashboard all name the requester.
    await context.clearCookies();
    await login(page, approver.email, approver.password);
    for (const path of ['/requests?bucket=all', '/approvals', '/']) {
      await page.goto(path);
      const row = page.locator(`a[href="/requests/${id}"]`).first();
      await expect(row.locator('.who')).toContainText(employee.name);
      await expect(row.locator('.who-i')).toHaveText('T' + runId.replace(/[^a-z0-9]/gi, '').charAt(0).toUpperCase());
    }
    // On the dashboard the name sits in the row's small line at its size; only
    // the row title takes the larger bold style.
    const dashRow = page.locator(`.a-list a[href="/requests/${id}"]`).first();
    const fontSize = (sel: string) => dashRow.locator(sel).first().evaluate((el) => getComputedStyle(el).fontSize);
    expect(await fontSize('.al-main > b')).toBe('13px');
    expect(await fontSize('.who b')).toBe(await fontSize('.al-main small'));
    await page.goto('/approvals');
    await page.locator(`a.req-card[href="/requests/${id}"]`).scrollIntoViewIfNeeded();
    await page.screenshot({ path: `${SHOTS}/approvals-desktop.png` });

    // Phone: the name stays on the card and nothing scrolls sideways.
    await page.setViewportSize({ width: 390, height: 844 });
    for (const path of ['/requests?bucket=all', '/approvals']) {
      await page.goto(path);
      await expect(page.locator(`a.req-card[href="/requests/${id}"] .who`)).toContainText(employee.name);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow, `${path} scrolls sideways at 390px`).toBeLessThanOrEqual(0);
    }
    await page.screenshot({ path: `${SHOTS}/approvals-390.png` });
    await context.close();
  });
});
