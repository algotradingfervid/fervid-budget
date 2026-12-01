import { page, prose, section, shot, steps } from '../../schema.mts';

export default page({
  section: 'getting-started',
  slug: 'signing-in',
  title: 'Signing in',
  summary: 'Sign in, recover access, and return to the page you were opening.',
  blocks: [
    section(`Sign in`),

    shot('shared/login', `The sign-in screen: **Email**, **Password** and **Login**, with the **Can't sign in?** link beneath.`),

    steps([
      { text: `Open your organisation's Fervid Budget address.` },
      { text: `Enter your account email and password.` },
      { text: `Select **Login**.` },
    ]),

    prose(`If you came from a protected page, successful sign-in returns you to that page when your
       roles allow you to open it. Otherwise your home screen opens. If the page you were heading
       for is one your account may not open, Home opens with the note "You’re signed in. The
       requested page isn’t available to your account, so we’ve opened Home." Invalid credentials
       use a general error without identifying which field was wrong.`),

    shot('shared/login-rejected', 'A refused sign-in. The message reads "Invalid email or password", whichever of the two was wrong.'),

    section(`Can't sign in?`),

    prose(`Select **Can't sign in?** on the login page. If email recovery is configured, request a
       reset using your account email. The response does not reveal whether an account exists. An
       eligible account receives a single-use reset link valid for 30 minutes; resetting the
       password also signs out existing sessions.

       If email recovery is unavailable or the message does not arrive, the help page names your
       administrator/operator contact. Use your organisation's usual support channel when the
       displayed address is local-only. An administrator can set a new password from Users.

       A wrong password does not lock your account. The product counts wrong passwords: 30 from
       one network, or 10 for one account, in 15 minutes stop sign-in on browsers that have never
       signed in to that account. The sign-in page then says why and how long to wait, for
       example "Too many wrong passwords for this account. Use a device you have signed in on
       before, or wait 15 minutes and try again." A laptop or phone you have signed in on before
       is never stopped by anyone else's wrong passwords.`),

    section(`Change your password`),

    steps([
      { text: `Select **Change password** under your name in the sidebar. On a phone or tablet it is in the **More** sheet, above **Log out**.` },
      { text: `Type your **Current password**, then the **New password** twice.`, note: `At least 12 characters, with at least one letter and one number, and different from your current password.` },
      { text: `Select **Change password**.`, note: `You stay signed in on this browser. Every other device and browser you are signed in on is signed out, and any reset link you asked for stops working.` },
    ]),

    prose(`A refused change shows the form again, empty, with the reason at the top: "Your current
       password is not correct.", "The new password and its confirmation do not match.", "Choose a
       new password that is different from your current one." or one of the password rules. After
       five wrong current passwords in 15 minutes the page answers "Too many wrong current
       passwords. Wait 15 minutes and try again." until the 15 minutes are up. Wrong current passwords are recorded in the audit
       trail as **Password change failed**; a change is recorded as **Password changed**.`),

    section(`Access depends on roles`),

    prose(`Successful sign-in does not grant access to every screen. Your menu and records depend on
       your roles and their data scopes. Ask an administrator about missing access.`),

    section(`Shared computers`),

    prose(`Use **Log out** when finished. It signs you out on every device and browser you are signed
       in on, not only the one in front of you. Do not share reset links or leave a signed-in
       browser open for other people.`),
  ],
});
