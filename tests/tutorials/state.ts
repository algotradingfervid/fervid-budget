import { expect, type Page } from '@playwright/test';
import * as story from './story';

/**
 * The company as it stands at the END of video N, built off camera so any
 * video can be recorded on its own, from serve.sh's empty company:
 *
 *   setup: (page) => companyAfter(page, 3)   // in video 4: rules, roles and people exist
 *
 * Each step does what its video does on camera, with the same values from
 * story.ts, through the app's own forms (posted from a signed-in window) or,
 * where a form needs a revision token, the real edit sheet. Nothing is
 * written to the database directly, so the audit trail reads as if Priya did
 * it all by hand.
 *
 * The page must belong to a fresh, unrecorded context (tutorial.ts runs
 * `setup` in one). It is left signed in as Priya.
 */
export async function companyAfter(page: Page, video: number) {
  const steps: [number, (p: Page) => Promise<void>][] = [
    [1, afterVideo1],
    [2, afterVideo2],
    [3, afterVideo3],
    [4, afterVideo4],
    [5, afterVideo5],
    [6, afterVideo6],
    [7, afterVideo7]
  ];
  await signIn(page, story.admin.email, story.admin.firstPassword);
  for (const [n, step] of steps) if (n <= video) await step(page);
}

export async function signIn(page: Page, email: string, password: string) {
  await page.context().clearCookies();
  await page.goto('/login');
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Login' }).click();
  await expect(page, `sign-in as ${email}`).toHaveURL(/\/(\?.*)?$/);
}

/**
 * Posts a form the way the browser would (same origin, CSRF token from the
 * cookie). The app answers a good save with a 303; anything else is a refusal
 * and throws with the app's own message.
 */
export async function postForm(page: Page, url: string, fields: [string, string][]) {
  const base = new URL(page.url()).origin;
  const csrf = (await page.context().cookies()).find((c) => c.name === 'fervid_csrf')?.value;
  if (!csrf) throw new Error('postForm: not signed in (no fervid_csrf cookie)');
  const res = await page.request.post(url, {
    data: new URLSearchParams(fields).toString(),
    headers: { 'Content-Type': 'application/x-www-form-urlencoded', Origin: base, 'X-CSRF-Token': csrf },
    maxRedirects: 0
  });
  const location = res.headers()['location'] ?? '';
  if (res.status() !== 303 || /error=/.test(location)) {
    const html = await res.text();
    const alert = /role="alert"[^>]*>([\s\S]*?)<\/(?:div|span|p)>\s*<\/div>/.exec(html)?.[1] ?? html.slice(0, 2000);
    const why = alert.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim().slice(0, 300);
    throw new Error(`POST ${url} was refused: HTTP ${res.status()} ${location} ${why}`);
  }
  return location;
}

/**
 * Plans every story head into month at ₹0, through the budget planner (a
 * Draft is created when the month has none): saving budgets never makes a
 * month, and a month's Budgets sheet lists only the heads in its plan.
 */
export async function planStoryHeads(page: Page, month: string) {
  await page.goto(`/budgets/new?month=${month}`);
  const config = JSON.parse((await page.locator('#budget-planner-data').textContent()) ?? '{}');
  const catalog: { id: number; name: string; heads: { id: number; name: string }[] }[] = config.catalog;
  const existing = await page.request.get(`/budgets/plan-data?month=${month}`);
  const plan = existing.status() === 200
    ? await existing.json()
    : { month, sourceMonth: '', revision: '', exists: false, locked: false, projects: [] };
  const projects: { id: number; name: string; heads: { id: number; name: string; lines: { description: string; amount: number }[] }[] }[] = plan.projects ?? [];
  for (const sp of story.projects) {
    const project = catalog.find((p) => p.name === sp.name);
    if (!project) throw new Error(`no active project ${sp.name}`);
    let planned = projects.find((p) => p.id === project.id);
    if (!planned) {
      planned = { id: project.id, name: project.name, heads: [] };
      projects.push(planned);
    }
    for (const sh of sp.heads) {
      const head = project.heads.find((h) => h.name === sh.name);
      if (!head) throw new Error(`no active head ${sp.name} / ${sh.name}`);
      if (!planned.heads.some((h) => h.id === head.id)) {
        planned.heads.push({ id: head.id, name: head.name, lines: [{ description: 'Monthly allocation', amount: 0 }] });
      }
    }
  }
  await postForm(page, '/budgets/plan', [['mode', plan.exists ? 'edit' : 'create'], ['draft', JSON.stringify({ ...plan, month, projects })]]);
}

/** Publishes a Draft month's budget, so the grid, reports and Home count it. */
export async function publishMonth(page: Page, month: string) {
  await postForm(page, `/months/${month}/publish`, [['confirm', '1']]);
}

/** The value of the <option> labelled `label` in the first select matching `selector` on `url`. */
async function optionValue(page: Page, url: string, selector: string, label: string) {
  await page.goto(url);
  const value = await page.locator(selector).first().evaluate(
    (s, l) => Array.from((s as HTMLSelectElement).options).find((o) => o.text.trim() === l)?.value ?? '',
    label
  );
  if (!value) throw new Error(`no option "${label}" in ${selector} on ${url}`);
  return value;
}

/** "YYYY-MM" for this month plus `ahead`, in local time (as the app counts months). */
export function monthKey(ahead = 0) {
  const d = new Date();
  const m = new Date(d.getFullYear(), d.getMonth() + ahead, 1);
  return `${m.getFullYear()}-${String(m.getMonth() + 1).padStart(2, '0')}`;
}

// ---------------------------------------------------------------- video 1

/** Priya replaces the password she was handed with her own; the save signs her out. */
export async function afterVideo1(page: Page) {
  await editUser(page, story.admin.name, async (sheet) => {
    await sheet.getByLabel('Reset password').fill(story.admin.password);
  });
  await signIn(page, story.admin.email, story.admin.password);
}

// ---------------------------------------------------------------- video 2

export async function afterVideo2(page: Page) {
  const c = story.configuration;
  const fields: [string, string][] = [
    ['number_prefix', c.numberPrefix],
    ['number_year_mode', c.yearSegment],
    ['number_width', String(c.numberWidth)],
    ['attachment_max_mb', String(c.attachmentMaxMb)],
    ['urgency_mode', c.urgencyMode],
    ['payment_modes', c.paymentModes],
    ['reminder_pending_days', String(c.reminderPendingDays)],
    ['reminder_repeat_days', String(c.reminderRepeatDays)],
    ['reminder_stale_days', String(c.reminderStaleDays)]
  ];
  if (c.requireAttachments) fields.push(['require_attachments', 'on']);
  if (c.allowApproverChoice) fields.push(['allow_approver_choice', 'on']);
  await page.goto('/configuration');
  await postForm(page, '/configuration', fields);
  if (c.accountsReview) await postForm(page, '/configuration/accounts-review', [['enabled', 'on']]);
}

// ---------------------------------------------------------------- video 3

/** Opens a person's edit sheet on Users, lets `change` fill it, and saves. */
export async function editUser(page: Page, name: string, change: (sheet: ReturnType<Page['locator']>) => Promise<void>) {
  await page.goto(`/users?q=${encodeURIComponent(name)}`);
  await page.locator('tr', { hasText: name }).getByRole('button', { name: 'Edit' }).click();
  const sheet = page.locator('.overlay:not([hidden])').filter({ hasText: name });
  await expect(sheet).toBeVisible();
  await change(sheet);
  await sheet.getByRole('button', { name: 'Save user' }).click();
  await page.waitForLoadState('domcontentloaded');
}

export async function afterVideo3(page: Page) {
  await page.goto('/users');
  const roleIds = await page.locator('#user-new input[name="role_ids"]').evaluateAll((els) =>
    Object.fromEntries(
      (els as HTMLInputElement[]).map((el) => [(el.labels?.[0]?.innerText ?? '').split(' — ')[0].trim(), el.value])
    )
  );
  for (const p of story.people) {
    const fields: [string, string][] = [['email', p.email], ['name', p.name], ['password', story.teamPassword], ['active', 'on']];
    for (const r of p.roles) {
      if (!roleIds[r]) throw new Error(`no role "${r}" on the Users screen`);
      fields.push(['role_ids', roleIds[r]]);
    }
    await postForm(page, '/users', fields);
  }
  for (const p of story.people.filter((x) => x.approver)) {
    const approver = story.person(p.approver!).name;
    await editUser(page, p.name, async (sheet) => {
      await sheet.getByLabel('Default approver for their own requests').selectOption({ label: approver });
    });
    await expect(page.locator('tr', { hasText: p.name })).toContainText(approver);
  }
}

// ---------------------------------------------------------------- video 4

/** Saves one row of an in-place list (Projects, Heads): the row's own Save posts its form. */
async function saveRow(page: Page, rowField: ReturnType<Page['locator']>, path: string) {
  const form = await rowField.getAttribute('form');
  if (!form) throw new Error(`saveRow: no row form on ${path}`);
  const posted = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === path);
  await page.locator(`button[form="${form}"]`).click();
  const res = await posted;
  if (res.status() !== 303) throw new Error(`saving a row on ${path} was refused: HTTP ${res.status()}`);
  await page.waitForLoadState('domcontentloaded');
}

/**
 * Projects (the first under its short name), then their heads; then, as on
 * camera, the first project is renamed and one head is switched off and on.
 */
export async function afterVideo4(page: Page) {
  const firstName = (i: number, name: string) => (i === 0 ? story.projectFirstName : name);
  for (const [i, project] of story.projects.entries()) {
    await page.goto('/projects');
    await postForm(page, '/projects', [['name', firstName(i, project.name)], ['sort_order', String(i + 1)], ['active', 'on']]);
  }
  for (const [i, project] of story.projects.entries()) {
    const projectId = await optionValue(page, '/heads', 'select[name="project_id"]', firstName(i, project.name));
    for (const [j, head] of project.heads.entries()) {
      await postForm(page, '/heads', [
        ['project_id', projectId], ['name', head.name], ['due_day', String(head.dueDay)], ['sort_order', String(j + 1)], ['active', 'on']
      ]);
    }
  }
  await page.goto('/projects');
  const name = page.getByLabel(`Name for ${story.projectFirstName}`, { exact: true });
  await name.fill(story.projects[0].name);
  await saveRow(page, name, '/projects');
  await expect(page.getByLabel(`Name for ${story.projects[0].name}`, { exact: true })).toBeVisible();
  for (const on of [false, true]) {
    await page.goto('/heads');
    const head = page.getByLabel(`Head name for ${story.headSwitchedOff}`, { exact: true });
    await page.locator(`input[form="${await head.getAttribute('form')}"][name="active"]`).setChecked(on);
    await saveRow(page, head, '/heads');
  }
  await page.goto('/heads');
  const head = page.getByLabel(`Head name for ${story.headSwitchedOff}`, { exact: true });
  await expect(page.locator(`input[form="${await head.getAttribute('form')}"][name="active"]`)).toBeChecked();
}

// ---------------------------------------------------------------- video 5

/**
 * This month planned with every story head, typed in on Budgets and published; each of the next story.budgetMonthsAhead
 * months made with Create budget, copying this month, each published; last month (before
 * go-live) locked with story.lockReason. No month a payment is dated in is locked.
 */
export async function afterVideo5(page: Page) {
  const month = monthKey(0);
  await planStoryHeads(page, month);
  await page.goto(`/budgets?month=${month}`);
  const fields: [string, string][] = [['month', month]];
  for (const project of story.projects) {
    for (const head of project.heads) {
      const input = page.getByLabel(`Budget for ${project.name} / ${head.name}`, { exact: true });
      const name = await input.getAttribute('name');
      if (!name) throw new Error(`no budget input for ${project.name} / ${head.name}`);
      fields.push([name, String(head.monthlyBudget)]);
    }
  }
  await postForm(page, '/budgets', fields);
  await publishMonth(page, month);
  for (let ahead = 1; ahead <= story.budgetMonthsAhead; ahead++) {
    await page.goto('/budgets/new');
    await page.getByLabel('Budget month').fill(monthKey(ahead));
    await page.getByText('Copy an existing budget').click();
    await page.getByLabel('Copy from').selectOption(month);
    await page.getByRole('button', { name: /Continue to amounts/ }).click();
    await page.getByRole('button', { name: /Review budget/ }).first().click();
    await page.getByRole('button', { name: 'Save as draft' }).click();
    await expect(page, `copy ${month} into ${monthKey(ahead)}`).toHaveURL(new RegExp(`/budgets/plan\\?month=${monthKey(ahead)}&saved=1`));
    await publishMonth(page, monthKey(ahead));
  }
  const last = monthKey(-1);
  await page.goto(`/grid?month=${last}`);
  await postForm(page, `/months/${last}/lock`, [['reason', story.lockReason]]);
}

// ---------------------------------------------------------------- video 6

export async function afterVideo6(page: Page) {
  for (const v of story.vendors) {
    await page.goto('/vendors/new');
    await postForm(page, '/vendors', [
      ['name', v.name], ['display_name', v.shortName], ['vendor_type', v.type], ['categories', v.categories], ['status', 'active'],
      ['gstin', v.gstin], ['pan', v.pan], ['msme_udyam', ''], ['tds_section', v.tdsSection], ['tds_rate', v.tdsRate],
      ['contact_person', v.contactPerson], ['phone', v.phone], ['email', v.email], ['address', v.address],
      ['city', v.city], ['state', v.state], ['state_code', v.stateCode],
      ['bank_account_name', v.bank.accountName], ['bank_account_number', v.bank.accountNumber], ['bank_ifsc', v.bank.ifsc],
      ['bank_name', v.bank.bankName], ['bank_branch', v.bank.branch], ['upi_id', ''],
      ['default_payment_mode', v.defaultMode], ['payment_terms_days', String(v.paymentTermsDays)], ['notes', '']
    ]);
  }
}

// ---------------------------------------------------------------- video 7

export async function afterVideo7(page: Page) {
  const cat = story.recoverableCategoryAdded;
  await page.goto('/configuration');
  await postForm(page, '/configuration/recoverable-categories', [['active', 'on'], ['name', cat.name], ['requires', cat.requires]]);
  // Email stays off: video 7 shows the Email is off notice and saves no
  // email settings, so DOSA tells people in the app only.
}
