import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { admin, firstRequest, person, teamPassword, videos } from './story';
import { companyAfter, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/** Video 8 — the script with its reasons is scripts/08-go-live-check.md. */

const vikram = person(firstRequest.raisedBy);
const anita = person(firstRequest.approvedBy);
const meera = person(firstRequest.paidBy);
const headLabel = `${firstRequest.project} / ${firstRequest.head}`;

/** The invoice date: a few days before recording day, in local time (never in the future). */
function invoiceDate() {
  const d = new Date();
  d.setDate(d.getDate() - firstRequest.invoiceDaysAgo);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

const checklist = () =>
  listCard({
    eyebrow: 'Before you go live',
    heading: 'Your go-live checklist',
    columns: 2,
    items: [
      { tag: '✓', title: 'Company rules', text: 'Request numbers, documents, urgency, reminders.' },
      { tag: '✓', title: 'People and approvers', text: 'Everyone added, each with a role and an approver.' },
      { tag: '✓', title: 'Projects and expense heads', text: 'Where every rupee is booked.' },
      { tag: '✓', title: 'Budgets', text: 'Set for this month and the next.' },
      { tag: '✓', title: 'Vendors', text: 'Added, with their bank details checked.' },
      { tag: '✓', title: 'Recoverables and notifications', text: 'Deposits tracked; email off for now, notices in the app.' },
      { tag: '✓', title: 'One request, end to end', text: 'Raised, approved, paid, and in the variance grid.' },
      { tag: '✓', title: 'Backups', text: 'Taken every night, with a copy kept elsewhere.' }
    ]
  });

/**
 * The Backups screen prints the server's folders. On the recording machine
 * those are a personal home folder, which Sunrise's administrator would never
 * see, so they are blurred on every load of the page.
 */
function blurServerPaths() {
  const blur = () =>
    document.querySelectorAll('code').forEach((el) => {
      const text = el.textContent ?? '';
      // Also the file and setting names in the restore steps, which still carry the app's old name.
      if (text.includes('/output/tutorials/') || /fervid/i.test(text)) (el as HTMLElement).style.filter = 'blur(5px)';
    });
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', blur);
  else blur();
}


async function ripple(t: Tut) {
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
}

defineTutorial({
  number: 8,
  slug: videos[7].slug,
  title: videos[7].title,
  summary:
    'The first request runs through the whole setup: a site engineer raises it with the invoice, his manager approves it, accounts pays it, and the administrator sees it in the variance grid, the audit log and the backups. Ends with a go-live checklist.',
  bullets: [
    'Run one real request from start to finish',
    'See the spend land against the budget',
    'Check the audit log and the backups, and go live'
  ],
  intro: [
    'Welcome to the last video in the series: the go-live check.',
    'Before everyone starts, run one real request from start to finish.',
    `${vikram.name} raises it, ${anita.name} approves it, ${meera.name} in accounts pays it, and ${admin.name} checks that it all adds up.`
  ],
  setup: (page) => companyAfter(page, 7),
  scenes: [
    {
      title: `Now signed in as ${vikram.name}, site engineer`,
      before: async (t) => {
        await signIn(t.page, vikram.email, teamPassword);
        await t.goto('/');
      },
      steps: [
        act(async (t) => {
          const newRequest = t.page.locator('.pb-actions a[href="/requests/new"]');
          await t.moveTo(newRequest);
          await t.ring(newRequest);
        }),
        say('On his home screen, he selects + New request.'),
        act(async (t) => {
          await t.click(t.page.locator('.pb-actions a[href="/requests/new"]'));
          await expect(t.page.getByText('What are you asking to be paid?')).toBeVisible();
          await t.ring(t.page.locator('a[href*="type=vendor_invoice"]'));
        }),
        say('He has an invoice from Deccan Cement, so he picks Vendor invoice payment.'),
        act(async (t) => {
          await t.click(t.page.locator('a[href*="type=vendor_invoice"]'));
          await expect(t.page.locator('#short-title')).toBeVisible();
          await t.ring(t.page.locator('#short-title'));
        }),
        say('First, a short title, which his approver sees in her list.'),
        act(async (t) => {
          await t.type(t.page.locator('#short-title'), firstRequest.shortTitle);
          await t.unring();
        }),
        say(`Then where it is charged: ${firstRequest.project}, ${firstRequest.head}, and the amount.`),
        act(async (t) => {
          await t.select(t.page.locator('#project'), firstRequest.project);
          // Choosing a project narrows the heads to that project's own (a server swap).
          await expect(t.page.locator('#head option').filter({ hasNotText: `${firstRequest.project} /` })).toHaveCount(1);
          await t.select(t.page.locator('#head'), headLabel);
          await t.type(t.page.locator('#amount'), String(firstRequest.amount));
          await expect(t.page.getByText('One lakh eighty five thousand rupees only')).toBeVisible();
          await t.ring(t.page.getByText('One lakh eighty five thousand rupees only'));
        }),
        say('The form spells it out in words, so a missing zero is easy to spot.'),
        say('Now the vendor, the invoice number, and its date.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('#vendor'));
          await t.type(t.page.locator('#vendor'), 'Deccan');
          await t.click(t.page.locator('#vendor-options .co', { hasText: firstRequest.vendor }).first());
          await expect(t.page.locator('#vendor-id')).not.toHaveValue('');
          await t.type(t.page.locator('#invoice-no'), firstRequest.invoiceNo);
          await t.click(t.page.locator('#invoice-date'));
          await t.page.locator('#invoice-date').fill(invoiceDate());
          await t.pause(0.5);
        }),
        say('The purpose explains the spend to someone who was not on site.'),
        act(async (t) => {
          await t.scrollTo(t.page.locator('#purpose'));
          await t.type(t.page.locator('#purpose'), firstRequest.purpose);
        }),
        say('The company rules ask for a document, so he attaches the invoice.'),
        act(async (t) => {
          await t.scrollTo(t.page.locator('#attachment'));
          await t.moveTo(t.page.locator('#attachment'), { dx: 50 });
          await ripple(t);
          await t.page.locator('#attachment').setInputFiles(pdfUpload(firstRequest.attachmentName));
          expect(await t.page.locator('#attachment').evaluate((el) => (el as HTMLInputElement).files?.length)).toBe(1);
          await t.pause(0.8);
          await t.scrollTo(t.page.locator('#approver'));
          await t.moveTo(t.page.locator('#approver'));
          await t.ring(t.page.locator('#approver'));
        }),
        say(`The approver is already set: ${anita.name}.`),
        act(async (t) => {
          await t.unring();
          await t.moveTo(t.page.getByRole('button', { name: 'Submit request' }));
        }),
        say('He selects Submit request.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Submit request' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+\/submitted$/);
          await expect(t.page.getByText(`Submitted. ${anita.name} has been notified.`)).toBeVisible();
          await t.moveTo(t.page.locator('.req-head .rh-no'));
          await t.ring(t.page.locator('.req-head'));
        }),
        say('It gets its number at once, in the shape you set in the company rules.'),
        act((t) => t.unring())
      ]
    },
    {
      title: `Now signed in as ${anita.name}, the approver`,
      before: async (t) => {
        await signIn(t.page, anita.email, teamPassword);
        await t.goto('/');
      },
      steps: [
        act(async (t) => {
          const card = t.page.locator('section.area', { hasText: 'Awaiting your approval' });
          await t.moveTo(card.locator('.a-list a').first());
          await t.ring(card);
        }),
        say('Anita’s home screen shows the new request, marked Waiting on you.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a[href="/approvals"]'));
          await expect(t.page.locator('a.req-card')).toHaveCount(1);
          await t.ring(t.page.locator('p.hint', { hasText: 'There is no bulk' }), 4);
        }),
        say('There is no approving in bulk: she opens each request.'),
        act(async (t) => {
          await t.click(t.page.locator('a.req-card').first());
          await expect(t.page.getByRole('button', { name: /^Approve ₹/ })).toBeVisible();
        }),
        say('She reads the details, and checks the attached invoice.'),
        act(async (t) => {
          await t.scrollTo(t.page.locator('.file-row').first());
          await t.moveTo(t.page.locator('.file-row').first());
          await t.ring(t.page.locator('.file-row').first());
          await t.pause(0.6);
          await t.unring();
          await t.moveTo(t.page.getByRole('button', { name: /^Approve ₹/ }));
        }),
        say('All in order, so she selects Approve.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: /^Approve ₹/ }));
          const sheet = t.page.locator('#approve-sheet');
          await expect(sheet).toBeVisible();
          await t.pause(0.4);
          await t.ring(sheet.getByLabel('Amount approved'));
        }),
        say('She could approve less, but never more. Here, she approves it in full.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('#approve-sheet').getByRole('button', { name: 'Approve request' }));
          await expect(t.page).toHaveURL(/\/approvals$/);
          await expect(t.page.locator('a.req-card')).toHaveCount(0);
        }),
        say('It now goes to accounts.')
      ]
    },
    {
      title: `Now signed in as ${meera.name}, accounts`,
      before: async (t) => {
        await signIn(t.page, meera.email, teamPassword);
        await t.goto('/accounts-queue');
      },
      steps: [
        act(async (t) => {
          const row = t.page.locator('tbody tr', { hasText: firstRequest.vendor });
          await t.moveTo(row.locator('td').first());
          await t.ring(row);
        }),
        say('Meera’s Accounts queue shows the request under Approved, unclaimed.'),
        act(async (t) => {
          await t.unring();
          await t.moveTo(t.page.getByRole('button', { name: 'Take for processing' }));
        }),
        say('She selects Take for processing, so nobody else can pay the same bill.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Take for processing' }));
          await expect(t.page.getByText('Reserved by you')).toBeVisible();
          await t.ring(t.page.locator('.card', { hasText: 'What was approved' }));
        }),
        say('The form shows what was approved, and fills in the amount to pay.'),
        act(async (t) => {
          await t.scrollTo(t.page.getByLabel('Amount actually paid'));
          await expect(t.page.getByLabel('Amount actually paid')).toHaveValue('1,85,000.00');
          await t.moveTo(t.page.getByLabel('Amount actually paid'));
          await t.ring(t.page.getByLabel('Amount actually paid'));
          await t.pause(1.0);
          await t.unring();
        }),
        say('She picks NEFT, and types the bank’s transaction reference.'),
        act(async (t) => {
          await t.select(t.page.getByLabel('Payment mode'), firstRequest.paymentMode);
          await t.type(t.page.getByLabel('Transaction / UTR reference'), firstRequest.utrReference);
          await t.moveTo(t.page.getByRole('button', { name: /Payment settled/ }));
        }),
        say('Then she selects Payment settled.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: /Payment settled/ }));
          const sheet = t.page.locator('.overlay .sheet');
          await expect(sheet).toBeVisible();
          await expect(sheet.locator('input[name="settlement"][value="settled"]')).toBeChecked();
          await t.pause(0.4);
          const payingTo = sheet.locator('[data-paying-to]');
          await expect(payingTo).toContainText('••••5678');
          await t.moveTo(payingTo);
          await t.ring(payingTo);
        }),
        say('The sheet shows where the money goes: the vendor’s bank account, with only the last four digits.'),
        act(async (t) => {
          await t.ring(t.page.locator('.overlay .sheet label', { hasText: 'Fully settled' }));
        }),
        say(
          'The amount matches, so it is fully settled.',
          'Once saved, it cannot be edited, so she checks, then confirms.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.overlay .sheet').getByRole('button', { name: 'Confirm and save payment' }));
          await expect(t.page).toHaveURL(/\/payments\/\d+$/);
          await expect(t.page.getByText('Payment saved. The request is completed.')).toBeVisible();
          await t.ring(t.page.locator('.banner.good'));
        }),
        say('The payment is saved, and the request is completed.'),
        act((t) => t.unring())
      ]
    },
    {
      title: `Now signed in as ${admin.name}, the administrator`,
      before: async (t) => {
        await signIn(t.page, admin.email, admin.password);
        await t.goto('/');
      },
      steps: [
        act(async (t) => {
          const events = t.page.locator('section.area', { hasText: 'Budget events' });
          await expect(events).toBeVisible();
          await t.moveTo(events.locator('.a-list a').first());
          await t.ring(events);
        }),
        say('Her home screen has a Budget events box: months to lock, heads over budget, and recent locks.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('main a.metric[href="/grid"]'));
          await expect(t.page).toHaveURL(/\/grid$/);
        }),
        say('The Variance grid compares each head’s budget with what was paid this month.'),
        act(async (t) => {
          const row = t.page.locator('tr.head', { has: t.page.locator('.hname', { hasText: firstRequest.head }) });
          await expect(row.locator('td.num').nth(1)).toHaveText('₹1,85,000.00');
          await expect(row.locator('td.num').nth(2)).toHaveText('₹23,15,000.00');
          await t.moveTo(row.locator('.hname'));
          await t.ring(row);
        }),
        say(`On ${firstRequest.head}, the budget is ₹25,00,000. The actual is ₹1,85,000: Meera’s payment.`),
        act(async (t) => {
          const row = t.page.locator('tr.head', { has: t.page.locator('.hname', { hasText: firstRequest.head }) });
          const status = row.locator('.pill', { hasText: 'Under budget' });
          await status.evaluate((el) => el.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'center' }));
          await t.pause(1.0);
          await t.moveTo(status);
          await t.ring(status);
        }),
        say('Under budget. The spend landed on the right head, in the right month.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'The audit log',
      before: (t) => t.goto('/audit'),
      steps: [
        say('The Audit log records who did what, and when. Nobody can edit it.'),
        say('To see this request’s story, choose Payment Request, and select Filter.'),
        act(async (t) => {
          await t.select(t.page.getByLabel('Entity'), 'Payment Request');
          await t.click(t.page.getByRole('button', { name: 'Filter' }));
          await expect(t.page.locator('main tbody tr')).toHaveCount(4);
          // Each row now lists what changed, so the rows are tall: bring Vikram's (the oldest, last) into view.
          await t.scrollTo(t.page.locator('main tbody tr').last(), 'end');
          await t.ring(t.page.locator('main tbody tr td[data-label="Action"]'), 4);
        }),
        say('Vikram submitted it. Anita approved it. Meera reserved it, and settled it.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Backups',
      before: async (t) => {
        await t.page.context().addInitScript(blurServerPaths);
        await t.goto('/backups');
      },
      steps: [
        say(
          'A backup is a full copy of your requests, payments and documents.',
          'The system takes one by itself every night, and keeps copies going back a year.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.getByRole('button', { name: 'Create Backup' }));
          await t.ring(t.page.getByRole('button', { name: 'Create Backup' }));
        }),
        say('You can also take one yourself, before a big change. Select Create Backup.'),
        act(async (t) => {
          await t.unring();
          // The server takes its daily backup when it starts, so a row may already be there.
          const rows = t.page.locator('tbody tr', { hasText: 'Files present' });
          const before = await rows.count();
          await t.click(t.page.getByRole('button', { name: 'Create Backup' }));
          await expect(rows).toHaveCount(before + 1);
          await t.moveTo(t.page.locator('tbody tr td').first());
          await t.ring(t.page.locator('tbody tr').first());
        }),
        say('Ask whoever installed the app to keep a copy elsewhere too, and to test a restore now and then.')
      ]
    },
    {
      title: 'Your company is ready',
      before: (t) => t.overlay({ panel: checklist() }, 0, true),
      steps: [
        say('Sunrise Infra is ready to go live. Check every line on this list before your own company does.'),
        say('Then send everyone the address and their first password. Your company is ready.')
      ]
    }
  ],
  recap: [
    'Vikram raised the first request, with the invoice attached',
    'Anita approved it, and Meera paid it',
    'The payment landed on the Cement and steel budget',
    'The audit log told the story, and backups are in place'
  ],
  outro: [
    'You ran one request from start to finish, and checked the budget, the audit log and the backups.',
    'That completes the series. Welcome to DOSA, and thank you for watching.',
    'The Using DOSA day to day videos, on the same Help videos page, explain each everyday task in detail.'
  ]
});
