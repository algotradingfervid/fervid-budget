import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { admin, person } from './story';
import { companyAfter } from './state';
import { afterState35, emailOn, resetLinkFor, wrongPassword, tempPassword, kavyaNewPassword } from './state-35';

/** Video 35 — the script with its reasons is scripts/35-forgot-your-password.md. */

const vikram = person('vikram');
const kavya = person('kavya');

const signedOut = async (t: Tut, url: string) => {
  await t.page.context().clearCookies();
  await t.goto(url);
};

defineTutorial({
  number: 35,
  series: 'using',
  slug: '35-forgot-your-password',
  title: 'Forgot your password',
  summary:
    'For everyone, and for administrators: what to do when you cannot sign in, how the administrator resets a password while email is off, and the emailed reset link once email is on.',
  bullets: [
    'What a wrong password looks like, and where to get help',
    'How the administrator resets a password while email is off',
    'The one-time reset link, once email is switched on'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for everyone who signs in to DOSA, and for the administrators who help them.',
    'You will see what to do when you cannot sign in, and how a password is reset, with email and without it.'
  ],
  setup: async (page) => {
    await companyAfter(page, 8);
    await afterState35(page);
  },
  scenes: [
    {
      title: 'A wrong password',
      steps: [
        say(`${vikram.name} is back from leave, and he cannot remember his password.`, 'He types his email, and the password he thinks is right.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), vikram.email);
          await t.type(t.page.getByLabel('Password'), wrongPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          const alert = t.page.locator('.alert.error');
          await expect(alert).toHaveText('Invalid email or password');
          await t.moveTo(alert);
          await t.ring(alert);
        }),
        say(
          'DOSA says Invalid email or password. It never says which of the two was wrong, so nobody can find out who has an account.',
          'Check the email address, and check that Caps Lock is off. Then try again.'
        ),
        act((t) => t.unring()),
        say(
          'DOSA does not lock your account after wrong tries.',
          'But if too many tries are made in one minute, it shows: Too many attempts. Try again later.',
          'Wait a minute, and then try again.'
        ),
        act(async (t) => {
          const link = t.page.getByRole('link', { name: "Can't sign in?" });
          await t.moveTo(link);
          await t.ring(link, 4);
        }),
        say('If you really have forgotten it, select Can’t sign in?, under the Login button.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'When email is off',
      steps: [
        act(async (t) => {
          await t.click(t.page.getByRole('link', { name: "Can't sign in?" }));
          const off = t.page.getByText('Email password reset is not enabled for this installation.');
          await expect(off).toBeVisible();
          await t.moveTo(off);
          await t.ring(off);
        }),
        say(
          'Sunrise Infra runs DOSA with email switched off for now, so this page says: Email password reset is not enabled for this installation.',
          'No reset email can be sent. Your administrator gets you back in instead.'
        ),
        act(async (t) => {
          const contact = t.page.locator('section', { has: t.page.getByRole('heading', { name: 'Contact your administrator' }) });
          await expect(contact).toContainText(admin.name);
          await t.moveTo(contact.getByRole('link'));
          await t.ring(contact);
        }),
        say(
          `Under Contact your administrator is who to ask: ${admin.name}, with her email address.`,
          'Send her your account email, and say what is wrong. Never send your password to anyone.'
        ),
        say(`${admin.name} first makes sure it really is you, for example with a phone call. Then she resets your password.`),
        act((t) => t.unring())
      ]
    },
    {
      title: 'The administrator resets the password',
      before: (t) => signedOut(t, '/login'),
      steps: [
        say(`Now we are ${admin.name}, the administrator. She signs in, and opens Users.`),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), admin.email);
          await t.type(t.page.getByLabel('Password'), admin.password);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
          const users = t.page.locator('aside.sidebar a[href="/users"]');
          await t.scrollTo(users);
          await t.click(users);
          await expect(t.page.getByRole('heading', { name: 'Users', exact: true })).toBeVisible();
          const row = t.page.locator('tr', { hasText: vikram.name });
          await t.moveTo(row.getByRole('button', { name: 'Edit' }));
          await t.ring(row);
        }),
        say(`She finds ${vikram.name}, and selects Edit.`),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.locator('tr', { hasText: vikram.name }).getByRole('button', { name: 'Edit' }));
          const sheet = t.page.locator('.overlay:not([hidden])').filter({ hasText: vikram.name });
          await expect(sheet).toBeVisible();
          await t.pause(0.4);
          const field = sheet.locator('.field', { has: t.page.getByLabel('Reset password') });
          await t.moveTo(sheet.getByLabel('Reset password'));
          await t.ring(field);
        }),
        say(
          'Near the bottom is Reset password. Left blank, the password stays as it is.',
          'She types a new, temporary password: at least twelve characters, with a letter and a number.'
        ),
        act(async (t) => {
          await t.unring();
          const sheet = t.page.locator('.overlay:not([hidden])').filter({ hasText: vikram.name });
          await t.type(sheet.getByLabel('Reset password'), tempPassword);
          await t.moveTo(sheet.getByRole('button', { name: 'Save user' }));
        }),
        say('Then she selects Save user.'),
        act(async (t) => {
          const sheet = t.page.locator('.overlay:not([hidden])').filter({ hasText: vikram.name });
          await t.click(sheet.getByRole('button', { name: 'Save user' }));
          await expect(t.page).toHaveURL(/\/users$/);
          await t.page.waitForLoadState('domcontentloaded');
          await t.pause(0.4);
        }),
        say(
          'The new password works at once. The old one stops working, and Vikram is signed out of DOSA everywhere.',
          'Priya tells him the new password privately, by phone or in person. Never in a group chat.'
        )
      ]
    },
    {
      title: 'Signing in with the new password',
      before: (t) => signedOut(t, '/login'),
      steps: [
        say('Vikram signs in with the password Priya gave him.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('Email'), vikram.email);
          await t.type(t.page.getByLabel('Password'), tempPassword);
          await t.click(t.page.getByRole('button', { name: 'Login' }));
          const hello = t.page.getByRole('heading', { name: `Good day, ${vikram.name}` });
          await expect(hello).toBeVisible();
          await t.moveTo(hello);
          await t.ring(hello);
        }),
        say('He is in, and his work is just as he left it.'),
        act((t) => t.unring()),
        say(
          'DOSA has no page where you change your own password.',
          'So keep this one to yourself, and do not write it where others can see it.',
          'Once email is switched on, Can’t sign in? lets you choose your own. Here is how that works.'
        )
      ]
    },
    {
      title: 'When email is switched on',
      before: async (t) => {
        await emailOn(t.page.context().browser()!, new URL(t.page.url()).origin);
        await signedOut(t, '/login/help');
      },
      steps: [
        act(async (t) => {
          const form = t.page.locator('form[action="/login/help"]');
          await expect(form).toBeVisible();
          const intro = t.page.getByText('Request a one-time password reset link.');
          await t.moveTo(intro);
          await t.ring(intro);
        }),
        say(
          'When email is on, the same page offers a reset link by email.',
          'The link can be used once, and it expires after thirty minutes.'
        ),
        act((t) => t.unring()),
        say(`${kavya.name} has forgotten her password. She types her account email, and selects Send reset link.`),
        act(async (t) => {
          await t.type(t.page.getByLabel('Account email'), kavya.email);
          await t.click(t.page.getByRole('button', { name: 'Send reset link' }));
          const notice = t.page.locator('.alert.success');
          await expect(notice).toContainText('a reset link will arrive shortly');
          await t.moveTo(notice);
          await t.ring(notice);
        }),
        say(
          'DOSA shows the same message for any address, so nobody can use this page to find out who has an account.',
          'If no email comes within a few minutes, check the spam folder. Then contact the administrator.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Choosing a new password from the link',
      before: async (t) => {
        const url = new URL(t.page.url());
        await t.goto(resetLinkFor(url.port, kavya.email));
      },
      steps: [
        say('The email is called Reset your DOSA password. Its link opens this page: Set a new password.'),
        act(async (t) => {
          const rules = t.page.getByText('Use at least 12 characters');
          await expect(rules).toBeVisible();
          await t.moveTo(rules);
          await t.ring(rules);
        }),
        say(
          'The new password needs at least twelve characters, with a letter and a number.',
          'Saving it signs her out anywhere she is still signed in.'
        ),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.getByLabel('New password'), kavyaNewPassword);
          await t.type(t.page.getByLabel('Confirm password'), kavyaNewPassword);
          const button = t.page.getByRole('button', { name: 'Reset password' });
          await t.moveTo(button);
          await t.ring(button, 4);
        }),
        say('She types it twice. Reset password saves it, and then she signs in with her new password.'),
        act(async (t) => {
          await t.unring();
          const again = t.page.getByRole('link', { name: 'Request another reset link' });
          await t.moveTo(again);
          await t.ring(again, 4);
        }),
        say('If the link has expired, or was already used, Request another reset link starts again.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Read Invalid email or password, and checked the email and Caps Lock',
    'Opened Can’t sign in? and found who to contact',
    'Reset a password from Users while email is off, and passed it on privately',
    'Signed in with the new password',
    'Asked for a one-time reset link once email is on'
  ],
  outro: [
    'In this video, you saw what to do when you cannot sign in, how the administrator resets a password, and how the emailed reset link works.',
    'Never share your password, and when in doubt, contact your administrator.'
  ],
  next: { n: 36, title: 'Audit log and backups' }
});
