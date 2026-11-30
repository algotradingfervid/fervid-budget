import { execFileSync } from 'node:child_process';
import type { Page } from '@playwright/test';
import { test, expect, admin, fixturePassword, login, openNewUserSheet, today, approveOnSheet } from '../e2e/fixtures';
import { Narrator, pause, signOut } from './narration';

/**
 * A narrated screen recording of email-off: while no mail server is set up the
 * app queues no email, and in-app notices carry on as usual. The admin sees
 * "Email is off" on Notification rules; a requester raises a request, the
 * manager is told in the app and approves it, the requester is told in the
 * app, and the mail outbox stays empty. Record and build it as
 * tests/demo/README.md describes. The server runs with no SMTP host and no
 * FERVID_SMTP_ALLOWED_HOSTS.
 */

const runId = Date.now().toString(36).slice(-4);
const narrator = new Narrator('email-off', runId);
const caption = (page: Page, step: string, text: string) => narrator.caption(page, step, text);

async function addPerson(page: Page, first: string, last: string, roles: RegExp[]) {
  const email = `${first}-${runId}@example.test`.toLowerCase();
  const name = `${first} ${last} ${runId}`;
  await page.goto('/users');
  await openNewUserSheet(page);
  const sheet = page.locator('#user-new');
  await sheet.getByLabel('Email').fill(email);
  await sheet.getByLabel('Name').fill(name);
  for (const role of roles) await sheet.getByRole('checkbox', { name: role }).check();
  await sheet.getByLabel('Password').fill(fixturePassword);
  await sheet.getByRole('button', { name: 'Add User' }).click();
  await expect(page).toHaveURL(/\/users$/);
  return { email, name, password: fixturePassword };
}

async function raise(page: Page, title: string, amount: string, purpose: string, approverName: string) {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill(amount);
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill(purpose);
  await page.getByLabel('Approver').selectOption({ label: approverName });
  await pause(page, 900);
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

/** Rows in the mail outbox, read straight from the demo server's database. */
function outboxRows(): number {
  const db = process.env.FERVID_E2E_DB;
  if (!db) throw new Error('FERVID_E2E_DB is not set: run through playwright.demo.config.ts');
  return Number(execFileSync('sqlite3', ['-cmd', '.timeout 5000', db, 'SELECT count(*) FROM mail_outbox']).toString().trim());
}

const offSentence = 'Email is off: no mail server is set up, so notifications are shown in the app only.';

test('Email off · in-app notices only, no email queued', async ({ page, browser }) => {
  test.setTimeout(420_000);
  narrator.start();
  // People for the story, made by the admin in an unrecorded window.
  const adminContext = await browser.newContext();
  const adminPage = await adminContext.newPage();
  await login(adminPage, admin.email, admin.password);
  const arjun = await addPerson(adminPage, 'Arjun', 'Nair', [/^Requester/]);
  const meera = await addPerson(adminPage, 'Meera', 'Iyer', [/^Manager/]);
  await adminContext.close();

  // 1 · Why.
  await login(page, admin.email, admin.password);
  await caption(page, 'Email off', 'For now, Fervid Budget runs alongside your email approvals. So it sends no email, and your inboxes stay clear.');

  // 2 · The rules screen says so.
  await page.goto('/admin/notifications');
  const banner = page.locator('fieldset .banner.warn', { hasText: offSentence });
  await expect(banner).toBeVisible();
  await banner.scrollIntoViewIfNeeded();
  await narrator.highlight(page, 'fieldset .banner.warn');
  await caption(page, '1 / 4', 'On Notification rules, the admin sees: Email is off. No mail server is set up, so notifications are shown in the app only.');
  await signOut(page);

  // 3 · A request goes through, with notices in the app.
  await login(page, arjun.email, arjun.password);
  await caption(page, '2 / 4', 'Arjun raises a request for his manager, Meera, to approve.');
  const id = await raise(page, 'Printer toner', '4200', 'Toner for the office printer.', meera.name);
  await signOut(page);

  await login(page, meera.email, meera.password);
  const meeraBadge = page.locator('.sidebar a[href="/notifications"] .n');
  await expect(meeraBadge).toBeVisible();
  await narrator.highlight(page, '.sidebar a[href="/notifications"]');
  await caption(page, '2 / 4', 'Meera is told in the app. Her notifications show a new item.');
  await page.goto('/notifications');
  await expect(page.locator('.notif.unread').first()).toBeVisible();
  await narrator.highlight(page, '.notif.unread');
  await caption(page, '2 / 4', 'There it is: Arjun’s request, waiting for her.');
  await caption(page, '2 / 4', 'She approves it.');
  await approveOnSheet(page, id, '4200');
  await signOut(page);

  await login(page, arjun.email, arjun.password);
  await page.goto('/notifications');
  await expect(page.locator('.notif.unread').first()).toBeVisible();
  await narrator.highlight(page, '.notif.unread');
  await caption(page, '3 / 4', 'Arjun sees the approval in the app, as usual.');
  expect(outboxRows(), 'email off: nothing may be queued').toBe(0);
  await caption(page, '3 / 4', 'And no email was queued, for either of them. Retry on failed email is switched off too.');
  await signOut(page);

  // 4 · Switching over later.
  await login(page, admin.email, admin.password);
  await page.goto('/admin/notifications');
  const smtp = page.locator('#smtp_host');
  await smtp.scrollIntoViewIfNeeded();
  await narrator.highlight(page, '#smtp_host');
  await caption(page, '4 / 4', 'When you are ready to switch over, the admin sets up a mail server here, in Email delivery.');
  await caption(page, '4 / 4', 'Email then starts with the next event. Nothing from before is sent, so there is no backlog.');

  // 5 · Close.
  await page.goto('/');
  await caption(page, 'Email off', 'That’s it: notices in the app now, email at switch-over.');
  await pause(page, 1500);
  narrator.save();
});
