import type { Browser, Locator, Page } from '@playwright/test';
import { test, expect, admin, fixturePassword, login, openNewUserSheet, today, thisMonth, approveOnSheet, pickVendor } from '../e2e/fixtures';
import { Narrator, pause, scrollTo, signOut } from './narration';

/**
 * A narrated screen recording of CR-03/05 · the Accounts Manager, deductions
 * and statutory payments, for showing the client. The admin makes the senior
 * accountant the Accounts Manager and turns on Accounts review; a vendor
 * invoice is approved, reviewed with TDS, assigned and paid at the net; the
 * budget counts the gross; an EPF payment is split across two projects; the
 * TDS paid to the government is compared with the TDS deducted. Record and
 * build it as tests/demo/README.md describes.
 *
 * The TDS statutory payment is for this month, the month the vendor's bank
 * transfer lands in: a settlement cannot be dated before its approval, so the
 * deduction can only land this month, and the comparison pairs it with the
 * TDS paid for the same period.
 */

const runId = Date.now().toString(36).slice(-4);
const narrator = new Narrator('cr-0305-accounts-manager', runId);
const caption = (page: Page, step: string, text: string) => narrator.caption(page, step, text);

// The story is long; a lighter slow-motion than the shared config keeps it near four minutes.
test.use({ launchOptions: { slowMo: 150 } });

type Person = { email: string; name: string; password: string };

/** Adds a person through the Users screen; the run suffix goes last in the name. */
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

async function addProject(page: Page, project: string) {
  await page.goto('/projects');
  const form = page.locator('form[action="/projects"]');
  await form.getByLabel('Project name').fill(project);
  await form.getByRole('button', { name: 'Add Project' }).click();
}

async function addHead(page: Page, project: string, head: string) {
  await page.goto('/heads');
  const form = page.locator('form[action="/heads"]');
  await form.getByLabel('Project').selectOption({ label: project });
  await form.getByLabel('Head name').fill(head);
  await form.getByRole('button', { name: 'Add Head' }).click();
}

async function addTdsVendor(page: Page, name: string) {
  await page.goto('/vendors/new');
  await page.getByLabel('Vendor name').fill(name);
  await page.getByLabel('Type').selectOption('company');
  await page.getByLabel('TDS section').selectOption('194C');
  await page.getByLabel('Default TDS rate').fill('2%');
  await page.getByRole('button', { name: 'Save vendor' }).click();
  await page.waitForURL(url => !url.pathname.endsWith('/vendors/new'));
}

async function raiseInvoice(
  page: Page,
  o: { title: string; project: string; head: string; vendor: string; amount: string; approver: string; purpose: string }
) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill(o.title);
  await page.locator('#project').selectOption({ label: o.project });
  await expect(page.locator(`#head option`, { hasText: `${o.project} / ${o.head}` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${o.project} / ${o.head}` });
  await pickVendor(page, o.vendor);
  await page.getByLabel('Amount').fill(o.amount);
  await page.getByLabel('Invoice number').fill(`WS/${runId.toUpperCase()}/${o.amount.slice(0, 2)}`);
  await page.getByLabel('Invoice date').fill(today());
  await page.getByLabel('Purpose').fill(o.purpose);
  await page.getByLabel('Approver').selectOption({ label: o.approver });
  await pause(page, 900);
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

/** Waits for the statutory form's middle to be re-drawn after `act`. */
async function redraw(page: Page, act: () => Promise<unknown>) {
  const swapped = page.waitForResponse(r => r.url().includes('/requests/new/statutory-fields'));
  await act();
  await swapped;
  await page.waitForTimeout(150);
}

async function fillAndCommit(page: Page, field: Locator, value: string) {
  await redraw(page, async () => {
    await field.fill(value);
    await field.dispatchEvent('change');
  });
}

const reviewRow = (page: Page, id: number) =>
  page.locator('tbody tr').filter({ has: page.locator(`a[href="/requests/${id}/accounts-review"]`) });
const assignedRow = (page: Page, id: number) =>
  page.locator('tbody tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
const gridRow = (page: Page, head: string) =>
  page.locator('table.grid tr.head').filter({ has: page.locator('.hname', { hasText: head }) });

/** CR-06: the deductions choice is required; `deduct` when the review adds lines, `none` otherwise. */
async function pickAndAssign(page: Page, who: Person, deductions: 'deduct' | 'none', note = '') {
  const first = who.name.split(' ')[0];
  await page.locator(`input[name="deductions"][value="${deductions}"]`).check();
  await page.locator('.picker label.pk', { hasText: who.name }).click();
  if (note) await page.getByLabel(`Note to ${first}`).pressSequentially(note, { delay: 30 });
  await pause(page, 700);
  await page.getByRole('button', { name: `Approve & assign to ${first}` }).click();
  await expect(page).toHaveURL(/\/accounts-review\?assigned=\d+$/);
}

async function recordPayment(page: Page, label: string, amount: string, utr: string) {
  await page.getByLabel(label).fill(amount);
  await page.getByLabel('Paid on').fill(today());
  await page.getByLabel('Payment mode').selectOption('neft');
  await page.getByLabel('Transaction / UTR reference').fill(utr);
}

async function confirmSheet(page: Page) {
  const sheet = page.locator('.overlay .sheet');
  const choice = sheet.locator('input[name="settlement"][value="settled"][type="radio"]');
  if (await choice.count()) await choice.check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page).toHaveURL(/\/payments\/\d+$/);
}

/** Someone acting off camera, in a context of their own. */
async function offCamera(browser: Browser, who: Person, act: (p: Page) => Promise<void>) {
  const context = await browser.newContext();
  try {
    const p = await context.newPage();
    await login(p, who.email, who.password);
    await act(p);
  } finally {
    await context.close();
  }
}

test('CR-03/05 · Accounts Manager, deductions and statutory payments', async ({ page, browser }) => {
  test.setTimeout(600_000);
  narrator.start();

  // The world for the story, made by the admin in an unrecorded window.
  const site = `Whitefield Site ${runId}`;
  const hq = `Headquarters ${runId}`;
  const civil = 'Civil contractors';
  const siteStaff = 'Site staff salaries';
  const hqStaff = 'Office salaries';
  const vendor = `Shree Ganesh Builders ${runId}`;
  const adminContext = await browser.newContext();
  const adminPage = await adminContext.newPage();
  await login(adminPage, admin.email, admin.password);
  const ravi = await addPerson(adminPage, 'Ravi', 'Kumar', [/^Requester/]);
  const anil = await addPerson(adminPage, 'Anil', 'Mehta', [/^Manager/]);
  const priya = await addPerson(adminPage, 'Priya', 'Sharma', [/^Accounts —/]);
  const lakshmi = await addPerson(adminPage, 'Lakshmi', 'Iyer', [/^Accounts —/]);
  await addPerson(adminPage, 'Suresh', 'Nair', [/^Accounts —/]);
  await addProject(adminPage, site);
  await addHead(adminPage, site, civil);
  await addHead(adminPage, site, siteStaff);
  await addProject(adminPage, hq);
  await addHead(adminPage, hq, hqStaff);
  await addTdsVendor(adminPage, vendor);
  await adminContext.close();

  // 1 · The ask.
  await login(page, admin.email, admin.password);
  await caption(page, 'CR-03/05', 'Accounts Manager. The senior accountant becomes the Accounts Manager, and every approved payment now passes through them before it goes to the bank.');

  // 2 · The admin gives Priya the role and turns the switch on.
  await page.goto(`/users?q=${encodeURIComponent(priya.name)}`);
  await caption(page, '1 / 9', `${priya.name} is the senior accountant. The admin opens her account on the Users screen.`);
  await page.locator('tr', { hasText: priya.name }).getByRole('button', { name: 'Edit' }).click();
  const userSheet = page.locator('.overlay:not([hidden])').filter({ hasText: priya.email });
  await expect(userSheet).toBeVisible();
  const amBox = userSheet.getByRole('checkbox', { name: /^Accounts Manager/ });
  await amBox.scrollIntoViewIfNeeded();
  await amBox.check();
  await narrator.highlight(page, '.overlay:not([hidden]) label.checkline:has-text("Accounts Manager")');
  await caption(page, '1 / 9', 'The admin ticks the new Accounts Manager role and saves.');
  await userSheet.getByRole('button', { name: 'Save user' }).click();
  await expect(page).toHaveURL(/\/users/);

  await page.goto('/configuration');
  const switchForm = page.locator('form[action="/configuration/accounts-review"]');
  await switchForm.scrollIntoViewIfNeeded();
  await narrator.highlight(page, '#accounts-review');
  await caption(page, '1 / 9', 'In Configuration, the admin turns on “Accounts review before payment”. From now on, every approval goes to the Accounts Manager first.');
  await switchForm.getByRole('checkbox', { name: 'Accounts review before payment' }).check();
  await switchForm.getByRole('button', { name: 'Save' }).click();
  await expect(page).toHaveURL(/\/configuration$/);
  await expect(page.locator('form[action="/configuration/accounts-review"]').getByRole('checkbox')).toBeChecked();
  await signOut(page);

  // 3 · A vendor invoice is raised and approved.
  await login(page, ravi.email, ravi.password);
  await caption(page, '2 / 9', `Site engineer ${ravi.name} raises a vendor invoice of ₹1,00,000 from Shree Ganesh Builders. Their vendor record says TDS under section 194C at 2 percent.`);
  const invoiceId = await raiseInvoice(page, {
    title: 'Foundation works, Block B', project: site, head: civil, vendor, amount: '100000',
    approver: anil.name, purpose: 'Running bill for the Block B foundation works.'
  });
  await signOut(page);

  await login(page, anil.email, anil.password);
  await caption(page, '2 / 9', `Project manager ${anil.name} approves it, as he does today.`);
  await approveOnSheet(page, invoiceId, '100000');
  await page.goto(`/requests/${invoiceId}`);
  await expect(page.locator('.rh-status')).toContainText('Accounts review');
  await narrator.highlight(page, '.rh-status');
  await caption(page, '2 / 9', 'The request does not go straight to the payment team any more. It now shows “Accounts review”.');
  await signOut(page);

  // 4 · Priya reviews: TDS suggested, net, assignee.
  await login(page, priya.email, priya.password);
  await page.getByRole('link', { name: /Accounts review/ }).first().click();
  await expect(page).toHaveURL(/\/accounts-review$/);
  await expect(reviewRow(page, invoiceId)).toBeVisible();
  await narrator.highlight(page, `tbody tr:has(a[href="/requests/${invoiceId}/accounts-review"])`);
  await caption(page, '3 / 9', 'Priya opens Accounts review. Every approved request waits here for her.');
  await reviewRow(page, invoiceId).getByRole('link', { name: 'Review' }).click();
  await expect(page.locator('[data-net]')).toHaveText('₹98,000.00');
  await scrollTo(page, '#ded-rows');
  await narrator.highlight(page, '#ded-rows .ded-row');
  await caption(page, '3 / 9', 'The app suggests TDS of ₹2,000, from the vendor master: 194C at 2 percent. She can accept it or change it.');
  await scrollTo(page, '[data-net-block]');
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '3 / 9', 'Net to transfer: ₹98,000. The request will still complete at the full ₹1,00,000, and the budget counts ₹1,00,000.');
  await scrollTo(page, '.picker');
  await narrator.highlight(page, '.picker');
  await caption(page, '3 / 9', 'She picks who pays it. Each name shows how many requests they hold now, so she chooses Lakshmi, who has none.');
  await pickAndAssign(page, lakshmi, 'deduct', 'Please transfer before Friday.');
  await expect(page.locator('body')).toContainText(`assigned to ${lakshmi.name}`);
  await caption(page, '3 / 9', 'She adds a note and presses Approve and assign. It leaves her list.');
  await signOut(page);

  // 5 · Lakshmi pays the net.
  await login(page, lakshmi.email, lakshmi.password);
  await page.goto('/accounts-queue');
  await expect(assignedRow(page, invoiceId)).toContainText('₹98,000.00');
  await narrator.highlight(page, `tbody tr:has(a[href="/requests/${invoiceId}"])`);
  await caption(page, '4 / 9', `${lakshmi.name} finds it under “Assigned to me”, with ₹98,000 to transfer, the TDS, and Priya’s note.`);
  await assignedRow(page, invoiceId).getByRole('link', { name: 'Record payment' }).click();
  await expect(page.getByLabel('Net to transfer')).toHaveValue('₹98,000.00');
  await recordPayment(page, 'Amount sent to the bank', '98000', `UTR${runId.toUpperCase()}4471`);
  await expect(page.locator('#diff-text')).toHaveText('Matches the net to transfer');
  await narrator.highlight(page, '#diff-text');
  await caption(page, '4 / 9', 'She cannot change the deductions. She sends ₹98,000 to the bank and enters the UTR reference.');
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const paySheet = page.locator('.overlay .sheet');
  await expect(paySheet).toContainText('Completed at ₹1,00,000.00');
  await caption(page, '4 / 9', 'The request completes at ₹1,00,000: ₹98,000 to the bank plus ₹2,000 TDS. Nothing is short, so no reason is asked for.');
  await paySheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page).toHaveURL(/\/payments\/\d+$/);

  await page.goto(`/requests/${invoiceId}`);
  await expect(page.locator('.rh-status')).toContainText('Completed');
  await scrollTo(page, '#deductions-outcome');
  await narrator.highlight(page, '#deductions-outcome');
  await caption(page, '4 / 9', 'The request page shows the outcome: approved ₹1,00,000, TDS set by Priya, ₹98,000 sent to the bank.');
  await scrollTo(page, 'ol.thread');
  await narrator.highlight(page, 'ol.thread > li:has-text("approved it for payment"), ol.thread > li:has-text("recorded ₹98,000.00")');
  await caption(page, '4 / 9', 'And the history records who approved it for payment, who paid it, and how it adds up.');

  // 6 · The variance grid counts the gross.
  await page.goto(`/grid?month=${thisMonth()}`);
  await expect(gridRow(page, civil).filter({ hasText: '₹1,00,000.00' })).toHaveCount(1);
  await gridRow(page, civil).first().scrollIntoViewIfNeeded();
  await narrator.highlight(page, `table.grid tr.head:has(.hname:text-is("${civil}"))`);
  await caption(page, '5 / 9', 'In the variance grid, Civil contractors shows the full ₹1,00,000 spent, not just the ₹98,000 that left the bank.');
  await signOut(page);

  // 7 · EPF split across two projects.
  await login(page, priya.email, priya.password);
  await page.goto('/requests/new');
  await narrator.highlight(page, 'a[href="/requests/new?type=statutory"]');
  await caption(page, '6 / 9', 'Statutory dues are paid through the app too. Only the Accounts Manager and the admin see this Statutory payment card.');
  await page.locator('a[href="/requests/new?type=statutory"]').first().click();
  await expect(page).toHaveURL(/\/requests\/new\?type=statutory$/);
  await redraw(page, () => page.getByLabel('Category').selectOption('epf'));
  await expect(page.getByLabel('Paid to (authority)')).toHaveValue('EPFO');
  await page.getByLabel('Period').fill(thisMonth());
  await page.getByLabel('Due by').fill(today());
  await fillAndCommit(page, page.locator('#amount'), '30000');
  await caption(page, '6 / 9', 'Priya raises this month’s EPF, ₹30,000. Staff on both projects are covered, so she splits it.');
  await redraw(page, () => page.getByLabel('Project, line 1').selectOption({ label: site }));
  await page.getByLabel('Head, line 1').selectOption({ label: siteStaff });
  await fillAndCommit(page, page.getByLabel('Amount, line 1'), '18000');
  await redraw(page, () => page.getByRole('button', { name: '＋ Add project' }).click());
  await redraw(page, () => page.getByLabel('Project, line 2').selectOption({ label: hq }));
  await page.getByLabel('Head, line 2').selectOption({ label: hqStaff });
  await fillAndCommit(page, page.getByLabel('Amount, line 2'), '10000');
  await page.getByLabel('Purpose').fill('EPF contribution for site and office staff.');
  await page.getByLabel('Approver').selectOption({ label: anil.name });
  await page.getByRole('button', { name: 'Submit for approval' }).click();
  await expect(page.locator('.banner.bad')).toContainText('They must equal the amount, ₹30,000.00.');
  await page.locator('.banner.bad').scrollIntoViewIfNeeded();
  await narrator.highlight(page, '.banner.bad');
  await caption(page, '6 / 9', 'She typed ₹10,000 for Headquarters by mistake. The app stops her: the lines add up to ₹28,000, not ₹30,000.');
  await fillAndCommit(page, page.getByLabel('Amount, line 2'), '12000');
  await expect(page.locator('.split-total')).toContainText('Fully split');
  await page.locator('.split-total').scrollIntoViewIfNeeded();
  await narrator.highlight(page, '.split-total');
  await caption(page, '6 / 9', 'She corrects it to ₹12,000. Fully split. She submits it for management approval, because paying a due is a cash-flow decision.');
  await page.getByRole('button', { name: 'Submit for approval' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const epfId = Number(new URL(page.url()).pathname.split('/')[2]);
  await signOut(page);

  await login(page, anil.email, anil.password);
  await caption(page, '6 / 9', 'Anil approves it.');
  await approveOnSheet(page, epfId, '30000');
  await signOut(page);

  await login(page, priya.email, priya.password);
  await page.goto('/accounts-review');
  await expect(reviewRow(page, epfId)).toContainText('Statutory · EPF');
  await narrator.highlight(page, `tbody tr:has(a[href="/requests/${epfId}/accounts-review"])`);
  await caption(page, '6 / 9', 'It comes back to Priya’s review list like any other payment. She assigns it to Lakshmi.');
  await page.goto(`/requests/${epfId}/accounts-review`);
  await pickAndAssign(page, lakshmi, 'none');
  await signOut(page);

  await login(page, lakshmi.email, lakshmi.password);
  await page.goto('/accounts-queue?tab=mine');
  await assignedRow(page, epfId).getByRole('link', { name: 'Record payment' }).click();
  await recordPayment(page, 'Amount actually paid', '30000', `EPF${runId.toUpperCase()}1102`);
  await caption(page, '6 / 9', 'Lakshmi pays the ₹30,000 challan in one payment.');
  await page.getByRole('button', { name: /Payment settled/ }).click();
  await confirmSheet(page);
  await page.goto(`/grid?month=${thisMonth()}`);
  await expect(gridRow(page, siteStaff).filter({ hasText: '₹18,000.00' })).toHaveCount(1);
  await expect(gridRow(page, hqStaff).filter({ hasText: '₹12,000.00' })).toHaveCount(1);
  await gridRow(page, siteStaff).first().scrollIntoViewIfNeeded();
  await narrator.highlight(page, `table.grid tr.head:has(.hname:text-is("${siteStaff}")), table.grid tr.head:has(.hname:text-is("${hqStaff}"))`);
  await caption(page, '6 / 9', 'In the grid, each project’s salary head carries its own share: ₹18,000 at Whitefield, ₹12,000 at Headquarters.');
  await signOut(page);

  // 8 · TDS to the government, and the comparison.
  await login(page, priya.email, priya.password);
  await page.goto('/requests/new?type=statutory');
  await redraw(page, () => page.getByLabel('Category').selectOption('tds'));
  await page.getByLabel('Period').fill(thisMonth());
  await page.getByLabel('Due by').fill(today());
  await page.locator('#amount').fill('1500');
  await page.getByLabel('Purpose').fill('TDS deposit for the month.');
  await page.getByLabel('Approver').selectOption({ label: anil.name });
  await narrator.highlight(page, '.lockline');
  await caption(page, '7 / 9', 'Now this month’s TDS deposit, ₹1,500. TDS has no project: it is outside the budget, because the vendor payment already counted it.');
  await page.getByRole('button', { name: 'Submit for approval' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const tdsId = Number(new URL(page.url()).pathname.split('/')[2]);

  // Approved, assigned and paid off camera: the same path as the EPF one.
  await offCamera(browser, anil, p => approveOnSheet(p, tdsId, '1500'));
  await page.goto(`/requests/${tdsId}/accounts-review`);
  await pickAndAssign(page, lakshmi, 'none');
  await offCamera(browser, lakshmi, async p => {
    await p.goto(`/payments/new?request=${tdsId}`);
    await recordPayment(p, 'Amount actually paid', '1500', `TDS${runId.toUpperCase()}0711`);
    await p.getByRole('button', { name: /Payment settled/ }).click();
    await confirmSheet(p);
  });
  await caption(page, '7 / 9', 'Anil approves it, and Lakshmi pays it, the same way as before.');

  await page.goto('/reports/monthly');
  await page.getByRole('link', { name: 'Statutory', exact: true }).click();
  await expect(page).toHaveURL(/\/reports\/statutory/);
  await page.getByRole('link', { name: 'TDS/TCS comparison' }).click();
  await expect(page).toHaveURL(/view=comparison/);
  const tdsRow = page.locator('table.st-cmp > tbody > tr').filter({ has: page.locator('td[data-label="Period"]', { hasText: 'TDS' }) }).first();
  await expect(tdsRow.locator('td[data-label="Deducted"]')).toHaveText('₹2,000.00');
  await expect(tdsRow.locator('td[data-label="Paid"]')).toHaveText('₹1,500.00');
  await expect(tdsRow.locator('td[data-label="Difference"]')).toContainText('₹500.00');
  await tdsRow.scrollIntoViewIfNeeded();
  await narrator.highlight(page, 'table.st-cmp > tbody > tr:has(td[data-label="Period"]:has-text("TDS"))');
  await caption(page, '7 / 9', 'Reports, Statutory, TDS and TCS comparison. This month, ₹2,000 of TDS was deducted from vendors and ₹1,500 paid to the government.');
  await caption(page, '7 / 9', 'The ₹500 difference is shown so Priya can follow it up. It is for reporting only: nothing is blocked or matched.');

  // 9 · Phone width. One more invoice waits for review, raised off camera.
  const phoneId = await (async () => {
    let id = 0;
    await offCamera(browser, ravi, async p => {
      id = await raiseInvoice(p, {
        title: 'Shuttering material hire', project: site, head: civil, vendor, amount: '45000',
        approver: anil.name, purpose: 'Shuttering hire for the Block B slab.'
      });
    });
    await offCamera(browser, anil, p => approveOnSheet(p, id, '45000'));
    return id;
  })();
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto('/accounts-review');
  // Phone width lists cards, not table rows.
  await expect(page.locator(`a[href="/requests/${phoneId}/accounts-review"]:visible`).first()).toBeVisible();
  await caption(page, '8 / 9', 'On a phone, Priya’s review list fits the screen.');
  await page.goto(`/requests/${phoneId}/accounts-review`);
  await expect(page.locator('[data-net]')).toHaveText('₹44,100.00');
  // Centred, so the sticky action bar and the caption do not cover it.
  await page.locator('[data-net-block]').evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 900);
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '8 / 9', 'And so does the review page, with the TDS and the net to transfer.');
  await page.setViewportSize({ width: 1280, height: 800 });

  // 10 · Close.
  await page.goto('/accounts-review');
  await caption(page, '9 / 9', 'Done. Every approved payment passes through the Accounts Manager, who sets the deductions and assigns it. The bank gets the net, the budget counts the full amount, and statutory dues are approved, split and compared.');
  await pause(page, 1500);
  narrator.save();
});
