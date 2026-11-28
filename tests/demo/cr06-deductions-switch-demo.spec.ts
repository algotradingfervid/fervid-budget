import type { Browser, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, fixturePassword, lastMonth, login, openNewUserSheet, thisMonth, today } from '../e2e/fixtures';
import { probePost } from '../e2e/audit-support';
import { Narrator, pause, scrollTo, signOut } from './narration';

/**
 * A narrated screen recording of CR-06 · the "deductions applicable" switch on
 * Accounts review, for showing the client. Everything the story needs (people,
 * masters, two statutory TDS payments, a vendor invoice, and a kept draft line
 * on the second statutory payment) is made off camera before the first
 * caption, so make-video.py trims it away. Record and build it as
 * tests/demo/README.md describes.
 *
 * The kept draft is made the way it arises in the app: the Accounts Manager
 * approves with a late-fee line and assigns it, and the assignee releases it
 * back to Accounts review before paying.
 */

const runId = Date.now().toString(36).slice(-4);
const narrator = new Narrator('cr-06-deductions-switch', runId);
const caption = (page: Page, step: string, text: string) => narrator.caption(page, step, text);

test.use({ launchOptions: { slowMo: 250 } });

type Person = { email: string; name: string; password: string };

const NONE = 'No deductions — transfer the full amount';
const DEDUCT = 'Deduct from this payment';

async function addPerson(page: Page, first: string, last: string, roles: RegExp[]): Promise<Person> {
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

async function asPerson(browser: Browser, who: Person, act: (p: Page) => Promise<void>) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  try {
    const p = await context.newPage();
    await login(p, who.email, who.password);
    await act(p);
  } finally {
    await context.close();
  }
}

/** A statutory TDS deposit raised by the Accounts Manager. */
async function raiseTds(page: Page, period: string, amount: string, approver: string) {
  await page.goto('/requests/new?type=statutory');
  const swapped = page.waitForResponse(r => r.url().includes('/requests/new/statutory-fields'));
  await page.getByLabel('Category').selectOption('tds');
  await swapped;
  await page.waitForTimeout(150);
  await page.getByLabel('Period').fill(period);
  await page.getByLabel('Due by').fill(today());
  await page.locator('#amount').fill(amount);
  await page.getByLabel('Purpose').fill(`TDS deposit for ${period}.`);
  await page.getByLabel('Approver').selectOption({ label: approver });
  await page.getByRole('button', { name: 'Submit for approval' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

const clearHighlights = (page: Page) =>
  page.evaluate(() => {
    for (const el of document.querySelectorAll<HTMLElement>('[style*="outline"]')) el.style.outline = '';
  });

test('CR-06 · the deductions switch on Accounts review', async ({ page, browser }) => {
  test.setTimeout(600_000);
  narrator.start();

  // ── Off camera: the world for the story. ──
  const site = `Whitefield Site ${runId}`;
  const civil = 'Civil contractors';
  const vendor = `Shree Ganesh Builders ${runId}`;
  const adminContext = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  const adminPage = await adminContext.newPage();
  await login(adminPage, admin.email, admin.password);
  const ravi = await addPerson(adminPage, 'Ravi', 'Kumar', [/^Requester/]);
  const anil = await addPerson(adminPage, 'Anil', 'Mehta', [/^Manager/]);
  const priya = await addPerson(adminPage, 'Priya', 'Sharma', [/^Accounts —/, /^Accounts Manager/]);
  const lakshmi = await addPerson(adminPage, 'Lakshmi', 'Iyer', [/^Accounts —/]);
  await adminPage.goto('/projects');
  await adminPage.locator('form[action="/projects"]').getByLabel('Project name').fill(site);
  await adminPage.locator('form[action="/projects"]').getByRole('button', { name: 'Add Project' }).click();
  await adminPage.goto('/heads');
  const heads = adminPage.locator('form[action="/heads"]');
  await heads.getByLabel('Project').selectOption({ label: site });
  await heads.getByLabel('Head name').fill(civil);
  await heads.getByRole('button', { name: 'Add Head' }).click();
  await adminPage.goto('/vendors/new');
  await adminPage.getByLabel('Vendor name').fill(vendor);
  await adminPage.getByLabel('Type').selectOption('company');
  await adminPage.getByLabel('TDS section').selectOption('194C');
  await adminPage.getByLabel('Default TDS rate').fill('2%');
  await adminPage.getByRole('button', { name: 'Save vendor' }).click();
  await adminPage.waitForURL(url => !url.pathname.endsWith('/vendors/new'));
  await adminPage.goto('/configuration');
  const switchForm = adminPage.locator('form[action="/configuration/accounts-review"]');
  await switchForm.getByRole('checkbox', { name: 'Accounts review before payment' }).check();
  await switchForm.getByRole('button', { name: 'Save' }).click();
  await expect(adminPage.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).toBeChecked();
  await adminContext.close();

  let tdsNow = 0;
  let tdsDraft = 0;
  let invoice = 0;
  await asPerson(browser, priya, async p => {
    tdsNow = await raiseTds(p, thisMonth(), '15000', anil.name);
    tdsDraft = await raiseTds(p, lastMonth(), '8000', anil.name);
  });
  await asPerson(browser, ravi, async p => {
    await p.goto('/requests/new?type=vendor_invoice');
    await p.getByLabel('Short title').fill('Foundation works, Block B');
    await p.locator('#project').selectOption({ label: site });
    await p.locator('#head').selectOption({ label: `${site} / ${civil}` });
    await p.locator('select#vendor').selectOption({ label: vendor });
    await p.getByLabel('Amount').fill('100000');
    await p.getByLabel('Invoice number').fill(`WS/${runId.toUpperCase()}/06`);
    await p.getByLabel('Invoice date').fill(today());
    await p.getByLabel('Purpose').fill('Running bill for the Block B foundation works.');
    await p.getByLabel('Approver').selectOption({ label: anil.name });
    await p.getByRole('button', { name: 'Submit request' }).click();
    await expect(p).toHaveURL(/\/requests\/\d+\/submitted$/);
    invoice = Number(new URL(p.url()).pathname.split('/')[2]);
  });
  await asPerson(browser, anil, async p => {
    await approveOnSheet(p, tdsNow, '15000');
    await approveOnSheet(p, tdsDraft, '8000');
    await approveOnSheet(p, invoice, '100000');
  });
  // The kept draft: approved with a ₹500 late fee, then released back by Lakshmi.
  await asPerson(browser, priya, async p => {
    await p.goto(`/requests/${tdsDraft}/accounts-review`);
    await p.getByRole('radio', { name: DEDUCT }).check();
    const row = p.locator('#ded-rows .ded-row').first();
    await row.getByLabel('Kind').selectOption('other');
    await row.getByLabel('Amount').fill('500');
    await row.getByLabel('Note').fill('Late fee');
    await p.locator('.picker label.pk', { hasText: lakshmi.name }).click();
    await p.getByRole('button', { name: 'Approve & assign to Lakshmi' }).click();
    await expect(p).toHaveURL(new RegExp(`/accounts-review\\?assigned=${tdsDraft}$`));
  });
  await asPerson(browser, lakshmi, async p => {
    const released = await probePost(p, `/requests/${tdsDraft}/release`, { confirm: 'on', reason: 'The challan amount needs a second look.' });
    expect(released.status).toBe(303);
  });

  const none = page.getByRole('radio', { name: NONE });
  const deduct = page.getByRole('radio', { name: DEDUCT });
  const editor = page.locator('[data-deductions-editor]');
  const amount = page.locator('#ded-rows .ded-row').first().getByLabel('Amount');
  const net = page.locator('[data-net]');
  const approve = page.getByRole('button', { name: 'Approve & assign to Lakshmi' });

  // ── 1 · The problem. ──
  await login(page, priya.email, priya.password);
  await page.goto('/accounts-review');
  await caption(page, 'CR-06', 'Deductions switch. Until now, every Accounts review opened with a TDS row, even for a statutory TDS payment to the government. So a deduction looked mandatory, when often nothing should be deducted.');
  await caption(page, 'CR-06', 'Now the review asks one clear question first: deduct from this payment, or transfer the full amount.');

  // ── 2 · Statutory payment opens on "No deductions". ──
  await page.goto(`/requests/${tdsNow}/accounts-review`);
  await expect(none).toBeChecked();
  await expect(editor).toBeHidden();
  await expect(net).toHaveText('₹15,000.00');
  await caption(page, '1 / 6', `${priya.name}, the Accounts Manager, opens this month’s TDS deposit of ₹15,000, a statutory payment to the Income Tax Department.`);
  await scrollTo(page, '.choice');
  await narrator.highlight(page, '.choice');
  await caption(page, '1 / 6', 'It opens on “No deductions, transfer the full amount”. There is no TDS row to clear.');
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '1 / 6', 'The net to transfer equals the approved amount: ₹15,000.');
  await signOut(page);

  // ── 3 · Vendor invoice opens on "Deduct" with the suggestion. ──
  await login(page, priya.email, priya.password);
  await page.goto(`/requests/${invoice}/accounts-review`);
  await expect(deduct).toBeChecked();
  await expect(amount).toHaveValue(/^2,?000$/);
  await expect(net).toHaveText('₹98,000.00');
  await caption(page, '2 / 6', 'Next, a vendor invoice of ₹1,00,000 from Shree Ganesh Builders. Their vendor record says TDS under section 194C at 2 percent.');
  await scrollTo(page, '.choice');
  await narrator.highlight(page, '.choice');
  await narrator.highlight(page, '#ded-rows .ded-row');
  await caption(page, '2 / 6', 'So it opens on “Deduct from this payment”, with the suggested TDS of ₹2,000 already filled in.');
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '2 / 6', 'The net to transfer is ₹98,000.');

  // ── 4 · The toggle. ──
  await clearHighlights(page);
  await none.check();
  await expect(editor).toBeHidden();
  await expect(net).toHaveText('₹1,00,000.00');
  await narrator.highlight(page, '.choice');
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '3 / 6', 'If this vendor should not have TDS this time, Priya chooses “No deductions”. The deduction lines hide, and the net jumps to the full ₹1,00,000.');
  await clearHighlights(page);
  await deduct.check();
  await expect(editor).toBeVisible();
  await expect(amount).toHaveValue(/^2,?000$/);
  await expect(net).toHaveText('₹98,000.00');
  await narrator.highlight(page, '#ded-rows .ded-row');
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '3 / 6', 'She switches back to “Deduct”. The TDS line she had is still there, and the net is ₹98,000 again. Nothing typed is lost.');
  await signOut(page);

  // ── 5 · "Deduct" with no line filled is refused. ──
  await login(page, priya.email, priya.password);
  await page.goto(`/requests/${tdsNow}/accounts-review`);
  await expect(none).toBeChecked();
  await deduct.check();
  await expect(editor).toBeVisible();
  await expect(amount).toHaveValue('');
  await scrollTo(page, '.choice');
  await narrator.highlight(page, '#ded-rows .ded-row');
  await caption(page, '4 / 6', 'Back on the TDS deposit. Suppose Priya picks “Deduct” but leaves the line empty.');
  await page.locator('.picker label.pk', { hasText: lakshmi.name }).click();
  await pause(page, 700);
  await approve.click();
  await expect(page).toHaveURL(new RegExp(`/requests/${tdsNow}/accounts-approve$`));
  await expect(page.locator('#ded-error')).toHaveText('Add a deduction, or choose No deductions.');
  await expect(deduct).toBeChecked();
  await expect(amount).toBeFocused();
  await page.locator('#ded-error').evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 600);
  await narrator.highlight(page, '#ded-error');
  await caption(page, '4 / 6', 'Approving is refused: “Add a deduction, or choose No deductions.” Nothing is saved, and the cursor waits in the Amount box.');

  // ── 6 · Approve on "No deductions": the full amount is due. ──
  await clearHighlights(page);
  await none.check();
  await expect(editor).toBeHidden();
  await expect(net).toHaveText('₹15,000.00');
  await page.locator('.picker label.pk', { hasText: lakshmi.name }).click();
  await scrollTo(page, '[data-net-block]');
  await narrator.highlight(page, '.choice');
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '5 / 6', 'Nothing should be deducted from a TDS deposit, so she chooses “No deductions” and approves it to Lakshmi.');
  await approve.click();
  await expect(page).toHaveURL(new RegExp(`/accounts-review\\?assigned=${tdsNow}$`));
  await page.goto(`/requests/${tdsNow}`);
  const thread = page.locator('ol.thread > li', { hasText: 'approved it for payment' });
  await expect(thread).toContainText(`approved it for payment and assigned it to ${lakshmi.name}`);
  await expect(thread).not.toContainText(/approved it for payment with/);
  await thread.first().scrollIntoViewIfNeeded();
  await narrator.highlight(page, 'ol.thread > li:has-text("approved it for payment")');
  await caption(page, '5 / 6', 'The history says she approved it and assigned it to Lakshmi, with no deductions.');
  await signOut(page);

  await login(page, lakshmi.email, lakshmi.password);
  await page.goto(`/payments/new?request=${tdsNow}`);
  await expect(page.getByLabel('Remaining approved balance')).toHaveValue('₹15,000.00');
  await expect(page.getByRole('heading', { name: 'What to transfer' })).toHaveCount(0);
  await narrator.highlight(page, '.card:has(h2:text-is("What was approved"))');
  await narrator.highlight(page, '.field:has(#approved)');
  await caption(page, '5 / 6', `On ${lakshmi.name}’s payment entry, the full ₹15,000 is due, with no deduction lines.`);
  await signOut(page);

  // ── 7 · A kept draft opens on "Deduct". ──
  await login(page, priya.email, priya.password);
  await page.goto(`/requests/${tdsDraft}/accounts-review`);
  await expect(deduct).toBeChecked();
  await expect(amount).toHaveValue('500');
  await expect(page.locator('#ded-rows .ded-row').first().getByLabel('Note')).toHaveValue('Late fee');
  await expect(net).toHaveText('₹7,500.00');
  await caption(page, '6 / 6', 'Last, last month’s TDS deposit. Priya had already entered a ₹500 late-fee line before Lakshmi sent it back to review.');
  await scrollTo(page, '.choice');
  await narrator.highlight(page, '.choice');
  await narrator.highlight(page, '#ded-rows .ded-row');
  await caption(page, '6 / 6', 'Even though it is statutory, it opens on “Deduct”, showing her line, so nothing she entered is hidden or lost.');

  await page.goto('/accounts-review');
  await caption(page, 'CR-06', 'Done. Accounts review now asks whether to deduct. Statutory payments start at the full amount, vendor TDS is still suggested, and an empty deduction is never approved by mistake.');
  await pause(page, 1500);
  narrator.save();
});
