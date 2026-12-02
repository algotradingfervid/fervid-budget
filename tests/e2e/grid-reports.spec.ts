import { mkdirSync } from 'node:fs';
import type { Page } from '@playwright/test';
import {
  test,
  expect,
  admin,
  aYearAhead,
  approveInFull,
  backdateExpectedReturn,
  createApprovedRequest,
  createApproverUser,
  login,
  openNewUserSheet,
  payerPage,
  planHeads,
  publishMonthIfDraft,
  settlePayment,
  thisMonth,
  today
} from './fixtures';

/*
 * The grid and reports rules, each driven from the
 * screen a person uses. Every test also leaves 1440px and 390px photographs in
 * output/playwright/fixwave-grid/ (ignored by git), which is where the visual
 * half of each fix — a colour, a card, a drawer — was looked at.
 *
 * Budgets and payments here live in 2026-08 and in the current month, which no
 * other default spec reads totals from; 2026-06 is the seeded month and is only
 * filtered, never written.
 */

test.beforeEach(async ({}, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'Each test sets both viewports itself.');
});

const SHOTS = 'output/playwright/fixwave-grid';
mkdirSync(SHOTS, { recursive: true });

const DESKTOP = { width: 1440, height: 900 };
const PHONE = { width: 390, height: 844 };

async function shoot(page: Page, name: string, full = true) {
  await page.screenshot({ path: `${SHOTS}/${name}.png`, fullPage: full });
}

function paise(text: string | null): number {
  const t = (text ?? '').replace(/[₹,\s]/g, '');
  if (!t || t === '—') return 0;
  return Math.round(Number(t) * 100);
}


/** Nothing is printed as "Project / Head" with one side missing. */
function assertNoDanglingSlash(text: string, where: string) {
  expect(/(^|\s)\/(\s|$|·)/.test(text.replace(/\S+\s\/\s\S+/g, '')), `${where} renders a dangling "/": ${JSON.stringify(text)}`).toBe(false);
}

async function raiseAndApproveEmd(page: Page, runId: string, amount: string, expectedReturn: string) {
  const approver = await createApproverUser(page, runId);
  // A deposit is its own request type: the "Deposit or guarantee" card carries
  // the category picker and asks who is paid.
  await page.goto('/requests/new?type=recoverable');
  await page.getByLabel('Short title').fill(`EMD ${runId}`);
  await page.locator('#rcategory').selectOption('emd');
  // The category change swaps #form-fields from the server; the swap is
  // settled when the option comes back selected server-side.
  await expect(page.locator('#rcategory option[value="emd"]')).toHaveAttribute('selected', '');
  await page.locator('#payee').fill(`Tender authority ${runId}`);
  await page.locator('#rproject').waitFor();
  await page.locator('#rproject').selectOption({ label: 'Operations' });
  await page.getByLabel('Expected return date').fill(expectedReturn);
  await page.getByLabel('Repayment or refund terms').fill('Refunded when the tender is awarded');
  await page.getByLabel('Amount').fill(amount);
  await page.getByLabel('Purpose').fill(`Tender deposit ${runId}`);
  await page.getByLabel('Approver').selectOption({ label: approver.name });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(page.url()).pathname.split('/')[2]);

  await approveInFull(page, approver, id, amount);
  return { id, approver };
}

test('recoverables-1/-2, grid-2, grid-1 — a recoverable never reaches the grid, is named not slashed, and is only overdue once paid', async ({
  adminPage,
  browser,
  runId
}) => {
  const amount = '250000';
  await adminPage.goto('/recoverables');
  const categoryTable = adminPage.locator('table', { has: adminPage.locator('tfoot td[data-label="Outstanding"]') }).first();
  const outstandingBefore = paise(await categoryTable.locator('tfoot td[data-label="Outstanding"]').innerText());
  const overdueBefore = paise(await categoryTable.locator('tfoot td[data-label="Overdue"]').innerText());
  const countBefore = Number(await categoryTable.locator('tfoot td[data-label="Count"]').innerText());
  const { id, approver } = await raiseAndApproveEmd(adminPage, runId, amount, aYearAhead());
  // The deposit was due back in January: it would be overdue, were it paid.
  backdateExpectedReturn(id, '2026-01-15');

  // Approved but unpaid remains visible in the register, with zero money
  // outstanding. Neither the category balance/count nor the overdue total may
  // increase before an actual payout.
  for (const [vp, tag] of [[DESKTOP, '1440'], [PHONE, '390']] as const) {
    await adminPage.setViewportSize(vp);
    await adminPage.goto('/recoverables');
    const tile = adminPage.locator('.metric', { hasText: 'Past expected return' }).locator('.metric-value');
    const tileOverdue = paise(await tile.innerText());
    const table = adminPage.locator('table', { has: adminPage.locator('tfoot td[data-label="Overdue"]') }).first();
    const rows = await table.locator('tbody td[data-label="Overdue"]').allInnerTexts();
    const rowSum = rows.reduce((sum, t) => sum + paise(t), 0);
    const total = paise(await table.locator('tfoot td[data-label="Overdue"]').innerText());
    expect(rowSum, 'the By-category overdue rows add up to their own Total row').toBe(total);
    expect(total, 'and the Total row agrees with the Past expected return tile').toBe(tileOverdue);
    expect(total, 'the unpaid EMD does not increase overdue money').toBe(overdueBefore);
    expect(paise(await table.locator('tfoot td[data-label="Outstanding"]').innerText()), 'unpaid approval is not money outstanding').toBe(outstandingBefore);
    expect(Number(await table.locator('tfoot td[data-label="Count"]').innerText()), 'only paid balances enter the outstanding count').toBe(countBefore);
    await shoot(adminPage, `rec1-dashboard-unpaid-${tag}`);
    await adminPage.goto('/recoverables/list?ageing=unpaid');
    const unpaidRow = adminPage.locator('tbody tr', { has: adminPage.locator(`a[href="/recoverables/${id}"]`) });
    await expect(unpaidRow).toBeVisible();
    expect(paise(await unpaidRow.locator('td[data-label="Outstanding"]').innerText())).toBe(0);
    expect(paise(await unpaidRow.locator('td[data-label="Paid out"]').innerText())).toBe(0);
    await expect(unpaidRow.locator('td[data-label="Ageing"]')).toHaveText('Awaiting payment');
  }
  await adminPage.setViewportSize(DESKTOP);
  await adminPage.goto('/recoverables/list?ageing=overdue');
  await expect(adminPage.locator(`a[href="/recoverables/${id}"]`), 'the overdue filter the tile links to leaves it out too').toHaveCount(0);

  // The picker and the reservation screen, before the payment exists.
  await adminPage.goto('/payments/new');
  const pickRow = adminPage.locator('.co', { has: adminPage.locator(`text=EMD ${runId}`) }).first();
  if (await pickRow.count()) assertNoDanglingSlash(await pickRow.innerText(), 'the payment picker row');
  // The admin raised it, so an accountant takes and pays it (ruling R3-5).
  const pay = await payerPage(adminPage);
  await pay.goto('/accounts-queue?tab=approved');
  await pay
    .locator('tr')
    .filter({ has: pay.locator(`a[href="/requests/${id}"]`) })
    .getByRole('button', { name: 'Take for processing' })
    .click();
  await expect(pay).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  const chargeTo = pay.locator('dt', { hasText: 'Charge to' }).locator('xpath=following-sibling::dd[1]');
  await expect(chargeTo, 'a recoverable is named on the reservation screen').toContainText('Recoverable');
  assertNoDanglingSlash(await chargeTo.innerText(), 'Charge to');
  await shoot(pay, 'rec2-reserve-1440');
  await pay.setViewportSize(PHONE);
  await shoot(pay, 'rec2-reserve-390');
  await pay.setViewportSize(DESKTOP);

  await pay.getByLabel('Amount actually paid').fill(amount);
  await pay.getByLabel('Paid on').fill(today());
  await pay.getByLabel('Payment mode').selectOption('neft');
  await pay.getByLabel('Transaction / UTR reference').fill(`UTR${id}`);
  await pay.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = pay.locator('.overlay .sheet');
  await sheet.locator('input[name="settlement"][value="settled"]').check();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(pay).toHaveURL(/\/payments\/\d+$/);
  const payPath = new URL(pay.url()).pathname;
  await pay.context().close();
  await adminPage.goto(payPath);

  const meta = adminPage.locator('.req-head .rh-meta').first();
  await expect(meta, 'the payment detail names the recoverable').toContainText('Recoverable · Operations');
  assertNoDanglingSlash(await meta.innerText(), 'the payment detail head');
  await shoot(adminPage, 'rec2-paid-1440');
  await adminPage.setViewportSize(PHONE);
  await shoot(adminPage, 'rec2-paid-390');

  // grid-2: the grid's own figures never counted it, and now its panel agrees.
  const month = today().slice(0, 7);
  for (const [vp, tag] of [[DESKTOP, '1440'], [PHONE, '390']] as const) {
    await adminPage.setViewportSize(vp);
    await adminPage.goto('/recoverables/list?ageing=overdue');
    const paidRow = adminPage.locator('tbody tr', { has: adminPage.locator(`a[href="/recoverables/${id}"]`) });
    await expect(paidRow, 'the paid, overdue deposit is now in the register').toBeVisible();
    expect(paise(await paidRow.locator('td[data-label="Outstanding"]').innerText())).toBe(Number(amount) * 100);
    expect(paise(await paidRow.locator('td[data-label="Paid out"]').innerText())).toBe(Number(amount) * 100);
    await expect(paidRow.locator('td[data-label="Counterparty"]'), 'the known tender authority is the counterparty').toHaveText(`Tender authority ${runId}`);
    expect(paise(await paidRow.locator('td[data-label="Returned / reconciled"]').innerText())).toBe(0);
    await adminPage.goto(`/grid?month=${month}`);
    const panel = adminPage.locator('section.split', { hasText: 'Recent Payments for' });
    await expect(panel, 'an admin still has the panel').toHaveCount(1);
    await expect(panel.locator(`a[href="${payPath}"]`), 'but not the recoverable payment in it').toHaveCount(0);
    await panel.scrollIntoViewIfNeeded();
    await shoot(adminPage, `grid2-recent-${tag}`);

    await adminPage.goto(`/payments?month=${month}`);
    const cell = adminPage.locator(`td[data-label="Project / Head"] a[href="${payPath}"]`);
    await expect(cell, 'the ledger names the recoverable').toContainText('Recoverable');
    assertNoDanglingSlash(await cell.innerText(), 'the ledger row');
    await shoot(adminPage, `rec2-ledger-${tag}`);
  }

  // grid-1: the approver holds grid:view but not payment:view. The panel is not
  // theirs, so it is absent rather than "No payments in this month.".
  const context = await browser.newContext({ viewport: DESKTOP });
  try {
    const mgr = await context.newPage();
    await login(mgr, approver.email, approver.password);
    const resp = await mgr.goto(`/grid?month=${month}`);
    expect(resp?.status()).toBe(200);
    await expect(mgr.locator('h1', { hasText: 'Variance grid' })).toBeVisible();
    await expect(mgr.getByText('Recent Payments for')).toHaveCount(0);
    await expect(mgr.getByText('No payments in this month.')).toHaveCount(0);
    await shoot(mgr, 'grid1-manager-1440');
    await mgr.setViewportSize(PHONE);
    await shoot(mgr, 'grid1-manager-390');
  } finally {
    await context.close();
  }
});

test('grid-pill-1 + audit-2 — On track is green like its legend, and budget saves audit only what changed', async ({
  adminPage,
  runId
}) => {
  // audit-2: the first save of the month writes what it creates; saving again
  // with nothing changed writes nothing; changing one head writes one readable
  // row. The month is this one because a payment can only be dated today, and
  // the seed budgets live in 2026-06, so nothing is budgeted here beforehand.
  const month = thisMonth();
  const auditRows = async () => {
    await adminPage.goto('/audit?entity=budget');
    return (await adminPage.locator('body').innerText()).match(new RegExp(`${month}:`, 'g'))?.length ?? 0;
  };
  // Saving never makes a month, and a month's sheet lists only its plan: the
  // two heads typed into below are planned (at ₹0) first, as the planner does.
  await planHeads(adminPage, month, [{ project: 'Operations', head: 'Office Rent' }, { project: 'Operations', head: 'Utilities' }]);
  const beforeFirst = await auditRows();
  await adminPage.goto(`/budgets?month=${month}`);
  await adminPage.getByLabel('Budget for Operations / Office Rent').fill('2,50,000.00');
  await adminPage.getByRole('button', { name: 'Save Budgets' }).click();
  await expect(adminPage).toHaveURL(new RegExp(`/budgets\\?month=${month}`));
  const afterFirst = await auditRows();
  // Every other head on the form went in at ₹0 with no budget behind it, which
  // is no change at all: the first save records the one head that was set.
  expect(afterFirst - beforeFirst, 'the first save audits only the head that was set').toBe(1);
  // Planned at ₹0 first, so the change reads ₹0.00 → ₹2,50,000.00.
  await expect(adminPage.getByText(new RegExp(`Operations / Office Rent ${month}: (set to|₹[\\d,.]+ →) ₹2,50,000\\.00`)).first()).toBeVisible();
  // The first save made the month a Draft; the grid counts it once published.
  await publishMonthIfDraft(adminPage, month);

  await adminPage.goto(`/budgets?month=${month}`);
  await adminPage.getByRole('button', { name: 'Save Budgets' }).click();
  await expect(adminPage).toHaveURL(new RegExp(`/budgets\\?month=${month}`));
  expect(await auditRows(), 'an unchanged save writes no audit rows').toBe(afterFirst);

  await adminPage.goto(`/budgets?month=${month}`);
  const utilities = adminPage.getByLabel('Budget for Operations / Utilities');
  const before = await utilities.inputValue();
  const next = paise(before) === 100000 ? '2,000.00' : '1,000.00';
  await utilities.fill(next);
  await adminPage.getByRole('button', { name: 'Save Budgets' }).click();
  await expect(adminPage).toHaveURL(new RegExp(`/budgets\\?month=${month}`));
  expect(await auditRows(), 'one head changed, one audit row').toBe(afterFirst + 1);
  // Utilities is in the plan (at ₹0 or more), so the change names both sides.
  const nextRe = next.replace(/[.]/g, '\\.');
  const summary = new RegExp(`Operations / Utilities ${month}: ₹[\\d,.]+ → ₹${nextRe}`);
  await expect(adminPage.getByText(summary).first()).toBeVisible();
  await shoot(adminPage, 'audit2-1440', false);

  // grid-pill-1: pay Utilities exactly the budget it was just given. On track
  // means actual equals budget to the paise, and every other spec in this run
  // pays Office Rent in this same month, so the head nobody else touches is the
  // one that can be made to land exactly on its budget.
  const exact = next.replace(/,/g, '');
  const request = await createApprovedRequest(adminPage, runId, { amount: exact, head: 'Operations / Utilities' });
  await settlePayment(adminPage, request.id, { amount: exact, paidOn: today() });
  for (const [vp, tag] of [[DESKTOP, '1440'], [PHONE, '390']] as const) {
    await adminPage.setViewportSize(vp);
    await adminPage.goto(`/grid?month=${month}&status=on-track`);
    const pill = adminPage.locator('.pill.on-track:visible').first();
    await expect(pill).toHaveText('On track');
    const colours = await adminPage.evaluate(() => {
      const p = document.querySelector('.pill.on-track') as HTMLElement;
      const sw = document.querySelector('.legend .sw.track') as HTMLElement;
      const over = document.createElement('span');
      over.className = 'pill over';
      document.body.appendChild(over);
      const c = {
        dot: getComputedStyle(p, '::before').backgroundColor,
        border: getComputedStyle(p).borderTopColor,
        swatch: getComputedStyle(sw).backgroundColor,
        text: getComputedStyle(p).color,
        overText: getComputedStyle(over).color
      };
      over.remove();
      return c;
    });
    expect(colours.dot, 'the pill dot is the legend swatch').toBe(colours.swatch);
    expect(colours.border, 'and so is its rule').toBe(colours.swatch);
    const [r, g, b] = colours.text.match(/\d+/g)!.map(Number);
    expect(g > r && g > b, `the pill text is green, not rust: ${colours.text}`).toBe(true);
    expect(colours.text).not.toBe(colours.overText);
    await shoot(adminPage, `pill-ontrack-${tag}`);
  }
});

test('grid-htmx-1 — filters swap the grid in over htmx, push the URL, and still work without JavaScript', async ({
  adminPage,
  browser
}) => {
  for (const [vp, tag] of [[DESKTOP, '1440'], [PHONE, '390']] as const) {
    await adminPage.setViewportSize(vp);
    await adminPage.goto('/grid?month=2026-06');
    await adminPage.evaluate(() => ((window as unknown as { __stay: number }).__stay = 1));
    const toolbar = adminPage.locator('form.toolbar[aria-label="Grid filters"]');
    const rows = vp === DESKTOP ? adminPage.locator('tr.head .hname') : adminPage.locator('.acc .hr-name');
    const all = await rows.count();
    expect(all).toBeGreaterThan(1);

    // Search: typing is enough, and the page is never reloaded.
    const swapped = adminPage.waitForResponse(r => r.url().includes('/grid?') && r.request().headers()['hx-request'] === 'true');
    await toolbar.locator('input[name="q"]').fill('Payroll');
    await swapped;
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('Payroll');
    await expect(adminPage).toHaveURL(/\/grid\?month=2026-06&status=[^&]*&q=Payroll/);
    expect(await adminPage.evaluate(() => (window as unknown as { __stay?: number }).__stay), 'no full page load').toBe(1);
    await expect(toolbar.locator('input[name="q"]'), 'the search box keeps its value and focus').toBeFocused();
    await expect(adminPage.locator('#grid-summary .sub')).toContainText('· 1 head ·');
    await expect(adminPage.locator('#grid-export')).toHaveAttribute('href', /q=Payroll/);
    await shoot(adminPage, `htmx-search-${tag}`);

    // Month: a change event swaps the header, the legend and the body.
    await toolbar.locator('input[name="q"]').fill('');
    await expect(rows).toHaveCount(all);
    await toolbar.locator('select[name="status"]').selectOption('not-paid');
    await expect(adminPage).toHaveURL(/status=not-paid/);
    await toolbar.locator('input[name="month"]').fill('2026-05');
    await expect(adminPage.locator('#grid-summary .sub')).toContainText('2026-05');
    await expect(adminPage).toHaveURL(/month=2026-05/);
    await expect(adminPage.locator('#grid-add')).toHaveAttribute('href', '/payments/new?month=2026-05');
    expect(await adminPage.evaluate(() => (window as unknown as { __stay?: number }).__stay), 'still no full page load').toBe(1);

    // Back returns to the pushed state.
    await adminPage.goBack();
    await expect(adminPage).toHaveURL(/month=2026-06/);
    await expect(adminPage.locator('#grid-summary .sub')).toContainText('2026-06');
    await expect(adminPage.locator('.sidebar, .tabbar').first()).toBeAttached();
  }

  // Without JavaScript the same form is a plain GET with an Apply button.
  const context = await browser.newContext({ javaScriptEnabled: false, viewport: DESKTOP });
  try {
    const page = await context.newPage();
    await page.goto('/login');
    await page.getByLabel('Email').fill(admin.email);
    await page.getByLabel('Password').fill(admin.password);
    await page.getByRole('button', { name: 'Login' }).click();
    await page.goto('/grid?month=2026-06');
    const toolbar = page.locator('form.toolbar[aria-label="Grid filters"]');
    await toolbar.locator('input[name="q"]').fill('Office Rent');
    await toolbar.getByRole('button', { name: 'Apply' }).click();
    await expect(page).toHaveURL(/\/grid\?month=2026-06&status=all&q=Office\+Rent/);
    await expect(page.locator('tr.head .hname')).toHaveCount(1);
    await shoot(page, 'htmx-nojs-1440');
  } finally {
    await context.close();
  }
});

/*
 * Typing a search and pressing Enter (or Apply) before the live-search pause
 * runs out sends exactly one grid request and logs no console error. Back and
 * Forward restore what was typed or picked in the controls together with the
 * grid rows, so the next change keeps the filter the page shows.
 */
test('grid-htmx-1 — search then Enter logs no errors, and Back/Forward keep the controls in step with the grid', async ({
  adminPage
}) => {
  const errors: string[] = [];
  adminPage.on('console', m => { if (m.type() === 'error') errors.push(`console: ${m.text()}`); });
  adminPage.on('pageerror', e => errors.push(`pageerror: ${e.message}`));
  const gridRequests: string[] = [];
  adminPage.on('request', r => { if (r.headers()['hx-request'] && r.url().includes('/grid?')) gridRequests.push(r.url()); });
  // A controllable clock, so the test can step past the live-search pause
  // instead of sleeping for it. Time still flows normally otherwise.
  await adminPage.clock.install();

  for (const [vp, tag] of [[DESKTOP, '1440'], [PHONE, '390']] as const) {
    await adminPage.setViewportSize(vp);
    await adminPage.goto('/grid?month=2026-06');
    const toolbar = adminPage.locator('form.toolbar[aria-label="Grid filters"]');
    const q = toolbar.locator('input[name="q"]');
    const status = toolbar.locator('select[name="status"]');
    const rows = vp === DESKTOP ? adminPage.locator('tr.head .hname') : adminPage.locator('.acc .hr-name');
    const all = await rows.count();

    // 1 — type and press Enter at once: one filtered grid, no cancelled request.
    gridRequests.length = 0;
    await q.fill('Office');
    await q.press('Enter');
    await expect(adminPage).toHaveURL(/q=Office/);
    await expect(rows.first()).toContainText('Office');
    await adminPage.clock.runFor(800); // well past the 350ms live-search pause
    expect(errors, 'no console error from a search submitted mid-pause').toEqual([]);
    expect(gridRequests, 'the pause does not fire the same search a second time').toHaveLength(1);
    await shoot(adminPage, `htmx-enter-${tag}`);

    // 2 — search Payroll, then narrow by status, then go Back and Forward.
    await q.fill('Payroll');
    await expect(adminPage).toHaveURL(/q=Payroll/);
    await expect(rows).toHaveCount(1);
    await status.selectOption('under');
    await expect(adminPage).toHaveURL(/status=under&q=Payroll/);

    await adminPage.goBack();
    await expect(adminPage).toHaveURL(/\/grid\?month=2026-06&status=all&q=Payroll$/);
    await expect(rows).toHaveCount(1);
    await expect(q, 'Back: the search box says what the grid is filtered by').toHaveValue('Payroll');
    await expect(status, 'Back: and so does the status').toHaveValue('all');
    await shoot(adminPage, `htmx-back-${tag}`);

    await adminPage.goForward();
    await expect(adminPage).toHaveURL(/status=under&q=Payroll$/);
    await expect(q, 'Forward: the search box is restored').toHaveValue('Payroll');
    await expect(status, 'Forward: the status is restored').toHaveValue('under');

    // 3 — the next change carries the filter the page shows, not an empty one.
    await adminPage.goBack();
    await expect(q).toHaveValue('Payroll');
    await status.selectOption('not-paid');
    await expect(adminPage).toHaveURL(/status=not-paid&q=Payroll$/);
    expect(await rows.count()).toBeLessThan(all);
    await shoot(adminPage, `htmx-after-back-${tag}`);
  }
  expect(errors, 'no console or page error anywhere in the run').toEqual([]);
});

test('recoverables-6 + ui-1 — compact total cards on a phone, rows that line up, and an Add user refusal that keeps the drawer', async ({
  adminPage,
  runId
}) => {
  // recoverables-6: no blank stripes in the total card at 390px.
  await adminPage.setViewportSize(PHONE);
  for (const path of ['/recoverables/list', '/vendors']) {
    await adminPage.goto(path);
    const blanks = await adminPage.locator('table.t-cards tfoot td').evaluateAll(cells =>
      cells.filter(c => (c as HTMLElement).offsetHeight > 0 && !(c.textContent ?? '').trim()).length
    );
    expect(blanks, `${path}: empty tfoot cells render as stripes`).toBe(0);
    await adminPage.locator('table.t-cards tfoot').scrollIntoViewIfNeeded();
    await adminPage.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    const footerBox = await adminPage.locator('table.t-cards tfoot').boundingBox();
    const navBox = await adminPage.locator('.tabbar').boundingBox();
    expect(footerBox).not.toBeNull();
    expect(navBox).not.toBeNull();
    expect(footerBox!.y + footerBox!.height, `${path}: the total remains reachable above fixed navigation`).toBeLessThanOrEqual(navBox!.y + 1);
    await shoot(adminPage, `rec6-tfoot${path.replace(/\//g, '-')}-390`, false);
  }
  await adminPage.setViewportSize(DESKTOP);
  await adminPage.goto('/recoverables/list');
  const desktopCells = await adminPage.locator('table.t-cards tfoot td').evaluateAll(cells => cells.filter(c => (c as HTMLElement).offsetHeight > 0).length);
  const headerCells = await adminPage.locator('table.t-cards thead th').count();
  expect(desktopCells, 'desktop footer spans all recovery accounting columns').toBe(headerCells);
  expect(headerCells, 'outstanding, paid out and reconciled columns remain distinct').toBe(13);
  const alignment = await adminPage.locator('table.t-cards').evaluate(table => {
    const header = Array.from(table.querySelectorAll('thead th')).find(cell => cell.textContent?.trim() === 'Outstanding')!.getBoundingClientRect();
    const footer = table.querySelector('tfoot td[data-label="Outstanding"]')!.getBoundingClientRect();
    return Math.abs(header.left - footer.left) + Math.abs(header.right - footer.right);
  });
  expect(alignment, 'the outstanding total stays directly beneath its financial column').toBeLessThanOrEqual(1);

  // ui-1 (b): /months at 1440 — the Actions cell ends where its row ends.
  await adminPage.goto('/months');
  const gaps = await adminPage.locator('table.t-cards tbody tr').evaluateAll(trs =>
    trs
      .filter(tr => tr.querySelector('td.actions-cell'))
      .map(tr => {
        const row = tr.getBoundingClientRect();
        const cell = tr.querySelector('td.actions-cell')!.getBoundingClientRect();
        return Math.abs(row.bottom - cell.bottom) + Math.abs(row.top - cell.top);
      })
  );
  expect(gaps.length).toBeGreaterThan(0);
  for (const gap of gaps) expect(gap, 'the Actions cell spans its row').toBeLessThanOrEqual(1);
  await shoot(adminPage, 'ui1-months-1440', false);

  // ui-1 (c): Add user with no role, at both widths.
  for (const [vp, tag] of [[DESKTOP, '1440'], [PHONE, '390']] as const) {
    await adminPage.setViewportSize(vp);
    await adminPage.goto('/users');
    await openNewUserSheet(adminPage);
    const sheet = adminPage.locator('#user-new');
    await sheet.getByLabel('Email').fill(`norole-${tag}-${runId}@example.test`);
    await sheet.getByLabel('Name').fill(`No Role ${tag}`);
    await sheet.getByLabel('Password').fill('StrongTestPassword!42');
    await sheet.getByRole('button', { name: 'Add User' }).click();
    await expect(sheet, 'the drawer is still open after the refusal').toBeVisible();
    await expect(sheet.locator('.alert.error')).toContainText('Choose at least one role for the new user.');
    await expect(sheet.getByLabel('Email')).toHaveValue(`norole-${tag}-${runId}@example.test`);
    await expect(sheet.getByLabel('Name')).toHaveValue(`No Role ${tag}`);
    await expect(sheet.getByLabel('Password')).toHaveValue('');
    await shoot(adminPage, `ui1-norole-${tag}`, false);
    // It is a registered dialog: Escape closes it.
    await adminPage.keyboard.press('Escape');
    await expect(sheet).toBeHidden();
  }
});
