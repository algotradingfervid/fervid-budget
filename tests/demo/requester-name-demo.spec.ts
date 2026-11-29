import type { Page } from '@playwright/test';
import { test, expect, admin, fixturePassword, login, openNewUserSheet, today, approveOnSheet } from '../e2e/fixtures';
import { Narrator, pause, signOut } from './narration';

/**
 * A narrated screen recording of CR-02 · the requester's name on every request
 * list, for showing the client. Two employees and the approver herself raise
 * requests; the approver then finds each name on Approvals, All requests and
 * the dashboard, searches by name, sees a deactivated requester marked
 * "inactive", and checks the phone layout. Record and build it as
 * tests/demo/README.md describes.
 */

const runId = Date.now().toString(36).slice(-4);
const narrator = new Narrator('cr-02-requester-name', runId);
const caption = (page: Page, step: string, text: string) => narrator.caption(page, step, text);

/**
 * Adds a person through the Users screen. The run suffix goes last in the
 * name, so the initials circle shows the first and last name ("TK").
 */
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

const card = (page: Page, id: number) => page.locator(`a.req-card[href="/requests/${id}"]`);

test('CR-02 · requester name on every request list', async ({ page, browser }) => {
  test.setTimeout(420_000);
  narrator.start();
  // People for the story, made by the admin in an unrecorded window.
  const adminContext = await browser.newContext();
  const adminPage = await adminContext.newPage();
  await login(adminPage, admin.email, admin.password);
  const tauseef = await addPerson(adminPage, 'Tauseef', 'Khan', [/^Requester/]);
  const sneha = await addPerson(adminPage, 'Sneha', 'Rao', [/^Requester/]);
  const kavita = await addPerson(adminPage, 'Kavita', 'Menon', [/^Requester/, /^Manager/]);
  const rohan = await addPerson(adminPage, 'Rohan', 'Das', [/^Manager/]);
  await adminContext.close();

  // 1 · The ask.
  await login(page, tauseef.email, tauseef.password);
  await caption(page, 'CR-02', 'Requester name on every request. Managers asked to see who raised each request, without opening it.');

  // 2 · Two employees, and Kavita herself, raise requests.
  await caption(page, '1 / 8', 'Tauseef raises a request for approval by his manager, Kavita.');
  const tauseefId = await raise(page, 'Laptop battery replacement', '8400', 'Battery no longer holds charge.', kavita.name);
  await signOut(page);
  await login(page, sneha.email, sneha.password);
  await caption(page, '1 / 8', 'Sneha raises one too, also to Kavita.');
  const snehaId = await raise(page, 'Client visit cab fares', '3250', 'Cabs to and from the Andheri client office.', kavita.name);
  await signOut(page);
  await login(page, kavita.email, kavita.password);
  await caption(page, '1 / 8', 'And Kavita raises one of her own, for Rohan to approve.');
  const kavitaId = await raise(page, 'Team offsite lunch', '6800', 'Quarterly planning offsite lunch.', rohan.name);

  // 3 · Kavita's Approvals queue.
  await page.goto('/approvals');
  await expect(card(page, tauseefId).locator('.who')).toContainText(tauseef.name);
  await expect(card(page, snehaId).locator('.who')).toContainText(sneha.name);
  await caption(page, '2 / 8', 'Kavita opens Approvals. Each card now starts with who raised it.');
  await narrator.highlight(page, 'a.req-card .who');
  await caption(page, '2 / 8', 'An initials circle and the full name, so she knows whose request it is at a glance.');

  // She approves Tauseef's request, so the lists hold more than one status.
  await caption(page, '2 / 8', 'She approves Tauseef’s request.');
  await approveOnSheet(page, tauseefId, '8400');

  // 4 · All requests, across statuses; her own says "You".
  await page.goto('/requests?bucket=all');
  await expect(card(page, kavitaId).locator('.who.is-you')).toHaveText(/You/);
  await caption(page, '3 / 8', 'All requests. The same name block on every card, whatever the status: approved or awaiting approval.');
  await narrator.highlight(page, `a.req-card[href="/requests/${kavitaId}"] .who`);
  await caption(page, '3 / 8', 'Her own request simply says “You”.');

  // 5 · The home dashboard.
  await page.goto('/');
  await expect(page.locator(`.a-list a[href="/requests/${snehaId}"] .who`)).toContainText(sneha.name);
  await narrator.highlight(page, '.a-list .who');
  await caption(page, '4 / 8', 'On the home page, the rows waiting on her show the requester’s name too.');

  // 6 · Search by requester name.
  await page.goto('/requests?bucket=all');
  await caption(page, '5 / 8', 'Search now finds requests by the requester’s name. The search box says so.');
  await page.locator('#q').pressSequentially('Sneha', { delay: 90 });
  await pause(page, 600);
  await page.locator('form.toolbar').getByRole('button', { name: /Apply|Search/ }).click();
  await expect(card(page, snehaId)).toBeVisible();
  await expect(card(page, tauseefId)).toHaveCount(0);
  await caption(page, '5 / 8', 'Typing Sneha leaves only Sneha’s request. This works on Approvals and the Accounts queue too.');
  await signOut(page);

  // 7 · The admin deactivates Sneha; her card says "inactive".
  await login(page, admin.email, admin.password);
  await page.goto(`/users?q=${encodeURIComponent(sneha.name)}`);
  await caption(page, '6 / 8', 'Sneha leaves the company. The admin deactivates her account on the Users screen.');
  await page.locator('tr', { hasText: sneha.name }).getByRole('button', { name: 'Edit' }).click();
  const sheet = page.locator('.overlay:not([hidden])').filter({ hasText: sneha.email });
  await expect(sheet).toBeVisible();
  await sheet.getByRole('checkbox', { name: 'Active', exact: true }).uncheck();
  await pause(page, 900);
  await sheet.getByRole('button', { name: 'Save user' }).click();
  await expect(page).toHaveURL(/\/users$/);
  await signOut(page);

  await login(page, kavita.email, kavita.password);
  await page.goto('/approvals');
  await expect(card(page, snehaId).locator('.who-tag')).toHaveText('inactive');
  await narrator.highlight(page, `a.req-card[href="/requests/${snehaId}"] .who`);
  await caption(page, '7 / 8', 'Kavita sees Sneha’s name greyed, tagged inactive, so she knows nobody will answer if she sends it back.');

  // 8 · Phone width.
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto('/approvals');
  await expect(card(page, snehaId).locator('.who')).toContainText(sneha.name);
  await narrator.highlight(page, 'a.req-card .who');
  await caption(page, '8 / 8', 'On a phone, the name stays on the card.');
  await page.setViewportSize({ width: 1280, height: 800 });

  // 9 · Close.
  await page.goto('/requests?bucket=all');
  await caption(page, 'CR-02', 'Done. Every request list now shows who raised each request, in the same place, for every status.');
  await pause(page, 1500);
  narrator.save();
});
