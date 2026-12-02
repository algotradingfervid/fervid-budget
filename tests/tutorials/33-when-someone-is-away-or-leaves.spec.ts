import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { admin, person, teamPassword } from './story';
import { companyAfter, signIn } from './state';
import { afterState33, waiting1, waiting2, reserved, leaverRequest, leaveReason, leaverRejectReason, reservationReason } from './state-33';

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
const stranded = (t: Tut) => t.page.locator('section.area', { has: t.page.getByRole('heading', { name: "Waiting on someone who can't act" }) });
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
    'For administrators and the Accounts Manager: change who approves a person’s requests, move approvals already waiting to another manager, take over a payment reserved by someone who is away, and switch off a person who leaves without leaving their work stuck.',
  bullets: [
    'Move waiting approvals to another manager, and change a default approver',
    'Take over a payment reserved by someone who is away',
    'Switch off a person who leaves, and close what they left behind'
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
        say(
          `All requests shows who each request is waiting on. Two of ${vikram.name}’s requests are waiting on Anita.`,
          `${admin.name} sends ${vikram.name}’s new requests to someone else first. Then she moves these two.`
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
          `From now on, ${vikram.name}’s new requests go to Rajesh.`,
          'This does not move requests already sent. Those stay with Anita.'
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
          'Only the approver, or an administrator, sees it.'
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
        say('She chooses Rajesh, and writes why. The list offers only people who can approve.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#reassign-approver-sheet').getByRole('button', { name: 'Reassign', exact: true }));
          const notice = t.page.getByText(`is now with ${rajesh.name} for approval.`);
          await expect(notice).toBeVisible();
          await t.moveTo(notice);
          await t.ring(notice);
        }),
        say(
          'Rajesh is told, and so are Anita and Vikram.',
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
          'Both are now waiting on Rajesh. If one is urgent, Rajesh can now give his yes by phone.',
          'A request Accounts already paid on Anita’s yes by phone cannot be moved. Only she can record that approval.'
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
          `Now Accounts. ${meera.name} reserved the crane hire request, for ₹1,15,000, then was called away.`,
          'While it is reserved, nobody else can pay it.'
        ),
        act(async (t) => {
          const row = t.page.locator('tr', { hasText: reserved.vendor });
          await expect(row).toContainText(`Reserved by ${meera.name}`);
          await t.moveTo(row.getByText(`Reserved by ${meera.name}`));
          await t.ring(row);
        }),
        say(`As Accounts Manager, ${suresh.name} can reassign it.`),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('tr', { hasText: reserved.vendor }).getByRole('link', { name: 'Reassign' }));
          await expect(t.page.getByRole('heading', { name: 'Release or reassign this request' })).toBeVisible();
          const choice = t.page.locator('#reservation-form .choice');
          await t.moveTo(choice.locator('label').first());
          await t.ring(choice);
        }),
        say('Release it puts the request back in the queue, for anyone in Accounts. Reassign to someone else hands it to one person.'),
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
        say('It is now his to pay. Meera, Vikram and Anita are all told.'),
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
        say(`Last, when someone leaves for good. ${kavya.name}, the office administrator, leaves Sunrise today.`),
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
          await expect(t.page.getByRole('heading', { name: `Deactivate ${kavya.name}?` })).toBeVisible();
          const banner = t.page.locator('.banner.warn', { hasText: `raised by ${kavya.name}` });
          await expect(t.page.locator('tbody tr', { hasText: leaverRequest.shortTitle })).toContainText('Returned for correction');
          await t.moveTo(banner.locator('b'));
          await t.ring(t.page.locator('main .banner.warn, main .table-wrap'));
        }),
        say(
          'DOSA stops first and lists what Kavya leaves behind. Nothing is saved yet.',
          'Rajesh returned one of her requests for correction. Once she leaves, nobody will correct it.',
          'Taking away someone’s role warns you the same way.'
        ),
        act(async (t) => {
          await t.unring();
          const tick = t.page.locator('label.checkline', { has: t.page.locator('input[name="confirm"]') });
          await t.click(tick);
          await expect(tick.locator('input')).toBeChecked();
          await t.click(t.page.getByRole('button', { name: 'Deactivate anyway' }));
          await expect(userRow(t, kavya.name).locator('td[data-label="Status"]')).toHaveText('Inactive');
          await t.click(menu(t, '/'));
          const area = stranded(t);
          await expect(area.locator('.a-list a')).toHaveCount(1);
          await expect(area).toContainText(`Waiting on ${kavya.name} (inactive)`);
          await t.scrollTo(area);
          await t.moveTo(area.locator('h2'));
          await t.ring(area);
        }),
        say(
          'Kavya can no longer sign in. Her name stays on everything she did, marked inactive.',
          'Home now lists it under Waiting on someone who can’t act: work stuck with someone who left, or lost the role to act.',
          'For an approval, use Reassign approval. For a payment held in Accounts, use Reassign.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(stranded(t).locator('.a-list a', { hasText: leaverRequest.shortTitle }));
          const btn = t.page.getByRole('button', { name: 'Reject', exact: true });
          await t.scrollTo(btn);
          await t.click(btn);
          const sheet = t.page.locator('#reject-returned-sheet');
          await expect(sheet).toContainText(`${kavya.name} (inactive)`);
          await t.type(sheet.locator('#rjr-reason'), leaverRejectReason);
          await t.ring(sheet.locator('.sheet'));
        }),
        say(
          'Nobody can correct Kavya’s request now. Her approver, or an administrator, rejects it with a reason.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#reject-returned-sheet').getByRole('button', { name: 'Reject permanently' }));
          const banner = t.page.getByText(`${admin.name} rejected this`);
          await expect(banner).toBeVisible();
          await expect(t.page.locator('.req-head')).toContainText('Rejected — final');
          await t.moveTo(banner);
          await t.ring(t.page.locator('.req-head'));
        }),
        say(
          'It is closed for good, and leaves the Home list.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(menu(t, '/'));
          await expect(stranded(t)).toHaveCount(0);
        })
      ]
    }
  ],
  recap: [
    `Changed ${vikram.name}’s default approver while Anita is on leave`,
    'Moved two waiting approvals to Rajesh, with a reason',
    `Took over a payment ${meera.name} had reserved, after checking nothing was paid`,
    `Switched off ${kavya.name}, who left, and closed the request she left behind`
  ],
  outro: [
    'In this video, you kept work moving while people were away, and when someone left.',
    'Always write a clear reason. It goes on the request’s history.'
  ],
  next: { n: 34, title: 'Changing budgets during the year' }
});
