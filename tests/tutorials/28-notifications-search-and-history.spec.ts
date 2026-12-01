import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import type { Card } from './overlay';
import { person, teamPassword } from './story';
import { companyAfter } from './state';
import { afterVideo28Setup, jcb } from './state-28';

/** Video 28 — the script with its reasons is scripts/28-notifications-search-and-history.md. */

const anita = person('anita');
const anitaComment = 'Thanks, Vikram. Please send the diesel bill as a separate request.';

const side = (t: Tut, href: string) => t.page.locator(`aside.sidebar a[href="${href}"]`);
const notice = (t: Tut, text: string) => t.page.locator('a.notif', { hasText: text });

/**
 * DOSA on a phone, as three real screenshots: a second window of the same
 * signed-in session, 390 px wide, taken under the transition card.
 */
type Phones = { home: string; more: string; notif: string };

async function phoneShots(t: Tut): Promise<Phones> {
  const p = await t.page.context().newPage();
  await p.setViewportSize({ width: 390, height: 844 });
  const shot = async () => {
    await p.evaluate(() => document.getElementById('tut-layer')?.remove());
    await p.waitForTimeout(300);
    return 'data:image/png;base64,' + (await p.screenshot()).toString('base64');
  };
  try {
    await p.goto('/');
    await expect(p.locator('nav.tabbar')).toBeVisible();
    const home = await shot();
    await p.locator('nav.tabbar .js-more').click();
    await expect(p.locator('#more-navigation')).toBeVisible();
    const more = await shot();
    await p.goto('/notifications');
    const notif = await shot();
    return { home, more, notif };
  } finally {
    await p.close();
  }
}

let phones: Phones | null = null;

function phoneCard(active?: number): Card {
  const RUST = '#a83a1f';
  const items: [string, string][] = [
    [phones!.home, 'Home, and the tabs'],
    [phones!.more, 'More: the full menu'],
    [phones!.notif, 'Notifications']
  ];
  const cells = items
    .map(([src, label], i) => {
      const on = i === active;
      const dim = active !== undefined && !on;
      return `<div style="text-align:center;opacity:${dim ? 0.45 : 1};transition:opacity .3s">
        <img src="${src}" alt="" style="width:276px;height:598px;display:block;border-radius:28px;
          border:${on ? 5 : 3}px solid ${on ? RUST : '#221d19'};box-shadow:0 10px 30px rgba(60,30,10,.22)">
        <div style="margin-top:12px;font-weight:700;font-size:17px;color:${on ? RUST : '#221d19'}">${label}</div></div>`;
    })
    .join('');
  const html = `<div style="font-family:inherit;color:#221d19;text-align:center;margin-top:-40px">
    <div style="font-weight:700;font-size:13px;letter-spacing:.14em;text-transform:uppercase;color:${RUST};margin-bottom:16px">DOSA on your phone</div>
    <div style="display:flex;gap:44px;justify-content:center">${cells}</div></div>`;
  return { html, bg: '#f4efe8', shown: true };
}

defineTutorial({
  number: 28,
  series: 'using',
  slug: '28-notifications-search-and-history',
  title: 'Notifications, search and history',
  summary:
    'For everyone: the menu badges and the Notifications page (unread, mentions, reminders), a request’s history and comments, searching all requests, DOSA on a phone, where to find these videos, and how to change or reset your password.',
  bullets: [
    'See what is waiting for you, in the badges and Notifications',
    'Follow a request’s history, and find any request fast',
    'Use DOSA on your phone, and get help when you need it'
  ],
  intro: [
    'Welcome back to Using DOSA day to day.',
    'This one is for everyone: how to stay on top of your work, and find things fast.',
    `We follow ${anita.name}, project manager on Pune Metro, after a few busy days.`
  ],
  setup: async (page) => {
    await companyAfter(page, 8);
    await afterVideo28Setup(page);
  },
  scenes: [
    {
      title: 'Signing in, and the badges',
      steps: [
        say('Anita opens DOSA in her browser, and signs in with her email and password.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), anita.email);
          await t.type(t.page.getByLabel('Password'), teamPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${anita.name}` })).toBeVisible();
          const tile = t.page.locator('a.metric', { hasText: 'Needs my action' });
          await expect(tile.locator('.metric-value')).toHaveText('2');
          await t.moveTo(tile);
          await t.ring(tile);
        }),
        say('Her home screen starts with what is waiting on her. Needs my action: two.'),
        act(async (t) => {
          await expect(side(t, '/notifications').locator('.n')).toHaveText('4');
          await t.moveTo(side(t, '/notifications'));
          await t.ring(side(t, '/notifications'), 4);
        }),
        say('On the menu, small numbers called badges count what is waiting. Notifications shows four unread notices.'),
        act(async (t) => {
          await expect(side(t, '/approvals').locator('.n')).toHaveText('1');
          await t.moveTo(side(t, '/approvals'));
          await t.ring(side(t, '/approvals'), 4);
        }),
        say('Approvals shows one request waiting for her decision.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'The Notifications page',
      steps: [
        act(async (t) => {
          await t.click(side(t, '/notifications'));
          await expect(t.page.getByText('4 unread of 7')).toBeVisible();
          await t.ring(t.page.locator('a.notif.unread'), 2);
        }),
        say(
          'Notifications is your in-box inside DOSA. When something happens to a request you raised, or approve, a notice lands here.',
          'New notices are shaded until you open them.'
        ),
        act(async (t) => {
          await t.moveTo(t.page.locator('a.notif').first().locator('b'));
          await t.ring(t.page.locator('a.notif').nth(0).or(t.page.locator('a.notif').nth(1)), 2);
        }),
        say('Her binding wire bill has been paid. And Rajesh returned another request for correction.'),
        act(async (t) => {
          await t.moveTo(t.page.locator('.segmented'));
          await t.ring(t.page.locator('.segmented'), 4);
        }),
        say('The tabs filter the list.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.segmented a', { hasText: 'Mentions' }));
          await expect(t.page.locator('a.notif')).toHaveCount(1);
          await t.ring(t.page.locator('a.notif'), 2);
        }),
        say('Mentions holds notices that need an answer from you, like a request returned for correction.'),
        act(async (t) => {
          await t.unring();
          const rem = t.page.locator('.segmented a', { hasText: 'Reminders' });
          await t.moveTo(rem);
          await t.ring(rem, 4);
        }),
        say('Reminders holds DOSA’s nudges. At Sunrise Infra, a request waiting on you for three days brings one, and another every two days.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.segmented a', { hasText: 'All' }));
          const mark = t.page.getByRole('button', { name: 'Mark all read' });
          await t.moveTo(mark);
          await t.ring(mark);
        }),
        say(
          'Mark all read clears the shading in one go.',
          'For now, DOSA sends no emails, so look here every day.'
        ),
        act(async (t) => {
          await t.unring();
          const row = notice(t, `${jcb.vendor}`).filter({ hasText: 'needs your approval' });
          await expect(row.locator('.n-open')).toHaveText('Open request →');
          await t.moveTo(row.locator('b'));
          await t.ring(row, 2);
        }),
        say('The JCB hire bill needs her approval. Every notice ends with Open request, and she selects it.'),
        act(async (t) => {
          await t.unring();
          await t.click(notice(t, `${jcb.vendor}`).filter({ hasText: 'needs your approval' }).locator('.n-open'));
          await expect(t.page.locator('.req-head').first()).toContainText(jcb.shortTitle);
          await expect(side(t, '/notifications').locator('.n')).toHaveText('3');
          await t.moveTo(side(t, '/notifications'));
          await t.ring(side(t, '/notifications'), 4);
        }),
        say('Opening a notice marks it read, and takes you straight to the request.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'A request’s history and comments',
      steps: [
        act(async (t) => {
          const head = t.page.getByRole('heading', { name: 'History and conversation' });
          await t.scrollTo(head, 'start');
          await t.moveTo(head);
          await t.ring(head.locator('..'), 6);
        }),
        say('At the bottom of every request is its history and conversation.'),
        act((t) => t.ring(t.page.locator('ol.thread'), 6)),
        say('It lists every step, who took it, and when.', 'If someone changes a detail, like the vendor or the head, it shows the old value and the new one.'),
        act(async (t) => {
          const c = t.page.locator('ol.thread li.is-comment');
          await t.moveTo(c);
          await t.ring(c, 4);
        }),
        say('Vikram has left a comment: diesel is extra. Anita replies with a comment of her own.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('#cmt'));
          await t.type(t.page.locator('#cmt'), anitaComment);
          await t.click(t.page.getByRole('button', { name: 'Post comment' }));
          const mine = t.page.locator('ol.thread li.is-comment', { hasText: anitaComment });
          await expect(mine).toBeVisible();
          await t.scrollTo(mine);
          await t.moveTo(mine);
          await t.ring(mine, 4);
        }),
        say('Her comment joins the history, with her name and the time.', 'Vikram gets a notice about it, and so would the approver and the accountant handling it.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Finding a request',
      steps: [
        say('To find any request, open All requests.'),
        act(async (t) => {
          await t.click(side(t, '/requests'));
          await t.moveTo(t.page.locator('#q'));
          await t.ring(t.page.locator('#q'));
        }),
        say('The search box takes a request number, a vendor, a person, or any word from the purpose.', 'For an invoice number, type it as it is on the bill, or just its last few digits.'),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.locator('#q'), 'Deccan');
          await t.click(t.page.locator('form.toolbar').getByRole('button', { name: 'Apply' }));
          await expect(t.page.locator('a.req-card')).toHaveCount(0);
          await t.moveTo(t.page.locator('.segmented a', { hasText: 'Closed' }));
          await t.ring(t.page.locator('.segmented'), 4);
        }),
        say('Anita types Deccan. Nothing is open for that vendor, but Closed counts two.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.segmented a', { hasText: /^All/ }));
          await expect(t.page.locator('a.req-card')).toHaveCount(2);
          await t.ring(t.page.locator('a.req-card'), 2);
        }),
        say('All shows every request, open or closed: here, the two paid Deccan bills.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'DOSA on your phone',
      before: async (t) => {
        phones = await phoneShots(t);
        await t.overlay({ panel: phoneCard() }, 0, true);
      },
      steps: [
        say('DOSA works on your phone too, in its browser.'),
        act((t) => t.showPanel(phoneCard(0))),
        say(
          'Along the bottom are tabs: Home and Requests on the left. The big round button in the middle is your main job: Approve, for a manager like Anita.',
                    'The envelope at the top shows your unread notices.'
        ),
        act((t) => t.showPanel(phoneCard(1))),
        say('More, at the bottom right, opens the full menu, with the same badges.')
      ]
    },
    {
      title: 'Help videos and your password',
      before: async (t) => {
        await t.overlay({ panel: null }, 0, true);
        await t.goto('/help/tutorials');
      },
      steps: [
        act(async (t) => {
          await expect(t.page.locator('.tut-tabs a', { hasText: 'Day to day' })).toHaveAttribute('aria-current', 'page');
          await t.moveTo(side(t, '/help/tutorials'));
          await t.ring(side(t, '/help/tutorials'), 4);
        }),
        say('These videos live under Help, in Help videos.'),
        act(async (t) => {
          await t.moveTo(t.page.locator('.tut-tabs'));
          await t.ring(t.page.locator('.tut-tabs'), 4);
        }),
        say('Day to day is for everyday work. Setup is for a new company.'),
        act(async (t) => {
          await t.moveTo(t.page.locator('.tut-for'));
          await t.ring(t.page.locator('.tut-for'), 4);
        }),
        say('Who is it for narrows the list to your job. Anita selects Approvers.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.tut-chip', { hasText: 'Approvers' }));
          await expect(t.page).toHaveURL(/for=approvers/);
          await t.ring(t.page.locator('ol.tut-list'), 6);
        }),
        say('Now the list shows only videos for approvers. She selects one.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('.tut-row', { hasText: 'Approving requests' }));
          await expect(t.page).toHaveURL(/v=22/);
          await t.ring(t.page.locator('#player video'), 4);
        }),
        say('The video plays on this page, with Previous and Next below it.'),
        act((t) => t.unring()),
        say('Last, your password, which is yours alone.'),
        act(async (t) => {
          const link = t.page.locator('aside.sidebar a.side-account');
          await t.scrollTo(link, 'end');
          await t.moveTo(link);
          await t.ring(link, 4);
        }),
        say('To change it, select Change password, at the bottom of the menu.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('aside.sidebar a.side-account'));
          await expect(t.page.getByRole('heading', { name: 'Change password' })).toBeVisible();
          await t.moveTo(t.page.getByLabel('Current password'));
          await t.ring(t.page.locator('form.form'), 6);
        }),
        say('Type your current password, then the new one twice: twelve characters or more, with a letter and a number.'),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(t.page.locator('aside.sidebar .side-logout'), 'end');
          await t.click(t.page.locator('aside.sidebar .side-logout button'));
          await expect(t.page).toHaveURL(/\/login/);
          const help = t.page.locator('a[href="/login/help"]');
          await t.moveTo(help);
          await t.ring(help);
        }),
        say('If you forget it, select Can’t sign in on the sign-in page.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('a[href="/login/help"]'));
          const contact = t.page.getByRole('heading', { name: 'Contact your administrator' });
          await expect(contact).toBeVisible();
          await expect(t.page.getByText('Email password reset is not enabled')).toBeVisible();
          await t.moveTo(contact);
          await t.ring(contact.locator('..'), 6);
        }),
        say('Reset by email is off here, so ask your administrator. They set a new password on the Users screen, and give it to you privately.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Read the menu badges and the Notifications page',
    'Used Unread, Mentions and Reminders, and opened a notice',
    'Read a request’s history, and added a comment',
    'Searched all requests, open and closed',
    'Saw DOSA on a phone, the Help videos, and how to change your password'
  ],
  outro: [
    'You saw where your work waits for you, how to follow a request’s story, and how to find any request in seconds.',
    'Next, fixing a request that was sent back to you. See you there.'
  ],
  next: { n: 29, title: 'Fixing a sent-back request' }
});
