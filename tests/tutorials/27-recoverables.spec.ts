import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { person, teamPassword } from './story';
import { signIn } from './state';
import { companyFor27, day27 } from './state-27';
import { advanceBills, emdReturn, siteAdjustment, vikramAdvance } from './story-27';
import { pdfUpload } from '../e2e/fixtures';

/** Video 27 — the script with its reasons is scripts/27-recoverables.md. */

const vikram = person('vikram');
const meera = person('meera');
const suresh = person('suresh');

const kinds = (active?: number) =>
  listCard({
    eyebrow: 'Recoverables',
    heading: 'Money paid out that comes back',
    columns: 2,
    active,
    items: [
      { title: 'Employee advances', text: 'Money to an employee up front, settled with bills or paid back.' },
      { title: 'Deposits', text: 'A security deposit or a site rental deposit, back when the lease ends.' },
      { title: 'Tender money', text: 'An EMD or a PBG, back when the tender or the contract is done.' },
      { title: 'Not budget spend', text: 'None of it counts against a budget head.' }
    ]
  });

async function ripple(t: Tut) {
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
}

/** Glides to a field and fills it in one go (long text the viewer need not watch being typed). */
async function quick(t: Tut, target: ReturnType<Tut['page']['locator']>, value: string) {
  await t.moveTo(target);
  await ripple(t);
  await target.fill(value);
  await t.pause(0.4);
}

/** Scrolls the wide recoverables table sideways, smoothly. */
async function tableTo(t: Tut, left: number) {
  await t.page.locator('.table-wrap').first().evaluate((el, x) => el.scrollTo({ left: x, behavior: 'smooth' }), left);
  await t.pause(1.0);
}

/** Fills the Record recovery form and saves it, accepting the browser's "are you sure" question. */
async function recordRecovery(t: Tut, kind: string, r: { amount: number; reference: string; note: string }) {
  const p = t.page;
  await t.scrollTo(p.locator('#record-recovery'), 'start');
  await t.select(p.locator('#recovery-kind'), kind);
  await t.type(p.locator('#recovery-amount'), String(r.amount));
  await quick(t, p.locator('#recovery-ref'), r.reference);
  await quick(t, p.locator('#recovery-note'), r.note);
}

async function saveRecovery(t: Tut) {
  t.page.once('dialog', (d) => d.accept());
  await t.click(t.page.getByRole('button', { name: 'Record recovery' }));
  await expect(t.page.getByText('Recovery recorded. The outstanding balance and dated history have been updated.')).toBeVisible();
}

const historyEntry = (t: Tut, label: string) => t.page.locator('#recovery-history li', { hasText: label });

defineTutorial({
  number: 27,
  series: 'using',
  slug: '27-recoverables',
  title: 'Recoverables: advances and deposits that come back',
  summary:
    'Everyday recoverables: raising an employee advance, reading the Recoverables screen and its list of overdue and due items, recording money returned in full and an advance settled in part with bills, writing off a small balance, and why none of it touches the budget.',
  bullets: [
    'Raise an advance that comes back',
    'Find what is overdue and what is due soon',
    'Record money returned, bills, and adjustments'
  ],
  intro: [
    'Welcome back to Using DOSA day to day.',
    'In this video, you follow money that Sunrise Infra pays out and expects back.'
  ],
  setup: companyFor27,
  scenes: [
    {
      title: 'Money that comes back',
      before: (t) => t.overlay({ panel: kinds() }, 0, true),
      steps: [
        say('Some money the company pays out comes back. DOSA calls it a recoverable.'),
        act((t) => t.showPanel(kinds(0))),
        say('An employee advance comes back as bills, or as cash.'),
        act((t) => t.showPanel(kinds(1))),
        say('A deposit comes back when the lease ends.'),
        act((t) => t.showPanel(kinds(2))),
        say('An EMD for a tender comes back when the tender is decided.'),
        act((t) => t.showPanel(kinds(3))),
        say('None of it is budget spend.')
      ]
    },
    {
      title: `Raising an advance, as ${vikram.name}`,
      before: async (t) => {
        await t.hidePanel();
        await signIn(t.page, vikram.email, teamPassword);
        await t.goto('/requests/new');
      },
      steps: [
        act(async (t) => {
          const cards = t.page.locator('a[href*="type=employee_advance"], a[href*="type=recoverable"]');
          await t.moveTo(cards.first());
          await t.ring(cards);
        }),
        say(
          'Two request types can come back: Employee advance, and Deposit or guarantee.',
          'Vikram needs money for a site inspection in Nashik, so he picks Employee advance.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('a[href*="type=employee_advance"]'));
          await expect(t.page.locator('#short-title')).toBeVisible();
          await quick(t, t.page.locator('#short-title'), vikramAdvance.shortTitle);
          const choice = t.page.locator('label', { has: t.page.locator('input[name="treatment"][value="recoverable"]') });
          await expect(choice.locator('input')).toBeChecked();
          await t.moveTo(choice);
          await t.ring(choice);
        }),
        say('Refundable or recoverable is already chosen, which keeps it out of the budget.'),
        act(async (t) => {
          await t.unring();
          const date = t.page.locator('#expected-return');
          await t.click(date);
          await date.fill(day27(vikramAdvance.returnInDays));
          await t.pause(0.5);
          await quick(t, t.page.locator('#terms'), vikramAdvance.terms);
          await t.ring(t.page.locator('#expected-return, #terms'));
        }),
        say('He adds when the money comes back, and on what terms.'),
        act(async (t) => {
          await t.unring();
          await quick(t, t.page.locator('#amount'), String(vikramAdvance.amount));
          await quick(t, t.page.getByLabel('What the money is for'), vikramAdvance.advanceFor);
          await quick(t, t.page.locator('#purpose'), vikramAdvance.purpose);
          await t.scrollTo(t.page.locator('#attachment'));
          await t.moveTo(t.page.locator('#attachment'), { dx: 50 });
          await ripple(t);
          await t.page.locator('#attachment').setInputFiles(pdfUpload(vikramAdvance.attachmentName));
          await t.pause(0.4);
          await t.click(t.page.getByRole('button', { name: 'Submit request' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+\/submitted$/);
          await t.moveTo(t.page.locator('.req-head .rh-no'));
          await t.ring(t.page.locator('.req-head'));
        }),
        say('Then the amount, the purpose and a document, and Submit request. Once it is approved and paid, it shows on the Recoverables screen.'),
        act((t) => t.unring())
      ]
    },
    {
      title: `The Recoverables screen, as ${meera.name}`,
      before: async (t) => {
        await signIn(t.page, meera.email, teamPassword);
        await t.goto('/');
      },
      steps: [
        say('Meera, in accounts, opens Recoverables in the menu.'),
        act(async (t) => {
          await t.click(t.page.locator('aside.sidebar a[href="/recoverables"]'));
          await expect(t.page.getByRole('heading', { name: 'Recoverable payments' })).toBeVisible();
          await t.moveTo(t.page.locator('.banner.brand b'));
          await t.ring(t.page.locator('.banner.brand'));
        }),
        say('The note at the top says it plainly: these payments never appear in the variance grid.'),
        act(async (t) => {
          const out = t.page.locator('a.metric', { hasText: 'Outstanding' });
          await expect(out).toContainText('₹4.45 L');
          await expect(out).toContainText('4 recoverables');
          await t.moveTo(out);
          await t.ring(out);
        }),
        say('Outstanding is everything paid out and not yet back: ₹4,45,000.'),
        act(async (t) => {
          const tiles = t.page.locator('a.metric', { hasText: 'Past expected return' }).or(t.page.locator('a.metric', { hasText: 'Due in 30 days' }));
          await t.moveTo(tiles.first());
          await t.ring(tiles);
        }),
        say('Past expected return is what is late. Due in 30 days is what should come back soon.'),
        act(async (t) => {
          await t.unring();
          const table = t.page.locator('table').first();
          await t.scrollTo(table);
          await t.moveTo(table.locator('td[data-label="Overdue"]').nth(1));
          await t.ring(table);
        }),
        say('Below, the same money by category. Overdue amounts are in red.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'What is due, and what is overdue',
      before: (t) => t.page.evaluate(() => window.scrollTo(0, 0)),
      steps: [
        act(async (t) => {
          await t.click(t.page.locator('a.metric', { hasText: 'Due in 30 days' }));
          await expect(t.page.locator('tbody tr')).toHaveCount(1);
          const row = t.page.locator('tbody tr').first();
          await t.moveTo(row.locator('td[data-label="Request"] a'));
          await tableTo(t, 2000);
          await t.ring(row.locator('td[data-label="Expected back"], td[data-label="Ageing"]'));
        }),
        say('Due in 30 days shows Farhan’s advance. Ageing counts the days to go.'),
        act(async (t) => {
          await t.unring();
          await tableTo(t, 0);
          await t.select(t.page.locator('#age'), 'Overdue');
          await t.click(t.page.getByRole('button', { name: 'Apply' }));
          await expect(t.page.locator('tbody tr')).toHaveCount(2);
          await tableTo(t, 2000);
          const ageing = t.page.locator('td[data-label="Ageing"]');
          await t.moveTo(ageing.first());
          await t.ring(ageing);
        }),
        say('Now Overdue, and Apply. Two items are late.'),
        act(async (t) => {
          await t.unring();
          await tableTo(t, 0);
          await t.click(t.page.locator('tbody tr', { hasText: 'EMD' }).locator('td[data-label="Request"] a'));
          await expect(t.page.getByText('Past its expected return date')).toBeVisible();
          await t.moveTo(t.page.locator('.banner.warn b'));
          await t.ring(t.page.locator('.banner.warn'));
        }),
        say('This EMD is late, so its page shows a warning. The tender is decided, and the money is back in the bank.')
      ]
    },
    {
      title: 'Money returned in full',
      steps: [
        say('Under Record recovery, Meera chooses Money returned, the full amount, the bank reference, and a note.'),
        act(async (t) => {
          await recordRecovery(t, 'Money returned', emdReturn);
          await saveRecovery(t);
          await expect(historyEntry(t, 'Money returned')).toContainText('₹1,50,000.00');
          await t.moveTo(historyEntry(t, 'Money returned').locator('b').first());
          await t.ring(historyEntry(t, 'Money returned'));
        }),
        say('After Record recovery and a confirm, the entry is saved for good, with her name and the date.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('.req-head'));
          const pill = t.page.locator('.rh-status .pill', { hasText: 'Reconciled' });
          await expect(pill).toBeVisible();
          await t.moveTo(pill);
          await t.ring(t.page.locator('.req-head'));
        }),
        say('The balance is now nil, and the recovery is Reconciled.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'An advance settled in part, with bills',
      before: async (t) => {
        await t.goto('/recoverables/list?ageing=outstanding');
        await t.page.locator('tbody tr', { hasText: 'Employee advance' }).locator('td[data-label="Request"] a').click();
        await t.page.waitForLoadState('domcontentloaded');
        await expect(t.page.getByRole('heading', { name: /Survey team/ })).toBeVisible();
      },
      steps: [
        act(async (t) => {
          await t.moveTo(t.page.locator('.req-head .rh-amt'));
          await t.ring(t.page.locator('.req-head'));
        }),
        say('Farhan brings hotel bills for ₹32,600 against his ₹40,000 advance. Bills are not cash, so Meera chooses Expense reconciled.'),
        act(async (t) => {
          await t.unring();
          await recordRecovery(t, 'Expense reconciled', advanceBills);
          await saveRecovery(t);
          await expect(t.page.locator('.req-head .rh-amt')).toHaveText('₹7,400.00');
          await t.moveTo(historyEntry(t, 'Expense reconciled').locator('b').first());
          await t.ring(historyEntry(t, 'Expense reconciled'));
        }),
        say('₹7,400 stays outstanding until Farhan pays it back. And reconciling bills does not charge a budget head by itself.'),
        act((t) => t.unring())
      ]
    },
    {
      title: `Writing off what will not come back, as ${suresh.name}`,
      before: async (t) => {
        await signIn(t.page, suresh.email, teamPassword);
        await t.goto('/recoverables/list?ageing=overdue');
        await t.page.locator('tbody tr', { hasText: 'Site rental deposit' }).locator('td[data-label="Request"] a').click();
        await t.page.waitForLoadState('domcontentloaded');
        await expect(t.page.getByRole('heading', { name: /casting yard/ })).toBeVisible();
      },
      steps: [
        act(async (t) => {
          await t.scrollTo(t.page.locator('#recovery-history'), 'start');
          await t.moveTo(historyEntry(t, 'Money returned').locator('b').first());
          await t.ring(historyEntry(t, 'Money returned'));
        }),
        say(
          'The landowner returned ₹55,000 of this ₹60,000 deposit, and kept ₹5,000 for crop damage.',
          'Meera paid this deposit, so someone else must write off the rest: Suresh, the finance controller.'
        ),
        act(async (t) => {
          await t.unring();
          await recordRecovery(t, 'Balance adjustment', siteAdjustment);
          await t.ring(t.page.locator('#recovery-note'));
        }),
        say('He chooses Balance adjustment, and the note says who authorised it.'),
        act(async (t) => {
          await t.unring();
          await saveRecovery(t);
          await expect(historyEntry(t, 'Balance adjustment')).toContainText('₹5,000.00');
          await t.moveTo(historyEntry(t, 'Balance adjustment').locator('b').first());
          await t.ring(t.page.locator('#recovery-history ol'));
        }),
        say('₹55,000 returned, ₹5,000 written off. The deposit is reconciled.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Recoverables and your budget',
      before: (t) => t.goto('/grid'),
      steps: [
        act(async (t) => {
          const actual = t.page.locator('.metric', { hasText: 'Actual' }).first();
          await expect(actual).toContainText('₹0.00');
          await t.moveTo(actual);
          await t.ring(actual);
        }),
        say(
          'On the Variance grid, actual spend is still nil, though ₹5,00,000 went out as recoverables.',
          'And when the money comes back, the budget does not change either.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a[href="/recoverables"]'));
          const tiles = t.page.locator('.metric-strip');
          await expect(tiles.locator('a.metric', { hasText: 'Past expected return' })).toContainText('0 overdue');
          await t.moveTo(tiles.locator('a.metric').nth(1));
          await t.ring(tiles);
        }),
        say('Back on Recoverables, nothing is overdue now.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Raised an employee advance that comes back',
    'Found what is due soon and what is overdue',
    'Recorded a full refund, and bills against an advance',
    'Wrote off a small balance, with someone else’s sign-off'
  ],
  outro: [
    'You raised an advance, found what was late, and recorded a refund, bills and a write-off.',
    'Next: notifications, search and history. Thank you for watching.'
  ],
  next: { n: 28, title: 'Notifications, search and history' }
});
