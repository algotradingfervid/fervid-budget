import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { admin, configuration as c, series, videos } from './story';
import { companyAfter } from './state';

/** Video 2 — the script with its reasons is scripts/02-company-rules.md. */

/** The financial-year segment the app puts in a request number today, e.g. "2026-27" (April start). */
function financialYear() {
  const d = new Date();
  const start = d.getMonth() < 3 ? d.getFullYear() - 1 : d.getFullYear();
  return `${start}-${String((start + 1) % 100).padStart(2, '0')}`;
}
const firstNumber = `${c.numberPrefix}, ${financialYear()}, ${'1'.padStart(c.numberWidth, '0')}`;

const block = (t: Tut, legend: string) => t.page.locator('fieldset', { has: t.page.locator('legend', { hasText: legend }) });
const check = (t: Tut, label: string) => t.page.locator('label.checkline', { hasText: label });

defineTutorial({
  number: 2,
  slug: videos[1].slug,
  title: videos[1].title,
  summary:
    'The Configuration screen in plain language: request numbering, attachments, urgency, approvals, payment modes and reminders, set for Sunrise Infra, saved, and seen in the audit log.',
  bullets: [
    'Set how request numbers look',
    'Decide what proof, urgency and approvals each request needs',
    'Choose payment modes and reminders, and see the change in the audit log'
  ],
  intro: [
    `Welcome back to ${series.title}.`,
    'In this video, you set the company rules for Sunrise Infra: request numbers, documents, urgency, approvals, payments, and reminders.',
    'These rules apply to everyone, so set them before anyone raises a request.'
  ],
  setup: (page) => companyAfter(page, 1),
  scenes: [
    {
      title: 'Opening the company rules',
      steps: [
        say('Sign in with your own password, as you did in the last video.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), admin.email);
          await t.type(t.page.getByLabel('Password'), admin.password);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
          const card = t.page.locator('.work-areas section.area', { hasText: 'Administration' });
          await t.ring(card, 6);
        }),
        say('On the Administration card, select Configuration.'),
        act(async (t) => {
          await t.click(t.page.locator('.work-areas a[href="/configuration"]'));
          await expect(t.page.getByRole('heading', { name: 'Configuration' })).toBeVisible();
        }),
        say(
          'This screen holds the rules every request follows, in six blocks, from Request numbering down to Reminders and ageing.',
          'One button, just below those six blocks, saves them all.'
        )
      ]
    },
    {
      title: 'Request numbering',
      steps: [
        act((t) => t.ring(block(t, 'Request numbering'))),
        say(
          'Every request gets a number, so people can talk about it and find it later.',
          'First, the Prefix: a few letters at the front. Sunrise uses SIP, short for Sunrise Infra Projects.'
        ),
        act((t) => t.type(t.page.getByLabel('Prefix'), c.numberPrefix)),
        say('Next, the Year segment. Sunrise’s books run from April to March, so choose Financial year.'),
        act((t) => t.select(t.page.getByLabel('Year segment'), 'Financial year')),
        say('Then the Number width: how many digits the running count has. Five is plenty, and the count starts again each financial year.'),
        act((t) => t.type(t.page.getByLabel('Number width'), String(c.numberWidth))),
        say(
          `So Sunrise’s first request this year will be numbered ${firstNumber}.`,
          'Set this now. A later change affects only new requests, and you would end up with two shapes of number.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Attachments and urgency',
      before: (t) => t.scrollTo(block(t, 'Attachments'), 'start'),
      steps: [
        act((t) => t.ring(check(t, 'Require a supporting document on every request'))),
        say(
          'Next, Attachments. A bill or quotation with each request makes approving and checking much easier.',
          'So tick Require a supporting document on every request.'
        ),
        act(async (t) => {
          await t.click(t.page.getByLabel('Require a supporting document on every request'));
          await expect(t.page.getByLabel('Require a supporting document on every request')).toBeChecked();
        }),
        say('This never blocks anyone. If a document is genuinely missing, the person gives a reason instead, and the approver sees it.'),
        act(async (t) => {
          await t.moveTo(t.page.getByLabel('Maximum file size (MiB)'));
          await t.ring(t.page.getByLabel('Maximum file size (MiB)'));
        }),
        say('Leave Maximum file size at 10. That is plenty for a clear scan of a bill.'),
        act(async (t) => {
          await t.moveTo(t.page.getByLabel('Marking a request urgent'));
          await t.ring(block(t, 'Urgency'));
        }),
        say(
          'Under Urgency, keep Requires a reason, so nobody marks a request urgent without saying why.',
          'Urgency changes who is told, and how soon. It never changes who may decide.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Approvals and payments',
      before: (t) => t.scrollTo(block(t, 'Approvals'), 'start'),
      steps: [
        act((t) => t.ring(check(t, 'Let the employee choose a different approver'))),
        say(
          'Now Approvals. Sunrise wants every request to go to the person’s own manager, not to anyone they pick.',
          'So untick Let the employee choose a different approver.'
        ),
        act(async (t) => {
          await t.click(t.page.getByLabel('Let the employee choose a different approver'));
          await expect(t.page.getByLabel('Let the employee choose a different approver')).not.toBeChecked();
        }),
        say('Now each request goes to that person’s default approver. You set those in the next video.'),
        act(async (t) => {
          await t.moveTo(check(t, 'Block self-approval'));
          await t.ring(check(t, 'Block self-approval'));
        }),
        say('Block self-approval is always on: nobody can ever approve their own request.'),
        act(async (t) => {
          await t.scrollTo(block(t, 'Payments'));
          await t.moveTo(t.page.getByLabel('Payment modes offered'));
          await t.ring(block(t, 'Payments'));
        }),
        say('Under Payments, list the ways Sunrise actually pays, in the order the payment form should offer them.'),
        act((t) => t.type(t.page.getByLabel('Payment modes offered'), c.paymentModes)),
        say('Sunrise pays by NEFT, RTGS, UPI, or cheque, and never in cash. A shorter list means fewer slips when accounts records a payment.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Reminders, then save',
      before: (t) => t.scrollTo(block(t, 'Reminders and ageing')),
      steps: [
        act((t) => t.ring(block(t, 'Reminders and ageing'))),
        say(
          'Last, Reminders and ageing. These stop a request from sitting forgotten in someone’s queue.',
          'Remind after is how long a request may wait with an approver before the first reminder. Sunrise uses 3 days.'
        ),
        act((t) => t.type(t.page.getByLabel('Remind after (days pending)'), String(c.reminderPendingDays))),
        say('Then repeat every: how often the reminder comes back while nothing happens. Sunrise uses every 2 days.'),
        act((t) => t.type(t.page.getByLabel('Then repeat every (days)'), String(c.reminderRepeatDays))),
        say('Reservation goes stale after: how long someone in accounts may hold a request without paying it. Sunrise allows 5 days.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Reservation goes stale after (days)'), String(c.reminderStaleDays));
          await t.unring();
          await t.moveTo(t.page.locator('.action-bar .ab-note'));
          await t.ring(t.page.locator('form[action="/configuration"] .action-bar'));
        }),
        say('Notice the line beside the button: Every change here is written to the audit log.', 'Select Save configuration.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Save configuration' }));
          await expect(t.page.getByLabel('Prefix')).toHaveValue(c.numberPrefix);
          await expect(t.page.getByLabel('Year segment')).toHaveValue(c.yearSegment);
          await expect(t.page.getByLabel('Number width')).toHaveValue(String(c.numberWidth));
          await expect(t.page.getByLabel('Payment modes offered')).toHaveValue(c.paymentModes);
          await expect(t.page.getByLabel('Let the employee choose a different approver')).not.toBeChecked();
          await expect(t.page.getByLabel('Require a supporting document on every request')).toBeChecked();
          await expect(t.page.getByLabel('Reservation goes stale after (days)')).toHaveValue(String(c.reminderStaleDays));
          await t.moveTo(t.page.getByLabel('Prefix'));
          await t.ring(block(t, 'Request numbering'));
        }),
        say('The page reloads with Sunrise’s rules in place.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Every change is on record',
      before: (t) => t.goto('/audit'),
      steps: [
        say('This is the Audit log, from the Admin group in the menu.'),
        act(async (t) => {
          const row = t.page.locator('tbody tr').first();
          await expect(row).toContainText('Settings saved');
          await expect(row).toContainText(admin.name);
          await t.moveTo(row.locator('td').first());
          await t.ring(row);
        }),
        say('The top row is the save you just made: when, who, and Settings saved.'),
        act(async (t) => {
          const changes = t.page.locator('tbody tr').first().locator('ul.audit-changes');
          await expect(changes.locator('li', { hasText: 'Year segment' })).toHaveText('Year segment: Calendar year → Financial year');
          await expect(changes.locator('li', { hasText: 'Let the employee choose a different approver' })).toHaveText(
            'Let the employee choose a different approver: Yes → No'
          );
          await t.moveTo(changes.locator('li', { hasText: 'Year segment' }));
          await t.ring(changes);
        }),
        say(
          'Below it, each change is listed by its name on the screen, with the old value, an arrow, and the new value.',
          'For example, Year segment went from Calendar year to Financial year.'
        ),
        act(async (t) => {
          const raw = t.page.locator('tbody tr').first().locator('details.audit-raw summary', { hasText: 'Technical details' });
          await t.moveTo(raw);
          await t.ring(raw);
        }),
        say(
          'Technical details holds the same change in full, if anyone ever needs the exact record.',
          'So if a rule ever changes, you can see who changed it, when, and what it was before.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Request numbers: SIP, financial year, five digits',
    'A document, or a reason, on every request; urgency needs a reason',
    'Requests go to each person’s default approver',
    'Paid by NEFT, RTGS, UPI or cheque; reminders after 3 days, then every 2',
    'Saw the change in the audit log'
  ],
  outro: [
    'In this video, you set Sunrise Infra’s request numbers, document and urgency rules, approvals, payment modes and reminders, and saw the change in the audit log.',
    'Next, we add the people, and decide who approves whom. See you there.'
  ],
  next: { n: 3, title: videos[2].title }
});
