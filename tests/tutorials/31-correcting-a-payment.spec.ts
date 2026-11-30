import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { person, teamPassword } from './story';
import { companyForVideo31, raisedRequest, video31 } from './state-31';

/** Video 31 — the script with its reasons is scripts/31-correcting-a-payment.md. */

const meera = person('meera');
const wrong = raisedRequest(video31.wrong.key);
const caught = raisedRequest(video31.caught.key);

const ledgerRow = (t: Tut) => t.page.locator('main tbody tr', { hasText: wrong.vendor });
const queueRow = (t: Tut, vendor: string) => t.page.locator('main tbody tr', { hasText: vendor });
const sheet = (t: Tut) => t.page.locator('.overlay .sheet');
const correction = `Bank reference typed wrongly on this payment. The correct reference is ${video31.wrong.rightUtr}.`;

const otherMistakes = (active?: number) =>
  listCard({
    eyebrow: 'When a saved payment is wrong',
    heading: 'What went wrong, and what to do',
    active,
    items: [
      { title: 'Wrong reference, note or bank advice', text: 'Post the right details as a comment on the request.' },
      { title: 'Paid less, saved as an Installment', text: 'The rest stays payable. Pay it from the Accounts queue, on the same request.' },
      { title: 'Saved as Fully settled, but more is owed', text: 'The request stays closed. Explain it in the conversation; the rest needs a new request.' },
      { title: 'Wrong amount or wrong payee at the bank', text: 'Correct it in your accounts outside DOSA, and explain it in the conversation.' }
    ]
  });

defineTutorial({
  number: 31,
  series: 'using',
  slug: '31-correcting-a-payment',
  title: 'Correcting a payment',
  summary:
    'For accounts staff: why a saved payment cannot be edited or removed, how to put a wrong detail right in the request conversation, what the history keeps, what to do for other mistakes, and how to catch a mistake before you save.',
  bullets: [
    'Why a saved payment cannot be edited, cancelled or removed',
    'Putting a mistake right in the request conversation',
    'Catching a mistake before you confirm'
  ],
  intro: [
    `This video is for the accounts team. ${meera.name} has saved a payment with a mistake in it.`,
    'You will see what can and cannot be changed once a payment is saved, how to put the record straight, and how to catch a mistake before it is saved.'
  ],
  setup: companyForVideo31,
  scenes: [
    {
      title: 'Spotting the mistake',
      steps: [
        say('Meera signs in with her email address and password.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), meera.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${meera.name}` })).toBeVisible();
          await t.click(t.page.locator('aside.sidebar a[href="/payments"]'));
          await expect(t.page.getByRole('heading', { name: 'Payments' })).toBeVisible();
          const ref = ledgerRow(t).locator('td[data-label="Reference"]');
          await expect(ref).toContainText(video31.wrong.typedUtr);
          await t.moveTo(ref);
          await t.ring(ref);
        }),
        say(
          'This morning she paid Deccan Cement ₹4,72,000 for steel bars.',
          'Checking the bank statement, she sees that she typed two digits of the bank reference the wrong way round.'
        ),
        act(async (t) => {
          const actions = ledgerRow(t).locator('td.actions-cell');
          await expect(actions.getByRole('link')).toHaveCount(1);
          await t.moveTo(actions);
          await t.ring(actions);
        }),
        say('In the Payments ledger, the row offers only View. There is no Edit, and no Remove.'),
        act(async (t) => {
          await t.unring();
          await t.click(ledgerRow(t).getByRole('link', { name: 'View' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          await expect(t.page.locator('.card .pill', { hasText: 'Read-only' })).toBeVisible();
        })
      ]
    },
    {
      title: 'Why a saved payment cannot be changed',
      steps: [
        act(async (t) => {
          const card = t.page.locator('.card', { has: t.page.locator('.card-head h2', { hasText: 'Payment' }) });
          await t.moveTo(card.locator('.pill', { hasText: 'Read-only' }));
          await t.ring(card);
        }),
        say(
          'The payment card is marked Read-only.',
          'The note under it says the payment was recorded against the request, and can no longer be edited or cancelled.'
        ),
        say(
          'A payment is the outcome of its request. The requester and the approver were told what was paid, so the record stays exactly as it was saved.',
          'Nobody can edit it, cancel it or remove it. Not Meera, not Suresh the finance controller, not even an administrator.'
        ),
        act(async (t) => {
          const note = t.page.locator('.action-bar .ab-note');
          await expect(note).toHaveText('Refunds and reversals are outside this version.');
          await t.scrollTo(note);
          await t.moveTo(note);
          await t.ring(note);
        }),
        say(
          'You cannot add a bank advice to it later, either.',
          'And money that has left the bank is not reversed in DOSA.'
        ),
        say(
          'In the ledger, Edit and Remove appear only on old payments that have no request behind them.',
          'Removing one of those needs a reason, and the row stays in the ledger, marked Removed.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Putting the record straight',
      steps: [
        say('The place for a correction is the conversation on the request. Meera selects Open the request.'),
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: 'Open the request' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+$/);
          const box = t.page.getByLabel('Add a comment');
          await t.scrollTo(box);
          await t.moveTo(box);
          await t.ring(t.page.locator('form.comment-box'));
        }),
        say('She writes what was wrong, and the correct reference from the bank statement.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.getByLabel('Add a comment'), correction);
          await t.click(t.page.getByRole('button', { name: 'Post comment' }));
          const posted = t.page.locator('.thread li.is-comment').last();
          await expect(posted).toContainText(video31.wrong.rightUtr);
          await t.scrollTo(posted);
          await t.moveTo(posted.locator('.tl-head'));
          await t.ring(posted);
        }),
        say(
          'Her comment is now in the history, with her name and the time.',
          'Everyone who can see this request sees it: the requester, the approver and accounts.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('link', { name: 'View the payment' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          const trail = t.page.locator('ol.thread');
          await expect(trail.locator('li').last()).toContainText('Meera Nair commented');
          await t.scrollTo(trail.locator('li').last());
          await t.ring(trail);
        }),
        say(
          'The payment’s full trail, from request to payment, now ends with her comment.',
          'The payment stays as it was saved, and the correction follows it, in order. Anyone checking later reads both.'
        ),
        say('Your administrator’s Audit log keeps every step as well: who did what, and when.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Other mistakes, and what to do',
      steps: [
        act((t) => t.showPanel(otherMistakes())),
        say('Other mistakes need other steps. Here are the common ones.'),
        act((t) => t.showPanel(otherMistakes(0))),
        say('A wrong reference, note or bank advice: post the right details as a comment on the request, as Meera did.'),
        act((t) => t.showPanel(otherMistakes(1))),
        say(
          'You paid less, and saved it as an Installment: nothing is lost.',
          'The rest stays payable on the same request. Pay it from the Accounts queue when the bank sends it.'
        ),
        act((t) => t.showPanel(otherMistakes(2))),
        say(
          'You saved it as Fully settled, but more is still owed: the request stays closed.',
          'Explain it in the conversation. The rest needs a new request, approved in the usual way.'
        ),
        act((t) => t.showPanel(otherMistakes(3))),
        say(
          'The bank paid the wrong amount, or the wrong payee: that is put right in your accounts, outside DOSA.',
          'Write what happened in the conversation, so the history explains it.'
        ),
        act((t) => t.hidePanel())
      ]
    },
    {
      title: 'Catching a mistake before you save',
      before: (t) => t.goto('/accounts-queue'),
      steps: [
        say(
          'The best correction is the one made before saving.',
          'Meera now pays Kulkarni and Associates ₹59,000 for the internal audit.'
        ),
        act(async (t) => {
          await t.click(queueRow(t, caught.vendor).getByRole('button', { name: 'Take for processing' }));
          await expect(t.page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
          const amount = t.page.getByLabel('Amount actually paid');
          await t.scrollTo(amount);
          await t.type(amount, String(video31.caught.slip));
          await t.select(t.page.getByLabel('Payment mode'), video31.caught.mode);
          await t.type(t.page.getByLabel('Transaction / UTR reference'), video31.caught.utr);
        }),
        say('She types the amount, the payment mode and the bank reference, and selects Payment settled.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          await expect(sheet(t)).toBeVisible();
          await t.pause(0.4);
          await expect(sheet(t).locator('.compare')).toContainText('₹5,900.00');
          await t.ring(sheet(t).locator('.compare'));
        }),
        say(
          'The sheet shows ₹5,900 actually paid, and ₹53,100 remaining.',
          'She meant ₹59,000. One zero is missing.'
        ),
        act(async (t) => {
          await t.unring();
          const back = sheet(t).getByRole('link', { name: 'Go back' });
          await t.moveTo(back);
          await t.ring(back);
        }),
        say('Nothing is saved yet. She selects Go back, and puts the amount right.'),
        act(async (t) => {
          await t.unring();
          await t.click(sheet(t).getByRole('link', { name: 'Go back' }));
          await expect(sheet(t)).toBeHidden();
          await t.type(t.page.getByLabel('Amount actually paid'), String(caught.amount));
          await expect(t.page.locator('#diff-text')).toHaveText('Matches the approved amount exactly');
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          await expect(sheet(t)).toBeVisible();
          await expect(sheet(t).locator('input[name="settlement"][value="settled"]')).toBeChecked();
          await t.pause(0.4);
          const warn = sheet(t).locator('.banner.info', { hasText: 'Confirming saves the payment' });
          await t.scrollTo(warn);
          await t.ring(warn);
        }),
        say(
          'Now the amounts match. The sheet reminds her that confirming saves the payment, and it cannot be edited or cancelled afterwards.',
          'So check the amount, the date and the reference once more, then confirm.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(sheet(t).getByRole('button', { name: 'Confirm and save payment' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          await expect(t.page.getByText('Payment saved. The request is completed.')).toBeVisible();
          await t.ring(t.page.locator('.banner.good'));
        }),
        say('Saved, and right the first time.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'A saved payment cannot be edited, cancelled or removed, by anyone',
    'Put a wrong detail right with a comment on the request',
    'The history keeps the payment and the correction, in order',
    'Check the confirm sheet, and go back if anything is wrong'
  ],
  outro: [
    'In this video, Meera put a wrong bank reference right in the request conversation, and caught a wrong amount before saving.',
    'Next, raising statutory payments.'
  ],
  next: { n: 32, title: 'Raising statutory payments' }
});
