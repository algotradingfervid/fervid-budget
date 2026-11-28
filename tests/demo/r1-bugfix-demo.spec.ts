import type { Browser, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, fixturePassword, login, openNewUserSheet, pdfUpload, today } from '../e2e/fixtures';
import { csrfToken, probePost, requestRevision } from '../e2e/audit-support';
import { Narrator, pause, scrollTo, signOut } from './narration';

/**
 * A narrated screen recording of the bug-hunt round 1 fixes, for showing the
 * client. One window; people are switched by clearing cookies. Everything the
 * story needs (people, masters, 205 paid requests, a rejected request, a
 * verbal pay-out and an instalment) is made off camera before the first
 * caption, so make-video.py trims it away. Record and build it as
 * tests/demo/README.md describes.
 */

const runId = Date.now().toString(36).slice(-4);
const narrator = new Narrator('r1-bugfixes', runId);
const caption = (page: Page, step: string, text: string) => narrator.caption(page, step, text);

// Eight short scenes at the shared config's slow-motion.
test.use({ launchOptions: { slowMo: 250 } });

type Person = { email: string; name: string; password: string };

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

async function userId(adminPage: Page, email: string): Promise<string> {
  await adminPage.goto('/users');
  const open = await adminPage.locator('tr', { hasText: email }).getByRole('button', { name: 'Edit' }).getAttribute('data-open');
  if (!open) throw new Error(`no users row for ${email}`);
  return open.replace('user-', '');
}

async function addProject(page: Page, project: string) {
  await page.goto('/projects');
  const form = page.locator('form[action="/projects"]');
  await form.getByLabel('Project name').fill(project);
  await form.getByRole('button', { name: 'Add Project' }).click();
  await expect(page).toHaveURL(/\/projects$/);
}

async function addHead(page: Page, project: string, head: string) {
  await page.goto('/heads');
  const form = page.locator('form[action="/heads"]');
  await form.getByLabel('Project').selectOption({ label: project });
  await form.getByLabel('Head name').fill(head);
  await form.getByRole('button', { name: 'Add Head' }).click();
  await expect(page).toHaveURL(/\/heads$/);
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

async function setReviewSwitch(page: Page, on: boolean) {
  await page.goto('/configuration');
  const form = page.locator('form[action="/configuration/accounts-review"]');
  const box = form.getByRole('checkbox', { name: 'Accounts review before payment' });
  if (on) await box.check();
  else await box.uncheck();
  await form.getByRole('button', { name: 'Save' }).click();
  await expect(page).toHaveURL(/\/configuration$/);
}

async function raiseInvoice(
  page: Page,
  o: { title: string; project: string; head: string; vendor: string; amount: string; approver: string; attachment?: string }
) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill(o.title);
  await page.locator('#project').selectOption({ label: o.project });
  await expect(page.locator('#head option', { hasText: `${o.project} / ${o.head}` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${o.project} / ${o.head}` });
  await page.locator('select#vendor').selectOption({ label: o.vendor });
  await page.getByLabel('Amount').fill(o.amount);
  await page.getByLabel('Invoice number').fill(`INV/${runId.toUpperCase()}/${o.amount}`);
  await page.getByLabel('Invoice date').fill(today());
  await page.getByLabel('Purpose').fill(`${o.title}, running bill.`);
  if (o.attachment) await page.locator('#attachment').setInputFiles(pdfUpload(o.attachment));
  await page.getByLabel('Approver').selectOption({ label: o.approver });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

/**
 * Scrolls the first match to the middle of the window, so the caption bar at
 * the foot never covers it; extra room at the page end lets the last row centre.
 */
async function center(page: Page, selector: string) {
  await page.locator(selector).first().evaluate(el => {
    document.body.style.paddingBottom = '160px';
    el.scrollIntoView({ block: 'center' });
  });
  await pause(page, 700);
}

/** Someone acting off camera, in a context of their own. */
async function offCamera(browser: Browser, who: Person, act: (p: Page) => Promise<void>) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  try {
    const p = await context.newPage();
    await login(p, who.email, who.password);
    await act(p);
  } finally {
    await context.close();
  }
}

async function signedIn(browser: Browser, who: Person) {
  const context = await browser.newContext();
  const p = await context.newPage();
  await login(p, who.email, who.password);
  return p;
}

/** The first value of each named hidden input in `html`, entities decoded. */
function hiddenValues(html: string, names: string[]) {
  const out: Record<string, string> = {};
  for (const n of names) {
    const m = new RegExp(`name="${n}" value="([^"]*)"`).exec(html);
    if (!m) throw new Error(`payment form has no ${n}`);
    out[n] = m[1].replace(/&#34;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
  }
  return out;
}

/**
 * Fills the Paid tab: `n` small reimbursements raised, approved and paid in
 * full through the app's own forms over HTTP (the same POSTs the screens send),
 * so the Accounts queue has more than one page of paid requests.
 */
async function seedPaid(
  req: Page, mgr: Page, acc: Page,
  ids: { manager: string; project: string; head: string },
  n: number
) {
  const [reqCsrf, mgrCsrf, accCsrf] = [await csrfToken(req.context()), await csrfToken(mgr.context()), await csrfToken(acc.context())];
  for (let i = 0; i < n; i++) {
    const amount = String(500 + i);
    const created = await req.request.post('/requests', {
      form: {
        csrf: reqCsrf, type: 'reimbursement', treatment: 'budget', short_title: `Site petty cash ${i + 1} ${runId}`,
        amount, purpose: `Petty cash for the site office, slip ${i + 1}.`, manager_id: ids.manager,
        project_id: ids.project, head_id: ids.head, expense_date: today()
      },
      maxRedirects: 0
    });
    const id = /\/requests\/(\d+)\/submitted/.exec(created.headers()['location'] ?? '')?.[1];
    if (!id) throw new Error(`seed request ${i}: ${created.status()} ${(await created.text()).slice(0, 300)}`);
    const revision = await requestRevision(mgr, Number(id));
    const approved = await mgr.request.post(`/requests/${id}/approve`, {
      form: { csrf: mgrCsrf, approved_amount: amount, note: 'Approved.', revision }, maxRedirects: 0
    });
    expect(approved.status(), `approve ${id}`).toBe(303);
    const reserved = await acc.request.post(`/requests/${id}/record-payment`, { form: { csrf: accCsrf }, maxRedirects: 0 });
    expect(reserved.status(), `reserve ${id}`).toBe(303);
    const form = await (await acc.request.get(`/payments/new?request=${id}`)).text();
    const hidden = hiddenValues(form, ['request_id', 'submission_key', 'expected_paid', 'head_id', 'vendor_payee', 'invoice_no']);
    const paid = await acc.request.post('/payments', {
      multipart: {
        csrf: accCsrf, ...hidden, amount, paid_on: today(), payment_mode: 'neft',
        reference_no: `N${runId.toUpperCase()}${String(i).padStart(5, '0')}`, settlement: 'settled'
      },
      maxRedirects: 0
    });
    if (paid.status() !== 303) throw new Error(`pay ${id}: ${paid.status()} ${(await paid.text()).slice(0, 400)}`);
  }
}

test('Round 1 · the bug fixes, end to end', async ({ page, browser }) => {
  test.setTimeout(1_200_000);
  narrator.start();

  // ---- The world for the story, made off camera. ----
  const site = `Whitefield Site ${runId}`;
  const civil = 'Civil contractors';
  const oldSite = `Old Depot ${runId}`;
  const vendor = `Shree Ganesh Builders ${runId}`;
  const lockMonth = '2031-05';

  const adminCtx = await browser.newContext();
  const adminPage = await adminCtx.newPage();
  await login(adminPage, admin.email, admin.password);
  const ravi = await addPerson(adminPage, 'Ravi', 'Kumar', [/^Requester/]);
  const anil = await addPerson(adminPage, 'Anil', 'Mehta', [/^Manager/]);
  const lakshmi = await addPerson(adminPage, 'Lakshmi', 'Iyer', [/^Accounts —/]);
  const priya = await addPerson(adminPage, 'Priya', 'Sharma', [/^Accounts Manager/]);
  await addProject(adminPage, site);
  await addHead(adminPage, site, civil);
  await addHead(adminPage, site, 'Site office');
  await addProject(adminPage, oldSite);
  await addHead(adminPage, oldSite, 'Rent');
  await addTdsVendor(adminPage, vendor);
  const anilId = await userId(adminPage, anil.email);
  await adminPage.goto('/requests/new?type=vendor_invoice');
  const ids = await adminPage.evaluate(([site, oldSite]) => {
    const value = (selector: string, label: string) =>
      Array.from(document.querySelectorAll<HTMLOptionElement>(selector)).find(o => (o.textContent ?? '').trim() === label)?.value ?? '';
    return {
      site: value('#project option', site),
      office: value('#head option', `${site} / Site office`),
      oldSite: value('#project option', oldSite),
      rent: value('#head option', `${oldSite} / Rent`)
    };
  }, [site, oldSite]);
  for (const [k, v] of Object.entries(ids)) if (!/^\d+$/.test(v)) throw new Error(`no id for ${k}`);

  // Scene 5: 205 paid requests, so the Paid tab has two pages.
  const req = await signedIn(browser, ravi);
  const mgr = await signedIn(browser, anil);
  const acc = await signedIn(browser, lakshmi);
  await seedPaid(req, mgr, acc, { manager: anilId, project: ids.site, head: ids.office }, 205);

  // Scene 4: two unfinished requests filed under the Old Depot project.
  for (const n of [1, 2]) {
    const raised = await probePost(req, '/requests', {
      type: 'reimbursement', treatment: 'budget', short_title: `Depot rent ${n} ${runId}`, amount: String(18000 + n),
      purpose: 'Depot rent for the month.', manager_id: anilId, project_id: ids.oldSite, head_id: ids.rent, expense_date: today()
    });
    if (!/\/submitted$/.test(raised.location ?? '')) throw new Error(`depot request ${n}: ${raised.outcome}`);
  }
  for (const p of [req, mgr, acc]) await p.context().close();

  // Scene 2: a vendor invoice with its bill attached, rejected by Anil.
  let rejectedId = 0;
  const billName = `shuttering-bill-${runId}.pdf`;
  await offCamera(browser, ravi, async p => {
    rejectedId = await raiseInvoice(p, { title: 'Shuttering hire, Block A', project: site, head: civil, vendor, amount: '38500', approver: anil.name, attachment: billName });
  });
  await offCamera(browser, anil, async p => {
    await p.goto(`/requests/${rejectedId}`);
    await p.getByRole('button', { name: 'Reject', exact: true }).click();
    await p.locator('#rj-reason').fill('Raise it against next month’s hire order.');
    await p.getByRole('button', { name: 'Reject permanently' }).click();
    await expect(p).toHaveURL(/\/approvals$/);
  });

  // Scene 6: an urgent request paid on Anil's verbal approval.
  let verbalId = 0;
  await offCamera(browser, ravi, async p => {
    await p.goto('/requests/new?type=reimbursement');
    await p.getByLabel('Short title').fill('Generator repair, site office');
    await p.locator('#project').selectOption({ label: site });
    await expect(p.locator('#head option', { hasText: `${site} / Site office` })).toHaveCount(1);
    await p.locator('#head').selectOption({ label: `${site} / Site office` });
    await p.getByLabel('Amount').fill('24500');
    await p.getByLabel('Expense date').fill(today());
    await p.getByLabel('Purpose').fill('Generator alternator replaced.');
    await p.getByLabel('Approver').selectOption({ label: anil.name });
    await p.getByRole('button', { name: 'Submit request' }).click();
    await expect(p).toHaveURL(/\/requests\/\d+\/submitted$/);
    verbalId = Number(new URL(p.url()).pathname.split('/')[2]);
    await p.goto(`/requests/${verbalId}`);
    await p.getByRole('link', { name: 'Mark as urgent' }).click();
    const sheet = p.locator('#mark-urgent-sheet');
    await sheet.getByLabel(/Why is it urgent/).fill('Generator down, site stopped');
    await sheet.getByRole('checkbox', { name: /is unavailable and approved this verbally/ }).check();
    await sheet.getByLabel('How').selectOption('phone');
    await sheet.getByLabel(/^Note/).fill('Approved on call');
    await sheet.getByRole('button', { name: 'Mark as urgent' }).click();
    await expect(p).toHaveURL(new RegExp(`/requests/${verbalId}$`));
  });
  await offCamera(browser, lakshmi, async p => {
    await p.goto('/accounts-queue');
    await p.getByRole('link', { name: /Urgent · verbal approval/ }).click();
    const card = p.locator('.req-card').filter({ has: p.locator(`a[href="/requests/${verbalId}"]`) });
    await card.getByRole('link', { name: 'Pay on verbal approval' }).click();
    const confirm = p.locator('#pay-verbal-sheet');
    await confirm.getByRole('checkbox', { name: /I've checked this verbal approval/ }).check();
    await confirm.getByRole('button', { name: 'Pay on verbal approval' }).click();
    await expect(p).toHaveURL(new RegExp(`/payments/new\\?request=${verbalId}$`));
    await p.getByLabel('Amount actually paid').fill('24500');
    await p.getByLabel('Paid on').fill(today());
    await p.getByLabel('Payment mode').selectOption('neft');
    await p.getByLabel('Transaction / UTR reference').fill(`N${runId.toUpperCase()}V0001`);
    await p.getByRole('button', { name: /Payment settled/ }).click();
    const settle = p.locator('.overlay .sheet');
    await settle.locator('input[name="settlement"][value="settled"]').check();
    await settle.getByRole('button', { name: 'Confirm and save payment' }).click();
    await expect(p).toHaveURL(/\/payments\/\d+$/);
  });

  // Scene 1: Accounts review on; ₹1,06,200 approved, reviewed with 2% TDS and
  // paid ₹50,000 as an instalment (₹47,876 to the bank plus ₹2,124 TDS).
  await setReviewSwitch(adminPage, true);
  await adminCtx.close();
  let instalmentId = 0;
  await offCamera(browser, ravi, async p => {
    instalmentId = await raiseInvoice(p, { title: 'Foundation works, Block B', project: site, head: civil, vendor, amount: '106200', approver: anil.name });
  });
  await offCamera(browser, anil, p => approveOnSheet(p, instalmentId, '106200'));
  await offCamera(browser, priya, async p => {
    await p.goto(`/requests/${instalmentId}/accounts-review`);
    await expect(p.locator('[data-net]')).toHaveText('₹1,04,076.00');
    await p.locator('.picker label.pk', { hasText: lakshmi.name }).click();
    await p.getByRole('button', { name: 'Approve & assign to Lakshmi' }).click();
    await expect(p).toHaveURL(/\/accounts-review\?assigned=\d+$/);
  });
  await offCamera(browser, lakshmi, async p => {
    await p.goto(`/payments/new?request=${instalmentId}`);
    await p.getByLabel('Amount sent to the bank').fill('47876');
    await p.getByLabel('Paid on').fill(today());
    await p.getByLabel('Payment mode').selectOption('neft');
    await p.getByLabel('Transaction / UTR reference').fill(`UTR${runId.toUpperCase()}1001`);
    await p.getByRole('button', { name: /Payment settled/ }).click();
    const sheet = p.locator('.overlay .sheet');
    await sheet.locator('input[name="settlement"][value="installment"]').check();
    await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
    await expect(p).toHaveURL(/\/payments\/\d+$/);
  });

  // ---- On camera. ----

  // 0 · Opening.
  await login(page, priya.email, priya.password);
  await caption(page, 'Round 1', 'Bug-hunt round one. Here are the main fixes you will notice, shown in the real app.');

  // 1 · USR-01: re-review after an instalment.
  await page.goto(`/requests/${instalmentId}`);
  await narrator.highlight(page, '.rh-status');
  await caption(page, '1 / 8', 'A vendor bill of ₹1,06,200 was approved and paid ₹50,000 as an instalment. The balance has come back to Priya, the Accounts Manager, for review.');
  await page.goto(`/requests/${instalmentId}/accounts-review`);
  const net = page.locator('[data-net-block]');
  await expect(net.locator('.cmp-row', { hasText: 'Unpaid balance (gross)' })).toContainText('₹56,200.00');
  await expect(page.locator('[data-net]')).toHaveText('₹56,200.00');
  await scrollTo(page, '[data-net-block]');
  await narrator.highlight(page, '[data-net-block]');
  await caption(page, '1 / 8', 'The review now works from the unpaid balance: ₹56,200, not the full ₹1,06,200 again.');
  const applied = page.locator('[data-applied-deductions]');
  await expect(applied).toContainText('₹2,124.00');
  await scrollTo(page, '[data-applied-deductions]');
  await narrator.highlight(page, '[data-applied-deductions]');
  await caption(page, '1 / 8', 'The ₹2,124 TDS already taken on the first payment is shown as history, read only. It cannot be entered twice.');
  const line = page.locator('#ded-rows .ded-row');
  await expect(line.getByLabel('Amount')).toHaveValue('');
  await line.getByLabel('Section').pressSequentially('194C', { delay: 40 });
  await line.getByLabel('Rate').pressSequentially('2', { delay: 40 });
  await line.getByLabel('Amount').fill('1124');
  await expect(page.locator('[data-net]')).toHaveText('₹55,076.00');
  await page.locator('[data-net-block]').evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 700);
  await narrator.highlight(page, '#ded-rows .ded-row, [data-net-block]');
  await caption(page, '1 / 8', 'A TDS of ₹1,124 on the balance brings the net to ₹55,076, and it goes on the next payment. Before the fix, it was shown here and then dropped.');
  await signOut(page);

  // 2 · DAT-01, DAT-02: re-raise once.
  await login(page, ravi.email, ravi.password);
  await page.goto(`/requests/${rejectedId}`);
  const raiseAgain = page.getByRole('button', { name: 'Raise it again' });
  await expect(raiseAgain).toBeVisible();
  await raiseAgain.evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 700);
  await narrator.highlight(page, 'form[action$="/reraise"] button');
  await caption(page, '2 / 8', 'Ravi’s shuttering bill was rejected. He raises it again, and presses the button twice.');
  // A second tab on the same page, off camera, presses it too.
  const tabB = await page.context().newPage();
  await tabB.goto(`/requests/${rejectedId}`);
  await raiseAgain.dblclick();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const copyId = new URL(page.url()).pathname.split('/')[2];
  expect(Number(copyId)).not.toBe(rejectedId);
  await tabB.getByRole('button', { name: 'Raise it again' }).click();
  await expect(tabB).toHaveURL(/\/requests\/\d+\/submitted$/);
  expect(new URL(tabB.url()).pathname.split('/')[2], 'the second tab lands on the same new request').toBe(copyId);
  await tabB.close();
  await page.goto(`/requests?bucket=all&q=${encodeURIComponent('Shuttering hire')}`);
  await expect(page.locator(`a[href="/requests/${copyId}"]`).first()).toBeVisible();
  await expect(page.locator(`a[href="/requests/${rejectedId}"]`).first()).toBeVisible();
  await expect(page.locator('main .req-card, main table tbody tr').filter({ hasText: 'Shuttering hire' })).toHaveCount(2);
  await narrator.highlight(page, 'main table tbody tr, main .req-card');
  await caption(page, '2 / 8', 'Even pressed twice, and again from a second tab, there is just one new request beside the rejected one.');
  await page.goto(`/requests/${copyId}`);
  const bill = page.getByText(billName, { exact: true });
  await expect(bill).toBeVisible();
  await bill.scrollIntoViewIfNeeded();
  await pause(page, 700);
  await narrator.highlight(page, `:text-is("${billName}")`);
  await caption(page, '2 / 8', 'The new request carries the original bill. Before the fix, the attachment was lost.');
  await page.goto(`/requests/${rejectedId}`);
  const view = page.getByRole('link', { name: 'View re-raised request' });
  await expect(view).toHaveAttribute('href', `/requests/${copyId}`);
  await view.evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 700);
  await narrator.highlight(page, `a[href="/requests/${copyId}"]:has-text("View re-raised request")`);
  await caption(page, '2 / 8', 'And the rejected request now links to it with “View re-raised request”, instead of offering to raise it again.');
  await signOut(page);

  // 3 · ADM-04: vendor master checks.
  await login(page, admin.email, admin.password);
  await page.goto('/vendors/new');
  await page.getByLabel('Vendor name').fill(`Sai Ready Mix ${runId}`);
  await page.getByLabel('PAN', { exact: true }).pressSequentially('ABCD1234', { delay: 40 });
  await page.getByLabel('Default TDS rate').fill('250');
  await page.getByLabel('IFSC').pressSequentially('HDFC1234567', { delay: 40 });
  await caption(page, '3 / 8', 'The vendor master. The admin types a PAN that is too short, an IFSC without its zero, and a TDS rate of 250 percent.');
  await page.getByRole('button', { name: 'Save vendor' }).click();
  const summary = page.locator('.alert.error', { hasText: 'Correct these fields' });
  await expect(summary).toBeVisible();
  await expect(page.getByLabel('PAN', { exact: true })).toHaveAttribute('aria-invalid', 'true');
  await expect(page.locator('#v-rate-error')).toBeVisible();
  await expect(page.locator('#b-ifsc-error')).toBeVisible();
  await expect(page.getByLabel('Default TDS rate')).toHaveValue('250');
  await narrator.highlight(page, '.alert.error');
  await caption(page, '3 / 8', 'Saving is refused. The summary lists each bad field and links to it, and nothing typed is lost.');
  await center(page, '#v-pan-error');
  await narrator.highlight(page, '#v-pan-error, #v-rate-error');
  await caption(page, '3 / 8', 'Each field says what is wrong: a PAN is five letters, four digits and a letter, and a rate must be from 0 to 100.');
  await page.getByLabel('PAN', { exact: true }).fill('');
  await page.getByLabel('PAN', { exact: true }).pressSequentially('aabcs1429b', { delay: 40 });
  await page.getByLabel('Default TDS rate').fill('2%');
  await page.getByLabel('IFSC').fill('');
  await page.getByLabel('IFSC').pressSequentially('hdfc0000521', { delay: 40 });
  await caption(page, '3 / 8', 'Now the correct values, typed in small letters.');
  await page.getByRole('button', { name: 'Save vendor' }).click();
  await expect(page).toHaveURL(/\/vendors\/\d+$/);
  await expect(page.getByLabel('PAN', { exact: true })).toHaveValue('AABCS1429B');
  await expect(page.getByLabel('IFSC')).toHaveValue('HDFC0000521');
  await scrollTo(page, '#v-pan');
  await narrator.highlight(page, '#v-pan, #b-ifsc');
  await caption(page, '3 / 8', 'The vendor saves, with the PAN and IFSC stored in capitals.');

  // 4 · DAT-07: retiring a project.
  await page.goto('/projects');
  const projectRow = () => page.locator('tbody tr').filter({ has: page.locator(`input[name="name"][value="${oldSite}"]`) });
  await projectRow().scrollIntoViewIfNeeded();
  await narrator.highlight(page, `tbody tr:has(input[name="name"][value="${oldSite}"])`);
  await caption(page, '4 / 8', 'The admin retires the Old Depot project: untick Active, then Save.');
  await projectRow().locator('input[name="active"]').uncheck();
  await projectRow().getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Deactivate ${oldSite}?`);
  await expect(page.getByText('2 unfinished requests are still filed under this project.')).toBeVisible();
  await narrator.highlight(page, 'main');
  await caption(page, '4 / 8', 'Before, it was retired at once. Now the app asks first, and says two unfinished requests are still filed under it, with links to them.');
  await page.getByRole('link', { name: 'Cancel' }).click();
  await expect(page).toHaveURL(/\/projects/);
  await expect(projectRow().locator('input[name="active"]')).toBeChecked();
  await projectRow().scrollIntoViewIfNeeded();
  await narrator.highlight(page, `tbody tr:has(input[name="name"][value="${oldSite}"]) input[name="active"]`);
  await caption(page, '4 / 8', 'Cancel leaves the project active, exactly as it was.');
  await signOut(page);

  // 5 · PERF-02: Paid tab paging.
  await login(page, lakshmi.email, lakshmi.password);
  await page.goto('/accounts-queue?tab=paid');
  const paging = page.locator('.cluster', { hasText: 'Showing' });
  await expect(paging).toContainText(/Showing 1–200 of 20\d/);
  const total = (/of (\d+)/.exec(await paging.innerText()) ?? [])[1];
  await caption(page, '5 / 8', 'The Accounts queue, Paid tab. Before, it tried to list every paid request on one enormous page. In our load test, that one page was over eighty megabytes.');
  await center(page, '.cluster:has-text("Showing")');
  await narrator.highlight(page, '.cluster:has-text("Showing")');
  await caption(page, '5 / 8', `Now it shows the newest 200 and says so: showing 1 to 200 of ${total}.`);
  await paging.getByRole('link', { name: 'Older →' }).click();
  await expect(page.locator('.cluster', { hasText: 'Showing' })).toContainText(`Showing 201–${total} of ${total}`);
  await center(page, '.cluster:has-text("Showing")');
  await narrator.highlight(page, '.cluster:has-text("Showing")');
  await caption(page, '5 / 8', 'Older takes her to the rest, and Newer brings her back.');
  await signOut(page);

  // 6 · USR-04: honest status text.
  await login(page, anil.email, anil.password);
  await page.goto(`/requests/${verbalId}`);
  const waiting = page.locator('.waiting.you');
  await expect(waiting).toHaveText('Waiting on you to record your approval');
  await narrator.highlight(page, '.waiting.you');
  await caption(page, '6 / 8', 'Anil approved this generator repair by phone, and Accounts paid it. His approval is not yet in the app.');
  await caption(page, '6 / 8', 'It used to say “Nothing pending”. Now it tells him: waiting on you to record your approval.');
  await signOut(page);
  await login(page, ravi.email, ravi.password);
  await page.goto(`/requests/${verbalId}`);
  await expect(page.locator('.waiting')).toContainText(`Waiting on ${anil.name} to record their approval`);
  await narrator.highlight(page, '.waiting');
  await caption(page, '6 / 8', 'Ravi, who raised it, sees whom it is waiting on: Anil, to record his approval.');
  await signOut(page);

  // 7 · ADM-03: locking a month.
  await login(page, admin.email, admin.password);
  await page.goto('/budgets/new');
  const monthField = page.locator('#bp-month');
  await expect(monthField).not.toHaveValue('');
  const suggested = await monthField.inputValue();
  await narrator.highlight(page, '#bp-month');
  await caption(page, '7 / 8', 'Create a monthly budget suggests the next month to plan. Remember this month.');
  await page.goto(`/grid?month=${lockMonth}`);
  const lockForm = page.locator(`form[action="/months/${lockMonth}/lock"]`);
  await lockForm.scrollIntoViewIfNeeded();
  await lockForm.getByLabel('Lock reason').pressSequentially('Freeze ahead of the audit', { delay: 30 });
  await caption(page, '7 / 8', 'The admin locks May 2031, far ahead, with a reason.');
  page.once('dialog', d => d.accept());
  await lockForm.getByRole('button', { name: 'Lock Month' }).click();
  await expect(page.locator('.locked')).toContainText(`Month ${lockMonth} is locked`);
  await page.locator('.locked').evaluate(el => el.scrollIntoView({ block: 'center' }));
  await narrator.highlight(page, '.locked');
  await caption(page, '7 / 8', 'May 2031 is locked, with who locked it and why.');
  await page.goto('/months');
  const lockRow = page.locator('tr', { has: page.locator(`strong:text-is("${lockMonth}")`) });
  await expect(lockRow).toContainText('Locked only');
  await lockRow.scrollIntoViewIfNeeded();
  await narrator.highlight(page, `tr:has(strong:text-is("${lockMonth}"))`);
  await caption(page, '7 / 8', 'Monthly plans lists it as “Locked only”, with no budget. Before, locking quietly created an empty plan for it.');
  await page.goto('/budgets/new');
  await expect(monthField).toHaveValue(suggested);
  await narrator.highlight(page, '#bp-month');
  await caption(page, '7 / 8', 'And the suggested month has not jumped to June 2031. It is the same month as before.');

  // 8 · JOB-02: two backups at once.
  await page.goto('/backups');
  const rows = page.locator('tbody tr td[data-label="Backup folder"]');
  const before = new Set(await rows.allInnerTexts());
  await caption(page, '8 / 8', 'Last, backups. Two Create Backup presses in the same second used to clash, and one failed.');
  const csrf = await csrfToken(page.context());
  const presses = await Promise.all([0, 1].map(() => page.request.post('/backups', { form: { csrf }, maxRedirects: 0 })));
  for (const r of presses) expect(r.status()).toBe(303);
  await page.goto('/backups');
  await expect(rows).toHaveCount(before.size + 2);
  const fresh = (await rows.allInnerTexts()).map(n => n.trim()).filter(n => !before.has(n));
  expect(new Set(fresh).size).toBe(2);
  await narrator.highlight(page, fresh.map(n => `td[data-label="Backup folder"]:text-is("${n}")`).join(', '));
  await caption(page, '8 / 8', 'Now both presses succeed, each in its own folder.');

  // Close.
  await caption(page, 'Round 1', 'That is round one: balances, re-raises, vendor checks, retiring, paging, status text, month locks and backups, all fixed and tested.');
  await pause(page, 1500);
  narrator.save();
});
