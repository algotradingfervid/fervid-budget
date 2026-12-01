import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { person, teamPassword } from './story';
import { companyForVideo24, queuedRequest, video24 } from './state-24';

/** Video 24 — the script with its reasons is scripts/24-paying-requests.md. */

const meera = person('meera');
const full = queuedRequest(video24.full.key);
const part = queuedRequest(video24.part.key);

const queueRow = (t: Tut, vendor: string) => t.page.locator('main tbody tr', { hasText: vendor });
const gridRow = (t: Tut, head: string) => t.page.locator('tr.head', { has: t.page.locator('.hname', { hasText: head }) });
const sheet = (t: Tut) => t.page.locator('.overlay .sheet');

defineTutorial({
  number: 24,
  series: 'using',
  slug: '24-paying-requests',
  title: 'Paying approved requests',
  summary:
    'For accounts staff: the Accounts queue, taking a request for processing, recording a full payment and a part payment, the Payments ledger, and how each payment counts against the budget.',
  bullets: [
    'Find approved requests in your Accounts queue, and take one to pay',
    'Record a payment in full, or in part',
    'See it in the Payments ledger and against the budget'
  ],
  intro: [
    `This video is for the accounts team. We follow ${meera.name}, who pays the bills at Sunrise Infra.`,
    'You will see where approved requests wait, how to take one, and how to record the payment.'
  ],
  setup: companyForVideo24,
  scenes: [
    {
      title: 'Your Accounts queue',
      steps: [
        say('Meera signs in with her email address and password.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), meera.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${meera.name}` })).toBeVisible();
          const card = t.page.locator('section.area', { hasText: 'Approved and unclaimed' });
          await t.moveTo(card.locator('.a-head'));
          await t.ring(card);
        }),
        say(
          'Her home screen lists the requests that are approved and waiting to be paid.',
          'To work on them, she opens the Accounts queue from the menu.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a[href="/accounts-queue"]'));
          await expect(t.page.getByRole('heading', { name: 'Accounts queue' })).toBeVisible();
          await t.ring(t.page.locator('.metric-strip'), 8);
        }),
        say(
          'The tiles count the work. Three requests are approved and not yet taken, worth ₹8,91,000 in all.'
        ),
        act(async (t) => {
          const amount = queueRow(t, full.vendor).locator('td.num');
          await t.moveTo(amount);
          await t.ring(amount);
        }),
        say('Each row shows the payee, the project and head it is charged to, and the amount still to pay.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Taking a request for processing',
      steps: [
        act(async (t) => {
          const take = queueRow(t, full.vendor).getByRole('button', { name: 'Take for processing' });
          await t.moveTo(take);
          await t.ring(take);
        }),
        say(
          'Before paying, Meera takes the request for herself, so nobody else in accounts can pay the same bill.'
        ),
        say('She takes the steel bars for Pune Metro. Select Take for processing.'),
        act(async (t) => {
          await t.unring();
          await t.click(queueRow(t, full.vendor).getByRole('button', { name: 'Take for processing' }));
          await expect(t.page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
          await t.moveTo(t.page.locator('.reserve-bar b'));
          await t.ring(t.page.locator('.reserve-bar'), 4);
        }),
        say('The bar at the top says Reserved by you. Colleagues see the request as reserved by Meera.'),
        act(async (t) => {
          const release = t.page.locator('.reserve-bar a', { hasText: 'Release' });
          await t.moveTo(release);
          await t.ring(release);
        }),
        say(
          'If she cannot finish it, she selects Release, and confirms that no payment was started at the bank.',
          'The request then goes back to the queue for anyone to take.'
        ),
        say('One more rule: you cannot take a request you raised or approved yourself.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Recording a payment in full',
      steps: [
        act(async (t) => {
          const card = t.page.locator('.card', { hasText: 'What was approved' });
          await t.moveTo(card.locator('.card-head h2'));
          await t.ring(card);
        }),
        say('This card shows what was approved, and where it is charged.'),
        act(async (t) => {
          await t.unring();
          const amount = t.page.getByLabel('Amount actually paid');
          await t.scrollTo(amount);
          await expect(amount).toHaveValue('4,72,000.00');
          await t.moveTo(amount);
          await t.ring(t.page.locator('.money-field'));
        }),
        say(
          'The amount actually paid is filled in with the remaining approved balance.',
          'A payment can never be more than that.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.getByLabel('Paid on'));
          await t.ring(t.page.getByLabel('Paid on'));
        }),
        say(
          'Paid on is today. If the bank paid on another day, change it here.',
          'This date decides which month’s budget the payment counts in.'
        ),
        say('Next, the payment mode, and the transaction reference from the bank. Both are required.'),
        act(async (t) => {
          await t.unring();
          await t.select(t.page.getByLabel('Payment mode'), video24.full.mode);
          await t.type(t.page.getByLabel('Transaction / UTR reference'), video24.full.utr);
          await t.moveTo(t.page.getByRole('button', { name: /Payment settled/ }));
        }),
        say('You can also attach the bank advice. Then select Payment settled.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          await expect(sheet(t)).toBeVisible();
          await expect(sheet(t).locator('input[name="settlement"][value="settled"]')).toBeChecked();
          await t.pause(0.4);
          await t.ring(sheet(t).locator('.compare'));
        }),
        say('Nothing is saved yet. The amounts match, so Fully settled is chosen for her.'),
        act(async (t) => {
          await t.unring();
          const payingTo = sheet(t).locator('[data-paying-to]');
          await expect(payingTo).toContainText('••••5678');
          await expect(sheet(t).locator('[data-bank-confirm]')).toHaveCount(0);
          await t.moveTo(payingTo.locator('.card-head'));
          await t.ring(payingTo);
        }),
        say(
          'Paying to shows the vendor’s bank account, with only its last four digits.',
          'If those details changed recently, she must also tick that she checked them with the vendor.'
        ),
        act(async (t) => {
          await t.unring();
          await t.moveTo(sheet(t).getByRole('button', { name: 'Confirm and save payment' }));
        }),
        say(
          'A saved payment cannot be edited. If it was wrong, an Admin or Accounts Manager must reverse it.',
          'So check it, then confirm.'
        ),
        act(async (t) => {
          await t.click(sheet(t).getByRole('button', { name: 'Confirm and save payment' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          await expect(t.page.getByText('Payment saved. The request is completed.')).toBeVisible();
          await t.ring(t.page.locator('.banner.good'));
        }),
        say('Saved. The request is completed, and the payment gets its own number.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Paying part of a request',
      before: (t) => t.goto('/accounts-queue'),
      steps: [
        say(
          'Sometimes you pay a bill in parts.',
          'Sahyadri Earthmovers are approved for ₹3,60,000, and today Meera pays ₹2,00,000.'
        ),
        act(async (t) => {
          await t.click(queueRow(t, part.vendor).getByRole('button', { name: 'Take for processing' }));
          await expect(t.page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
          const amount = t.page.getByLabel('Amount actually paid');
          await t.scrollTo(amount);
          await t.type(amount, String(video24.part.amount));
          await expect(t.page.locator('#diff-text')).toHaveText('₹1,60,000.00 less than approved');
          await t.ring(t.page.locator('#diff-banner'));
        }),
        say('The form spells out the amount, and warns that it is ₹1,60,000 less than approved.'),
        act(async (t) => {
          await t.unring();
          await t.select(t.page.getByLabel('Payment mode'), video24.part.mode);
          await t.type(t.page.getByLabel('Transaction / UTR reference'), video24.part.utr);
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          await expect(sheet(t)).toBeVisible();
          await t.pause(0.4);
          await t.ring(sheet(t).locator('.choice'));
        }),
        say('Now she says what happens to the rest.'),
        say(
          'Installment means the balance is still owed, and will be paid later.',
          'Fully settled closes the request with less paid, with a reason.',
          'And Ask manager to accept a shortfall sends it back to the approver, who decides whether the rest is written off.'
        ),
        say('Sahyadri will get the rest next week, so she picks Installment.'),
        act(async (t) => {
          await t.unring();
          await t.click(sheet(t).locator('label', { hasText: 'Installment — pay the balance later' }));
          await expect(sheet(t).locator('input[value="installment"]')).toBeChecked();
          await t.click(sheet(t).getByRole('button', { name: 'Confirm and save payment' }));
          await expect(t.page.getByText('Payment saved. The request is still payable for the remaining balance.')).toBeVisible();
          const owed = t.page.locator('.cmp-row', { hasText: 'Still owed to the payee' });
          await t.moveTo(owed);
          await t.ring(owed);
        }),
        say(
          'Saved. ₹1,60,000 is still owed on the same approval.',
          'The request goes back to Approved, unclaimed, and the reservation ends, so anyone in accounts can pay the rest.',
          'Farhan, who raised it, gets a notice that part was paid, and the rest will follow.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'The Payments ledger',
      before: (t) => t.goto('/accounts-queue'),
      steps: [
        act(async (t) => {
          await expect(queueRow(t, part.vendor).locator('td.num')).toContainText('₹1,60,000.00');
          await t.click(t.page.locator('aside.sidebar a[href="/payments"]'));
          await expect(t.page.getByRole('heading', { name: 'Payments' })).toBeVisible();
          await expect(t.page.locator('main tbody tr')).toHaveCount(2);
          await t.ring(t.page.locator('main tbody'), 4);
        }),
        say(
          'The Payments ledger lists every payment recorded: the date, the head, the amount, the payee, and the bank reference.',
          'It shows one month at a time, with its total at the top.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'How a payment counts against the budget',
      before: (t) => t.goto('/grid'),
      steps: [
        say('Finally, the Variance grid compares each head’s budget with what was paid in the month.'),
        act(async (t) => {
          const row = gridRow(t, full.head);
          await expect(row.locator('td.num').nth(1)).toHaveText('₹4,72,000.00');
          await t.moveTo(row.locator('.hname'));
          await t.ring(row);
        }),
        say('On Cement and steel, the actual is now ₹4,72,000, Meera’s first payment, out of a budget of ₹25,00,000.'),
        act(async (t) => {
          const row = gridRow(t, part.head);
          await expect(row.locator('td.num').nth(1)).toHaveText('₹2,00,000.00');
          await t.moveTo(row.locator('.hname'));
          await t.ring(row);
        }),
        say(
          'On Machinery hire, the actual is ₹2,00,000: only what was paid.',
          'The ₹1,60,000 still owed counts when it is paid, in the month of its Paid on date.'
        ),
        act((t) => t.unring()),
        say('In this grid, an approval is not counted as spending. Only a recorded payment is.')
      ]
    }
  ],
  recap: [
    'Found approved requests in the Accounts queue',
    'Took a request for processing, so nobody else can pay it',
    'Recorded one payment in full, and one in part as an installment',
    'Saw both in the Payments ledger and in the Variance grid'
  ],
  outro: [
    'Meera paid one request in full and one in part, and saw both in the ledger and against the budget.',
    'Next, a closer look at the variance grid and budgets.'
  ],
  next: { n: 25, title: 'The variance grid, Home and Budgets' }
});
