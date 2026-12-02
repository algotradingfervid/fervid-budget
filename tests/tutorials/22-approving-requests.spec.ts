import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { person, teamPassword } from './story';
import { companyAfter } from './state';
import { afterState22, toApprove, toReturn, verbal, returnReason, recordNote } from './state-22';

/** Video 22 — the script with its reasons is scripts/22-approving-requests.md. */

const anita = person('anita');
const vikram = person('vikram');
const meera = person('meera');

const card = (t: Tut, title: string) => t.page.locator('.req-card', { hasText: title });
const menuApprovals = (t: Tut) => t.page.locator('aside.sidebar a[href="/approvals"]');

defineTutorial({
  number: 22,
  series: 'using',
  slug: '22-approving-requests',
  title: 'Approving requests',
  summary:
    'For managers: find the requests waiting for you, check one before deciding, approve it, send one back with a reason, and record an approval you gave by phone on an urgent request.',
  bullets: [
    'Find what is waiting for you, and check a request before deciding',
    'Approve a request, or send it back with a clear reason',
    'Record an approval you gave by phone'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for managers: the people who approve their team’s requests.',
    'You will find what is waiting for you, check a request, approve it, send one back, and record an approval you gave by phone.'
  ],
  setup: async (page) => {
    await companyAfter(page, 8);
    await afterState22(page);
  },
  scenes: [
    {
      title: `Signing in as ${anita.name}, the approver`,
      steps: [
        say(
          `${anita.name} manages the Pune Metro project, and approves ${vikram.name}’s requests.`,
          'She signs in with her email and password.'
        ),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), anita.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${anita.name}` })).toBeVisible();
          const tile = t.page.locator('.metric-strip a[href="/approvals"]');
          await expect(tile.locator('.metric-value')).toHaveText('3');
          await t.moveTo(tile);
          await t.ring(tile);
        }),
        say('Her home screen shows what is waiting. Awaiting my approval counts the requests she has to decide: three today.'),
        act(async (t) => {
          await expect(menuApprovals(t)).toContainText('3');
          await t.moveTo(menuApprovals(t));
          await t.ring(menuApprovals(t), 4);
        }),
        say('The same number shows next to Approvals in the menu, so she sees it on every page.'),
        act(async (t) => {
          const tile = t.page.locator('.metric-strip a[href="/requests?bucket=needs-me"]');
          await t.moveTo(tile);
          await t.ring(tile);
        }),
        say('Needs my action is wider. It also counts her own requests that were sent back to her.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'The approvals queue',
      steps: [
        say('To decide, she opens Approvals.'),
        act(async (t) => {
          await t.click(menuApprovals(t));
          await expect(t.page.locator('.req-card')).toHaveCount(3);
          await t.moveTo(card(t, verbal.shortTitle).locator('.rc-amt, .pill.urgent').first());
          await t.ring(card(t, verbal.shortTitle));
        }),
        say('Urgent requests come first, marked in red. We will come back to this one.'),
        act(async (t) => {
          await t.moveTo(card(t, toApprove.shortTitle).locator('.rc-title, span').first());
          await t.ring(card(t, toApprove.shortTitle));
        }),
        say('Each card shows the number, the amount, who raised it, and the project and head it is charged to.'),
        act(async (t) => {
          const hint = t.page.locator('p.hint', { hasText: 'There is no bulk' });
          await t.moveTo(hint);
          await t.ring(hint, 4);
        }),
        say('There is no approving in bulk. Every decision is made after opening the request.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Check the request before deciding',
      steps: [
        act(async (t) => {
          await t.click(card(t, toApprove.shortTitle));
          await expect(t.page.getByRole('button', { name: /^Approve ₹/ })).toBeVisible();
          const details = t.page.locator('.card', { has: t.page.getByRole('heading', { name: 'Details' }) });
          await t.moveTo(details.locator('dd.big').first());
          await t.ring(details);
        }),
        say(
          `She opens ${vikram.name}’s request for ₹72,000, to hire an excavator.`,
          'The details show the amount, the project and head, the vendor, the invoice, and the purpose.'
        ),
        act(async (t) => {
          const file = t.page.locator('.file-row').first();
          await t.scrollTo(file);
          await t.moveTo(file);
          await t.ring(file);
        }),
        say('Under Attachments is the invoice he attached. Download opens it, so she can check that it matches the amount.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Approving',
      steps: [
        say('All in order, so she selects Approve.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: /^Approve ₹/ }));
          const sheet = t.page.locator('#approve-sheet');
          await expect(sheet).toBeVisible();
          await t.pause(0.4);
          await t.ring(sheet.locator('.money-field'));
        }),
        say(
          'The amount is already filled in. She may approve a smaller amount, but never more than was asked for.',
          'A note is optional. It goes on the request’s history.'
        ),
        act(async (t) => {
          const line = t.page.locator('#approve-sheet [data-head-commitment]');
          await expect(line).toContainText('₹6,00,000.00 budget in');
          await expect(line).toContainText('₹38,000.00 paid');
          await expect(line).toContainText('₹0.00 approved this month, not yet paid');
          await expect(line).toContainText('₹0.00 approved in earlier months, still unpaid');
          await expect(t.page.locator('#approve-sheet')).not.toContainText('cancellation requested');
          await t.moveTo(line.locator('b'));
          await t.ring(line, 4);
        }),
        say(
          'Below, the sheet shows the Equipment hire budget for this month: ₹6,00,000.',
          '₹38,000 is already paid. Nothing else is approved and waiting to be paid, from this month or earlier months. So ₹72,000 fits.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#approve-sheet').getByRole('button', { name: 'Approve request' }));
          await expect(t.page).toHaveURL(/\/approvals$/);
          await expect(t.page.locator('.req-card')).toHaveCount(2);
          await t.ring(menuApprovals(t), 4);
        }),
        say(
          `Accounts can now take it for payment, and ${vikram.name} can no longer change it.`,
          'Her queue is down to two.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Sending a request back',
      steps: [
        act(async (t) => {
          await t.click(card(t, toReturn.shortTitle));
          const file = t.page.locator('.file-row').first();
          await expect(file).toContainText(toReturn.attachmentName);
          await t.scrollTo(file);
          await t.moveTo(file);
          await t.ring(file);
        }),
        say('Next, steel bars for ₹8,40,000. But the file attached is a quotation, not the invoice.'),
        act(async (t) => {
          const reject = t.page.getByRole('button', { name: 'Reject' });
          await t.moveTo(reject);
          await t.ring(reject, 4);
        }),
        say(
          'This is easy to fix, so she does not reject it.',
          `Rejecting is final: ${vikram.name} would have to raise a new request.`
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Return for correction' }));
          await expect(t.page.locator('#return-sheet')).toBeVisible();
          await t.pause(0.4);
          await t.ring(t.page.locator('#rt-reason'));
        }),
        say('She selects Return for correction, and writes exactly what to fix. This is the whole message he gets.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#rt-reason'), returnReason);
          await t.click(t.page.locator('#return-sheet').getByRole('button', { name: 'Return request' }));
          await expect(t.page).toHaveURL(/\/approvals$/);
          await expect(t.page.locator('.req-card')).toHaveCount(1);
        }),
        say(
          'He can correct it and send it again. It keeps its number and its history.',
          'If he cannot fix it, she can still open it and reject it.'
        )
      ]
    },
    {
      title: 'Recording an approval you gave by phone',
      steps: [
        act(async (t) => {
          const c = card(t, verbal.shortTitle);
          await t.moveTo(c.locator('.pill', { hasText: 'approval to be recorded' }));
          await t.ring(c);
        }),
        say('The last card is different. It says Paid, approval to be recorded.'),
        say(
          'When an urgent request cannot wait, you can say yes by phone, in person, or by message.',
          'Accounts checks that, and can pay before you approve in the app. Only you can then record your approval.'
        ),
        act(async (t) => {
          await t.click(card(t, verbal.shortTitle).locator('a.btn', { hasText: 'Record approval' }));
          const banner = t.page.locator('.banner.warn', { hasText: 'on your verbal approval' });
          await expect(banner).toBeVisible();
          await t.moveTo(banner.locator('b').first());
          await t.ring(banner);
        }),
        say(`The banner says what happened: ${meera.name} noted that ${anita.name} approved by phone, checked it, and paid ₹38,000.`),
        act(async (t) => {
          await t.unring();
          await expect(t.page.getByRole('button', { name: 'I did not approve this' })).toBeVisible();
          const line = t.page.locator('.banner.warn p', { hasText: 'I did not approve this' });
          await t.moveTo(line);
          await t.ring(line, 4);
        }),
        say(
          'If she never said yes, she selects I did not approve this. The request is marked as disputed, and Accounts is told at once.',
          'Here, she did say yes by phone.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('button[data-open="record-approval-sheet"]'));
          const sheet = t.page.locator('#record-approval-sheet');
          await expect(sheet).toBeVisible();
          await t.pause(0.4);
          await t.ring(sheet.locator('.compare'));
        }),
        say('Record approval shows the phone approval, the payment, and the amount she approves. Nothing is paid again.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#ra-note'), recordNote);
          await t.click(t.page.locator('#record-approval-sheet').getByRole('button', { name: 'Record approval' }));
          const head = t.page.locator('.req-head');
          await expect(head).toContainText('Completed');
          await expect(head).toContainText('Nothing pending');
          await t.ring(head);
        }),
        say('The request is now complete, and her approval is on its history.'),
        act(async (t) => {
          await t.unring();
          await t.click(menuApprovals(t));
          await expect(t.page.locator('.req-card')).toHaveCount(0);
          const tab = t.page.locator('a', { hasText: /^To approve/ });
          await t.moveTo(tab);
          await t.ring(tab, 4);
        }),
        say('Her queue is clear.'),
        act(async (t) => {
          await t.unring();
          const tab = t.page.locator('a', { hasText: /^Decided/ });
          await t.click(tab);
          await expect(t.page.locator('.req-card')).toHaveCount(3);
          await expect(card(t, toApprove.shortTitle)).toContainText('Approved — awaiting payment');
          await expect(card(t, toReturn.shortTitle)).toContainText('Returned for correction');
          await expect(card(t, verbal.shortTitle)).toContainText('Completed');
          await t.moveTo(card(t, verbal.shortTitle).locator('.pill', { hasText: 'Completed' }));
          await t.ring(t.page.locator('.req-card').first());
        }),
        say(
          'Decided is her history. It keeps every request she decided, even after Accounts pays it, and shows where each one is now.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Found the requests waiting for you: Awaiting my approval and Approvals',
    'Checked the details, the attachment, and the head’s budget on the approve sheet',
    'Approved a request in full',
    'Sent a request back with a clear reason, instead of rejecting it',
    'Recorded an approval you gave by phone, and saw what to do if you did not give it',
    'Looked back at everything you decided on the Decided tab'
  ],
  outro: [
    'In this video, you found what was waiting for you, checked a request, approved it, sent one back, and recorded an approval you gave by phone.',
    'Open every request before you decide, and when something can be fixed, send it back with a clear reason.'
  ],
  next: { n: 23, title: 'Accounts review' }
});
