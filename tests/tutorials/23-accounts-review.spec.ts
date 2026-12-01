import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { person, teamPassword } from './story';
import { companyAfter } from './state';
import { reviewQueueFor23 } from './state-23';
import { reviewInvoices, sendBackComment, noteToMeera } from './story-23';

/** Video 23 — the script with its reasons is scripts/23-accounts-review.md. */

const suresh = person('suresh');
const meera = person('meera');
const inv = (key: string) => reviewInvoices.find((r) => r.key === key)!;
const steel = inv('steel');
const excavator = inv('excavator');

const flow = (active?: number) =>
  listCard({
    eyebrow: 'Accounts review',
    heading: 'Every approved request stops with you first',
    active,
    items: [
      { title: 'Approve', text: 'A manager approves the request, as usual.' },
      { title: 'Accounts review', text: 'You check it, set the deductions, and choose who pays.' },
      { title: 'Pay', text: 'That colleague transfers the money and records the payment.' }
    ]
  });

const row = (t: Tut, text: string) => t.page.locator('table.t-cards tbody tr', { hasText: text });
const checkCell = (t: Tut, label: string) => t.page.locator('.review-check .dl > div', { has: t.page.locator(`dt:text-is("${label}")`) });
const picker = (t: Tut) => t.page.locator('.picker');
const pick = (t: Tut, name: string) => t.page.locator('.picker label.pk', { hasText: name });

defineTutorial({
  number: 23,
  series: 'using',
  slug: '23-accounts-review',
  title: 'Accounts review: checking requests before payment',
  summary:
    'For the accounts manager: the review list, what to check on each approved request, setting deductions such as TDS, approving and assigning it for payment, sending a request back with a reason, and statutory payments.',
  bullets: [
    'See what waits for your review, and why',
    'Check a request, set its deductions and assign it',
    'Send a request back, and handle a statutory payment'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for the accounts manager: the person who checks every approved request before any money goes to the bank.',
    'You will review requests, approve them for payment, send one back, and handle a statutory payment.'
  ],
  setup: async (page) => {
    await companyAfter(page, 8);
    await reviewQueueFor23(page);
  },
  startUrl: '/login',
  scenes: [
    {
      title: 'Where Accounts review fits',
      before: (t) => t.overlay({ panel: flow() }, 0, true),
      steps: [
        say('When Accounts review before payment is switched on in Configuration, every approved request comes to you before it reaches the accounts team.'),
        act((t) => t.showPanel(flow(0))),
        say('First, a manager approves the request, as usual.'),
        act((t) => t.showPanel(flow(1))),
        say('Then it waits in Accounts review. You check it, decide what to deduct, such as TDS, and choose who will pay it.'),
        act((t) => t.showPanel(flow(2))),
        say('Finally, that colleague transfers the money, and records the payment.')
      ]
    },
    {
      title: 'Your review list',
      steps: [
        say('Sign in as yourself. Here, that is Suresh Menon, the finance controller.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), suresh.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          const tile = t.page.locator('a.metric', { hasText: 'Waiting for Accounts review' });
          await expect(tile).toContainText('4');
          await t.moveTo(tile);
          await t.ring(tile);
        }),
        say('On your home screen, the Waiting for Accounts review tile counts what is waiting for you.'),
        act((t) => t.unring()),
        say('To see the list, select Accounts review in the menu.'),
        act(async (t) => {
          await t.click(t.page.locator('aside.sidebar a[href="/accounts-review"]'));
          await expect(t.page.locator('h1', { hasText: 'Accounts review' })).toBeVisible();
          await t.ring(t.page.locator('.metric-strip .metric').first());
        }),
        say('The tiles at the top show four requests waiting, worth ₹5,98,500 in all.'),
        act(async (t) => {
          await t.moveTo(row(t, steel.shortTitle), { dx: 400 });
          await t.ring(t.page.locator('table.t-cards'), 4);
        }),
        say('Each row shows the request, the payee, the amount, and who approved it.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Checking a request',
      steps: [
        say('Let us start with Vikram’s request for steel bars. Select Review.'),
        act(async (t) => {
          await t.click(row(t, steel.shortTitle).getByRole('link', { name: 'Review' }));
          await expect(t.page.getByRole('heading', { name: 'Check before you approve' })).toBeVisible();
          await t.ring(checkCell(t, 'Approved'));
        }),
        say('First, who approved it, and for how much: Anita Desai, for the full ₹3,40,000.'),
        act(async (t) => {
          const payee = checkCell(t, 'Payee');
          await expect(payee).toContainText('Bank details on file');
          await expect(payee).toContainText('TDS 194Q at 0.1% on file');
          await t.ring(payee);
        }),
        say('Whom you are paying, with their bank details and TDS rate on file.'),
        act((t) => t.ring(checkCell(t, 'Invoice'))),
        say('The invoice number and date, and the bill attached. Open it, and compare it with the request.'),
        act((t) => t.ring(checkCell(t, 'Charge to'))),
        say('Where it is charged, and how much budget that head has left this month.'),
        act((t) => t.ring(t.page.locator('.check-dup'))),
        say('And DOSA has already checked that no other request uses the same vendor and invoice number.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Deductions, and approving for payment',
      steps: [
        act(async (t) => {
          const line = t.page.locator('#ded-rows .ded-row').first();
          await expect(line.getByLabel('Amount')).toHaveValue(/^340$/);
          await t.scrollTo(t.page.locator('.ded-hint'));
          await t.moveTo(line.getByLabel('Amount'));
          await t.ring(t.page.locator('#ded-rows .ded-row, .ded-hint'));
        }),
        say(
          'Next, the deductions. Deccan’s record says TDS under section 194Q at 0.1%, so DOSA has filled in one TDS line of ₹340.',
          'If this invoice is different, change the line, or select Add a deduction. If nothing should be cut, choose No deductions.',
          'If an amount does not match its rate, DOSA warns you, but still saves what you typed.'
        ),
        act(async (t) => {
          await expect(t.page.locator('[data-net]')).toHaveText('₹3,39,660.00');
          await t.moveTo(t.page.locator('[data-net]'));
          await t.ring(t.page.locator('[data-net-block]'));
        }),
        say(
          'On the right, the net to transfer is ₹3,39,660. That is what goes to the bank.',
          'The request still completes at the full ₹3,40,000, and the budget counts the full amount.'
        ),
        act((t) => t.ring(picker(t))),
        say('Now choose who will pay it. Each name shows how many requests that person already holds.'),
        act(async (t) => {
          await t.unring();
          await t.click(pick(t, meera.name));
          await expect(t.page.getByLabel('Note to Meera')).toBeVisible();
        }),
        say('Pick Meera Nair, and add a short note for her if you like.'),
        act((t) => t.type(t.page.getByLabel('Note to Meera'), noteToMeera)),
        say('Then select Approve & assign to Meera.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Approve & assign to Meera' }));
          const notice = t.page.locator('.alert.success');
          await expect(notice).toContainText(`is approved for payment and assigned to ${meera.name}.`);
          await t.ring(notice);
        }),
        say('Done. It is now in Meera’s Assigned to me tab, with the net amount and your note.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Sending a request back',
      steps: [
        say('Next, Farhan’s request for excavator hire.'),
        act(async (t) => {
          await t.click(row(t, excavator.shortTitle).getByRole('link', { name: 'Review' }));
          await expect(t.page.getByRole('heading', { name: 'Check before you approve' })).toBeVisible();
          await t.ring(t.page.locator('.req-head'));
        }),
        say(
          'Suppose the bill attached comes to ₹1,12,000, but the request asks for ₹1,20,000.',
          'Only management can change what was approved, so you send it back. Select Send back.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.review-actions').getByRole('button', { name: 'Send back' }));
          const sheet = t.page.locator('#send-back-sheet .sheet');
          await expect(sheet).toBeVisible();
          await t.pause(0.4);
          await t.ring(sheet, 4);
        }),
        say('Write what needs fixing, in plain words. The approver and the requester will both read it.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#sb-comment'), sendBackComment);
        }),
        say('It goes back to Rajesh for approval. Select Send back.'),
        act(async (t) => {
          await t.click(t.page.locator('#send-back-sheet').getByRole('button', { name: 'Send back' }));
          const notice = t.page.locator('.alert.success');
          await expect(notice).toContainText('went back to Rajesh Iyer for approval.');
          await t.ring(notice);
        }),
        say('When Rajesh approves it again, it comes back to you.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Statutory payments',
      steps: [
        act(async (t) => {
          const r = row(t, 'Statutory · TDS');
          await t.moveTo(r.locator('.pill').first());
          await t.ring(r);
        }),
        say(
          'Statutory payments, such as TDS or GST, come here too. You raise them, and management approves them.',
          'This one is last month’s TDS. It is marked Statutory, and it sits outside the budget.'
        ),
        act(async (t) => {
          await t.click(row(t, 'Statutory · TDS').getByRole('link', { name: 'Review' }));
          await expect(t.page.getByRole('radio', { name: 'No deductions — transfer the full amount' })).toBeChecked();
          await t.ring(t.page.locator('.choice, [data-net-block]'));
        }),
        say('Check it the same way. Nothing is cut from a tax payment, so No deductions is already chosen, and the net is the full ₹48,500.'),
        act(async (t) => {
          const hint = t.page.locator('p.hint', { hasText: 'No other Accounts Manager can review it, so you may' });
          await expect(hint).toBeVisible();
          await t.scrollTo(hint);
          await t.ring(hint);
        }),
        say(
          'You raised this one, so normally another accounts manager reviews it.',
          'Suresh is the only one here, so DOSA lets you, and the history notes it.'
        ),
        act(async (t) => {
          await expect(pick(t, 'You')).toHaveCount(0);
          await t.ring(picker(t));
        }),
        say('And you are not in the list of payers, so somebody else pays it.'),
        act((t) => t.unring()),
        say('Choose Meera, and approve it.'),
        act(async (t) => {
          await t.click(pick(t, meera.name));
          await t.click(t.page.getByRole('button', { name: 'Approve & assign to Meera' }));
          await expect(t.page.locator('.alert.success')).toContainText(`assigned to ${meera.name}.`);
          await expect(t.page.locator('table.t-cards tbody tr')).toHaveCount(1);
          await t.ring(t.page.locator('table.t-cards tbody tr'));
        }),
        say('Only Kavya’s audit fees are left, ready for your next review.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Opened your review list from the menu',
    'Checked the approval, payee, invoice, budget and duplicates',
    'Kept the suggested TDS and saw the net to transfer',
    'Approved a request and assigned it to Meera',
    'Sent one back with a clear reason',
    'Approved a statutory payment for someone else to pay'
  ],
  outro: [
    'In this video, you checked, approved and assigned requests, sent one back, and handled a statutory payment.',
    'Next, we see how the accounts team pays approved requests. See you there.'
  ],
  next: { n: 24, title: 'Paying approved requests' }
});
