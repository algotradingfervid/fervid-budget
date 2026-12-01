import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { firstRequest, person, teamPassword } from './story';
import { reimbursement as re } from './story-21';
import { companyBefore21 } from './state-21';
import { pdfUpload } from '../e2e/fixtures';

/** Video 21 — the script with its reasons is scripts/21-raising-a-request.md. */

const vikram = person('vikram');
const anita = person(firstRequest.approvedBy);

/** A date `days` from recording day, as a date field takes it (local time). */
function isoDate(days: number) {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

async function ripple(t: Tut) {
  await t.page.evaluate(() => (window as unknown as { __tut: { ripple: () => void } }).__tut.ripple());
}

async function typeDate(t: Tut, selector: string, value: string) {
  await t.click(t.page.locator(selector));
  await t.page.locator(selector).fill(value);
  await t.pause(0.6);
}

const tab = (t: Tut, name: string) => t.page.locator('.segmented a', { hasText: name });
const card = (t: Tut, title: string) => t.page.locator('.req-list a.req-card', { hasText: title });

defineTutorial({
  number: 21,
  series: 'using',
  slug: '21-raising-a-request',
  title: 'Raising a request',
  summary:
    'For requesters: how to raise a request for a vendor bill or for money you spent yourself, attach the bill, what the form says when something is missing or the bill was already raised, and how to follow the request in My requests until it is paid.',
  bullets: [
    'Raise a request: for a vendor bill, or money you spent yourself',
    'Attach the bill, and fix what the form asks for',
    'Follow your request until it is paid'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for everyone who asks the company for money.',
    `We will sign in as ${vikram.name}, a site engineer on the Pune Metro project, and raise a request with him.`
  ],
  setup: companyBefore21,
  startUrl: '/login',
  scenes: [
    {
      title: 'Sign in and find My requests',
      steps: [
        say('Sign in with your email address and your password.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), vikram.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${vikram.name}` })).toBeVisible();
          await t.ring(t.page.locator('.metric-strip'), 8);
        }),
        say(
          'Your home screen counts two things: what needs your action, and your open requests.',
          'Both are zero right now.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a', { hasText: 'My requests' }));
          await expect(t.page.getByRole('heading', { name: 'My requests' })).toBeVisible();
          await t.ring(t.page.locator('.segmented'), 4);
        }),
        say(
          'My requests lists everything you have raised.',
          'Open holds the requests still on their way. Closed holds the finished ones.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(tab(t, 'Closed'));
          await expect(card(t, firstRequest.shortTitle)).toBeVisible();
          await t.moveTo(card(t, firstRequest.shortTitle).locator('.rc-title'));
          await t.ring(card(t, firstRequest.shortTitle));
        }),
        say('Here is the cement bill Vikram raised earlier. It is completed: paid in full.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Choose the kind of request',
      steps: [
        say('To ask for money, select + New request.'),
        act(async (t) => {
          await t.click(t.page.locator('main a[href="/requests/new"]').first());
          await expect(t.page.getByText('What are you asking to be paid?')).toBeVisible();
          await t.ring(t.page.locator('a[href*="type=vendor_invoice"]'));
        }),
        say('First, pick what kind of request it is.', 'Vendor invoice payment is for a bill from a vendor that the company must pay.'),
        act((t) => t.ring(t.page.locator('a[href*="type=reimbursement"]'))),
        say('Reimbursement is for money you already spent from your own pocket, and want back.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'A reimbursement, step by step',
      steps: [
        say('Vikram paid for two nights in a hotel during a night concrete pour. That is his own money, so he picks Reimbursement.'),
        act(async (t) => {
          await t.click(t.page.locator('a[href*="type=reimbursement"]'));
          await expect(t.page.locator('#short-title')).toBeVisible();
          await t.ring(t.page.locator('#short-title'));
        }),
        say('Start with a short title. Your approver sees it in their list.'),
        act(async (t) => {
          await t.type(t.page.locator('#short-title'), re.shortTitle);
          await t.unring();
        }),
        say('Then say where the money is charged: the project, and then the head, which is the budget line.'),
        act(async (t) => {
          await t.select(t.page.locator('#project'), re.project);
          await expect(t.page.locator('#head option').filter({ hasNotText: `${re.project} /` })).toHaveCount(1);
          await t.select(t.page.locator('#head'), `${re.project} / ${re.head}`);
        }),
        say('Now the amount, in rupees. Type the full number, in digits.'),
        act(async (t) => {
          await t.type(t.page.locator('#amount'), String(re.amount));
          await expect(t.page.getByText(re.amountWords)).toBeVisible();
          await t.ring(t.page.getByText(re.amountWords));
        }),
        say('The form writes it out in words, so a wrong zero is easy to spot.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('#expense-date'));
          await t.ring(t.page.locator('#expense-date'));
        }),
        say('A reimbursement also asks the date you spent the money.'),
        act(async (t) => {
          await t.unring();
          await typeDate(t, '#expense-date', isoDate(-re.expenseDaysAgo));
        }),
        say('In Purpose, explain the spend for someone who was not there.'),
        act(async (t) => {
          await t.scrollTo(t.page.locator('#purpose'));
          // Pasted, not typed: the long sentence would hold the narration up.
          await t.click(t.page.locator('#purpose'));
          await t.page.locator('#purpose').fill(re.purpose);
          await t.pause(0.8);
          await t.moveTo(t.page.getByRole('button', { name: 'Submit request' }));
        }),
        say('Now, suppose Vikram forgets the hotel bill, and selects Submit request.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Submit request' }));
          const banner = t.page.getByText('Attach a supporting document, or say why you cannot.');
          await expect(banner).toBeVisible();
          await t.moveTo(banner);
          await t.ring(banner);
        }),
        say(
          'Nothing is saved. The form comes back with the problem in red at the top.',
          'Everything he typed is still there.'
        ),
        act(async (t) => {
          await t.unring();
          await expect(t.page.locator('#purpose')).toHaveValue(re.purpose);
          await t.scrollTo(t.page.locator('#attachment'));
          await t.ring(t.page.locator('#attachment').locator('xpath=ancestor::div[contains(@class,"field")][1]'), 4);
        }),
        say(
          'Your company asks for a bill with every request.',
          'Attach a photo or a P D F of it here. If you cannot, say why in the box below.'
        ),
        act(async (t) => {
          await t.unring();
          await t.moveTo(t.page.locator('#attachment'), { dx: 60 });
          await ripple(t);
          await t.page.locator('#attachment').setInputFiles(pdfUpload(re.attachmentName));
          expect(await t.page.locator('#attachment').evaluate((el) => (el as HTMLInputElement).files?.length)).toBe(1);
          await expect(t.page.locator('[data-hides-with-file]')).toBeHidden();
          await t.pause(0.8);
          await t.ring(t.page.locator('#attachment').locator('xpath=ancestor::div[contains(@class,"field")][1]'), 4);
        }),
        say(
          'Once a file is chosen, the box asking why goes away.',
          'A file that cannot be used, such as a locked P D F, is refused with a clear message.'
        ),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('#approver'));
          await t.ring(t.page.locator('#approver'));
        }),
        say(`The approver is already set: ${anita.name}, his manager. You can never approve your own request.`),
        act(async (t) => {
          await t.unring();
          await t.moveTo(t.page.getByRole('button', { name: 'Submit request' }));
        }),
        say('Now select Submit request again.'),
        act(async (t) => {
          await t.click(t.page.getByRole('button', { name: 'Submit request' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+\/submitted$/);
          await expect(t.page.getByText(`Submitted. ${anita.name} has been notified.`)).toBeVisible();
          await t.moveTo(t.page.locator('.req-head .rh-no'));
          await t.ring(t.page.locator('.req-head'));
        }),
        say('Submitted. The request gets its number at once, and Anita is told it is waiting for her.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('ol.thread'));
          await t.ring(t.page.locator('ol.thread'), 6);
        }),
        say('What happens next shows the same path: Anita reviews it, accounts pays it, and it settles.'),
        act(async (t) => {
          await t.unring();
        }),
        say('Now, what if Vikram goes back to the form by mistake, and submits it again?'),
        act(async (t) => {
          // Back to the filled form: the page before is the refused form's
          // POST, which Chrome would only offer to resubmit, so go two back.
          await t.page.evaluate(() => history.go(-2));
          await t.page.waitForURL(/\/requests\/new/);
          await t.page.waitForLoadState('domcontentloaded');
          await expect(t.page.locator('#short-title')).toHaveValue(re.shortTitle);
          await t.pause(0.6);
          await t.scrollTo(t.page.locator('#attachment'));
          await t.moveTo(t.page.locator('#attachment'), { dx: 60 });
          await ripple(t);
          await t.page.locator('#attachment').setInputFiles(pdfUpload(re.attachmentName));
          await t.pause(0.6);
          await t.click(t.page.getByRole('button', { name: 'Submit request' }));
          const repeat = t.page.locator('#recent-repeat');
          await expect(repeat).toContainText('You already raised this request as');
          await t.scrollTo(repeat);
          await t.moveTo(repeat.locator('b'));
          await t.ring(repeat);
        }),
        say(
          'DOSA notices. He already raised this request a few minutes ago, so it is not raised a second time.',
          'Tick This is a separate request only if you really need a second one.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'A vendor bill, and the duplicate warning',
      before: async (t) => {
        await t.goto('/requests/new?type=vendor_invoice');
        await t.page.locator('#amount').fill(String(firstRequest.amount));
      },
      steps: [
        say('Next, a vendor invoice. Deccan Cement has sent Vikram a bill, and he starts filling in the form.'),
        act(async (t) => {
          await t.scrollTo(t.page.locator('#vendor'));
          await t.type(t.page.locator('#vendor'), 'Deccan');
          await t.click(t.page.locator('#vendor-options .co', { hasText: firstRequest.vendor }).first());
          await expect(t.page.locator('#vendor-id')).not.toHaveValue('');
          await t.type(t.page.locator('#invoice-no'), firstRequest.invoiceNo.replace(/\//g, ' '));
          await t.click(t.page.locator('#invoice-date'));
          const warning = t.page.locator('#dup-check .banner.warn');
          await expect(warning).toContainText('A similar request already exists');
          await t.scrollTo(warning);
          await t.moveTo(warning.locator('b').first());
          await t.ring(warning);
        }),
        say(
          'He types the invoice number with spaces instead of slashes, and still a warning appears: A similar request already exists.',
          'It is the same invoice, already paid. He must not raise it again.'
        ),
        act(async (t) => {
          await t.unring();
          await t.moveTo(t.page.getByRole('link', { name: 'Cancel' }));
        }),
        say('He selects Cancel. Nothing was saved.'),
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: 'Cancel' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${vikram.name}` })).toBeVisible();
        }),
        say('If the same invoice really must be paid again within a year, the form asks you to explain why. That reason goes on record.')
      ]
    },
    {
      title: 'Follow your request',
      steps: [
        act(async (t) => {
          await t.ring(t.page.locator('.metric-strip'), 8);
        }),
        say('Back home, My open requests now shows one.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a', { hasText: 'My requests' }));
          await expect(card(t, re.shortTitle)).toBeVisible();
          await t.moveTo(card(t, re.shortTitle).locator('.rc-title'));
          await t.ring(card(t, re.shortTitle));
        }),
        say('In My requests, under Open, each card shows the amount, the status, and whose turn it is.'),
        act(async (t) => {
          await t.unring();
          await t.click(card(t, re.shortTitle));
          await expect(t.page.locator('.rh-status')).toBeVisible();
          await t.moveTo(t.page.locator('.rh-status .waiting'));
          await t.ring(t.page.locator('.rh-status'));
        }),
        say('Open it to see the request page. At the top: who has it now. Here, it is waiting on Anita.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('ol.thread'));
          await t.ring(t.page.locator('ol.thread'), 6);
        }),
        say(
          'At the bottom is the history: every step, with a name and a time.',
          'When Anita approves, and when accounts pays, it shows up here, and you get a notification.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Found My requests, with its Open and Closed tabs',
    'Raised a reimbursement with project, head, amount, dates and the bill',
    'Saw a refused form, the repeat check, and the duplicate invoice warning',
    'Followed the request: who has it now, and its history'
  ],
  outro: [
    'You raised a request, attached the bill, and saw how the form stops mistakes.',
    'Next, we see the same request from the other side: how Anita approves it.'
  ],
  next: { n: 22, title: 'Approving requests' }
});
