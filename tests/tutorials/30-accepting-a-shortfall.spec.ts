import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { person, teamPassword } from './story';
import { signIn } from './state';
import { companyForVideo30, shortRequest, video30 } from './state-30';

/** Video 30 — the script with its reasons is scripts/30-accepting-a-shortfall.md. */

const meera = person('meera');
const anita = person('anita');
const cement = shortRequest('cement');
const crane = shortRequest('crane');

const queueRow = (t: Tut, vendor: string) => t.page.locator('main tbody tr', { hasText: vendor });
const gridRow = (t: Tut, head: string) => t.page.locator('tr.head', { has: t.page.locator('.hname', { hasText: head }) });
const sheet = (t: Tut) => t.page.locator('.overlay .sheet');
const statusPill = (t: Tut) => t.page.locator('.rh-status').first();

defineTutorial({
  number: 30,
  series: 'using',
  slug: '30-accepting-a-shortfall',
  title: 'Accepting a shortfall',
  summary:
    'For accounts staff and approvers: paying less than approved and asking the approver to accept the shortfall, then accepting it (the balance is written off) or keeping the balance payable, and what the Variance grid counts.',
  bullets: [
    'Pay less than approved, and ask the approver to accept it',
    'Accept the shortfall, or keep the balance payable',
    'See the result on the request and in the Variance grid'
  ],
  intro: [
    'Sometimes Accounts pays less than was approved. The vendor gave a discount, or part of the goods never came.',
    'This video shows what Accounts chooses then, and how the approver accepts the shortfall, or says the rest is still owed.'
  ],
  setup: companyForVideo30,
  scenes: [
    {
      title: 'Paying less than approved',
      before: async (t) => {
        await signIn(t.page, meera.email, teamPassword);
        await t.goto('/accounts-queue');
        await expect(t.page.getByRole('heading', { name: 'Accounts queue' })).toBeVisible();
      },
      steps: [
        act(async (t) => {
          const amount = queueRow(t, cement.vendor).locator('td.num');
          await t.moveTo(amount);
          await t.ring(queueRow(t, cement.vendor));
        }),
        say(`${meera.name} in accounts has opened her Accounts queue.`),
        say(
          'Deccan Cement were approved ₹3,20,000 for 800 bags of cement.',
          'Only 760 bags came, and Deccan sent a credit note for ₹16,000.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(queueRow(t, cement.vendor).getByRole('button', { name: 'Take for processing' }));
          await expect(t.page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
          const amount = t.page.getByLabel('Amount actually paid');
          await t.scrollTo(amount);
          await t.type(amount, String(cement.paid));
          await expect(t.page.locator('#diff-text')).toHaveText('₹16,000.00 less than approved');
          await t.ring(t.page.locator('#diff-banner'));
        }),
        say(
          'Meera takes the request and types what she actually paid, ₹3,04,000.',
          'The form warns that it is ₹16,000 less than approved.'
        ),
        act(async (t) => {
          await t.unring();
          await t.select(t.page.getByLabel('Payment mode'), cement.mode);
          await t.type(t.page.getByLabel('Transaction / UTR reference'), cement.utr);
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          await expect(sheet(t)).toBeVisible();
          await t.pause(0.4);
          await t.ring(sheet(t).locator('.choice'));
        }),
        say(
          'She selects Payment settled. Now she must say what happens to the ₹16,000.',
          'Installment keeps the balance payable, to be paid later, and tells the requester what has been paid.',
          'Fully settled closes the request at once, when the difference is already agreed. The history records what was written off, and why.',
          'Ask manager to accept a shortfall puts the decision with the person who approved the request.'
        ),
        say(
          'The bags will never come, so the approver should agree that the ₹16,000 is not owed.',
          'Meera asks Anita, and gives the reason.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(sheet(t).locator('label', { hasText: 'Ask manager to accept a shortfall' }));
          await expect(sheet(t).locator('input[name="settlement"][value="partial"]')).toBeChecked();
          await t.type(sheet(t).locator('#partial_reason'), cement.reason);
          await t.moveTo(sheet(t).getByRole('button', { name: 'Confirm and save payment' }));
        }),
        say('The reason is shown to the approver, so make it clear. Then confirm.'),
        act(async (t) => {
          await t.click(sheet(t).getByRole('button', { name: 'Confirm and save payment' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          await expect(t.page.getByText('Payment saved. The request is with the manager.')).toBeVisible();
          await expect(t.page.getByText(`Waiting on ${anita.name}`)).toBeVisible();
          await t.ring(t.page.locator('.pill', { hasText: 'Partial — manager review' }).first());
        }),
        say(
          `Saved. The request is now Partial, manager review, waiting on ${anita.name}.`,
          'Nothing more can be paid on it until she decides.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'What the approver sees',
      before: async (t) => {
        await signIn(t.page, anita.email, teamPassword);
        await expect(t.page.getByRole('heading', { name: `Good day, ${anita.name}` })).toBeVisible();
      },
      steps: [
        act(async (t) => {
          const card = t.page.locator('section.area', { has: t.page.locator('.a-head', { hasText: 'Partial payments to review' }) });
          await t.moveTo(card.locator('.a-head'));
          await t.ring(card);
        }),
        say(
          `${anita.name} approves Pune Metro’s requests. Her home screen has a card: Partial payments to review.`,
          'There are two. One is a crane hire Meera paid short earlier today.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('link', { name: /Open the partial reviews/ }));
          await expect(t.page.getByRole('heading', { name: 'Waiting on you' })).toBeVisible();
          const row = t.page.locator('main a', { hasText: cement.shortTitle }).first();
          await t.moveTo(row);
          await t.ring(row);
        }),
        say('She opens the partial reviews. The cement order is the one Meera just sent.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('main a', { hasText: cement.shortTitle }).first());
          const decide = t.page.getByRole('link', { name: 'Decide the partial payment' });
          await t.moveTo(decide);
          await t.ring(decide);
        }),
        say('On the request, she selects Decide the partial payment.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('link', { name: 'Decide the partial payment' }));
          await expect(t.page).toHaveURL(/\/partial-review$/);
          await t.ring(t.page.locator('main .compare').first());
        }),
        say('The page shows what was approved, what was paid, and what is still owed.'),
        act(async (t) => {
          const reason = t.page.locator('.banner', { hasText: 'marked this a genuine partial payment' });
          await t.moveTo(reason);
          await t.ring(reason);
        }),
        say('Below it, Meera’s reason, in her own words. The payment itself cannot be changed here.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Accepting the shortfall',
      steps: [
        act(async (t) => {
          const bar = t.page.locator('.action-bar');
          await t.scrollTo(t.page.locator('#continue-form'), 'end');
          await t.moveTo(bar.getByRole('button', { name: 'Raise a concern' }));
          await t.ring(bar);
        }),
        say(
          'Anita has three answers.',
          'Accept and close writes off the rest.',
          'Raise a concern asks Accounts a question first. Meera answers in the conversation, and the request stays open meanwhile.'
        ),
        act(async (t) => {
          const form = t.page.locator('#continue-form');
          await t.moveTo(form.locator('h2'));
          await t.ring(form);
        }),
        say('And Keep balance payable, below, says the rest is still owed.'),
        say('The bags never came, so she selects Accept and close.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.action-bar').getByRole('button', { name: 'Accept and close' }));
          const s = t.page.locator('#close-sheet');
          await expect(s.getByRole('heading', { name: 'Accept ₹3,04,000.00 and close?' })).toBeVisible();
          await t.pause(0.4);
          await t.ring(s.locator('.compare'));
        }),
        say(
          'The sheet spells it out. ₹16,000 will never be paid against this request.',
          'A note is optional.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#close-sheet').getByRole('button', { name: 'Accept and close' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+$/);
          await expect(t.page.locator('.pill', { hasText: 'Completed — partly paid' }).first()).toBeVisible();
          await t.ring(statusPill(t));
        }),
        say('The request is now Completed, partly paid.'),
        act(async (t) => {
          const row = t.page.locator('.cmp-row', { hasText: 'Balance written off' });
          await expect(row).toContainText(`shortfall accepted by ${anita.name}`);
          await t.scrollTo(row);
          await t.moveTo(row);
          await t.ring(row);
        }),
        say('The ₹16,000 is shown as written off, with Anita’s name, for anyone who reads it later.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'When the rest is still owed',
      before: (t) => t.goto('/approvals?bucket=partial-review'),
      steps: [
        say('Now the crane hire. Meera paid ₹1,50,000 of ₹1,80,000, and held back ₹30,000 for two idle days.'),
        act(async (t) => {
          await t.click(t.page.locator('main a', { hasText: crane.shortTitle }).first());
          await t.click(t.page.getByRole('link', { name: 'Decide the partial payment' }));
          await expect(t.page).toHaveURL(/\/partial-review$/);
          const reason = t.page.locator('.banner', { hasText: 'marked this a genuine partial payment' });
          await t.moveTo(reason);
          await t.ring(reason);
        }),
        say(
          'But the crane stood idle because the site’s power failed.',
          'That was not Sahyadri’s fault, so the ₹30,000 is still owed.'
        ),
        act(async (t) => {
          await t.unring();
          const note = t.page.locator('#continue-note');
          await t.scrollTo(t.page.locator('#continue-form'), 'end');
          await t.ring(t.page.locator('#continue-form'));
          await t.moveTo(note);
        }),
        say(
          'So Anita does not accept the shortfall.',
          'Under Pay the remaining balance later, she writes why, and when to pay.'
        ),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#continue-note'), video30.keepNote);
          await t.click(t.page.getByRole('button', { name: 'Keep balance payable' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+$/);
          await expect(t.page.locator('.pill', { hasText: 'Approved — awaiting payment' }).first()).toBeVisible();
          await t.ring(statusPill(t));
        }),
        say('The request is approved again, waiting on Accounts.'),
        act(async (t) => {
          const row = t.page.locator('.cmp-row', { hasText: 'Still owed to the payee' });
          await expect(row).toContainText('₹30,000.00');
          await t.scrollTo(row);
          await t.moveTo(row);
          await t.ring(row);
        }),
        say('₹30,000 is still to pay, on the same approval. No new request is needed.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Back with Accounts, and on the budget',
      before: async (t) => {
        await signIn(t.page, meera.email, teamPassword);
        await t.goto('/accounts-queue');
      },
      steps: [
        act(async (t) => {
          const amount = queueRow(t, crane.vendor).locator('td.num');
          await expect(amount).toContainText('₹30,000.00');
          await t.moveTo(amount);
          await t.ring(queueRow(t, crane.vendor));
        }),
        say('Back in Meera’s Accounts queue, the crane hire is waiting again, for the remaining ₹30,000.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a[href="/grid"]'));
          const row = gridRow(t, cement.head);
          await expect(row.locator('td.num').nth(1)).toHaveText('₹3,04,000.00');
          await t.moveTo(row.locator('.hname'));
          await t.ring(row);
        }),
        say(
          'On the Variance grid, Cement and steel shows ₹3,04,000: only what was paid.',
          'A written-off amount never counts as spending.'
        ),
        act(async (t) => {
          const row = gridRow(t, crane.head);
          await expect(row.locator('td.num').nth(1)).toHaveText('₹1,50,000.00');
          await t.moveTo(row.locator('.hname'));
          await t.ring(row);
        }),
        say('Equipment hire shows ₹1,50,000 for now. The ₹30,000 counts when Meera pays it.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Paid less than approved, and asked the approver to accept the shortfall',
    'Accepted a shortfall, so the request closed as Completed, partly paid',
    'Kept a balance payable when the rest was still owed',
    'Saw that only what is paid counts on the Variance grid'
  ],
  outro: [
    'In this video, Meera paid two bills short. Anita accepted one shortfall, and kept the other balance payable.',
    'The Variance grid counted only what was paid. Next, how to correct a payment.'
  ],
  next: { n: 31, title: 'Correcting a payment' }
});
