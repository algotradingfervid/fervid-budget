import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { companyAfter } from './state';
import { admin, recoverableCategoryAdded, series, videos } from './story';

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

defineTutorial({
  number: 7,
  slug: videos[6].slug,
  title: videos[6].title,
  summary:
    'What recoverables are and why their categories matter, adding Sunrise Infra’s own category, who is told about each event, and why email can stay off while everyone is told in the app.',
  bullets: [
    'Understand recoverables, and why their categories matter',
    'Add Sunrise Infra’s own category',
    'See who is told what, with email off for now'
  ],
  intro: [
    `Welcome back to ${series.title}.`,
    'In this video, you set up the kinds of money Sunrise Infra expects back, and see who is told what, and how.'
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
        say(
          'On Notification rules, under Admin, each row is something that happens to a request: submitted, approved, paid, and so on.',
          'There are 46 in all.'
        ),
        act(async (t) => {
          await expect(t.page.locator('table tbody tr')).toHaveCount(46);
          await t.moveTo(rows(t, 'In-app').first());
          await t.ring(rows(t, 'In-app'), 3);
        }),
        say('In-app is On for every one. People see these under Notifications, in the menu, the moment it happens.'),
        act(async (t) => {
          await t.moveTo(rows(t, 'Email').first());
          await t.ring(rows(t, 'Email'), 3);
        }),
        say('Email is Off for every one, and it can stay off until your company decides to use email.'),
        act(async (t) => {
          const cell = t.page.locator('tr', { hasText: 'request_cancellation_requested' }).locator('td[data-label="Goes to"]');
          await expect(cell).toHaveText('Approver + the accountant holding it (all of Accounts if nobody holds it)');
          await t.scrollTo(cell);
          await t.moveTo(cell);
          await t.ring(cell, 4);
        }),
        say(
          'Goes to says who is told.',
          'A cancellation request, for example, goes to the approver and the accountant holding it, or to all of Accounts if nobody holds it.',
          'Now select Edit on Request submitted.'
        ),
        act(async (t) => {
          await t.unring();
          const row = t.page.locator('tr', { hasText: 'request_submitted' });
          await t.scrollTo(row);
          await t.click(row.getByRole('button', { name: 'Edit' }));
          await expect(sheet(t)).toBeVisible();
          const locked = sheet(t).locator('label.checkline', { hasText: 'The approver' });
          await expect(locked.locator('input')).toBeChecked();
          await expect(locked.locator('input')).toBeDisabled();
          await t.moveTo(locked);
          await t.ring(sheet(t).locator('.field', { hasText: 'Who it goes to' }), 4);
        }),
        say(
          'In Who it goes to, The approver is ticked and greyed out, because they must act on it.',
          'The person who must act next is always told in the app, and that cannot be switched off.'
        ),
        act(async (t) => {
          const who = sheet(t).locator('.field', { hasText: 'Who it goes to' });
          await t.moveTo(who.getByText('The Accounts group'));
        }),
        say('You can tick the requester or the Accounts group too, if they should also know.', 'Nothing needs changing today, so select Cancel.'),
        act(async (t) => {
          await t.unring();
          await t.click(sheet(t).getByRole('button', { name: 'Cancel' }));
          await expect(sheet(t)).toBeHidden();
        })
      ]
    },
    {
      title: 'Email is off for now',
      before: async (t) => {
        await t.page.evaluate(() => window.scrollTo(0, 0));
      },
      steps: [
        act(async (t) => {
          const off = emailBlock(t).locator('.banner.warn');
          await expect(off).toContainText('Email is off: no mail server is set up, so notifications are shown in the app only.');
          await t.moveTo(off);
          await t.ring(off, 4);
        }),
        say(
          'At the top, Email delivery says Email is off. No mail server is set up, so everyone is told in the app only.',
          'That is fine. Sunrise Infra runs DOSA alongside its usual email approvals for now, so it leaves email off.'
        ),
        act(async (t) => {
          await expect(emailBlock(t).locator('#smtp_host')).toHaveValue('');
          await expect(emailBlock(t).locator('#smtp_port')).toHaveValue('');
          await t.moveTo(emailBlock(t).locator('legend'));
          await t.ring(emailBlock(t).locator('.form-grid').first(), 4);
        }),
        say('These settings stay empty for now.'),
        act(async (t) => {
          const note = emailBlock(t).locator('p.hint', { hasText: 'whoever installed DOSA' });
          await expect(note).not.toContainText('FERVID');
          await t.scrollTo(note);
          await t.moveTo(note);
          await t.ring(note, 4);
        }),
        say(
          'As this note says, the mail server password is set on the server by whoever installed DOSA.',
          'When the company is ready, they set up the mail server, and email is turned on here, event by event.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'In-app notices still work',
      steps: [
        say('Now open Notifications, in the menu.'),
        act(async (t) => {
          const link = t.page.locator('aside.sidebar a[href="/notifications"]');
          await t.scrollTo(link);
          await t.click(link);
          await expect(t.page.getByRole('heading', { name: 'Notifications', exact: true })).toBeVisible();
          const tabs = t.page.locator('.segmented');
          await t.moveTo(tabs);
          await t.ring(tabs, 4);
        }),
        say('This is where each person’s notices arrive, with tabs for Unread, Mentions and Reminders.'),
        act(async (t) => {
          const empty = t.page.locator('.notif', { hasText: 'Nothing here yet' });
          await t.moveTo(empty);
          await t.ring(empty, 4);
        }),
        say(
          'It is empty for now, because no request has been raised yet.',
          'Each notice says what happened, and ends with Open request, which takes you straight to it.',
          'In the next video, Vikram raises the first request, and Anita is told here, with email still off.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Learned what recoverables are, and why categories matter',
    'Added Site rental deposit, tied to a project',
    'Saw who is told about each event; the person who must act always is',
    'Left email off: everyone is told in the app'
  ],
  outro: [
    'In this video, you added a recoverable category, saw who is told about each event, and saw that DOSA tells everyone in the app while email is off.',
    'Next is the go-live check: the first request, from start to finish. See you there.'
  ],
  next: { n: 8, title: videos[7].title }
});
