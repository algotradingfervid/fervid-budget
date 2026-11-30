import { defineTutorial, say, act, expect, offCamera, type Tut, type TutorialDef } from './tutorial';
import { listCard } from './cards';
import { person, teamPassword } from './story';
import { monthKey, signIn } from './state';
import { approve32, companyFor32, day32, review32 } from './state-32';
import { epf, epfTotal, sureshApprover, staffHead, tds, tdsLastMonth } from './story-32';
import { pdfUpload } from '../e2e/fixtures';

/** Video 32 — the script with its reasons is scripts/32-raising-statutory-payments.md. */

const suresh = person('suresh');
const meera = person('meera');
const rajesh = person(sureshApprover);

const kinds = (active?: number) =>
  listCard({
    eyebrow: 'Statutory payments',
    heading: 'Seven categories, in two kinds',
    active,
    items: [
      { title: 'Outside the budget', text: 'TDS, TCS, GST and income tax. The vendor bills were already counted in full.' },
      { title: 'Split across projects', text: 'EPF, ESI and professional tax. Each project’s head carries its share.' },
      { title: 'Raise, approve, pay', text: 'You raise it, management approves it, and the accounts team pays it.' }
    ]
  });

/** The id of the TDS request raised on camera, for the off-camera approval. */
let tdsId = 0;

type Loc = ReturnType<Tut['page']['locator']>;

const redrawn = (t: Tut) => t.page.waitForResponse((r) => r.url().includes('/requests/new/statutory-fields'));

/** Glide to a field, ripple, and put a value in it (month and date pickers are not typed into key by key). */
async function put(t: Tut, target: Loc, value: string) {
  await t.moveTo(target);
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
  await target.fill(value);
  await t.pause(0.5);
}

/** Types a value, then tabs out, so the form redraws its statutory fields. */
async function typeAndRedraw(t: Tut, target: Loc, value: string) {
  await t.type(target, value);
  const swapped = redrawn(t);
  await t.page.keyboard.press('Tab');
  await swapped;
  await t.pause(0.4);
}

async function chooseCategory(t: Tut, label: string) {
  const swapped = redrawn(t);
  await t.select(t.page.locator('#st-category'), label);
  await swapped;
  await t.pause(0.4);
}

const submitted = (t: Tut) => t.page.getByText(`Submitted. ${rajesh.name} has been notified.`);
const registerRow = (t: Tut, category: string) => t.page.locator('table.st-register tbody tr', { has: t.page.locator(`b:text-is("${category}")`) });

export const def32: TutorialDef = {
  number: 32,
  series: 'using',
  slug: '32-raising-statutory-payments',
  title: 'Raising statutory payments',
  summary:
    'For the accounts manager: the statutory categories, checking how much TDS to deposit, raising TDS outside the budget and EPF split across projects, who approves and pays them, and the statutory register with paid on time and paid late.',
  bullets: [
    'See how much TDS to deposit, and raise it',
    'Split provident fund across projects',
    'Follow it to payment, and read the statutory register'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for the accounts manager, who pays the company’s taxes and contributions to the government.',
    'You will raise last month’s TDS and provident fund, and follow them to the statutory register.'
  ],
  setup: (page) => companyFor32(page),
  startUrl: '/login',
  scenes: [
    {
      title: 'What a statutory payment is',
      before: (t) => t.overlay({ panel: kinds() }, 0, true),
      steps: [
        say('A statutory payment is a tax or contribution owed to the government. DOSA has seven categories, in two kinds.'),
        act((t) => t.showPanel(kinds(0))),
        say('TDS, TCS, GST and income tax sit outside the budget. The vendor bills were already counted in full.'),
        act((t) => t.showPanel(kinds(1))),
        say('EPF, ESI and professional tax count on the budgets, so you split them across projects.'),
        act((t) => t.showPanel(kinds(2))),
        say('Either way, you raise it, management approves it, and the accounts team pays it.')
      ]
    },
    {
      title: 'How much TDS to deposit',
      before: async (t) => {
        await t.overlay({ panel: null }, 0, true);
        await signIn(t.page, suresh.email, teamPassword);
      },
      steps: [
        say(
          'You are signed in as Suresh Menon, the finance controller.',
          'To see how much TDS to deposit, open Reports, then Statutory, then the TDS and TCS comparison.'
        ),
        act(async (t) => {
          await t.click(t.page.locator('aside.sidebar a[href="/reports/monthly"]'));
          await t.click(t.page.locator('.tabs a.tab', { hasText: 'Statutory' }));
          await t.click(t.page.locator('.st-switch a', { hasText: 'TDS/TCS comparison' }));
          const row = t.page.locator('table.st-cmp tbody tr').first();
          await expect(row).toContainText('₹23,560.00');
          await expect(row).toContainText('Not due yet');
          await t.moveTo(row.locator('td').nth(1));
          await t.ring(row);
        }),
        say('Last month, ₹23,560 of TDS was kept back from four vendor payments. It is due on the 7th, and nothing is paid yet.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Raising last month’s TDS',
      before: (t) => t.goto('/'),
      steps: [
        say('Now raise it. Select New request, then Statutory payment.'),
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: '＋ New request' }));
          await t.click(t.page.locator('a.type-card[href="/requests/new?type=statutory"]'));
          await expect(t.page.getByRole('heading', { name: 'Statutory payment' })).toBeVisible();
          await chooseCategory(t, tds.category);
          await expect(t.page.locator('#st-authority')).toHaveValue('Income Tax Department (TDS)');
          await t.ring(t.page.locator('#st-authority'));
        }),
        say('Choose the category. DOSA fills in whom you pay: here, the Income Tax Department.'),
        act(async (t) => {
          await t.unring();
          await put(t, t.page.locator('#st-period'), monthKey(-1));
          await put(t, t.page.locator('#st-due'), day32(0, tds.dueDay));
        }),
        say(
          'Period is the month the tax belongs to: last month. Due by is the legal due date, the 7th.',
          'If you are paying late, enter the real due date anyway, even though it has passed.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('#st-challan'));
          await t.ring(t.page.locator('#st-challan'));
        }),
        say('No challan number yet? Leave it empty. The bank reference takes its place.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#amount'), String(tdsLastMonth));
          const lock = t.page.locator('.lockline');
          await t.scrollTo(lock);
          await t.ring(t.page.locator('#st-penalty, .lockline'));
        }),
        say(
          'The amount is ₹23,560. Any interest or penalty is part of it, and shown in the next box.',
          'TDS is outside the budget, so no project is charged.'
        ),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#purpose'), tds.purpose);
          await t.page.locator('#attachment').setInputFiles(pdfUpload(tds.attachmentName));
          await t.moveTo(t.page.locator('#approver'));
          await t.ring(t.page.locator('#approver, .action-bar .ab-note'));
        }),
        say(
          'Add the purpose and your TDS working. The approver is set for you: Rajesh Iyer, the managing director.',
          'It goes to him, then to Accounts review. Select Submit for approval.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Submit for approval' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+\/submitted$/);
          tdsId = Number(new URL(t.page.url()).pathname.split('/')[2]);
          await t.ring(submitted(t));
        }),
        say('Submitted, and Rajesh has been told.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Splitting provident fund across projects',
      before: (t) => t.goto('/requests/new?type=statutory'),
      steps: [
        say('Provident fund has one extra step. Choose EPF, the period, the due date, and the amount: ₹68,400.'),
        act(async (t) => {
          await chooseCategory(t, epf.category);
          await put(t, t.page.locator('#st-period'), monthKey(-1));
          await put(t, t.page.locator('#st-due'), day32(0, epf.dueDay));
          await typeAndRedraw(t, t.page.locator('#amount'), String(epfTotal));
          const split = t.page.locator('fieldset', { has: t.page.locator('legend', { hasText: 'Split across projects' }) });
          await t.scrollTo(split);
          await t.ring(split);
        }),
        say('Now Split across projects appears. Charge each project’s staff cost head with its share.'),
        act(async (t) => {
          await t.unring();
          const swapped = redrawn(t);
          await t.select(t.page.locator('#sp-project-0'), epf.lines[0].project);
          await swapped;
          await t.select(t.page.locator('#sp-head-0'), staffHead);
          await typeAndRedraw(t, t.page.locator('#sp-amount-0'), String(epf.lines[0].amount));
          await t.ring(t.page.locator('.split-total'));
        }),
        say('Pune Metro, Staff salaries and PF: ₹41,600. The bar shows what is left to split.'),
        act(async (t) => {
          await t.unring();
          const swapped = redrawn(t);
          await t.click(t.page.getByRole('button', { name: '＋ Add project' }));
          await swapped;
          await t.pause(0.3);
          const again = redrawn(t);
          await t.select(t.page.locator('#sp-project-1'), epf.lines[1].project);
          await again;
          await t.select(t.page.locator('#sp-head-1'), staffHead);
          await typeAndRedraw(t, t.page.locator('#sp-amount-1'), String(epf.lines[1].amount));
          await expect(t.page.locator('.split-total')).toContainText('Fully split');
          await t.ring(t.page.locator('.split-total'));
        }),
        say('Nashik Highway gets the other ₹26,800. Fully split: DOSA only accepts the request when the lines add up.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#purpose'), epf.purpose);
          await t.page.locator('#attachment').setInputFiles(pdfUpload(epf.attachmentName));
          await t.click(t.page.getByRole('button', { name: 'Submit for approval' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+\/submitted$/);
          await t.ring(submitted(t));
        }),
        say('Add the purpose and the working, and it goes to Rajesh too.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Approved and paid',
      before: async (t) => {
        // Off camera: Rajesh approves the TDS, and Suresh assigns it to Meera in Accounts review.
        const base = new URL(t.page.url()).origin;
        await offCamera(t.page.context().browser()!, base, async (p) => {
          await approve32(p, sureshApprover, tdsId);
          await review32(p, tdsId);
        });
        await signIn(t.page, meera.email, teamPassword);
        await t.goto('/accounts-queue?tab=mine');
      },
      steps: [
        say(
          'Rajesh approved the TDS. It came back to you in Accounts review, and you assigned it to Meera Nair.',
          'You can never pay a request you raised yourself.'
        ),
        act(async (t) => {
          const row = t.page.locator('table tbody tr', { hasText: 'Income Tax Department (TDS)' });
          await expect(row).toBeVisible();
          await t.moveTo(row.locator('td').first());
          await t.ring(row);
        }),
        say('In Meera’s Accounts queue, it waits under Assigned to me.'),
        act(async (t) => {
          const row = t.page.locator('table tbody tr', { hasText: 'Income Tax Department (TDS)' });
          await t.click(row.getByRole('link').last());
          await expect(t.page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
        }),
        say('She pays the Income Tax Department from the bank, then records the date, the mode and the bank’s reference.'),
        act(async (t) => {
          await t.select(t.page.getByLabel('Payment mode'), tds.mode);
          await t.type(t.page.getByLabel('Transaction / UTR reference'), tds.utr);
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          const sheet = t.page.locator('.overlay .sheet');
          await expect(sheet).toBeVisible();
          const settled = sheet.locator('input[name="settlement"][value="settled"]');
          if ((await settled.getAttribute('type')) === 'radio' && !(await settled.isChecked())) await t.click(settled);
          await t.click(sheet.getByRole('button', { name: 'Confirm and save payment' }));
          const notice = t.page.getByText('Payment saved. The request is completed.');
          await expect(notice).toBeVisible();
          await t.ring(notice);
        }),
        say('Payment settled, then Confirm and save payment. The TDS is paid.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'The statutory register',
      before: async (t) => {
        await signIn(t.page, suresh.email, teamPassword);
        await t.goto('/reports/statutory');
      },
      steps: [
        say('Back as Suresh, the register lists every statutory payment, its due date, and the day it was paid.'),
        act(async (t) => {
          const r = registerRow(t, 'TDS');
          await expect(r.locator('.pill')).toHaveText('Paid on time');
          await t.moveTo(r.locator('.pill'));
          await t.ring(r);
        }),
        say('The TDS went before the 7th: Paid on time.'),
        act(async (t) => {
          const r = registerRow(t, 'EPF');
          await expect(r.locator('.pill')).toHaveText('Due');
          await t.moveTo(r.locator('.pill'));
          await t.ring(r);
        }),
        say('EPF waits for Rajesh. It is Due until its due date, then Overdue.'),
        act(async (t) => {
          const r = registerRow(t, 'GST');
          await expect(r.locator('.pill')).toHaveText('Paid late');
          await t.moveTo(r.locator('.pill'));
          await t.ring(r);
        }),
        say('This GST was due on the 20th of last month and paid today: Paid late, with ₹1,400 of interest in the Penalty column.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.st-switch a', { hasText: 'TDS/TCS comparison' }));
          const diff = t.page.locator('.metric-strip .metric').nth(2);
          await expect(diff).toContainText('deducted and paid match');
          await t.moveTo(diff);
          await t.ring(t.page.locator('.metric-strip'));
        }),
        say('And the TDS and TCS comparison now shows deducted and paid match.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Checked how much TDS was kept back last month',
    'Raised the TDS, outside the budget, with its period and due date',
    'Split EPF across two projects’ staff cost heads',
    'Followed the TDS through approval to Meera’s payment',
    'Read the register: Due, Paid on time and Paid late'
  ],
  outro: [
    'In this video, you raised TDS and provident fund, followed the TDS to payment, and read the statutory register.',
    'Next: when someone is away, or leaves. See you there.'
  ],
  next: { n: 33, title: 'When someone is away or leaves' }
};

defineTutorial(def32);
