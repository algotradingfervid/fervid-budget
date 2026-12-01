import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { admin, person } from './story';
import { companyAfter } from './state';
import { wrongPassword, tempPassword, vikramOwnPassword } from './state-35';

/** Video 35 — the script with its reasons is scripts/35-forgot-your-password.md. */

const vikram = person('vikram');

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
    'For everyone, and for administrators: what to do when you cannot sign in, how the administrator sets a temporary password, and how you change your own password.',
  bullets: [
    'What a wrong password looks like, and where to get help',
    'How the administrator sets a temporary password from Users',
    'Changing your own password on the Change password page'
  ],
  intro: [
    'Welcome to Using DOSA day to day.',
    'This video is for everyone who signs in to DOSA, and for the administrators who help them.',
    'You will see what to do when you cannot sign in, how the administrator gets you back in, and how you change your own password.'
  ],
  setup: (page) => companyAfter(page, 8),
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
          'Only wrong passwords count against you.',
          'After many wrong passwords in a short time, DOSA stops sign-in for a while, with a message such as: Too many wrong passwords for this account.',
          'The message tells you how many minutes to wait, or to use a computer or phone you have signed in on before.'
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
          'No reset email can be sent. Your administrator can get you back in without email.'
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
      title: 'The administrator sets a temporary password',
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
          const email = sheet.getByLabel('Sign-in email');
          await expect(email).toHaveValue(vikram.email);
          await t.moveTo(email);
          await t.ring(sheet.locator('.field', { has: t.page.getByLabel('Sign-in email') }));
        }),
        say(
          'At the top is Sign-in email.',
          'If an address was typed wrong when someone was added, the administrator can correct it here.',
          'Saving a new address signs the person out everywhere, and they then sign in with the new one.'
        ),
        act(async (t) => {
          await t.unring();
          const sheet = t.page.locator('.overlay:not([hidden])').filter({ hasText: vikram.name });
          const field = sheet.locator('.field', { has: t.page.getByLabel('Reset password') });
          await t.moveTo(sheet.getByLabel('Reset password'));
          await t.ring(field);
        }),
        say(
          'Vikram’s address is right, so Priya leaves it. Near the bottom is Reset password. Left blank, the password stays as it is.',
          'She types a temporary password: at least twelve characters, with a letter and a number.'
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
          'Priya tells him the temporary password privately, by phone or in person. Never in a group chat.'
        )
      ]
    },
    {
      title: 'Signing in with the temporary password',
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
        act(async (t) => {
          await t.unring();
          const link = t.page.locator('aside.sidebar a.side-account');
          await expect(link).toHaveText('Change password');
          await t.scrollTo(link);
          await t.moveTo(link);
          await t.ring(link, 4);
        }),
        say(
          'Priya knows this temporary password, so Vikram changes it straight away to one only he knows.',
          'Change password is at the bottom of the menu, just under his name.'
        ),
        act((t) => t.unring())
      ]
    },
    {
      title: 'Changing your own password',
      steps: [
        act(async (t) => {
          await t.click(t.page.locator('aside.sidebar a.side-account'));
          await expect(t.page.getByRole('heading', { name: 'Change password' })).toBeVisible();
          const sub = t.page.locator('.page-banner .sub');
          await t.moveTo(sub);
          await t.ring(sub);
        }),
        say(
          'This is the Change password page. Everyone in DOSA has it, and you can use it at any time.',
          'The new password needs at least twelve characters, with a letter and a number.'
        ),
        act(async (t) => {
          await t.unring();
          await t.type(t.page.getByLabel('Current password'), tempPassword);
        }),
        say('First he types his current password. That is the temporary one from Priya.'),
        act(async (t) => {
          await t.type(t.page.getByLabel('New password', { exact: true }), vikramOwnPassword);
          await t.type(t.page.getByLabel('Confirm new password'), vikramOwnPassword);
          const button = t.page.getByRole('button', { name: 'Change password' });
          await t.moveTo(button);
          await t.ring(button, 4);
        }),
        say(
          'Then his new password, twice, so a typing mistake cannot lock him out.',
          'He selects Change password.'
        ),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('button', { name: 'Change password' }));
          const notice = t.page.getByText('Your password has been changed.');
          await expect(notice).toBeVisible();
          await t.moveTo(notice);
          await t.ring(notice);
        }),
        say(
          'DOSA says: Your password has been changed.',
          'He stays signed in on this computer. Anywhere else he was signed in, he is signed out.'
        ),
        say(
          'If the current password is typed wrong, DOSA says so, and nothing changes.',
          'Keep your password to yourself, and do not write it where others can see it.'
        ),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Read Invalid email or password, and checked the email and Caps Lock',
    'Opened Can’t sign in? and found who to contact',
    'Set a temporary password from Users, and passed it on privately',
    'Signed in with the temporary password',
    'Changed it on the Change password page'
  ],
  outro: [
    'In this video, you saw what to do when you cannot sign in, how the administrator gets you back in, and how to change your own password.',
    'Never share your password, and when in doubt, contact your administrator.'
  ],
  next: { n: 36, title: 'Audit log and backups' }
});
