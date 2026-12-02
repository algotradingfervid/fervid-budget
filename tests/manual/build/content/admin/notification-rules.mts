import { page, prose, section, subsection, shot, steps, note, warning, tip, table, fields, faq } from '../../schema.mts';

export default page({
  section: 'admin',
  slug: 'notification-rules',
  title: 'Notification rules and email',
  summary: 'Deciding who is told what, and pointing the product at a mail server.',
  blocks: [
    prose(`The product announces 33 things that can happen to a request. Each announcement has a rule
       behind it saying who is told and what the message says, and this screen is where those rules
       live.

       The sub-line states how the screen works: the person who must act next is always told in the
       app; you choose who else is told, and whether an email goes out too. There is no switch that
       turns the in-app notification off, and nobody gets an email until you switch that event on.
       Who is told — in the app and by email alike — is the audience you tick on each rule.`),

    note(`This is not the same screen as the bell in your own sidebar. **Notification rules** is the
       editor; [Notifications](page:getting-started/notifications) is your own centre, showing what
       the product has told you.`, `Two different screens`),

    section(`Email delivery`),

    shot('admin/notification-rules', `The rules screen. Mail settings at the top, then one row per event.`),

    prose(`Nothing is emailed anywhere until the product knows about a mail server. The **Email
       delivery** block at the top is where you tell it.`),

    note(`Email is set up only when an SMTP host is saved here **and** that host is on the server's
       \`FERVID_SMTP_ALLOWED_HOSTS\` list, which is empty unless whoever runs the server fills it in.
       Until then the top of **Email delivery** says "Email is off: no mail server is set up, so
       notifications are shown in the app only.", or, when a saved host is not on the list, names that
       host and says it is not in \`FERVID_SMTP_ALLOWED_HOSTS\`. The failed-email list says "Email is
       off, so these can't be retried; dismiss them, or set up a mail server first." While email is off the product queues no email at
       all: every event and reminder is shown in the app only, the per-event **Email** switches have no
       effect, **Sign-in help** offers no reset link, and emails that failed earlier can be dismissed
       but not retried. Nothing piles up to fail, and nothing is
       held back to go out later: once email is set up, it starts with the next event.`, `Email is off until it is set up`),

    note(`Only the built-in **Admin** can change the email delivery settings: the SMTP server, sender,
       base URL and management copy list. Anyone else who can edit notification rules sees these
       fields read-only, with no **Save email settings** button, and a save is refused with "Only the
       Admin can change the email delivery settings". They can still switch each event's email on or
       off, choose who it goes to, and edit its message.`, `Admin only`),

    fields([
      { name: `SMTP host`, required: false, note: `The mail server. The placeholder shows the shape — \`smtp.example.com\`. The host must be one the person who runs the server has allowed; any other is refused with "SMTP host must be authorized in FERVID_SMTP_ALLOWED_HOSTS by the server operator."` },
      { name: `Port`, required: false, note: `The port the mail server listens on: 587 (STARTTLS) or 465 (TLS). Blank, as it shows until one is saved, means 587.` },
      { name: `Username`, required: false, note: `The account the product authenticates as.` },
      { name: `From name`, required: false, note: `The display name on the messages the product sends.` },
      { name: `From address`, required: false, note: `The address the messages come from.` },
      { name: `Base URL for links`, required: false, note: `Where the product is reachable, so the links inside an email go somewhere. The placeholder is \`https://budget.example.com\`. It must start with \`https://\`; plain \`http://\` is accepted only for localhost, 127.0.0.1 or [::1].` },
      { name: `Management copy list`, required: false, note: `Comma-separated addresses. The hint says exactly when they are used: "Copied on approvals and on urgent requests once they are approved."` },
    ]),

    warning(`There is no password field on this screen, and its absence is deliberate. The mail server
       password is set on the server by whoever installed DOSA (the deployment guide names the
       setting) and is never stored in the database. If mail is not going out and everything here
       looks right, that password is the first thing to check with whoever runs the server.`, `Where the password lives`),

    steps([
      { text: `Fill in the mail server fields.` },
      { text: `Select **Save email settings**.` },
      { text: `Type an address in **Send a test email to** and select **Send a test email**.`, note: `Your own address is filled in already. A successful send reports "Test email sent to …" with the address. A failure reports "The test email could not be sent. Check the operator SMTP configuration and server logs." rather than pretending it worked; the mail server's own error goes to the server log, not to the screen.` },
    ]),

    tip(`Send the test before you enable email on any event. A test that fails costs you nothing;
       forty-six events quietly failing to deliver costs you a week of people saying they were
       never told.`),

    section(`The events`),

    prose(`The table below the mail settings has one row per event. There are 35 of them.`),

    table(
      [`Column`, `What it shows`],
      [
        [`Event`, `The event in words, with its internal name underneath — \`request_submitted\` and so on.`],
        [`In-app`, `Always \`On\`. It is a fixed pill, not a control, because in-app delivery always fires and a switch that did nothing would be a lie.`],
        [`Email`, `\`On\` or \`Off\` for this event.`],
        [`Goes to`, `Who is told, in words, built from the rule's three audience tick boxes: \`Approver\`, \`Requester + approver\`, \`Approver + the accountant holding it (all of Accounts if nobody holds it)\`, and so on. It changes as soon as you save a different audience. It reads \`Nobody\` with every box clear, or \`Only the fixed addresses\` when its email is on and it still has To or Cc addresses.`],
        [`Fixed To / CC`, `Any addresses this event always emails on top of the audience, To and Cc separated by a slash, or an em dash.`],
        [`Edit`, `Opens the rule editor for that event. Without permission to edit notification rules, this cell shows an em dash.`],
      ],
    ),

    subsection(`What the 46 events are`),

    table(
      [`Event`, `Internal name`, `Goes to`],
      [
        [`Request submitted`, `\`request_submitted\``, `Approver`],
        [`Request edited before approval`, `\`request_edited\``, `Approver`],
        [`Returned for correction`, `\`request_returned\``, `Requester`],
        [`Rejected`, `\`request_rejected\``, `Requester`],
        [`Approved`, `\`request_approved\``, `Requester + Accounts group`],
        [`Urgent request raised`, `\`request_urgent\``, `Approver while pending + Accounts group once approved`],
        [`Put on hold`, `\`request_on_hold\``, `Requester`],
        [`Cancellation requested`, `\`request_cancellation_requested\``, `Approver + the accountant holding it (all of Accounts if nobody holds it)`],
        [`Payment recorded and settled`, `\`payment_settled\``, `Requester + approver`],
        [`Partial payment sent for review`, `\`payment_partial_review\``, `Approver`],
        [`Pending reminder`, `\`reminder_pending\``, `Approver`],
        [`Stale reservation`, `\`reminder_stale_reservation\``, `Assigned accountant`],
        [`Withdrawn by the requester`, `\`request_withdrawn\``, `Approver`],
        [`Raised again after a rejection`, `\`request_reraised\``, `Approver`],
        [`Hold lifted`, `\`request_unheld\``, `Requester`],
        [`Reservation released`, `\`reservation_released\``, `Requester + approver`],
        [`Reservation handed to someone else`, `\`reservation_reassigned\``, `Requester + approver. The new holder hears *Assigned for payment* instead, and the previous holder *Reservation handed on — previous holder told*.`],
        [`Partial payment accepted`, `\`payment_partial_accepted\``, `Requester + the accountant holding it (all of Accounts if nobody holds it)`],
        [`Concern raised about a partial payment`, `\`payment_partial_concern\``, `The accountant holding it (all of Accounts if nobody holds it)`],
        [`Cancellation accepted`, `\`request_cancellation_accepted\``, `Requester + the accountant holding it (all of Accounts if nobody holds it)`],
        [`Cancellation declined`, `\`request_cancellation_declined\``, `Requester + the accountant holding it (all of Accounts if nobody holds it)`],
        [`Sent to a different approver`, `\`approval_reassigned\``, `Approver`],
        [`Cancelled by the approver`, `\`request_cancelled\``, `Requester + Accounts group`],
        [`Verbal approval recorded`, `\`request_verbal_approval\``, `Approver + those who may pay on a verbal approval`],
        [`Paid on verbal approval — approval to record`, `\`approval_to_record\``, `Approver (never the requester)`],
        [`Approved — Accounts review needed`, `\`accounts_review_needed\``, `Accounts Managers`],
        [`Assigned for payment`, `\`request_assigned\``, `Assigned accountant`],
        [`Sent back from Accounts review`, `\`request_sent_back\``, `Requester + approver`],
        [`Accounts review reminder`, `\`reminder_accounts_review\``, `Accounts Managers`],
        [`Hold answered`, `\`request_hold_answered\``, `Those in Accounts who may lift the hold`],
        [`Balance closed unpaid`, `\`payment_balance_closed\``, `Requester + approver`],
        [`Approval to record reminder`, `\`reminder_approval_to_record\``, `Approver`],
        [`Balance kept payable`, `\`payment_balance_payable\``, `Requester + Accounts group`],
        [`Payment reversed`, `\`payment_reversed\``, `Requester + approver`],
        [`Vendor bank details changed`, `\`vendor_bank_changed\``, `Accounts Managers and administrators. It links to the vendor only for readers who may open the vendor page, and stops showing for anyone who can no longer see bank details.`],
        [`Verbal approval disputed`, `\`verbal_approval_disputed\``, `Accounts group, Accounts Managers and administrators`],
        [`Withdrawn after a verbal approval — do not pay`, `\`request_withdrawn_verbal\``, `Those told it could be paid on a verbal approval`],
        [`Installment paid`, `\`payment_installment_paid\``, `Requester`],
        [`Balance back for Accounts review`, `\`accounts_review_balance\``, `Accounts Managers`],
        [`Payment reversed — told to Accounts`, `\`payment_reversed_accounts\``, `Payer + accountant who held it`],
        [`Comment added`, `\`request_comment\``, `Requester + approver + assigned accountant (never the comment's author)`],
        [`Moved to a different approver — previous approver told`, `\`approval_moved_away\``, `The approver it left`],
        [`Sent to a different approver — requester told`, `\`approval_reassigned_requester\``, `Requester`],
        [`Verbal approval no longer stands — do not pay on it`, `\`verbal_approval_lapsed\``, `Those told it could be paid on a verbal approval`],
        [`Payment reversed — back to the approver to decide again`, `\`payment_reversed_review\``, `Approver (always told)`],
        [`Reservation handed on — previous holder told`, `\`reservation_moved_away\``, `The accountant who held it before. The \`{{holder}}\` token names who holds it now.`],
      ],
      `The event catalogue, in the order the screen lists it. The "Goes to" column is the audience each rule starts with; it changes when you tick a different one. It names the usual audience: some events narrow it by the request's state at the time, such as an urgent request telling the approver only while it is pending.`,
    ),

    section(`Editing one rule`),

    shot('admin/notification-rule-sheet', `The editor for one event, opened on Request submitted.`),

    steps([
      { text: `Select **Edit** on the event’s row.` },
      { text: `Tick **Also send an email for this event** if you want mail as well as the in-app notification.`, note: `Leaving it clear does not silence the event. The in-app notification still fires.` },
      { text: `Choose the audience under **Who it goes to**.`, note: `Three tick boxes: **The requester**, **The approver** and **The Accounts group**. They are resolved per request, so "the approver" means whoever is actually approving that one. They decide who gets the in-app notification as well as the email. The person who must act next is always ticked and cannot be cleared: the approver on Request submitted, edited, raised again, sent to a different approver, cancellation requested, partial payment sent for review, approval to record and sent back from Accounts review; the requester on Returned for correction and Put on hold; the accountant on Assigned for payment and Concern raised. You can add other recipients to those. On **Paid on verbal approval — approval to record** **The requester** is never ticked and cannot be: the notice asks the approver who gave the verbal approval to record it. One action tells each person once: when it raises two notices for the same person, they get only the more specific one (a requester answering a hold tells the accountant "hold answered", not a comment as well; a withdrawal after a verbal approval tells those who may pay on it "do not pay", not the plain withdrawal as well; an edit that moves the approver tells the new approver "edited and re-sent", not "reassigned" as well).` },
      { text: `Add fixed addresses in **Always also send To** and **Always copy (Cc)** if the event has a standing audience.`, note: `Email addresses separated by commas, with no display names. These are added to the email audience above rather than replacing it; they get no in-app notification. A malformed address is refused, for example "Always copy (Cc) contains an invalid email address; enter addresses such as name@example.com separated by commas". Only the built-in Admin can change these two fields; for anyone else they are read-only, and a change is refused with "Only the Admin can change who an event always emails (To and Cc)".` },
      { text: `Edit the **Subject** and the **Message**.` },
      { text: `Select **Save rule**.`, note: `The panel closes and the row updates. **Cancel** abandons the change.` },
    ]),

    subsection(`Writing the subject and message`),

    prose(`The wording is yours. Placeholders in double braces are replaced with the request’s own
       values when the message goes out. The eighteen available are listed under the message box on
       the screen itself:`),

    table(
      [`Placeholder`, `What it becomes`],
      [
        [`\`{{number}}\``, `The request number.`],
        [`\`{{amount}}\``, `The amount asked for.`],
        [`\`{{approved_amount}}\``, `The amount actually approved.`],
        [`\`{{payee}}\``, `Who is being paid.`],
        [`\`{{requester}}\``, `Who raised it.`],
        [`\`{{approver}}\``, `Who is deciding it.`],
        [`\`{{actor}}\``, `Who did what the notice reports, such as who rejected it: the approver, or an administrator rejecting a returned request. In a reminder, nobody acted, so it names the approver.`],
        [`\`{{project}}\``, `The project.`],
        [`\`{{head}}\``, `The expense head.`],
        [`\`{{purpose}}\``, `What the request is for.`],
        [`\`{{status}}\``, `Where the request has got to, in the words the screens use, such as \`Awaiting approval\` or \`Accounts review\`.`],
        [`\`{{needed_by}}\``, `The required-by date.`],
        [`\`{{submitted_on}}\``, `When it was submitted.`],
        [`\`{{processing_on}}\``, `When it was taken for processing.`],
        [`\`{{paid_amount}}\``, `What has actually left the bank against the request — every payment recorded on it so far, installments included. Empty until the first payment is recorded.`],
        [`\`{{paid_on}}\``, `The date of the most recent payment recorded against it.`],
        [`\`{{bank_amount}}\``, `The part of the amount paid that was transferred to the bank.`],
        [`\`{{deductions}}\``, `What was withheld from the payment, by kind, such as \`₹2,000.00 TDS + ₹500.00 GST\`, or \`none\`.`],
        [`\`{{after_decline}}\``, `For the Cancellation declined notice: where the decline sent the request, such as back on hold waiting on the requester, back with the accountant holding it, back in Accounts review, or approved again.`],
        [`\`{{link}}\``, `A link straight to the request, built from the Base URL above. Only the email shows it: the in-app row leaves the address out, because the row itself opens the request. A line that is just the address, or a label such as "Open it:" and the address, is dropped there; an address in the middle of a sentence reads "this request".`],
      ],
    ),

    note(`Anything else in double braces is rejected when you save. The editor reopens with what you
       typed and a "That did not save" banner naming the bad field, for example
       \`Unknown template field(s): amout.\` A typo cannot reach an inbox as an empty gap that nobody
       can debug afterwards — it fails here, while you are looking at it.`, `A typo fails on save`),

    tip(`Always put \`{{link}}\` in the message. An email telling somebody a request needs them, with
       no way to open it, is an email that generates a reply asking where it is.`),

    faq([
      { q: `Can I turn off in-app notifications for an event?`, a: `No. The In-app column is a fixed \`On\` pill rather than a switch. Email is the only per-event delivery choice.` },
      { q: `Nothing is arriving by email.`, a: `First look for "Email is off" at the top of **Email delivery**: while it shows, no email is sent by design. Otherwise check three things in order: the mail server settings save, the **Send a test email** result, and whether the event itself has **Email** switched on.` },
      { q: `The test email failed and the message does not say why.`, a: `The screen only reports that the send failed. The mail server's actual error is written to the server log, so ask whoever runs the server to look there, and to check the mail server password set on the server at the same time.` },
      { q: `A workflow action happened but nobody was told.`, a: `Delivery failures never fail the action itself — an approval succeeds whether or not the email goes. The in-app notification is written before any email is attempted, so check the recipient’s notification centre before you conclude nothing fired.` },
      { q: `Who is in "the Accounts group"?`, a: `Everybody whose roles carry the payment **Process** permission and who is allowed to see the request. For events about one accountant's work — a cancellation request, a stale reservation, a reservation handed over, a partial payment accepted or queried, a cancellation accepted or declined — it means the accountant holding the request instead, and falls back to the whole group only when nobody holds it. It is not a list you maintain here — you change it by changing roles on [Roles and permissions](page:admin/roles-and-permissions) or by changing who holds them on [People and accounts](page:admin/people).` },
    ]),

    section(`Password recovery delivery`),

    prose(`Email reset needs an SMTP host that the server's \`FERVID_SMTP_ALLOWED_HOSTS\` list allows,
       a from address, and a trusted Base URL (HTTPS, or loopback HTTP for local development). The
       **Sign-in help** page offers email recovery only when all three hold; otherwise it points users
       to their administrator. Reset links are single-use, expire after 30 minutes, and replacing the
       password revokes existing sessions. Keep the Base URL correct so recovery links reach the
       intended deployment.

       When whoever runs the server sets the \`FERVID_BASE_URL\` environment variable, reset links and
       the links in notification emails are built from it, and the **Base URL for links** on this
       screen is not used for them. If that variable is not a usable address, emailed reset is off,
       the server logs a warning naming it, and notification links fall back to the Base URL saved here.

       Two warnings can appear at the top of **Email delivery**. The first says email is off: no SMTP
       host is saved, or the saved one is not in \`FERVID_SMTP_ALLOWED_HOSTS\`, so notifications are
       shown in the app only, no email is queued or sent, and Sign-in help does not offer reset links.
       When a host is saved, the warning names it; to send email, ask the operator to allow the host,
       or save one they allow.

       The second appears when an SMTP host is saved but no site address is known: it says no base URL
       is set, or, when the operator set \`FERVID_BASE_URL\` to an address that cannot be used, that it
       is not usable and no base URL is saved here. Links in emails are then bare paths a mail client
       cannot open. Enter the site address under **Base URL for links**, or ask the operator to fix
       \`FERVID_BASE_URL\`.`),
  ],
});
