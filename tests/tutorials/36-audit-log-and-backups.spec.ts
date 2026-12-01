import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { admin, firstRequest, person, vendors } from './story';
import { budgetChange36, companyFor36 } from './state-36';
import { signIn } from './state';

/** Video 36 — the script with its reasons is scripts/36-audit-log-and-backups.md. */

const meera = person('meera');
const sahyadri = vendors[1];

const questions = (active?: number) =>
  listCard({
    eyebrow: 'For administrators',
    heading: 'Two questions only you can answer',
    active,
    items: [
      { title: 'Who changed this, and when?', text: 'The audit log: every change, by whom, and at what time.' },
      { title: 'Can we get our records back?', text: 'Backups: a full copy every night, and one whenever you ask.' }
    ]
  });

const whoSees = (active?: number) =>
  listCard({
    eyebrow: 'Who sees what',
    heading: 'Who can open the history',
    active,
    items: [
      { title: 'Administrators', text: 'Out of the box, only the Admin role opens the Audit log and Backups.' },
      { title: 'A role you choose', text: 'Give it Audit · view on Roles. It sees requests and payments only if it may open them.' },
      { title: 'Everyone on a request', text: 'A request’s own history is open to everyone who can see the request.' }
    ]
  });

/**
 * The Backups screen prints the server's folders and its setting names, which
 * Sunrise's administrator would never see on the recording machine, so every
 * code and command box on it is blurred on each load (as in video 8). Backup
 * rows and audit lines show only the folder name, so they stay sharp.
 */
function blurServerDetails() {
  const blur = () => {
    if (location.pathname === '/backups') {
      document.querySelectorAll('main code, main pre').forEach((el) => ((el as HTMLElement).style.filter = 'blur(5px)'));
    }
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', blur);
  else blur();
}

async function ripple(t: Tut) {
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
}

const sideLink = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const auditRows = (t: Tut) => t.page.locator('main table tbody tr');

async function filterAudit(t: Tut, entity: string, action: string) {
  await t.select(t.page.locator('select[name="entity"]'), entity);
  await t.select(t.page.locator('select[name="action"]'), action);
  await t.click(t.page.getByRole('button', { name: 'Filter' }));
}

defineTutorial({
  number: 36,
  series: 'using',
  slug: '36-audit-log-and-backups',
  title: 'Audit log and backups',
  summary:
    'For administrators: answer "who changed this, and when?" with the audit log and its filters, read a record’s own history, see who can open what, then check the nightly backups, take one by hand, and learn how a restore is done with whoever runs the server.',
  bullets: [
    'Find who changed something, and when',
    'Read a vendor’s and a request’s own history',
    'Check backups, and know how a restore works'
  ],
  intro: [
    'Welcome to the last video in this series. It is for administrators.',
    'You will use the audit log to find who changed something, and when, and then look after your backups.'
  ],
  setup: (page) => companyFor36(page),
  scenes: [
    {
      title: 'Two questions only you can answer',
      before: async (t) => {
        await t.page.context().addInitScript(blurServerDetails);
        await t.overlay({ panel: questions() }, 0, true);
      },
      steps: [
        act((t) => t.showPanel(questions(0))),
        say(`First: who changed this, and when? For example, ${meera.name} in accounts sees that ${sahyadri.shortName}’s bank account is different.`),
        act((t) => t.showPanel(questions(1))),
        say('Second: if something goes wrong, can we get our records back?'),
        say(`Both are answered in the Admin part of the menu, so here we are signed in as ${admin.name}, the administrator.`)
      ]
    },
    {
      title: 'The audit log',
      before: async (t) => {
        await t.overlay({ panel: null }, 0, true);
        await signIn(t.page, admin.email, admin.password);
        await t.goto('/');
      },
      steps: [
        say('Scroll down the menu to Admin, and select Audit log.'),
        act(async (t) => {
          await t.scrollTo(sideLink(t, '/audit'));
          await t.click(sideLink(t, '/audit'));
          await expect(t.page.getByRole('heading', { name: 'Audit Log' })).toBeVisible();
          await t.moveTo(t.page.locator('main table thead th').first());
          await t.ring(t.page.locator('main table thead'), 3);
        }),
        say(
          'Every change in DOSA is written here, newest first: when, who, what, and a short summary.',
          'Nobody can change or delete it. That is what makes it trustworthy.'
        ),
        act(async (t) => {
          const login = auditRows(t).filter({ hasText: 'Logged in' }).first();
          await t.moveTo(login.locator('td').nth(4));
          await t.ring(login);
        }),
        say('Even sign-ins are recorded, with the address they came from. The filters at the top find things.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Find a change with the filters',
      steps: [
        say(`Back to ${meera.name}’s question. Choose Vendor under Entity, and Updated under Action. Then select Filter.`),
        act(async (t) => {
          await filterAudit(t, 'Vendor', 'Updated');
          const row = auditRows(t).filter({ hasText: `Updated vendor ${sahyadri.name}` });
          await expect(auditRows(t)).toHaveCount(1);
          await t.moveTo(row.locator('td').nth(1));
          await t.ring(row, 3);
        }),
        say(`One row. ${admin.name} changed ${sahyadri.name}, on this date, at this time.`),
        act(async (t) => {
          await t.unring();
          const line = auditRows(t).first().locator('ul.audit-changes li', { hasText: 'Where the vendor is paid changed' });
          await expect(line).toBeVisible();
          await t.moveTo(line);
          await t.ring(line, 3);
        }),
        say(
          'Under it, in plain words: where the vendor is paid changed, the account number, IFSC and bank name.',
          'The numbers themselves are never copied into the log.'
        ),
        act(async (t) => {
          await t.unring();
          const raw = auditRows(t).first().locator('details.audit-raw summary', { hasText: 'Technical details' });
          await t.moveTo(raw);
          await t.ring(raw, 3);
        }),
        say('Technical details, folded away below, is for whoever supports DOSA.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('form.toolbar'));
          await filterAudit(t, 'Budget', 'Updated');
          const row = auditRows(t).filter({ hasText: `${budgetChange36.project} / ${budgetChange36.head}` });
          await expect(auditRows(t)).toHaveCount(1);
          await expect(row).toContainText('₹6,00,000.00 → ₹7,50,000.00');
          await t.moveTo(row.locator('td').last(), { dx: 60 });
          await t.ring(row, 3);
        }),
        say(
          'The same works for money. Choose Budget, and filter again.',
          `Here, ${admin.name.split(' ')[0]} raised ${budgetChange36.head} on Pune Metro from ₹6,00,000 to ₹7,50,000 this month.`
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('link', { name: 'Reset' }));
          await t.type(t.page.locator('input[name="actor"]'), meera.name.split(' ')[0]);
          await t.click(t.page.getByRole('button', { name: 'Filter' }));
          await expect(auditRows(t).filter({ hasNotText: meera.name })).toHaveCount(0);
          await expect(auditRows(t)).toHaveCount(4);
          await t.ring(auditRows(t).locator('td[data-label="Action"]'), 3);
        }),
        say(
          `To see everything one person did, type their name under Actor. ${meera.name} signed in, reserved the request, recorded the payment, and settled it.`
        ),
        act(async (t) => {
          await t.unring();
          const paid = auditRows(t).filter({ hasText: 'Recorded payment' }).locator('ul.audit-changes');
          await expect(paid).toContainText('Payment mode: NEFT');
          await t.moveTo(paid);
          await t.ring(paid, 3);
        }),
        say(
          'The payment lines use the names on the payment screen: amount, payment mode, reference number.',
          'From and To narrow it to a range of days.'
        ),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('form.toolbar'));
        })
      ]
    },
    {
      title: 'A record’s own history',
      before: async (t) => {
        await t.goto(`/vendors?q=${encodeURIComponent(sahyadri.shortName)}`);
        await t.page.locator('main td a[href^="/vendors/"]', { hasText: sahyadri.shortName }).first().click();
        await t.page.waitForLoadState('domcontentloaded');
      },
      steps: [
        say(`A record also keeps its own history. On ${sahyadri.shortName}’s vendor record, select the History tab.`),
        act(async (t) => {
          await t.click(t.page.locator('nav.segmented a', { hasText: 'History' }));
          const row = auditRows(t).filter({ hasText: `Updated vendor ${sahyadri.name}` });
          await t.click(row.locator('details summary', { hasText: 'Details' }));
          const line = row.getByText('Where the vendor is paid changed');
          await expect(line).toBeVisible();
          await t.ring(row, 3);
        }),
        say('Every change to this vendor, by whom, and when, in plain words.'),
        act((t) => t.unring()),
        say('For a request, select All requests, then the Closed tab, because this one is paid. Open it.'),
        act(async (t) => {
          await t.click(sideLink(t, '/requests'));
          await t.click(t.page.locator('main .segmented a', { hasText: 'Closed' }));
          const card = t.page.locator('a.req-card', { hasText: firstRequest.shortTitle });
          await t.click(card);
          const thread = t.page.locator('ol.thread');
          await expect(thread).toContainText('settled the request');
          await t.scrollTo(t.page.getByRole('heading', { name: 'History and conversation' }), 'start');
          await t.ring(thread, 4);
        }),
        say(
          `At the foot, under History and conversation: ${person(firstRequest.raisedBy).name} submitted it, ${person(firstRequest.approvedBy).name} approved it, and ${meera.name} reserved and settled it.`
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Who can see what',
      before: (t) => t.overlay({ panel: whoSees() }, 0, true),
      steps: [
        act((t) => t.showPanel(whoSees(0))),
        say('Out of the box, only administrators can open the Audit log and Backups.'),
        act((t) => t.showPanel(whoSees(1))),
        say('An auditor’s role can be given Audit view, on Roles. It sees requests and payments only if it could open them.'),
        act((t) => t.showPanel(whoSees(2))),
        say('And a request’s own history is open to everyone who can see that request.')
      ]
    },
    {
      title: 'Backups',
      before: async (t) => {
        await t.overlay({ panel: null }, 0, true);
        await t.goto('/backups');
      },
      steps: [
        act(async (t) => {
          const row = t.page.locator('main tbody tr').first();
          await expect(t.page.locator('main tbody tr')).toHaveCount(1);
          await t.moveTo(row.locator('td').first());
          await t.ring(row, 3);
        }),
        say(
          'Backups, under Admin. A backup is a full copy of everything in DOSA, with the attached documents.',
          'DOSA takes one by itself every night: this one, at two in the morning. It keeps thirty days of them, and one a month for a year.'
        ),
        act(async (t) => {
          await t.unring();
          await t.moveTo(t.page.getByRole('button', { name: 'Create Backup' }));
          await t.ring(t.page.getByRole('button', { name: 'Create Backup' }));
        }),
        say('Before a big change, take one yourself: select Create Backup.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Create Backup' }));
          await expect(t.page.locator('main tbody tr')).toHaveCount(2);
          const row = t.page.locator('main tbody tr').first();
          await t.moveTo(row.locator('td').first());
          await t.ring(row, 3);
        }),
        say('The new one is at the top, with today’s date and time.'),
        act(async (t) => {
          const ready = t.page.locator('main tbody td[data-label="Readiness"]').first();
          await expect(ready).toHaveText('Files present · not restore-tested');
          await t.moveTo(ready);
          await t.ring(ready, 4);
        }),
        say(
          'Readiness says the files are present, but not restore-tested. A copy only counts once someone has tried it.'
        ),
        act(async (t) => {
          await t.unring();
          const where = t.page.locator('main p', { hasText: /Stored on the application server|To get a copy, ask the operator/ });
          await expect(where).toHaveCount(2);
          await t.moveTo(where.last());
          await t.ring(where, 4);
        }),
        say(
          'Backups stay on the computer that runs DOSA, with the operator named here. There is no download: to get a copy, ask them.',
          'Ask them to copy one somewhere safe every week.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'How a restore works',
      steps: [
        say('Bringing a backup back is called a restore. It replaces everything, so it is not a button in DOSA.'),
        act(async (t) => {
          const summary = t.page.locator('main tbody tr').first().locator('summary', { hasText: 'Operator restore command' });
          await t.click(summary);
          const box = t.page.locator('main tbody tr').first().locator('details[open]');
          await expect(box.locator('pre')).toBeVisible();
          await t.ring(box, 4);
        }),
        say(
          'Each backup has an Operator restore command, for the person who runs the server, with DOSA stopped.'
        ),
        act(async (t) => {
          await t.unring();
          const steps = t.page.locator('#recovery-instructions');
          await t.scrollTo(steps, 'start');
          await t.ring(steps.locator('ol li').nth(0), 3);
        }),
        say('Agree these steps with them. First, choose the backup. Anything done after it was taken is lost.'),
        act(async (t) => {
          const li = t.page.locator('#recovery-instructions ol li');
          await t.ring(li.nth(2).or(li.nth(3)).or(li.nth(4)), 3);
        }),
        say('They test it on a separate copy first. Then they stop DOSA, keep a copy of today’s records, and restore.'),
        act(async (t) => {
          const last = t.page.locator('#recovery-instructions ol li').nth(5);
          await t.moveTo(last);
          await ripple(t);
          await t.ring(last, 3);
        }),
        say('Last, you sign in and check the totals, requests and documents yourself.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Found who changed a vendor’s bank details, and a budget, with the filters',
    'Saw everything one person did, with Actor',
    'Read a vendor’s and a request’s own history',
    'Checked the nightly backup, took one by hand, and learned how a restore works'
  ],
  outro: [
    'You can now answer who changed what, and when, and you know your records are safe, and how to get them back.',
    'That completes the series on using DOSA day to day. Thank you for watching.'
  ]
});
