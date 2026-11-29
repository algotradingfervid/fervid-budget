import type { Browser, Page } from '@playwright/test';
import { test, expect, admin, approveOnSheet, fixturePassword, login, openNewUserSheet, today, pickVendor } from '../e2e/fixtures';
import { csrfToken, probePost, requestRevision } from '../e2e/audit-support';
import { Narrator, pause, scrollTo, signOut } from './narration';

/**
 * A narrated screen recording of the bug-hunt round 2 fixes, for showing the
 * client. One window; people are switched by clearing cookies. The people,
 * masters, requests and the long lists the story needs are made off camera
 * before the first caption, so make-video.py trims them away. Two short
 * off-camera steps happen mid-story (another person's edit, a reassignment,
 * a reply); the captions say what they did. Record and build it as
 * tests/demo/README.md describes.
 */

const runId = Date.now().toString(36).slice(-4);
const narrator = new Narrator('r2-bugfixes', runId);
const caption = (page: Page, step: string, text: string) => narrator.caption(page, step, text);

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
  await adminPage.goto(`/users?q=${encodeURIComponent(email)}`);
  const id = await adminPage.locator('tr', { hasText: email }).locator('input[name="edit"]').getAttribute('value');
  if (!id) throw new Error(`no users row for ${email}`);
  return id;
}

/** Replaces a user's roles with exactly the one whose checkbox label starts with `role`. */
async function setOnlyRole(adminPage: Page, email: string, role: string) {
  await adminPage.goto(`/users?q=${encodeURIComponent(email)}`);
  await adminPage.locator('tr', { hasText: email }).getByRole('button', { name: 'Edit' }).click();
  const edit = adminPage.locator('.overlay:not([hidden])');
  await expect(edit).toBeVisible();
  const boxes = edit.locator('input[name="role_ids"]');
  for (let i = 0; i < (await boxes.count()); i++) await boxes.nth(i).uncheck();
  await edit.getByRole('checkbox', { name: new RegExp(`^${role}`) }).check();
  await edit.getByRole('button', { name: 'Save user' }).click();
  await expect(adminPage).toHaveURL(/\/users$/);
}

async function addVendor(page: Page, name: string): Promise<string> {
  const made = await probePost(page, '/vendors', { name, vendor_type: 'company', status: 'active' });
  const id = /\/vendors\/(\d+)$/.exec(made.location ?? '')?.[1];
  if (!id) throw new Error(`vendor ${name}: ${made.status} ${made.body?.slice(0, 300)}`);
  return id;
}

/** Raises a reimbursement through the form, routed to `approver`; returns its id. */
async function raiseReimbursement(page: Page, title: string, amount: string, approver: string, purpose = `${title}.`) {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: 'Operations / Office Rent' });
  await page.getByLabel('Amount').fill(amount);
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill(purpose);
  await page.getByLabel('Approver').selectOption({ label: approver });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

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

/** Shows a closed select's options as an open list, so the viewer can read them. */
async function openList(page: Page, selector: string) {
  await page.locator(selector).evaluate((el: HTMLSelectElement) => {
    el.size = el.options.length;
    el.style.height = 'auto';
  });
}

test('Round 2 · the bug fixes, end to end', async ({ page, browser }) => {
  test.setTimeout(1_500_000);
  narrator.start();

  // ---- The world for the story, made off camera. ----
  const omSai = `Om Sai Traders ${runId}`;
  const zenith = `Zenith Traders ${runId}`;
  const siteHead = `Site Head ${runId}`;

  const adminCtx = await browser.newContext();
  const adminPage = await adminCtx.newPage();
  await login(adminPage, admin.email, admin.password);
  const ravi = await addPerson(adminPage, 'Ravi', 'Kumar', [/^Requester/]);
  const meena = await addPerson(adminPage, 'Meena', 'Joshi', [/^Requester/]);
  const farhan = await addPerson(adminPage, 'Farhan', 'Ali', [/^Requester/]);
  const anil = await addPerson(adminPage, 'Anil', 'Mehta', [/^Manager/]);
  const kavita = await addPerson(adminPage, 'Kavita', 'Rao', [/^Manager/]);
  const suresh = await addPerson(adminPage, 'Suresh', 'Nair', [/^Manager/]);
  const lakshmi = await addPerson(adminPage, 'Lakshmi', 'Iyer', [/^Accounts —/]);
  const priya = await addPerson(adminPage, 'Priya', 'Sharma', [/^Accounts Manager/]);
  const anilId = await userId(adminPage, anil.email);
  await adminPage.goto('/requests/new?type=vendor_invoice');
  const ids = await adminPage.evaluate(() => {
    const value = (selector: string, label: string) =>
      Array.from(document.querySelectorAll<HTMLOptionElement>(selector)).find(o => (o.textContent ?? '').trim() === label)?.value ?? '';
    return { project: value('#project option', 'Operations'), head: value('#head option', 'Operations / Office Rent') };
  });
  for (const [k, v] of Object.entries(ids)) if (!/^\d+$/.test(v)) throw new Error(`no id for ${k}`);

  // Scene 6: a role that may approve but sees only its own requests.
  await adminPage.goto('/roles');
  await adminPage.getByRole('button', { name: 'New role' }).click();
  await adminPage.locator('#role-new').getByLabel('Role name').fill(siteHead);
  await adminPage.locator('#role-new').getByRole('button', { name: 'Create role' }).click();
  await expect(adminPage).toHaveURL(/\/roles\?role=\d+$/);
  const roleId = new URL(adminPage.url()).searchParams.get('role')!;
  const roleForm = new URLSearchParams({ csrf: await csrfToken(adminCtx), role_id: roleId, name: siteHead, description: 'Approves; sees own requests only', scope_request: 'own' });
  for (const g of ['approval:approve', 'approval:reject', 'request:view', 'request:create']) roleForm.append('perm', g);
  const saved = await adminPage.request.post('/roles', {
    headers: { 'content-type': 'application/x-www-form-urlencoded' }, data: roleForm.toString(), maxRedirects: 0
  });
  expect(saved.status(), 'role saved').toBe(303);

  // Scenes 5 and 8: a vendor with Ravi's open invoice INV-12 on it.
  const omSaiId = await addVendor(adminPage, omSai);
  // Scene 7: 120 vendors, so the list has two pages.
  const zenithIds: string[] = [];
  for (let i = 1; i <= 120; i++) zenithIds.push(await addVendor(adminPage, `${zenith} ${String(i).padStart(3, '0')}`));

  const req = await signedIn(browser, ravi);
  const raise = async (p: Page, form: Record<string, string>) => {
    const r = await probePost(p, '/requests', { treatment: 'budget', manager_id: anilId, ...form });
    const id = /\/requests\/(\d+)\/submitted/.exec(r.location ?? '')?.[1];
    if (!id) throw new Error(`raise ${form.short_title}: ${r.status} ${r.body?.slice(0, 400)}`);
    return Number(id);
  };
  const invoice = (title: string, vendorId: string, invoiceNo: string, amount: string) => ({
    type: 'vendor_invoice', short_title: title, amount, purpose: `${title}.`, project_id: ids.project, head_id: ids.head,
    vendor_id: vendorId, invoice_no: invoiceNo, invoice_date: today()
  });
  const inv12 = await raise(req, invoice('Cement bags, Block C', omSaiId, 'INV-12', '18400'));
  await raise(req, invoice('Steel binding wire', zenithIds[119], `ZT-${runId}-120`, '9600'));
  await req.context().close();

  // Scene 7: 110 employee advances raised by Farhan, approved by Anil and paid
  // by Lakshmi through the app's own forms over HTTP, for the recoverables report.
  const far = await signedIn(browser, farhan);
  const mgr = await signedIn(browser, anil);
  const acc = await signedIn(browser, lakshmi);
  const [mgrCsrf, accCsrf] = [await csrfToken(mgr.context()), await csrfToken(acc.context())];
  let advanceTotal = 0;
  for (let i = 0; i < 110; i++) {
    const amount = String(2000 + i * 50);
    advanceTotal += Number(amount);
    const id = await raise(far, {
      type: 'employee_advance', treatment: 'recoverable', recoverable_category: 'employee_advance',
      short_title: `Site travel advance ${i + 1}`, amount, purpose: 'Travel float for the site visit.',
      advance_reason: 'Travel float for the site visit.', expected_return_date: '2027-03-31', repayment_notes: 'Settled against the trip bills.'
    });
    const revision = await requestRevision(mgr, id);
    const approved = await mgr.request.post(`/requests/${id}/approve`, {
      form: { csrf: mgrCsrf, approved_amount: amount, note: 'Approved.', revision }, maxRedirects: 0
    });
    expect(approved.status(), `approve ${id}`).toBe(303);
    const reserved = await acc.request.post(`/requests/${id}/record-payment`, { form: { csrf: accCsrf }, maxRedirects: 0 });
    expect(reserved.status(), `reserve ${id}`).toBe(303);
    const form = await (await acc.request.get(`/payments/new?request=${id}`)).text();
    const hidden: Record<string, string> = {};
    for (const n of ['request_id', 'submission_key', 'expected_paid', 'head_id', 'vendor_payee', 'invoice_no']) {
      const m = new RegExp(`name="${n}" value="([^"]*)"`).exec(form);
      if (m) hidden[n] = m[1].replace(/&#34;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
    }
    const paid = await acc.request.post('/payments', {
      multipart: {
        csrf: accCsrf, ...hidden, amount, paid_on: today(), payment_mode: 'neft',
        reference_no: `A${runId.toUpperCase()}${String(i).padStart(5, '0')}`, settlement: 'settled'
      },
      maxRedirects: 0
    });
    if (paid.status() !== 303) throw new Error(`pay ${id}: ${paid.status()} ${(await paid.text()).slice(0, 400)}`);
  }
  for (const p of [far, mgr, acc]) await p.context().close();

  // Scene 1: an urgent generator repair Anil approved by phone.
  let verbalId = 0;
  // Scene 2: two requests waiting on Anil. Scene 3: one Anil approved.
  // Scene 4: one Anil will approve with JavaScript off. Scene 6: one Suresh rejects.
  let commentedId = 0, editedId = 0, holdId = 0, nojsId = 0, rejectedId = 0;
  await offCamera(browser, ravi, async p => {
    verbalId = await raiseReimbursement(p, 'Generator repair, site office', '24500', anil.name, 'Generator alternator replaced.');
    await p.goto(`/requests/${verbalId}`);
    await p.getByRole('link', { name: 'Mark as urgent' }).click();
    const sheet = p.locator('#mark-urgent-sheet');
    await sheet.getByLabel(/Why is it urgent/).fill('Generator down, site stopped');
    await sheet.getByRole('checkbox', { name: /is unavailable and approved this verbally/ }).check();
    await sheet.getByLabel('How').selectOption('phone');
    await sheet.getByLabel(/^Note/).fill('Approved on call');
    await sheet.getByRole('button', { name: 'Mark as urgent' }).click();
    await expect(p).toHaveURL(new RegExp(`/requests/${verbalId}$`));
    commentedId = await raiseReimbursement(p, 'Site office rent, December', '42000', anil.name);
    editedId = await raiseReimbursement(p, 'Diesel for the generator', '6800', anil.name, 'Diesel for the generator, 80 litres.');
    holdId = await raiseReimbursement(p, 'Tiles for the lobby', '31500', anil.name);
    nojsId = await raiseReimbursement(p, 'Scaffolding hire, Block A', '12000', anil.name);
    rejectedId = await raiseReimbursement(p, 'Safety helmets, 40 nos', '16000', suresh.name);
  });
  await offCamera(browser, anil, p => approveOnSheet(p, holdId, '31500'));
  await offCamera(browser, suresh, async p => {
    await p.goto(`/requests/${rejectedId}`);
    await p.getByRole('button', { name: 'Reject', exact: true }).click();
    await p.locator('#rj-reason').fill('Raise it after the stock check.');
    await p.getByRole('button', { name: 'Reject permanently' }).click();
    await expect(p).toHaveURL(/\/approvals$/);
  });
  await setOnlyRole(adminPage, suresh.email, siteHead);

  const setReview = async (on: boolean) => {
    const form: Record<string, string> = on ? { enabled: 'on' } : {};
    const r = await probePost(adminPage, '/configuration/accounts-review', form);
    expect(r.status, 'accounts review switch').toBe(303);
  };
  await setReview(false);

  // ---- On camera. ----

  // 0 · Opening.
  await login(page, lakshmi.email, lakshmi.password);
  await caption(page, 'Round 2', 'Bug-hunt round two. Here are the main fixes, shown in the real app.');

  // 1 · R2-5: a verbal approval cannot pay a changed amount.
  await page.goto('/accounts-queue');
  await page.getByRole('link', { name: /Urgent · verbal approval/ }).click();
  const card = page.locator('.req-card').filter({ has: page.locator(`a[href="/requests/${verbalId}"]`) });
  await card.getByRole('link', { name: 'Pay on verbal approval' }).click();
  await expect(page).toHaveURL(new RegExp(`/requests/${verbalId}/pay-verbal$`));
  const confirm = page.locator('#pay-verbal-sheet');
  await expect(confirm.locator('.compare')).toContainText('₹24,500.00');
  await narrator.highlight(page, '#pay-verbal-sheet .compare');
  await caption(page, '1 / 8', 'The most serious fix. Anil approved this ₹24,500 generator repair by phone, and Lakshmi in Accounts opens the window to pay it.');
  await caption(page, '1 / 8', 'While her window is open, Ravi, who raised it, edits the amount to ₹2,45,000.');
  await offCamera(browser, ravi, async p => {
    await p.goto(`/requests/${verbalId}/edit`);
    await p.getByLabel('Amount').fill('245000');
    await p.getByRole('button', { name: /^Save and notify/ }).click();
    await expect(p).toHaveURL(new RegExp(`/requests/${verbalId}$`));
  });
  await confirm.getByRole('checkbox', { name: /I've checked this verbal approval/ }).check();
  await caption(page, '1 / 8', 'Lakshmi ticks the check and confirms. Before the fix, this paid the new amount on Anil’s approval of the old one.');
  await confirm.getByRole('button', { name: 'Pay on verbal approval' }).click();
  const refusal = page.locator('#pay-verbal-sheet .banner.bad');
  await expect(refusal).toContainText(/This request changed/);
  await expect(page.locator('#pay-verbal-sheet .compare')).toContainText('₹2,45,000.00');
  await narrator.highlight(page, '#pay-verbal-sheet .banner.bad');
  await caption(page, '1 / 8', 'Now it is refused: this request changed after you opened it. Nothing was paid.');
  await scrollTo(page, '#pay-verbal-sheet .compare');
  await narrator.highlight(page, '#pay-verbal-sheet .compare, #verbal_how');
  await caption(page, '1 / 8', 'The window now shows the new amount, and the phone approval no longer counts. A fresh approval has to be entered.');
  await page.goto(`/requests/${verbalId}`);
  await expect(page.locator('.rh-status')).toContainText('Awaiting approval');
  await narrator.highlight(page, '.rh-status');
  await caption(page, '1 / 8', 'The request is still awaiting approval, with no payment against it.');
  await signOut(page);

  // 2 · R2-17: a stale form keeps other people's changes.
  await login(page, anil.email, anil.password);
  await page.goto(`/requests/${commentedId}`);
  await page.getByRole('button', { name: /^Approve / }).click();
  const approve = page.locator('#approve-sheet');
  await expect(approve).toBeVisible();
  await caption(page, '2 / 8', 'Anil opens the approve sheet for the December rent. Meanwhile Ravi adds a comment to the request.');
  await offCamera(browser, ravi, async p => {
    await p.goto(`/requests/${commentedId}`);
    await p.getByLabel('Add a comment').fill('The landlord’s receipt follows by mail.');
    await p.getByRole('button', { name: 'Post comment' }).click();
  });
  await approve.getByRole('button', { name: 'Approve request' }).click();
  await expect(page).toHaveURL(/\/approvals$/);
  await page.goto(`/requests/${commentedId}`);
  await expect(page.locator('.rh-status')).toContainText('Approved');
  await narrator.highlight(page, '.rh-status');
  await caption(page, '2 / 8', 'Before, a comment made his open sheet out of date, and the approval was refused. Now it goes straight through.');
  await signOut(page);

  await login(page, ravi.email, ravi.password);
  await page.goto(`/requests/${editedId}/edit`);
  const purpose = page.getByLabel('Purpose');
  await purpose.fill('Diesel for the generator, 120 litres for the week.');
  await scrollTo(page, '#purp');
  await caption(page, '2 / 8', 'Ravi has the edit form open on his diesel request, and corrects the purpose. Meanwhile an admin moves the approval from Anil to Kavita.');
  const adminReassign = await browser.newContext();
  try {
    const p = await adminReassign.newPage();
    await login(p, admin.email, admin.password);
    await p.goto(`/requests/${editedId}`);
    await p.getByRole('button', { name: 'Reassign approval' }).click();
    const sheet = p.locator('#reassign-approver-sheet');
    await sheet.getByLabel('Send it to').selectOption({ label: kavita.name });
    await sheet.getByLabel('Why').fill('Anil is on leave this week');
    await sheet.getByRole('button', { name: 'Reassign' }).click();
    await expect(p).toHaveURL(new RegExp(`/requests/${editedId}$`));
  } finally {
    await adminReassign.close();
  }
  await page.getByRole('button', { name: /^Save and notify/ }).click();
  await expect(page.locator('.alert.error, .banner.bad').first()).toContainText(/changed/i);
  await expect(page.locator('#apr option:checked')).toHaveText(kavita.name);
  const typed = page.locator('.hint[role="status"]', { hasText: 'You typed:' });
  await expect(typed).toContainText(anil.name);
  await expect(purpose).toHaveValue('Diesel for the generator, 120 litres for the week.');
  await narrator.highlight(page, '.alert.error, .banner.bad');
  await caption(page, '2 / 8', 'Saving says the request changed since he opened it.');
  await center(page, '#apr');
  await narrator.highlight(page, `#apr, .hint[role="status"]:has-text("You typed:")`);
  await caption(page, '2 / 8', 'Before, saving again would have quietly put Anil back. Now the form shows Kavita, the new approver, with “You typed: Anil” beside it.');
  await center(page, '#purp');
  await narrator.highlight(page, '#purp');
  await caption(page, '2 / 8', 'And Ravi’s own correction to the purpose is kept, exactly as he typed it.');
  await signOut(page);

  // 3 · USR-05, USR-06: holds reach the right people.
  await login(page, lakshmi.email, lakshmi.password);
  await page.goto(`/requests/${holdId}`);
  const number = (await page.locator('.rh-no').first().innerText()).trim();
  await page.getByRole('button', { name: 'Put on hold' }).click();
  await page.locator('#hold-reason').fill('Please upload the stamped tile invoice.');
  await caption(page, '3 / 8', 'Lakshmi puts Ravi’s approved tile bill on hold: she needs the stamped invoice.');
  await page.locator('#hold-sheet').getByRole('button', { name: 'Put on hold' }).click();
  await expect(page.getByRole('button', { name: 'Release hold' })).toBeVisible();
  await signOut(page);
  await login(page, ravi.email, ravi.password);
  await page.goto('/requests?bucket=needs-me');
  const mine = page.locator('.rc-no', { hasText: number });
  await expect(mine).toHaveCount(1);
  await center(page, `.rc-no:has-text("${number}")`);
  await narrator.highlight(page, `.req-card:has(.rc-no:has-text("${number}")), tr:has(.rc-no:has-text("${number}"))`);
  await caption(page, '3 / 8', 'It now appears in Ravi’s “Needs me” list, because the next step is his. Before, a hold never reached him there.');
  await page.goto(`/requests/${holdId}`);
  await page.getByLabel('Add a comment').fill('Uploaded the stamped invoice to the shared drive.');
  await page.getByRole('button', { name: 'Post comment' }).click();
  const replied = page.getByText('You have replied.');
  await expect(replied).toBeVisible();
  await replied.scrollIntoViewIfNeeded();
  await narrator.highlight(page, ':text("You have replied.")');
  await caption(page, '3 / 8', 'He replies, and the page tells him Accounts has been told.');
  await signOut(page);
  await login(page, lakshmi.email, lakshmi.password);
  await page.goto('/notifications');
  const told = page.getByText(`answered the hold on ${number}`).first();
  await expect(told).toBeVisible();
  await narrator.highlight(page, `:text("answered the hold on ${number}")`);
  await caption(page, '3 / 8', 'Lakshmi gets a notification that Ravi answered the hold.');
  await page.goto(`/accounts-queue?tab=hold&q=${encodeURIComponent(number)}`);
  const readReply = page.locator('tr', { has: page.locator(`a[href="/requests/${holdId}"]`) }).getByRole('link', { name: 'Read reply' });
  await expect(readReply).toBeVisible();
  await narrator.highlight(page, `tr:has(a[href="/requests/${holdId}"]) a:has-text("Read reply")`);
  await caption(page, '3 / 8', 'And the On hold tab now offers “Read reply”, so she knows it is her turn.');
  await signOut(page);

  // 4 · R2-18: without JavaScript.
  await setReview(true);
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Emulation.setScriptExecutionDisabled', { value: true });
  await login(page, anil.email, anil.password);
  await page.goto(`/requests/${nojsId}`);
  await caption(page, '4 / 8', 'JavaScript is now switched off in this browser. Every sheet in the app must still work.');
  await page.getByRole('button', { name: /^Approve / }).click();
  const nojsApprove = page.locator('#approve-sheet');
  await expect(nojsApprove).toBeVisible();
  await nojsApprove.getByLabel('Amount approved').fill('12000');
  await narrator.highlight(page, '#approve-sheet .sheet');
  await caption(page, '4 / 8', 'JavaScript off. Anil’s approve sheet opens, and he approves the scaffolding hire.');
  await nojsApprove.getByRole('button', { name: 'Approve request' }).click();
  await expect(page).toHaveURL(/\/approvals$/);
  await page.goto(`/requests/${nojsId}`);
  await expect(page.locator('.rh-status')).toContainText(/Approved|review/i);
  await narrator.highlight(page, '.rh-status');
  await caption(page, '4 / 8', 'JavaScript off. The approval is saved.');
  await signOut(page);
  await login(page, priya.email, priya.password);
  await page.goto(`/requests/${nojsId}/accounts-review`);
  const rows = page.locator('.ded-row');
  const net = page.locator('[data-net]');
  await page.getByRole('radio', { name: 'Deduct from this payment' }).check();
  await rows.nth(0).getByLabel('Amount').fill('240');
  await page.getByRole('button', { name: '＋ Add a deduction' }).click();
  await expect(rows).toHaveCount(2);
  await expect(net).toHaveText('₹11,760.00');
  await center(page, '#ded-rows');
  await narrator.highlight(page, '#ded-rows');
  await caption(page, '4 / 8', 'JavaScript off. Priya, the Accounts Manager, takes a ₹240 TDS and adds a second deduction line. The first line is kept.');
  await rows.nth(1).getByLabel('Kind').selectOption('gst');
  await rows.nth(1).getByLabel('Amount').fill('600');
  await page.getByRole('button', { name: 'Update the net' }).click();
  await expect(net).toHaveText('₹11,160.00');
  await center(page, '[data-net-block]');
  await narrator.highlight(page, '#ded-rows, [data-net-block]');
  await caption(page, '4 / 8', 'JavaScript off. With ₹600 GST on the second line, Update the net shows ₹11,160. The server works out the sum.');
  await cdp.send('Emulation.setScriptExecutionDisabled', { value: false });
  await cdp.detach();
  await setReview(false);
  await signOut(page);

  // 5 · R2-10: duplicate invoices.
  await login(page, ravi.email, ravi.password);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill('Cement bags, Block C, again');
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: 'Operations / Office Rent' });
  await pickVendor(page, omSai);
  await page.getByLabel('Amount').fill('18400');
  await caption(page, '5 / 8', 'Duplicate invoices. Ravi already raised Om Sai Traders’ invoice INV-12. Now he types it again, in small letters with a trailing space.');
  await page.getByLabel('Invoice number').pressSequentially('inv-12 ', { delay: 60 });
  await page.getByLabel('Invoice date').fill(today());
  const dup = page.locator('#dup-check');
  await expect(dup).toContainText(/similar request/i);
  await center(page, '#dup-check');
  await narrator.highlight(page, '#dup-check');
  await caption(page, '5 / 8', 'It is caught as the same invoice, and the form points to his earlier request. Before, the different spelling slipped past.');
  await page.getByLabel('Purpose').fill('Cement bags, Block C.');
  await page.getByLabel('Approver').selectOption({ label: anil.name });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).not.toHaveURL(/\/submitted$/);
  await expect(page.locator('.alert.error, .banner.bad').first()).toContainText(/already exists/i);
  await narrator.highlight(page, '.alert.error, .banner.bad');
  await caption(page, '5 / 8', 'Submitting is refused until he checks it, or gives a reason for paying the same invoice twice.');
  await signOut(page);
  await login(page, meena.email, meena.password);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill('Cement for the canteen');
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: 'Operations / Office Rent' });
  await pickVendor(page, omSai);
  await page.getByLabel('Amount').fill('18400');
  await page.getByLabel('Invoice number').fill('INV-12');
  await page.getByLabel('Invoice date').fill(today());
  await page.getByLabel('Purpose').fill('Cement for the canteen floor.');
  await page.getByLabel('Approver').selectOption({ label: anil.name });
  await caption(page, '5 / 8', 'Meena, another requester, enters the same invoice. She cannot open Ravi’s request.');
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page.locator('.alert.error')).toContainText(/already on a request you can.t open/);
  await expect(page.locator(`a[href="/requests/${inv12}"]`)).toHaveCount(0);
  await narrator.highlight(page, '.alert.error, .banner.bad');
  await caption(page, '5 / 8', 'She is told the invoice is already on a request she can’t open, and to check with Accounts. Ravi’s request itself stays hidden from her.');
  await signOut(page);

  // 6 · R2-2: only people who can see a request get it.
  await login(page, ravi.email, ravi.password);
  await page.goto('/requests/new?type=reimbursement');
  const approverSelect = page.getByLabel('Approver');
  await expect(approverSelect.locator('option', { hasText: anil.name })).toHaveCount(1);
  await expect(approverSelect.locator('option', { hasText: suresh.name })).toHaveCount(0);
  await center(page, '#approver');
  await openList(page, '#approver');
  await narrator.highlight(page, '#approver');
  await caption(page, '6 / 8', 'Suresh’s role was changed: he can still approve, but sees only his own requests. A request sent to him would wait for ever.');
  await caption(page, '6 / 8', 'So the approver list no longer offers him. Anil and Kavita, who can see what is sent to them, are offered.');
  await page.goto(`/requests/${rejectedId}`);
  const raiseAgain = page.getByRole('button', { name: 'Raise it again' });
  await raiseAgain.evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 700);
  await caption(page, '6 / 8', 'Suresh rejected Ravi’s helmet request earlier. Ravi raises it again.');
  await raiseAgain.click();
  const choose = page.locator('#reraise-manager');
  await expect(choose).toBeVisible();
  await expect(page.locator('.alert.error, .banner.bad').first()).toContainText('can no longer approve it');
  await expect(choose.locator('option', { hasText: suresh.name })).toHaveCount(0);
  await narrator.highlight(page, '.alert.error, .banner.bad');
  await caption(page, '6 / 8', 'Before, the copy went back to Suresh. Now the app says he can no longer approve it, and asks Ravi to choose an approver.');
  await choose.selectOption({ label: kavita.name });
  await choose.evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 700);
  await narrator.highlight(page, '#reraise-manager');
  await page.getByRole('button', { name: 'Raise it again' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  await page.goto(new URL(page.url()).pathname.replace(/\/submitted$/, ''));
  await expect(page.locator('main')).toContainText(kavita.name);
  await caption(page, '6 / 8', 'He picks Kavita, and the helmet request is raised again, routed to her.');
  await signOut(page);

  // 7 · QUA-04, QUA-09: long lists page, with totals for the whole list.
  await login(page, admin.email, admin.password);
  await page.goto(`/vendors?q=${encodeURIComponent(zenith)}`);
  const paging = page.locator('.cluster', { hasText: 'Showing' });
  await expect(paging).toContainText('Showing 1–100 of 120');
  await expect(page.locator('tfoot')).toContainText('100 shown of 120');
  await caption(page, '7 / 8', 'Long lists. The vendor list, searched for the 120 Zenith Traders vendors. Before, it tried to show every vendor at once.');
  await center(page, '.cluster:has-text("Showing")');
  await narrator.highlight(page, '.cluster:has-text("Showing")');
  await caption(page, '7 / 8', 'Now it shows a hundred at a time: showing 1 to 100 of 120.');
  const footOpen = page.locator('tfoot td[data-label="Open"]');
  await expect(footOpen).toHaveText('1');
  await narrator.highlight(page, 'tfoot tr');
  await caption(page, '7 / 8', 'The footer totals cover the whole list. It counts one open request, though none of these hundred vendors has one.');
  await paging.getByRole('link', { name: 'Next →' }).click();
  await expect(page.locator('.cluster', { hasText: 'Showing' })).toContainText('Showing 101–120 of 120');
  const last = page.locator('tbody tr', { hasText: `${zenith} 120` });
  await expect(last.locator('td[data-label="Open requests"]')).toHaveText('1');
  await center(page, `tbody tr:has-text("${zenith} 120")`);
  await narrator.highlight(page, `tbody tr:has-text("${zenith} 120")`);
  await caption(page, '7 / 8', 'It is on page two, vendor 120. Before the fix, totals were added up from the rows on screen only.');
  await page.goto(`/recoverables/list?q=${encodeURIComponent(farhan.name)}`);
  const recPaging = page.locator('.cluster', { hasText: 'Showing' });
  await expect(recPaging).toContainText('Showing 1–100 of 110');
  const rupees = (n: number) => '₹' + n.toLocaleString('en-IN') + '.00';
  await expect(page.locator('tfoot')).toContainText('110 recoverables');
  await expect(page.locator('tfoot td[data-label="Outstanding"]')).toHaveText(rupees(advanceTotal));
  await center(page, '.cluster:has-text("Showing")');
  await narrator.highlight(page, '.cluster:has-text("Showing"), tfoot tr');
  await caption(page, '7 / 8', `The recoverables report does the same. Farhan’s 110 travel advances show a hundred at a time, and the footer gives all 110, ${rupees(advanceTotal).replace('.00', '')} outstanding.`);
  await signOut(page);

  // 8 · R2-19: inactive vendors are visible.
  await login(page, admin.email, admin.password);
  await page.goto(`/vendors/${omSaiId}`);
  await page.getByLabel('Status').selectOption('inactive');
  await caption(page, '8 / 8', 'Last, the admin sets Om Sai Traders to inactive and saves.');
  await page.getByRole('button', { name: 'Save vendor' }).click();
  await expect(page.locator('h1')).toHaveText(`Deactivate ${omSai}?`);
  await expect(page.locator('.banner.warn')).toContainText('1 open request names this vendor.');
  await narrator.highlight(page, '.banner.warn');
  await caption(page, '8 / 8', 'Before, it was switched off at once. Now the app asks first, and says one open request names this vendor. It can still be approved and paid.');
  await page.getByLabel('Deactivate this vendor').check();
  await page.getByRole('button', { name: 'Deactivate anyway' }).click();
  await expect(page).toHaveURL(new RegExp(`/vendors/${omSaiId}$`));
  await page.goto(`/requests/${inv12}`);
  const pill = page.locator('.dl .pill', { hasText: 'Vendor inactive' });
  await expect(pill).toBeVisible();
  await pill.evaluate(el => el.scrollIntoView({ block: 'center' }));
  await pause(page, 700);
  await narrator.highlight(page, '.dl .pill:has-text("Vendor inactive")');
  await caption(page, '8 / 8', 'And Ravi’s cement bill now says “Vendor inactive” beside the payee, here and on the review and payment screens.');

  // Close.
  await caption(page, 'Round 2', 'That is round two: verbal approvals, stale forms, holds, no-JavaScript sheets, duplicate invoices, approver choice, long lists and inactive vendors. All fixed and tested.');
  await pause(page, 1500);
  narrator.save();
  await adminCtx.close();
});
