import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { admin, people, person, teamPassword, videos, type Person } from './story';
import { companyAfter, postForm, signIn } from './state';

/** Video 3 — the script with its reasons is scripts/03-roles-and-people.md. */

const rolesCard = (active?: number) =>
  listCard({
    eyebrow: 'Roles, in plain words',
    heading: 'Who does what',
    active,
    items: [
      { title: 'Requester raises', text: 'Asks for money, with the reason and the bill.' },
      { title: 'Manager approves', text: 'Decides on the requests sent to them.' },
      { title: 'Accounts pays', text: 'Pays approved requests and records how and when.' },
      { title: 'Admin runs the setup', text: 'The rules, the people and the lists.' },
      { tag: '+', title: 'Accounts Manager oversees accounts', text: 'Leads the accounts team; can correct or reverse a payment.' }
    ]
  });

/** On camera, the people Priya adds herself; the rest are added off camera under a card. */
const onCamera = ['rajesh', 'anita'];

const nameCell = (t: Tut, name: string) => t.page.locator('td[data-label="Name"]', { hasText: name });
const userRow = (t: Tut, name: string) => t.page.locator('tbody tr', { has: nameCell(t, name) });
const openSheet = (t: Tut) => t.page.locator('.overlay:not([hidden])');
const roleBox = (t: Tut, role: string) =>
  t.page.locator('#user-new label.checkline', { hasText: new RegExp(`^\\s*${role} —`) }).locator('input');

async function addOnCamera(t: Tut, p: Person, rolesStep?: () => Promise<void>) {
  await t.click(t.page.getByRole('button', { name: '＋ Add user' }));
  const sheet = t.page.locator('#user-new');
  await expect(sheet).toBeVisible();
  await t.type(sheet.getByLabel('Email'), p.email);
  await t.type(sheet.getByLabel('Name'), p.name);
  if (rolesStep) await rolesStep();
}

async function setApprover(t: Tut, who: string, approverKey: string) {
  const approver = person(approverKey).name;
  await t.click(userRow(t, who).getByRole('button', { name: 'Edit' }));
  const sheet = openSheet(t).filter({ hasText: who });
  await expect(sheet).toBeVisible();
  await t.select(sheet.getByLabel('Default approver for their own requests'), approver);
  return sheet;
}

async function saveUser(t: Tut, who: string, approverKey: string) {
  await t.click(openSheet(t).getByRole('button', { name: 'Save user' }));
  await expect(userRow(t, who).locator('td[data-label="Default approver"]')).toHaveText(person(approverKey).name);
}

/** The rest of the team, off camera, through the same form afterVideo3 uses, in story order. */
async function addTheRest(t: Tut) {
  await t.goto('/users');
  const roleIds = await t.page.locator('#user-new input[name="role_ids"]').evaluateAll((els) =>
    Object.fromEntries((els as HTMLInputElement[]).map((el) => [(el.labels?.[0]?.innerText ?? '').split(' — ')[0].trim(), el.value]))
  );
  for (const p of people.filter((x) => !onCamera.includes(x.key))) {
    const fields: [string, string][] = [['email', p.email], ['name', p.name], ['password', teamPassword], ['active', 'on']];
    for (const r of p.roles) fields.push(['role_ids', roleIds[r]]);
    await postForm(t.page, '/users', fields);
  }
  await t.goto('/users');
  await expect(t.page.locator('tbody tr')).toHaveCount(people.length + 1);
}

defineTutorial({
  number: 3,
  slug: videos[2].slug,
  title: videos[2].title,
  summary:
    'The built-in roles in plain words, the Roles & permissions screen at a glance, adding Sunrise Infra’s seven people with their roles and default approvers, and where to switch off someone who leaves.',
  bullets: [
    'Understand the built-in roles, in plain words',
    'Add Sunrise’s team, each with the right roles',
    'Choose who approves whom, and know what to do when someone leaves'
  ],
  intro: [
    'Welcome back. Sunrise Infra’s rules are set; now it needs its people.',
    'In this video, you meet the roles, add the team, choose who approves whom, and see what to do when someone leaves.'
  ],
  setup: (page) => companyAfter(page, 2),
  scenes: [
    {
      title: 'Four roles, in plain words',
      before: (t) => t.overlay({ panel: rolesCard() }, 0, true),
      steps: [
        say('What a person may do in DOSA comes from their roles. Four are built in.'),
        act((t) => t.showPanel(rolesCard(0))),
        say('A Requester raises requests: asks for money, with the reason and the bill.'),
        act((t) => t.showPanel(rolesCard(1))),
        say('A Manager approves: they decide on the requests sent to them, and approve, send back, or reject.'),
        act((t) => t.showPanel(rolesCard(2))),
        say('Accounts pays: they take approved requests, pay them, and record how and when.'),
        act((t) => t.showPanel(rolesCard(3))),
        say('And an Admin runs the setup: the rules, the people, the lists, as Priya is doing now.'),
        act((t) => t.showPanel(rolesCard(4))),
        say(
          'There is also a ready-made fifth role, Accounts Manager, for whoever oversees the accounts team.',
          'They can look at budgets and monthly plans, and correct or reverse a payment.'
        ),
        act((t) => t.showPanel(rolesCard())),
        say('One person can hold several roles.')
      ]
    },
    {
      title: 'The Roles & permissions screen',
      // Signing in was shown in videos 1 and 2; here it happens under the card.
      before: async (t) => {
        await signIn(t.page, admin.email, admin.password);
        await t.goto('/roles');
      },
      steps: [
        act(async (t) => {
          await expect(t.page.getByRole('heading', { name: 'Roles & permissions' })).toBeVisible();
          await t.moveTo(t.page.locator('.segmented a', { hasText: 'Accounts Manager' }));
          await t.ring(t.page.locator('.segmented'));
        }),
        say(
          'This is Roles & permissions, from the Administration card on Home.',
          'Each tab is one role. Accounts Manager is marked custom: it is a starting point you may change.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('table.perm-table thead th', { hasText: 'Approve' }));
          await t.ring(t.page.locator('table.perm-table thead'));
        }),
        say('The grid shows what the role may do on each part of the app: view, create, edit, approve, and so on.'),
        act(async (t) => {
          await expect(t.page.getByLabel('Role name', { exact: true }).first()).toHaveValue('Accounts');
          const bank = t.page.locator('table.perm-table tbody tr:has(td.perm-row-head:text-is("Vendor bank details"))');
          await t.scrollTo(bank);
          await t.moveTo(bank.locator('td.perm-row-head'));
          await t.ring(bank);
        }),
        say('For example, Accounts may view a vendor’s bank details, to pay the right account, but not change them.'),
        act(async (t) => {
          await t.moveTo(t.page.locator('table.perm-table thead th', { hasText: 'Records it can see' }));
          await t.ring(t.page.locator('table.perm-table thead th:has-text("Records it can see"), table.perm-table .perm-scope'), 3);
        }),
        say('Records it can see decides whose requests and payments they see: their own, the ones sent to them, or all of them.'),
        act(async (t) => {
          await t.moveTo(t.page.getByRole('button', { name: 'Copy this role' }));
          await t.ring(t.page.getByRole('button', { name: 'Copy this role' }));
        }),
        say('Sunrise keeps the built-in roles. For a different mix, you would copy a role and change the copy.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Adding your team',
      before: (t) => t.goto('/users'),
      steps: [
        act(async (t) => {
          await t.moveTo(userRow(t, admin.name).locator('td').first());
          await t.ring(userRow(t, admin.name));
        }),
        say(
          'People are added on the Users screen. Right now, only Priya is here.',
          'Start with Rajesh Iyer, the Managing Director. Select Add user.'
        ),
        act(async (t) => {
          await t.unring();
          await addOnCamera(t, person('rajesh'));
        }),
        say('Rajesh approves requests, so tick Manager.'),
        act(async (t) => {
          await t.click(roleBox(t, 'Manager'));
          await expect(roleBox(t, 'Manager')).toBeChecked();
        }),
        say('Give him a starting password of at least twelve characters, and hand it to him privately.'),
        act((t) => t.type(t.page.locator('#user-new').getByLabel('Password'), teamPassword)),
        say('Leave Active ticked, and add him.'),
        act(async (t) => {
          await t.click(t.page.locator('#user-new').getByRole('button', { name: 'Add User' }));
          await expect(userRow(t, 'Rajesh Iyer')).toContainText('Manager');
          await t.moveTo(userRow(t, 'Rajesh Iyer').locator('td').first());
          await t.ring(userRow(t, 'Rajesh Iyer'));
        }),
        say('Rajesh is on the list. Next, Anita Desai, the project manager for Pune Metro.'),
        act(async (t) => {
          await t.unring();
          await addOnCamera(t, person('anita'));
        }),
        say('Anita raises requests for her project, and approves her site team’s. So tick both Requester and Manager.'),
        act(async (t) => {
          await t.click(roleBox(t, 'Requester'));
          await t.click(roleBox(t, 'Manager'));
          await expect(roleBox(t, 'Requester')).toBeChecked();
          await expect(roleBox(t, 'Manager')).toBeChecked();
          // Typed once on camera for Rajesh; here it goes in at once to keep the video under six minutes.
          await t.click(t.page.locator('#user-new').getByLabel('Password'));
          await t.page.locator('#user-new').getByLabel('Password').fill(teamPassword);
          await t.pause(0.4);
          await t.click(t.page.locator('#user-new').getByRole('button', { name: 'Add User' }));
          await expect(userRow(t, 'Anita Desai')).toContainText('Requester');
          await expect(userRow(t, 'Anita Desai')).toContainText('Manager');
          await t.moveTo(userRow(t, 'Anita Desai').locator('td[data-label="Roles"]'));
          await t.ring(userRow(t, 'Anita Desai'));
        }),
        say('Roles add up: Anita can do everything both roles allow.', 'Add the rest of the team the same way.')
      ]
    },
    {
      title: 'Who approves whom',
      before: addTheRest,
      steps: [
        say(
          'Here is the whole team: Farhan, Vikram and Kavya raise requests, Meera works in accounts,',
          'and Suresh Menon, the finance controller, is the Accounts Manager.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('thead th', { hasText: 'Default approver' }));
          await t.ring(t.page.locator('thead th:has-text("Default approver"), td[data-label="Default approver"]'), 3);
        }),
        say(
          'The Default approver column is empty, and with approver choice off, nobody can send a request until theirs is set.',
          'Select Edit on Anita’s row.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(userRow(t, 'Anita Desai').getByRole('button', { name: 'Edit' }));
          await expect(openSheet(t).filter({ hasText: 'Anita Desai' })).toBeVisible();
          const email = openSheet(t).locator('.field', { has: t.page.getByLabel('Sign-in email') });
          await t.moveTo(email.locator('input'));
          await t.ring(email);
        }),
        say(
          'This panel is also where you correct a mistyped sign-in email.'
        ),
        act((t) => t.unring()),
        say('Anita’s requests go to Rajesh. Choose him in Default approver for their own requests.'),
        act(async (t) => {
          const sheet = openSheet(t);
          await t.select(sheet.getByLabel('Default approver for their own requests'), 'Rajesh Iyer');
          await t.ring(sheet.locator('.field', { has: t.page.getByLabel('Default approver for their own requests') }));
        }),
        say('Only people who can approve are offered, and never Anita herself. Select Save user.'),
        act((t) => saveUser(t, 'Anita Desai', 'rajesh')),
        say('Farhan’s requests go to Rajesh too.'),
        act(async (t) => {
          await setApprover(t, 'Farhan Qureshi', 'rajesh');
          await saveUser(t, 'Farhan Qureshi', 'rajesh');
        }),
        say('Vikram’s go to Anita, his project manager.'),
        act(async (t) => {
          await setApprover(t, 'Vikram Singh', 'anita');
          await saveUser(t, 'Vikram Singh', 'anita');
        }),
        say('And Kavya’s to Rajesh.'),
        act(async (t) => {
          await setApprover(t, 'Kavya Reddy', 'rajesh');
          await saveUser(t, 'Kavya Reddy', 'rajesh');
          await t.moveTo(t.page.locator('thead th', { hasText: 'Default approver' }));
          await t.ring(t.page.locator('thead th:has-text("Default approver"), td[data-label="Default approver"]'), 3);
        }),
        say('Now everyone who raises requests has someone to send them to.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'When someone leaves',
      steps: [
        say('Last, when someone leaves. Let’s try it with Rajesh’s Edit panel.'),
        act(async (t) => {
          await t.click(userRow(t, 'Rajesh Iyer').getByRole('button', { name: 'Edit' }));
          const sheet = openSheet(t).filter({ hasText: 'Rajesh Iyer' });
          await expect(sheet).toBeVisible();
          const active = sheet.locator('label.checkline', { hasText: /^\s*Active\s*$/ });
          await t.moveTo(active);
          await t.ring(active);
        }),
        say(
          'You never delete a person. You untick Active, and select Save user.',
          'They can no longer sign in, but every request they raised, approved or paid keeps their name.'
        ),
        act(async (t) => {
          const sheet = openSheet(t);
          await t.click(sheet.locator('label.checkline', { hasText: /^\s*Active\s*$/ }).locator('input'));
          await t.click(sheet.getByRole('button', { name: 'Save user' }));
          await expect(t.page.getByRole('heading', { name: 'Deactivate Rajesh Iyer?' })).toBeVisible();
          await t.moveTo(t.page.getByText('Nothing has been saved yet.'));
          await t.ring(t.page.locator('.banner.warn, .table-wrap'));
        }),
        say(
          'Nothing is saved yet. The app lists the three people whose requests go to Rajesh, and any requests waiting for him.'
        ),
        act(async (t) => {
          const tick = t.page.locator('label.checkline', { hasText: 'I will give these users a new default approver' });
          await t.moveTo(tick);
          await t.ring(tick);
        }),
        say(
          'To go ahead, you tick that you will give them a new approver, and select Deactivate anyway.'
        ),
        act(async (t) => {
          const cancel = t.page.getByRole('link', { name: 'Cancel' });
          await t.moveTo(cancel);
          await t.ring(cancel);
        }),
        say('Nobody is leaving Sunrise today, so select Cancel.'),
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: 'Cancel' }));
          await expect(userRow(t, 'Rajesh Iyer').locator('td[data-label="Status"]')).toHaveText('Active');
          await t.moveTo(userRow(t, 'Rajesh Iyer').locator('td[data-label="Status"]'));
          await t.pause(0.5);
        })
      ]
    }
  ],
  recap: [
    'Requester raises, Manager approves, Accounts pays, Admin runs the setup',
    'Saw Roles & permissions, and left the built-in roles as they are',
    'Added Sunrise’s seven people with their roles',
    'Gave every requester a default approver',
    'Know how to switch off someone who leaves'
  ],
  outro: [
    'You met the roles, added Sunrise’s team, and chose who approves whom.',
    'Next, projects and expense heads, where every rupee is booked. See you there.'
  ],
  next: { n: 4, title: videos[3].title }
});
