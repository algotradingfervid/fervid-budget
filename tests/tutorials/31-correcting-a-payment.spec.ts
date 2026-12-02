import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { person, teamPassword } from './story';
import { signIn } from './state';
import { companyForVideo31, raisedRequest, video31 } from './state-31';

/** Video 31 — the script with its reasons is scripts/31-correcting-a-payment.md. */

const meera = person('meera');
const suresh = person('suresh');
const wrong = raisedRequest(video31.wrong.key);
const rejected = raisedRequest(video31.rejected.key);

const row = (t: Tut, vendor: string) => t.page.locator('main tbody tr', { hasText: vendor });
const menu = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const sheet = (t: Tut) => t.page.locator('.overlay .sheet');
const fixCard = (t: Tut) => t.page.locator('#payment-fix');
const paymentHint = (t: Tut) => t.page.locator('.card p.hint', { hasText: 'Its amount, date and payee are fixed' });
const correctionReason = 'Two digits of the reference were swapped. Checked against the bank statement.';
const reversalReason = 'The bank rejected this RTGS transfer, so the money did not go out.';

const rules = (active?: number) =>
  listCard({
    eyebrow: 'Putting a payment right',
    heading: 'Who can, and when',
    active,
    items: [
      { title: 'An Admin or an Accounts Manager', text: 'Corrects or reverses, always with a reason.' },
      { title: 'Never on their own request', text: 'Not the requester, the approver, or whoever paid it.' },
      { title: 'Not in a locked month', text: 'The choices are hidden until the month is unlocked.' },
      { title: 'A written-off balance', text: 'The request goes back to the approver to decide again.' }
    ]
  });

defineTutorial({
  number: 31,
  series: 'using',
  slug: '31-correcting-a-payment',
  title: 'Correcting a payment',
  summary:
    'For accounts staff: how an Accounts Manager corrects a wrong bank reference on a saved payment, how a payment the bank rejected is reversed, who may do either, and how Accounts pays the request again.',
  bullets: [
    'Correcting a wrong bank reference, with a reason',
    'Reversing a payment the bank rejected',
    'Paying the request again'
  ],
  intro: [
    'This video is for the accounts team. Sometimes a saved payment turns out to be wrong.',
    'You will see how a wrong bank reference is corrected, how a payment the bank rejected is reversed, and how the request is paid again.'
  ],
  setup: companyForVideo31,
  scenes: [
    {
      title: 'Spotting the mistake',
      steps: [
        say(`${meera.name} signs in with her email address and password.`),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), meera.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${meera.name}` })).toBeVisible();
          await t.click(menu(t, '/payments'));
          await expect(t.page.getByRole('heading', { name: 'Payments' })).toBeVisible();
          const ref = row(t, wrong.vendor).locator('td[data-label="Reference"]');
          await expect(ref).toContainText(video31.wrong.typedUtr);
          await t.moveTo(ref);
          await t.ring(ref);
        }),
        say(
          'This morning she paid Deccan Cement ₹4,72,000 for steel bars.',
          'Checking the bank statement, she sees that two digits of the bank reference are the wrong way round.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(row(t, wrong.vendor).getByRole('link', { name: 'View' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          await expect(fixCard(t)).toHaveCount(0);
          await t.scrollTo(paymentHint(t));
          await t.moveTo(paymentHint(t));
          await t.ring(paymentHint(t));
        }),
        say(
          'A saved payment is read-only, even for the person who saved it.',
          'The note says what can be done. An Admin or Accounts Manager can correct its reference, mode or remarks.',
          'A wrong amount, date or payee is different: they reverse the payment, and Accounts pays the request again.'
        ),
        say(`Meera recorded this payment, so she cannot correct it herself. She asks ${suresh.name}, the finance controller.`),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Correcting the reference',
      before: async (t) => {
        await signIn(t.page, suresh.email, teamPassword);
        await t.goto('/payments');
        await expect(t.page.getByRole('heading', { name: 'Payments' })).toBeVisible();
      },
      steps: [
        act(async (t) => {
          await t.click(row(t, wrong.vendor).getByRole('link', { name: 'View' }));
          await expect(fixCard(t)).toBeVisible();
          await t.scrollTo(fixCard(t));
          await t.moveTo(fixCard(t).locator('h2'));
          await t.ring(fixCard(t));
        }),
        say(
          'Suresh is an Accounts Manager, and had no hand in this request. On the same payment, he sees a card Meera did not: Put this payment right.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#correct-payment summary'));
          const ref = t.page.locator('#fix-reference');
          await expect(ref).toHaveValue(video31.wrong.typedUtr);
          await t.moveTo(ref);
          await t.ring(t.page.locator('#correct-payment form'));
        }),
        say('He opens Correct the reference, mode or remarks. The form starts with what Meera saved.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#fix-reference'), video31.wrong.rightUtr);
          await t.type(t.page.locator('#fix-reason'), correctionReason);
        }),
        say(
          'He types the reference from the bank statement, and a reason. The reason is required.',
          'Stand-ins such as nil, or a row of zeros, are refused. It must be the reference the bank gave.'
        ),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Save correction' }));
          await expect(t.page.getByText('Payment details corrected.')).toBeVisible();
          const refCell = t.page.locator('.card .dl div', { hasText: 'Reference' }).locator('dd');
          await expect(refCell).toHaveText(video31.wrong.rightUtr);
          await t.moveTo(refCell);
          await t.ring(refCell);
        }),
        say('Saved. The payment now shows the right reference.'),
        act(async (t) => {
          const last = t.page.locator('ol.thread li').last();
          await expect(last).toContainText(`${suresh.name} corrected`);
          await t.scrollTo(last);
          await t.moveTo(last.locator('.tl-head'));
          await t.ring(t.page.locator('ol.thread li').filter({ hasText: 'orrected' }));
        }),
        say(
          'The trail below says who corrected it, when, and why.',
          'The administrator’s Audit log keeps the old reference and the new one, side by side.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Reversing a payment',
      before: async (t) => {
        await t.goto('/payments');
        await expect(t.page.getByRole('heading', { name: 'Payments' })).toBeVisible();
      },
      steps: [
        act(async (t) => {
          const ref = row(t, rejected.vendor).locator('td[data-label="Reference"]');
          await t.moveTo(ref);
          await t.ring(row(t, rejected.vendor));
        }),
        say(
          'Next, a message from the bank. The RTGS transfer of ₹3,60,000 to Sahyadri Earthmovers was rejected.',
          'The money never went out, but DOSA shows the bill as paid.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(row(t, rejected.vendor).getByRole('link', { name: 'View' }));
          await t.click(t.page.locator('#reverse-payment summary'));
          const hint = t.page.locator('#reverse-payment p.hint');
          await expect(hint).toContainText('You cannot then pay it yourself');
          await expect(hint).toContainText('will be approved and back with Accounts to be paid again');
          await t.scrollTo(hint);
          await t.moveTo(hint);
          await t.ring(hint);
        }),
        say(
          'Suresh opens Reverse payment. It says what will happen.',
          'The payment stays in the history, but stops counting in every total. The request will be approved, and back with Accounts to be paid again.',
          'The requester, the approver and Meera are told. And Suresh cannot pay it himself.'
        ),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#reverse-reason'), reversalReason);
          t.page.once('dialog', (d) => void d.accept());
          await t.click(t.page.locator('#reverse-payment').getByRole('button', { name: 'Reverse payment' }));
          const done = t.page.locator('.banner.good', { hasText: 'Payment reversed.' });
          await expect(done).toBeVisible();
          await expect(done).toContainText('is approved and back with Accounts to be paid again');
          await t.moveTo(done.locator('b'));
          await t.ring(t.page.locator('.banner.good, #payment-reversed'));
        }),
        say(
          'He writes the reason, selects Reverse payment, and confirms.',
          'The payment is marked reversed, with his reason. The request is approved, and back with Accounts to be paid again.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(menu(t, '/accounts-queue'));
          await t.click(row(t, rejected.vendor).getByRole('button', { name: 'Take for processing' }));
          const refused = t.page.getByText('You reversed a payment on this request, so someone else must pay it again.');
          await expect(refused).toBeVisible();
          await t.moveTo(refused);
          await t.ring(refused);
        }),
        say(
          'Could Suresh pay it again himself? He tries, and DOSA refuses.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Who can put a payment right',
      steps: [
        act((t) => t.showPanel(rules(0))),
        say('Only an Admin or an Accounts Manager can correct or reverse a payment, and always with a reason.'),
        act((t) => t.showPanel(rules(1))),
        say('Never on a request they raised or approved, or a payment they recorded.'),
        act((t) => t.showPanel(rules(2))),
        say('If the payment’s month is locked, the choices are hidden until the month is unlocked.'),
        act((t) => t.showPanel(rules(3))),
        say(
          'And if the request’s balance had been written off, a reversal sends it back to the approver, to decide again.'
        ),
        act((t) => t.hidePanel())
      ]
    },
    {
      title: 'Paying it again',
      before: async (t) => {
        await signIn(t.page, meera.email, teamPassword);
        await expect(t.page.getByRole('heading', { name: `Good day, ${meera.name}` })).toBeVisible();
      },
      steps: [
        act(async (t) => {
          await expect(menu(t, '/notifications')).toContainText('1');
          await t.click(menu(t, '/notifications'));
          const notice = t.page.locator('a.notif', { hasText: 'was reversed' });
          await expect(notice).toBeVisible();
          await expect(notice).toContainText('approved and back with Accounts');
          await t.moveTo(notice);
          await t.ring(notice);
        }),
        say(
          'Back with Meera. Her notifications tell her the Sahyadri payment was reversed.',
          'The notice says where the request went: approved, and back with Accounts.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(menu(t, '/accounts-queue'));
          await expect(row(t, rejected.vendor)).toContainText('₹3,60,000.00');
          await t.ring(row(t, rejected.vendor));
        }),
        say('It is in her Accounts queue, approved, for the full ₹3,60,000.'),
        act(async (t) => {
          await t.unring();
          await t.click(row(t, rejected.vendor).getByRole('button', { name: 'Take for processing' }));
          await expect(t.page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
          await t.scrollTo(t.page.getByLabel('Payment mode'));
          await t.select(t.page.getByLabel('Payment mode'), video31.rejected.mode);
          await t.type(t.page.getByLabel('Transaction / UTR reference'), video31.rejected.newUtr);
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          await expect(sheet(t)).toBeVisible();
          await expect(sheet(t).locator('input[name="settlement"][value="settled"]')).toBeChecked();
          await t.pause(0.4);
          await t.ring(sheet(t).locator('.compare'));
        }),
        say(
          'The bank has now sent the money. She records the new RTGS reference, and checks the confirm sheet.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(sheet(t).getByRole('button', { name: 'Confirm and save payment' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          await expect(t.page.getByText('Payment saved. The request is completed.')).toBeVisible();
          await t.ring(t.page.locator('.banner.good'));
        }),
        say('Saved. The request is completed again.'),
        act(async (t) => {
          await t.unring();
          await t.click(menu(t, '/payments'));
          await t.select(t.page.locator('form.toolbar select[name="status"]'), 'All');
          await t.click(t.page.locator('form.toolbar').getByRole('button', { name: 'Filter' }));
          const rows = row(t, rejected.vendor);
          await expect(rows).toHaveCount(2);
          await expect(rows.filter({ hasText: 'Reversed' })).toHaveCount(1);
          await t.moveTo(rows.filter({ hasText: 'Reversed' }).locator('td[data-label="Status"]'));
          await t.ring(rows);
        }),
        say(
          'In the Payments ledger, she sets Status to All. The reversed payment stays, marked Reversed by Suresh, and the new payment is beside it.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'A wrong reference, mode or remarks: an Admin or Accounts Manager corrects it, with a reason',
    'A wrong amount, date or payee, or money not sent: reverse it, then Accounts pays again',
    'Never by the requester, the approver, or whoever paid or reversed it',
    'The trail and the Audit log keep every change'
  ],
  outro: [
    'In this video, Suresh corrected a bank reference and reversed a rejected payment, and Meera paid the request again.',
    'Next, raising statutory payments.'
  ],
  next: { n: 32, title: 'Raising statutory payments' }
});
