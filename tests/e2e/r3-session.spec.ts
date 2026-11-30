import type { Browser, Page } from '@playwright/test';
import { admin, createUser, expect, login, test, today } from './fixtures';

/*
 * R3-18 and the round-3 session findings, driven in a real browser:
 *   USR-03  a signed-out htmx swap goes to the login page, never into the form
 *   USR-13  a post after the session ended says it was not saved and returns
 *           to its page after sign-in
 *   USR-04  the phone and tablet More tab works with JavaScript off
 *   USR-11  the error page's "Go back" works under the CSP and without JS
 *
 * Each person who signs out is created for the test: signing out ends every
 * session of that user, and the admin fixture's must survive.
 */

const PHONE = { width: 390, height: 844 };
const TABLET = { width: 820, height: 1180 };
const DESKTOP = { width: 1366, height: 900 };

async function r3SessionSignIn(browser: Browser, who: { email: string; password: string }, viewport: { width: number; height: number }, js = true) {
  const context = await browser.newContext({ viewport, javaScriptEnabled: js });
  const page = await context.newPage();
  await login(page, who.email, who.password);
  return page;
}

/** Signs `page`'s user out from a second tab of the same browser. */
async function r3SessionSignOutElsewhere(page: Page) {
  const other = await page.context().newPage();
  await other.goto('/');
  await other.locator('form[action="/logout"]').first().evaluate(form => (form as HTMLFormElement).submit());
  await expect(other).toHaveURL(/\/login$/);
  await other.close();
}

/** Raises a pending reimbursement as `page`'s user; returns its id. */
async function r3SessionRaise(page: Page, title: string, approverName: string) {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill('1500');
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill(`Session check ${title}.`);
  await page.getByLabel('Approver').selectOption({ label: approverName });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

test.describe('R3-18 · when the session ends', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'Each test sizes its own pages.');
  });

  test('USR-03: an htmx swap after sign-out opens the login page, then returns to the form', async ({ adminPage, browser, runId }) => {
    const requester = await createUser(adminPage, 'SessHx', runId, [/^Requester/]);
    for (const viewport of [PHONE, TABLET, DESKTOP]) {
      const page = await r3SessionSignIn(browser, requester, viewport);
      try {
        await page.goto('/requests/new?type=vendor_invoice');
        await page.getByLabel('Short title').fill('Typed before sign-out');
        await r3SessionSignOutElsewhere(page);
        await page.locator('#project').selectOption({ index: 1 });
        await expect(page).toHaveURL(/\/login\?next=%2Frequests%2Fnew%3Ftype%3Dvendor_invoice$/);
        // The whole page is the login page: no request form around it.
        await expect(page.locator('h1')).toHaveText(['Sign in']);
        await expect(page.locator('form[action="/login"]')).toHaveCount(1);
        await page.getByLabel('Email').fill(requester.email);
        await page.getByLabel('Password').fill(requester.password);
        await page.getByRole('button', { name: 'Login' }).click();
        await expect(page).toHaveURL(/\/requests\/new\?type=vendor_invoice$/);
      } finally {
        await page.context().close();
      }
    }
  });

  for (const js of [true, false]) {
    test(`USR-13: a comment posted after sign-out says it was not saved and returns to the request (JS ${js ? 'on' : 'off'})`, async ({ adminPage, browser, runId }) => {
      const manager = await createUser(adminPage, `SessMgr${js ? 'J' : 'N'}`, runId, [/^Manager/]);
      const requester = await createUser(adminPage, `SessPost${js ? 'J' : 'N'}`, runId, [/^Requester/]);
      const setup = await r3SessionSignIn(browser, requester, DESKTOP);
      const id = await r3SessionRaise(setup, `Session post ${runId} ${js}`, manager.name);
      await setup.context().close();
      for (const viewport of [PHONE, TABLET, DESKTOP]) {
        const page = await r3SessionSignIn(browser, requester, viewport, js);
        try {
          await page.goto(`/requests/${id}`);
          await page.locator('textarea[name=body]').fill('A comment typed before the session ended.');
          await r3SessionSignOutElsewhere(page);
          // From the keyboard: on a phone the sticky action bar can sit over the button.
          await page.getByRole('button', { name: 'Post comment' }).press('Enter');
          await expect(page).toHaveURL(new RegExp(`/login\\?next=%2Frequests%2F${id}&signed_out=1$`));
          await expect(page.getByRole('status')).toHaveText(/you were signed out, so your last change was not saved/i);
          await page.getByLabel('Email').fill(requester.email);
          await page.getByLabel('Password').fill(requester.password);
          await page.getByRole('button', { name: 'Login' }).click();
          await expect(page).toHaveURL(new RegExp(`/requests/${id}$`));
          await expect(page.locator('ol.thread')).not.toContainText('A comment typed before the session ended.');
        } finally {
          await page.context().close();
        }
      }
    });
  }

  for (const viewport of [PHONE, TABLET]) {
    test(`USR-04: the More tab works with JavaScript off at ${viewport.width}px`, async ({ browser, runId, adminPage }) => {
      // The admin's sheet offers every section the sidebar does.
      const adminNoJs = await r3SessionSignIn(browser, admin, viewport, false);
      try {
        const sheet = adminNoJs.locator('.more-sheet');
        await expect(sheet).toBeHidden();
        await adminNoJs.locator('.tabbar .js-more').click();
        await expect(sheet).toBeVisible();
        const sidebar = await adminNoJs.locator('.side-nav a[href]').evaluateAll(as => as.map(a => a.getAttribute('href')));
        const more = await sheet.locator('.ms-list a[href]').evaluateAll(as => as.map(a => a.getAttribute('href')));
        // The sheet offers every section, then Change password beside Log out.
        expect(more).toEqual([...sidebar, '/account/password']);
        expect(more).toEqual(expect.arrayContaining(['/reports/monthly', '/recoverables', '/users', '/configuration', '/backups']));
        await expect(sheet.getByRole('button', { name: /Log out/ })).toBeVisible();
        await sheet.getByRole('button', { name: 'Close' }).click();
        await expect(sheet).toBeHidden();
        await adminNoJs.locator('.tabbar .js-more').click();
        await sheet.locator('.ms-list a[href="/reports/monthly"]').click();
        await expect(adminNoJs).toHaveURL(/\/reports\/monthly/);
      } finally {
        await adminNoJs.context().close();
      }

      const requester = await createUser(adminPage, `SessMore${viewport.width}`, runId, [/^Requester/]);
      const page = await r3SessionSignIn(browser, requester, viewport, false);
      try {
        await page.locator('.tabbar .js-more').click();
        await page.locator('.more-sheet').getByRole('button', { name: /Log out/ }).click();
        await expect(page).toHaveURL(/\/login$/);
      } finally {
        await page.context().close();
      }
    });
  }

  test('USR-04 positive control: with JavaScript on the More sheet is still the focus-trapped dialog', async ({ adminPage }) => {
    for (const viewport of [PHONE, TABLET]) {
      await adminPage.setViewportSize(viewport);
      await adminPage.goto('/');
      const tab = adminPage.locator('.tabbar .js-more');
      await tab.click();
      const dialog = adminPage.getByRole('dialog', { name: 'More navigation' });
      await expect(dialog).toBeVisible();
      await expect(tab).toHaveAttribute('aria-expanded', 'true');
      expect(await adminPage.locator('main').evaluate(el => (el as HTMLElement).inert)).toBe(true);
      await adminPage.keyboard.press('Escape');
      await expect(dialog).toBeHidden();
      await expect(tab).toBeFocused();
    }
  });

  for (const js of [true, false]) {
    test(`USR-11: Go back on an error page returns to the page before (JS ${js ? 'on' : 'off'})`, async ({ browser }) => {
      for (const viewport of [PHONE, TABLET, DESKTOP]) {
        const page = await r3SessionSignIn(browser, admin, viewport, js);
        const blocked: string[] = [];
        page.on('console', message => {
          if (/Content Security Policy/i.test(message.text())) blocked.push(message.text());
        });
        try {
          await page.goto('/vendors');
          // As if a link on the vendors list led to a record that is gone.
          await page.goto('/requests/999999', { referer: new URL('/vendors', page.url()).href });
          await expect(page.locator('.error-code')).toHaveText('404');
          await page.getByRole('link', { name: 'Go back', exact: true }).click();
          await expect(page).toHaveURL(/\/vendors$/);
          expect(blocked).toEqual([]);
        } finally {
          await page.context().close();
        }
      }
    });
  }
});
