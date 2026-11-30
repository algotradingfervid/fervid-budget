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
      { tag: '+', title: 'Accounts Manager oversees accounts', text: 'A ready-made extra role for whoever leads the accounts team.' }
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
    'In this video, you meet the built-in roles, add Sunrise’s team, choose who approves whom, and see what to do when someone leaves.'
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
        say('There is also a ready-made fifth role, Accounts Manager, for whoever oversees the accounts team.'),
        act((t) => t.showPanel(rolesCard())),
        say('One person can hold several roles. A project manager, for example, raises requests and also approves their team’s.')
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
          'This is the Roles & permissions screen, from the Administration card on your home screen.',
          'Each tab is one role. Accounts Manager is marked custom: it is a starting point you may change.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('table.perm-table thead th', { hasText: 'Approve' }));
          await t.ring(t.page.locator('table.perm-table thead'));
        }),
        say('The grid shows what the role may do on each part of the app: view, create, edit, approve, and so on.'),
        act(async (t) => {
          await t.moveTo(t.page.locator('table.perm-table thead th', { hasText: 'Records it can see' }));
          await t.ring(t.page.locator('table.perm-table thead th:has-text("Records it can see"), table.perm-table .perm-scope'), 3);
        }),
        say('Records it can see decides whose requests and payments they see: their own, the ones sent to them, or all of them.'),
        act(async (t) => {
          await t.moveTo(t.page.getByRole('button', { name: 'Copy this role' }));
          await t.ring(t.page.getByRole('button', { name: 'Copy this role' }));
        }),
        say(
          'The built-in roles suit most companies, so Sunrise changes nothing here.',
          'If you ever need a different mix, select Copy this role, and change the copy.'
        ),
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
          'Start with the approvers. First, Rajesh Iyer, the Managing Director. Select Add user.'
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
        say('Leave Active ticked, and select Add User.'),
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
          await t.type(t.page.locator('#user-new').getByLabel('Password'), teamPassword);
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
          'Here is the whole team.',
          'Farhan Qureshi runs Nashik Highway. Vikram Singh is a site engineer, and Kavya Reddy runs the office.',
          'Meera Nair works in accounts, and Suresh Menon, the finance controller, is the Accounts Manager.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('thead th', { hasText: 'Default approver' }));
          await t.ring(t.page.locator('thead th:has-text("Default approver"), td[data-label="Default approver"]'), 3);
        }),
        say(
          'The Default approver column is empty. Because Sunrise switched off choosing an approver, nobody can send a request until theirs is set.',
          'Select Edit on Anita’s row.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(userRow(t, 'Anita Desai').getByRole('button', { name: 'Edit' }));
          await expect(openSheet(t).filter({ hasText: 'Anita Desai' })).toBeVisible();
        }),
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
        say('And Kavya’s go to Rajesh.'),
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
        say('Last, what to do when someone leaves the company. Open their Edit panel.'),
        act(async (t) => {
          await t.click(userRow(t, 'Kavya Reddy').getByRole('button', { name: 'Edit' }));
          const sheet = openSheet(t).filter({ hasText: 'Kavya Reddy' });
          await expect(sheet).toBeVisible();
          const active = sheet.locator('label.checkline', { hasText: /^\s*Active\s*$/ });
          await t.moveTo(active);
          await t.ring(active);
        }),
        say(
          'You never delete a person. You untick Active, and select Save user.',
          'They can no longer sign in, but every request they raised, approved or paid keeps their name.',
          'If requests are waiting for their decision, or people have them as their default approver, the app lists them first, before anything is saved.',
          'Then pass those requests to someone else, and give those people a new default approver.'
        ),
        act(async (t) => {
          const cancel = openSheet(t).getByRole('link', { name: 'Cancel' });
          await t.moveTo(cancel);
          await t.ring(cancel);
        }),
        say('Nobody is leaving Sunrise today, so select Cancel.'),
        act(async (t) => {
          await t.click(openSheet(t).getByRole('link', { name: 'Cancel' }));
          await expect(userRow(t, 'Kavya Reddy')).toContainText('Active');
          await t.moveTo(userRow(t, 'Kavya Reddy').locator('td[data-label="Status"]'));
          await t.pause(1.0);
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
    'In this video, you met the roles, added Sunrise’s team of seven, and chose who approves whom.',
    'Next, we set up projects and expense heads, where every rupee is booked. See you there.'
  ],
  next: { n: 4, title: videos[3].title }
});
