import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { admin, person, teamPassword } from './story';
import { companyAfter, signIn } from './state';
import { afterState33, waiting1, waiting2, reserved, leaveReason, reservationReason } from './state-33';

/** Video 33 — the script with its reasons is scripts/33-when-someone-is-away-or-leaves.md. */

const anita = person('anita');
const vikram = person('vikram');
const rajesh = person('rajesh');
const meera = person('meera');
const suresh = person('suresh');
const kavya = person('kavya');

const card = (t: Tut, title: string) => t.page.locator('.req-card', { hasText: title });
const menu = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const nameCell = (t: Tut, name: string) => t.page.locator('td[data-label="Name"]', { hasText: name });
const userRow = (t: Tut, name: string) => t.page.locator('tbody tr', { has: nameCell(t, name) });
const openSheet = (t: Tut) => t.page.locator('.overlay:not([hidden])');
const approverField = 'Default approver for their own requests';

/** Opens a waiting request from All requests and hands it to Rajesh with the leave reason. */
async function moveToRajesh(t: Tut, title: string) {
  await t.click(menu(t, '/requests'));
  await t.click(card(t, title));
  const btn = t.page.getByRole('button', { name: 'Reassign approval' });
  await t.scrollTo(btn);
  await t.click(btn);
  const sheet = t.page.locator('#reassign-approver-sheet');
  await expect(sheet).toBeVisible();
  await t.select(sheet.locator('#ra-manager'), rajesh.name);
  await t.type(sheet.locator('#ra-reason'), leaveReason);
  await t.click(sheet.getByRole('button', { name: 'Reassign', exact: true }));
  const notice = t.page.getByText(`is now with ${rajesh.name} for approval.`);
  await expect(notice).toBeVisible();
  return notice;
}

defineTutorial({
  number: 33,
  series: 'using',
  slug: '33-when-someone-is-away-or-leaves',
  title: 'When someone is away or leaves',
  summary:
    'For administrators and the Accounts Manager: change who approves a person’s requests, move approvals already waiting to another manager, take over a payment reserved by someone who is away, and switch off a person who leaves.',
  bullets: [
    'Move waiting approvals to another manager, and change a default approver',
    'Take over a payment reserved by someone who is away',
    'Switch off a person who leaves, without losing their history'
  ],
  intro: [
    'Welcome back to Using DOSA day to day.',
    'People go on leave, fall ill, or leave the company. Their work should not wait for them.',
    'You will move approvals to another manager, take over a reserved payment, and switch off a person who leaves.'
  ],
  setup: async (page) => {
    await companyAfter(page, 8);
    await afterState33(page);
  },
  scenes: [
    {
      title: `${anita.name} is on leave`,
      steps: [
        say(
          `${anita.name} approves ${vikram.name}’s requests, and she is on leave for two weeks.`,
          `${admin.name}, the administrator, makes sure nothing waits for her.`
        ),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), admin.email);
          await t.type(t.page.getByLabel('Password'), admin.password);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
          await t.click(menu(t, '/requests'));
          const waiting = t.page.locator('.req-card', { hasText: `Waiting on ${anita.name}` });
          await expect(waiting).toHaveCount(2);
          await t.moveTo(card(t, waiting1.shortTitle).getByText(`Waiting on ${anita.name}`));
          await t.ring(waiting);
        }),
        say(`All requests shows who each request is waiting on. Two of ${vikram.name}’s requests are waiting on Anita.`),
        say(
          `${admin.name} does two things. First, she sends ${vikram.name}’s new requests to someone else.`,
          'Then she moves the two that are already waiting.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Changing a default approver',
      before: (t) => t.goto('/users'),
      steps: [
        act(async (t) => {
          const cell = userRow(t, vikram.name).locator('td[data-label="Default approver"]');
          await expect(cell).toHaveText(anita.name);
          await t.moveTo(cell);
          await t.ring(userRow(t, vikram.name));
        }),
        say('On the Users screen, the Default approver column shows where each person’s requests go.'),
        act(async (t) => {
          await t.unring();
          await t.click(userRow(t, vikram.name).getByRole('button', { name: 'Edit' }));
          const sheet = openSheet(t).filter({ hasText: vikram.name });
          await expect(sheet).toBeVisible();
          await t.select(sheet.getByLabel(approverField), rajesh.name);
          await t.ring(sheet.locator('.field', { has: t.page.getByLabel(approverField) }));
        }),
        say(
          `In ${vikram.name}’s Edit panel, she chooses ${rajesh.name}, the managing director, as his default approver.`
        ),
        act(async (t) => {
          await t.unring();
          await t.click(openSheet(t).getByRole('button', { name: 'Save user' }));
          const cell = userRow(t, vikram.name).locator('td[data-label="Default approver"]');
          await expect(cell).toHaveText(rajesh.name);
          await t.moveTo(cell);
          await t.ring(cell);
        }),
        say(
          `From now on, ${vikram.name}’s new requests go to Rajesh. When Anita is back, ${admin.name} changes it back the same way.`,
          'This does not move requests already sent. Those stay with Anita, so Priya moves them next.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Moving a waiting approval',
      steps: [
        act(async (t) => {
          await t.click(menu(t, '/requests'));
          await t.click(card(t, waiting1.shortTitle));
          const btn = t.page.getByRole('button', { name: 'Reassign approval' });
          await t.scrollTo(btn);
          await t.moveTo(btn);
          await t.ring(btn, 4);
        }),
        say(
          'She opens the first request, for ₹46,500. At the bottom is Reassign approval.',
          'Only the approver, or an administrator, sees it. Anita could also have moved them herself before her leave.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Reassign approval' }));
          const sheet = t.page.locator('#reassign-approver-sheet');
          await expect(sheet).toBeVisible();
          await expect(sheet).toContainText(`Currently with ${anita.name}`);
          await t.select(sheet.locator('#ra-manager'), rajesh.name);
          await t.type(sheet.locator('#ra-reason'), leaveReason);
          await t.ring(sheet.locator('.sh-body'));
        }),
        say('She chooses Rajesh, and writes why. The list offers only people who can approve, never the person who raised the request.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#reassign-approver-sheet').getByRole('button', { name: 'Reassign', exact: true }));
          const notice = t.page.getByText(`is now with ${rajesh.name} for approval.`);
          await expect(notice).toBeVisible();
          await t.moveTo(notice);
          await t.ring(notice);
        }),
        say(
          'The request keeps its number and its history. Rajesh is told, and the reminder clock starts again.',
          'She moves the second request the same way.'
        ),
        act(async (t) => {
          await t.unring();
          await moveToRajesh(t, waiting2.shortTitle);
          await t.click(menu(t, '/requests'));
          const moved = t.page.locator('.req-card', { hasText: `Waiting on ${rajesh.name}` });
          await expect(moved).toHaveCount(2);
          await t.moveTo(card(t, waiting2.shortTitle).getByText(`Waiting on ${rajesh.name}`));
          await t.ring(moved);
        }),
        say(
          'Both are now waiting on Rajesh, in his Approvals.',
          'If one is urgent, Rajesh is now the one who can give his yes by phone.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'A payment reserved by someone who is away',
      before: async (t) => {
        await signIn(t.page, suresh.email, teamPassword);
        await t.goto('/accounts-queue?tab=processing');
      },
      steps: [
        say(
          `Now Accounts. ${meera.name} reserved the crane hire request, for ₹1,15,000, to pay it. Then she was called away.`,
          `While it is reserved, nobody else can pay it. ${suresh.name}, the Accounts Manager, opens the Processing tab.`
        ),
        act(async (t) => {
          const row = t.page.locator('tr', { hasText: reserved.vendor });
          await expect(row).toContainText(`Reserved by ${meera.name}`);
          await t.moveTo(row.getByText(`Reserved by ${meera.name}`));
          await t.ring(row);
        }),
        say(`It says Reserved by ${meera.name}. As Accounts Manager, Suresh can reassign it.`),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('tr', { hasText: reserved.vendor }).getByRole('link', { name: 'Reassign' }));
          await expect(t.page.getByRole('heading', { name: 'Release or reassign this request' })).toBeVisible();
          const choice = t.page.locator('#reservation-form .choice');
          await t.moveTo(choice.locator('label').first());
          await t.ring(choice);
        }),
        say(
          'He has two choices. Release it puts the request back in the queue, for anyone in Accounts.',
          'Reassign to someone else hands it to one person.'
        ),
        act(async (t) => {
          const banner = t.page.locator('.banner.bad', { hasText: 'Confirm no payment has been started' });
          await t.moveTo(banner.locator('b'));
          await t.ring(banner);
        }),
        say('First, he checks with Meera that she has not started the transfer in the bank. Otherwise it could be paid twice.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#reservation-form label', { has: t.page.locator('input[value="reassign"]') }));
          await t.select(t.page.locator('#to_user_id'), suresh.name);
          await t.type(t.page.locator('#reason'), reservationReason);
          await t.click(t.page.locator('label.checkline', { hasText: 'I confirm no payment has been initiated' }));
          await expect(t.page.locator('input[name="confirm"]')).toBeChecked();
          await t.ring(t.page.locator('#reservation-form .form-grid'));
        }),
        say('He takes it over himself, writes why, and confirms that no payment was started.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Reassign', exact: true }));
          const head = t.page.locator('.req-head');
          await expect(head).toContainText('taken by you');
          await t.moveTo(head.getByText(/taken by you/));
          await t.ring(head);
        }),
        say(
          'It is now his to pay, and Vikram and Anita are told.',
          'If Meera knows she will be away, she can release it herself first, with Release reservation on the request.',
          'Only an Accounts Manager or an administrator can move someone else’s.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'When someone leaves',
      before: async (t) => {
        await signIn(t.page, admin.email, admin.password);
        await t.goto('/users');
      },
      steps: [
        say(
          `Last, when someone leaves for good. ${kavya.name}, the office administrator, leaves Sunrise today.`,
          'Video 3 of the setup series showed where this is done.'
        ),
        act(async (t) => {
          await t.click(userRow(t, kavya.name).getByRole('button', { name: 'Edit' }));
          const sheet = openSheet(t).filter({ hasText: kavya.name });
          await expect(sheet).toBeVisible();
          const active = sheet.locator('label.checkline', { hasText: /^\s*Active\s*$/ });
          await t.click(active);
          await expect(active.locator('input')).not.toBeChecked();
          await t.ring(active);
        }),
        say(`${admin.name} opens Kavya’s Edit panel, unticks Active, and selects Save user.`),
        act(async (t) => {
          await t.unring();
          await t.click(openSheet(t).getByRole('button', { name: 'Save user' }));
          const status = userRow(t, kavya.name).locator('td[data-label="Status"]');
          await expect(status).toHaveText('Inactive');
          await t.moveTo(nameCell(t, kavya.name));
          await t.ring(userRow(t, kavya.name));
        }),
        say(
          'Kavya can no longer sign in, but her name stays on everything she did.',
          'If anything were still waiting on her, DOSA would list it first: requests for her decision, payments she reserved, and people whose requests go to her.',
          'Move those the way you just saw, then deactivate.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    `Changed ${vikram.name}’s default approver while Anita is on leave`,
    'Moved two waiting approvals to Rajesh, with a reason',
    `Took over a payment ${meera.name} had reserved, after checking nothing was paid`,
    `Switched off ${kavya.name}, who left, and kept her history`
  ],
  outro: [
    'In this video, you kept work moving while people were away, and when someone left.',
    'Always write a clear reason. It goes on the request’s history, so everyone knows why the work moved.'
  ],
  next: { n: 34, title: 'Changing budgets during the year' }
});
