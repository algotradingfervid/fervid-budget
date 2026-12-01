import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { companyAfter } from './state';
import { admin, notifications, recoverableCategoryAdded, series, videos } from './story';

/** Video 7 — the script with its reasons is scripts/07-recoverables-and-notifications.md. */

const money = (active?: number) =>
  listCard({
    eyebrow: 'Recoverables',
    heading: 'Money the company expects back',
    columns: 2,
    active,
    items: [
      { title: 'Employee advances', text: 'Site travel money, settled with bills or cash.' },
      { title: 'Deposits', text: 'With a landlord or a client, back when the contract ends.' },
      { title: 'Tender money', text: 'An EMD comes back when the tender is decided.' },
      { title: 'The category matters', text: 'It groups the register, and decides the extra details asked for.' }
    ]
  });

const REQUIRES_LABEL = { none: 'Nothing extra', project: 'Related project', counterparty: 'Counterparty company', both: 'Related project and counterparty company' };

const rcBlock = (t: Tut) => t.page.locator('fieldset', { has: t.page.locator('legend', { hasText: 'Recoverable categories' }) });
const rows = (t: Tut, label: string, n = 6) => t.page.locator(`table tbody tr:nth-child(-n+${n}) td[data-label="${label}"]`);
const sheet = (t: Tut) => t.page.locator('#ev-request_submitted');
const field = (t: Tut, id: string) => t.page.locator(`#${id}`);
const emailBlock = (t: Tut) => t.page.locator('fieldset', { has: t.page.locator('legend', { hasText: 'Email delivery' }) });

/** Glides to a field and fills it in one go. */
async function quick(t: Tut, id: string, value: string) {
  await t.moveTo(field(t, id));
  await field(t, id).fill(value);
  await t.pause(0.3);
}

defineTutorial({
  number: 7,
  slug: videos[6].slug,
  title: videos[6].title,
  summary:
    'What recoverables are and why their categories matter, adding Sunrise Infra’s own category, who is told about each event in the app and by email, and the email settings.',
  bullets: [
    'Understand recoverables, and why their categories matter',
    'Add Sunrise Infra’s own category',
    'Decide who is told what, and set up email'
  ],
  intro: [
    `Welcome back to ${series.title}.`,
    'In this video, you set up the kinds of money Sunrise Infra expects back, and decide who is told what, and how.'
  ],
  setup: (page) => companyAfter(page, 6),
  scenes: [
    {
      title: 'Money that comes back',
      before: (t) => t.overlay({ panel: money() }, 0, true),
      steps: [
        say('Most money the company pays out is spent for good. But some of it is expected back.'),
        act((t) => t.showPanel(money(0))),
        say('An advance to an employee for site travel comes back as bills, or as cash.'),
        act((t) => t.showPanel(money(1))),
        say('A security deposit, for example with a landlord, comes back when the contract ends.'),
        act((t) => t.showPanel(money(2))),
        say('An earnest money deposit for a tender, called an EMD, comes back when the tender is decided.'),
        act((t) => t.showPanel(money(3))),
        say(
          'DOSA calls this money a recoverable, and whoever raises one picks a category from your list.',
          'The category groups the register, and decides what extra details are asked for, such as the project.'
        )
      ]
    },
    {
      title: 'The categories you start with',
      steps: [
        say('Sign in, then open Configuration, under Admin in the menu.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), admin.email);
          await t.type(t.page.getByLabel('Password'), admin.password);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
          const link = t.page.locator('aside.sidebar a[href="/configuration"]');
          await t.scrollTo(link);
          await t.click(link);
          await expect(t.page.getByRole('heading', { name: 'Configuration', exact: true })).toBeVisible();
          await t.page.evaluate(() => document.querySelector('aside.sidebar')?.scrollTo({ top: 0 }));
          await t.scrollTo(rcBlock(t), 'start');
          await t.moveTo(rcBlock(t).locator('legend'));
          await t.ring(rcBlock(t).locator('table'), 4);
        }),
        say(
          'Recoverable categories sit near the bottom of Configuration, below Save configuration.',
          'Six come with the app, from Employee advance to Other.'
        ),
        act(async (t) => {
          const req = rcBlock(t).locator('td[data-label="Requires"]');
          await t.moveTo(req.nth(1));
          await t.ring(req, 3);
        }),
        say('Requires shows the extra details each one asks for, such as the project for an EMD.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Adding a category of your own',
      before: async (t) => {
        await field(t, 'nc-name').evaluate((el) => el.scrollIntoView({ block: 'center' }));
      },
      steps: [
        say(
          'Sunrise Infra pays landowners a deposit for land next to its sites, so it adds a category for that.',
          'The deposit belongs to a site, so in Must also capture, choose Related project. Then select Add category.'
        ),
        act(async (t) => {
          await t.type(field(t, 'nc-name'), recoverableCategoryAdded.name);
          await t.select(field(t, 'nc-req'), REQUIRES_LABEL[recoverableCategoryAdded.requires]);
          await t.click(t.page.getByRole('button', { name: 'Add category' }));
          const name = t.page.getByLabel(`Name for ${recoverableCategoryAdded.name}`);
          await expect(name).toHaveValue(recoverableCategoryAdded.name);
          await t.scrollTo(name);
          const row = t.page.locator('tr', { has: name });
          await t.moveTo(name);
          await t.ring(row, 4);
        }),
        say('Site rental deposit is now at the top of the list, and your team can choose it straight away.'),
        act(async (t) => {
          const row = t.page.locator('tr', { has: t.page.getByLabel(`Name for ${recoverableCategoryAdded.name}`) });
          await expect(row.locator('input[name="active"]')).toBeChecked();
          await t.moveTo(row.locator('label.checkline'));
          await t.ring(row.locator('td[data-label="Active"]'), 4);
        }),
        say(
          'To retire a category later, untick Active. Old requests keep it, and new ones can no longer choose it.',
          'Delete works only for a category that no request has used.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Notification rules: who is told what',
      before: async (t) => {
        await t.goto('/admin/notifications');
        await t.page.locator('table').first().evaluate((el) => el.scrollIntoView({ block: 'start' }));
      },
      steps: [
        say('On Notification rules, under Admin, each row is something that happens to a request: submitted, approved, paid, and so on.'),
        act(async (t) => {
          await t.moveTo(rows(t, 'In-app').first());
          await t.ring(rows(t, 'In-app'), 3);
        }),
        say('In-app notifications are always on. People see them under Notifications, the moment it happens.'),
        act(async (t) => {
          await t.moveTo(rows(t, 'Email').first());
          await t.ring(rows(t, 'Email'), 3);
        }),
        say('Email is your choice, event by event. In a new company, every email starts switched off.'),
        act(async (t) => {
          await t.moveTo(rows(t, 'Goes to').first());
          await t.ring(rows(t, 'Goes to'), 3);
        }),
        say('Goes to says who is told: for example the requester, the approver, or the accounts team.', 'Now select Edit on Request submitted.'),
        act(async (t) => {
          await t.unring();
          const row = t.page.locator('tr', { hasText: 'request_submitted' });
          await t.scrollTo(row);
          await t.click(row.getByRole('button', { name: 'Edit' }));
          await expect(sheet(t)).toBeVisible();
          await t.moveTo(sheet(t).locator('label.checkline').first());
          await t.ring(sheet(t).locator('label.checkline').first(), 4);
        }),
        say('Also send an email turns on email for this event.'),
        act(async (t) => {
          const who = sheet(t).locator('.field', { hasText: 'Who it goes to' });
          await t.moveTo(who.getByText('The approver'));
          await t.ring(who, 4);
        }),
        say('Who it goes to picks the people: here, the approver.'),
        act(async (t) => {
          const words = sheet(t).locator('#sub-request_submitted, #body-request_submitted');
          await t.moveTo(words.first());
          await t.ring(words, 4);
        }),
        say(
          'Below are the subject and the message. Words in double curly brackets are filled in from each request, such as its number.',
          'Leave email off until your email settings work, so select Cancel.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(sheet(t).getByRole('button', { name: 'Cancel' }));
          await expect(sheet(t)).toBeHidden();
        })
      ]
    },
    {
      title: 'Email settings',
      before: async (t) => {
        await t.page.evaluate(() => window.scrollTo(0, 0));
      },
      steps: [
        act(async (t) => {
          const off = emailBlock(t).locator('.banner.warn');
          await expect(off).toContainText('Email is off: no mail server is set up');
          await t.moveTo(off);
          await t.ring(off, 4);
        }),
        say(
          'Email needs a mail server. Until one is set up, this notice says Email is off, and people are told in the app only.',
          'Your IT team will give you the details: the SMTP host, the port, and the mailbox username.'
        ),
        act(async (t) => {
          await t.unring();
          await quick(t, 'smtp_host', notifications.smtpHost);
          await t.type(field(t, 'smtp_port'), String(notifications.smtpPort));
          await quick(t, 'smtp_username', notifications.smtpUsername);
        }),
        say(
          'From name and From address are what people see in their inbox.',
          'Base URL for links is the address of DOSA, so a link in an email opens the right request.'
        ),
        act(async (t) => {
          await quick(t, 'smtp_from_name', notifications.fromName);
          await quick(t, 'smtp_from_addr', notifications.fromAddress);
          await quick(t, 'base_url', notifications.baseUrl);
        }),
        say(
          'The Management copy list is copied on approvals, and on urgent requests once approved. Sunrise Infra adds its Managing Director, Rajesh Iyer.',
          'Then select Save email settings.'
        ),
        act((t) => quick(t, 'management_recipients', notifications.managementCopy)),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Save email settings' }));
          await expect(field(t, 'smtp_host')).toHaveValue(notifications.smtpHost);
          await expect(field(t, 'management_recipients')).toHaveValue(notifications.managementCopy);
          await expect(t.page.getByRole('alert')).toHaveCount(0);
          await expect(emailBlock(t).locator('.banner.warn')).toHaveCount(0);
          await t.moveTo(emailBlock(t).locator('legend'));
          await t.ring(field(t, 'smtp_host'), 4);
        }),
        say(
          'The notice has gone, because whoever installed DOSA has allowed this mail server.',
          'If yours still says Email is off after saving, the server is not allowed yet. That is normal. DOSA keeps everyone informed under Notifications until it is.'
        ),
        act(async (t) => {
          await t.unring();
          const note = t.page.getByText('The mail server password is set on the server');
          await t.moveTo(note);
          await t.ring(note, 6);
        }),
        say('The mailbox password is never typed here. Whoever installed DOSA keeps it safely on the server.'),
        act(async (t) => {
          const test = t.page.locator('#test_to, button:text-is("Send a test email")');
          await t.moveTo(t.page.locator('#test_to'));
          await t.ring(test, 4);
        }),
        say(
          'Send a test email proves the settings work. If it fails, ask whoever installed DOSA to check the mail server.',
          'Any email that cannot be sent is listed at the top of this page, ready to retry.',
          'Once a test email arrives, come back and switch on email for the events that matter most, such as Request submitted.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Learned what recoverables are, and why categories matter',
    'Added Site rental deposit, tied to a project',
    'Saw who is told about each event, in the app and by email',
    'Saved the email settings, ready for a test email'
  ],
  outro: [
    'In this video, you added a recoverable category, saw who is told about each event, and saved the email settings.',
    'Next is the go-live check: the first request, from start to finish. See you there.'
  ],
  next: { n: 8, title: videos[7].title }
});
