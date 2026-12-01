import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { person, teamPassword } from './story';
import { companyAfter } from './state';
import { pdfUpload } from '../e2e/fixtures';
import { afterState29, toReview, toReraise, fixedAmount, fixedAttachment } from './state-29';

/** Video 29 — the script with its reasons is scripts/29-fixing-a-sent-back-request.md. */

const vikram = person('vikram');
const anita = person('anita');
const suresh = person('suresh');

const menu = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const notice = (t: Tut, text: string) => t.page.locator('a.notif', { hasText: text });
const head = (t: Tut) => t.page.locator('.req-head').first();

defineTutorial({
  number: 29,
  series: 'using',
  slug: '29-fixing-a-sent-back-request',
  title: 'Fixing a sent-back request',
  summary:
    'For anyone who raises requests: where you find out that a request came back, how to read the reason, correct it and send it again, what happens when Accounts sends one back, and how to raise a rejected request again.',
  bullets: [
    'Find out when a request comes back to you, and read the reason',
    'Correct a returned request and send it again',
    'Know the difference between returned and rejected, and raise a rejected request again'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for everyone who raises requests.',
    'Sometimes a request comes back to you. You will see how to fix it and send it again, and what to do when one is rejected.'
  ],
  setup: async (page) => {
    await companyAfter(page, 8);
    await afterState29(page);
  },
  scenes: [
    {
      title: 'Where you find out',
      steps: [
        say(
          `${vikram.name} is a site engineer on the Pune Metro project. He raises requests, and ${anita.name} approves them.`,
          'He signs in with his email and password.'
        ),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), vikram.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${vikram.name}` })).toBeVisible();
          const tile = t.page.locator('.metric-strip a[href="/requests?bucket=needs-me"]');
          await expect(tile.locator('.metric-value')).toHaveText('1');
          await t.moveTo(tile);
          await t.ring(tile.or(t.page.locator('.pill', { hasText: 'Returned for correction' }).first()));
        }),
        say(
          'On his home screen, Needs my action shows one request waiting on him.',
          'Below it, the request is marked Returned for correction, and Waiting on you.'
        ),
        act(async (t) => {
          await expect(menu(t, '/notifications')).toContainText('4');
          await t.moveTo(menu(t, '/notifications'));
          await t.ring(menu(t, '/notifications'), 4);
        }),
        say('The number next to Notifications counts his unread messages.'),
        act(async (t) => {
          await t.click(menu(t, '/notifications'));
          await expect(t.page.locator('a.notif')).toHaveCount(4);
          await t.ring(t.page.locator('a.notif').filter({ hasText: /returned for correction|was rejected|sent back from Accounts review/ }));
        }),
        say(
          'Notifications lists what happened, newest first.',
          'One request was returned for correction, one was rejected, and one was sent back from Accounts review.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Reading the reason',
      steps: [
        act(async (t) => {
          await t.click(notice(t, 'was returned for correction'));
          const banner = t.page.locator('.banner.warn', { hasText: `${anita.name} sent this back` });
          await expect(banner).toBeVisible();
          await t.moveTo(banner.locator('b'));
          await t.ring(banner);
        }),
        say(
          'A notification opens the request it is about.',
          `At the top is ${anita.name}’s reason: his file is the quotation, and she needs the final invoice, for ₹48,000.`
        ),
        act(async (t) => {
          const hint = t.page.locator('p.hint', { hasText: 'Returned is not rejected' });
          await t.moveTo(hint);
          await t.ring(hint, 4);
        }),
        say(
          'Returned is not rejected. The request keeps its number and its history.',
          'He only has to correct it and send it again.'
        ),
        act(async (t) => {
          const box = t.page.locator('#cmt');
          await t.scrollTo(box);
          await t.moveTo(box);
          await t.ring(box);
        }),
        say(`If the reason is not clear, he can ask ${anita.name} in the comment box at the bottom, instead of guessing.`),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('legend', { hasText: 'Correct and resubmit' }), 'start');
        })
      ]
    },
    {
      title: 'Correcting it and sending it again',
      steps: [
        act(async (t) => {
          const fields = t.page.locator('fieldset', { has: t.page.locator('legend', { hasText: 'Correct and resubmit' }) }).locator('.form-grid');
          await t.moveTo(t.page.locator('#rt-title'));
          await t.ring(fields);
        }),
        say('The fields that most often need a fix are right here: the title, the invoice, the amount and the purpose.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#rt-amt'), String(fixedAmount));
          const words = t.page.locator('.money-field .in-words').first();
          await expect(words).toContainText(/forty.eight thousand/i);
          await t.ring(t.page.locator('.money-field').first());
        }),
        say('He changes the amount to ₹48,000. The amount in words changes with it, so he can check it.'),
        act(async (t) => {
          await t.unring();
          const up = t.page.locator('.uploader');
          await t.scrollTo(up);
          await t.moveTo(up.locator('input[type="file"]'));
          await t.page.locator('#rt-attachment').setInputFiles(pdfUpload(fixedAttachment));
          await t.pause(0.6);
          await t.ring(up);
        }),
        say(
          'Next, under Attach the corrected document, he adds the invoice.',
          'The quotation stays on the request too, next to the invoice.'
        ),
        act(async (t) => {
          await t.unring();
          const bar = t.page.locator('.action-bar').first();
          await t.moveTo(bar.getByRole('link', { name: 'Edit every field' }));
          await t.ring(bar.getByRole('link', { name: 'Edit every field' }), 4);
        }),
        say(
          'To change anything else, such as the project, the head or the vendor, Edit every field opens the full form.',
          'Those changes show in the history too.'
        ),
        act(async (t) => {
          await t.unring();
          const bar = t.page.locator('.action-bar').first();
          await t.click(bar.getByRole('button', { name: 'Withdraw' }));
          const sheet = t.page.locator('#withdraw-sheet');
          await expect(sheet).toBeVisible();
          await expect(sheet).toContainText('This cannot be undone');
          await t.moveTo(sheet.locator('.banner b'));
          await t.ring(sheet.locator('.sheet'));
        }),
        say(
          'If the request is no longer needed, Withdraw closes it.',
          'DOSA asks first, because this cannot be undone. Here, he keeps it.'
        ),
        act(async (t) => {
          await t.unring();
          const sheet = t.page.locator('#withdraw-sheet');
          await t.click(sheet.getByRole('button', { name: 'Keep it' }));
          await expect(sheet).toBeHidden();
          const bar = t.page.locator('.action-bar').first();
          await t.moveTo(bar.getByRole('button', { name: 'Save corrections' }));
          await t.ring(bar.getByRole('button', { name: /Save corrections|Resubmit for approval/ }), 4);
        }),
        say(
          'Save corrections keeps it with him, to finish later.',
          `Resubmit for approval sends it back to ${anita.name}. If she could no longer approve, this screen would say so, and show who it goes to instead.`
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Resubmit for approval' }));
          await expect(head(t)).toContainText('Awaiting approval');
          await expect(head(t)).toContainText('₹48,000.00');
          await t.moveTo(head(t).locator('.pill').first());
          await t.ring(head(t));
        }),
        say(`It is back with ${anita.name}, Awaiting approval, for ₹48,000. She gets one notice that it is back.`),
        act(async (t) => {
          await t.unring();
          const edited = t.page.locator('.thread li', { hasText: 'edited request' });
          await expect(edited).toContainText('₹45,000.00 → ₹48,000.00');
          await t.scrollTo(edited);
          await t.moveTo(edited.locator('b').first());
          await t.ring(edited);
        }),
        say('Its history shows exactly what he changed, and the invoice he added.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Sent back from Accounts review',
      steps: [
        act(async (t) => {
          await t.click(menu(t, '/notifications'));
          await t.click(notice(t, 'sent back from Accounts review'));
          await expect(head(t)).toContainText(toReview.shortTitle);
          await expect(head(t)).toContainText(`Waiting on ${anita.name}`);
          await t.moveTo(head(t).locator('.pill').first());
          await t.ring(head(t));
        }),
        say(
          `Before anything is paid, ${suresh.name}, the Accounts Manager, checks each approved request. He sent this one back.`,
          `See where it went: back to ${anita.name}, Awaiting approval. Accounts sends a request back to the approver, not to you.`
        ),
        act(async (t) => {
          const entry = t.page.locator('.thread li', { hasText: `${suresh.name} sent it back` });
          await t.scrollTo(entry);
          await t.moveTo(entry.locator('b').first());
          await t.ring(entry);
        }),
        say('His comment is in the history: the invoice has no GST number, so Deccan must send a corrected one.'),
        act(async (t) => {
          await t.unring();
          const edit = t.page.locator('.action-bar').getByRole('link', { name: 'Edit request' });
          await t.moveTo(edit);
          await t.ring(edit, 4);
        }),
        say(
          `While it is awaiting approval, ${vikram.name} can still change it.`,
          `When the corrected invoice arrives, he attaches it with Edit request, and ${anita.name} approves it again.`
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Rejected, and raising it again',
      steps: [
        act(async (t) => {
          await t.click(menu(t, '/requests'));
          await t.click(t.page.locator('.segmented a', { hasText: /^Closed/ }));
          const c = t.page.locator('.req-card', { hasText: toReraise.shortTitle });
          await expect(c).toContainText('Rejected');
          await t.moveTo(c.locator('.pill').first());
          await t.ring(c);
        }),
        say('The third request was rejected. Under My requests, the Closed tab keeps it.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.req-card', { hasText: toReraise.shortTitle }));
          const banner = t.page.locator('.banner.bad', { hasText: `${anita.name} rejected this` });
          await expect(banner).toBeVisible();
          await t.moveTo(banner.locator('b'));
          await t.ring(t.page.locator('.req-head .pill').first().or(banner));
        }),
        say(
          'Rejected is different. It is final: the request is closed, and can no longer be changed or paid.',
          `${anita.name}’s reason: the client has put the girder lift on hold.`
        ),
        act(async (t) => {
          await t.unring();
          const again = t.page.getByRole('button', { name: 'Raise it again' });
          await t.moveTo(again);
          await t.ring(again, 4);
        }),
        say(
          'When the work restarts, he does not have to type it all again.',
          'Raise it again makes a new request from the rejected one.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Raise it again' }));
          await expect(t.page).toHaveURL(/\/requests\/\d+\/submitted$/);
          const done = t.page.locator('.banner.good', { hasText: `Submitted. ${anita.name} has been notified.` });
          await t.moveTo(t.page.locator('.req-head .rh-no'));
          await t.ring(t.page.locator('.req-head').first().or(done));
        }),
        say(
          `It gets a new number, and goes straight to ${anita.name} for approval.`
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('link', { name: 'View this request' }));
          const file = t.page.locator('.file-row', { hasText: toReraise.attachmentName });
          await expect(file).toBeVisible();
          await t.scrollTo(file);
          await t.moveTo(file);
          await t.ring(file);
        }),
        say('The copy keeps every detail, and the invoice he attached.'),
        act(async (t) => {
          const first = t.page.locator('.thread li', { hasText: 're-raised' }).first();
          await t.moveTo(first.locator('b').first());
          await t.ring(first);
        }),
        say(
          'Its history starts fresh, and says which request it came from. The old one stays rejected, with its reason.',
          'A rejected request can be raised again only once.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Found out from Needs my action and Notifications',
    'Read the reason at the top of a returned request',
    'Corrected the amount, attached the invoice, and resubmitted it',
    'Saw that Accounts review sends a request back to the approver',
    'Raised a rejected request again, as a new request'
  ],
  outro: [
    'In this video, you fixed a returned request and sent it again, and raised a rejected one again.',
    'When a request comes back, read the reason first, and fix exactly what was asked.'
  ],
  next: { n: 30, title: 'Accepting a shortfall' }
});
