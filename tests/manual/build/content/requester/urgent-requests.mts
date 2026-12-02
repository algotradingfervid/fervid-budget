import { page, prose, section, shot, steps, note, warning, tip, table, faq } from '../../schema.mts';

export default page({
  section: 'requester',
  slug: 'urgent-requests',
  title: 'Marking a request urgent',
  summary: 'When to flag a request as urgent, and what it changes for the people downstream.',
  blocks: [
    prose(
      `Urgency is a flag you set as you raise a request. It does not shorten the route or skip anybody:
       the same approver still decides, and Accounts still pays. What it changes is where the request
       sits in other people's lists and how loudly they are told about it.`,
    ),

    section('Setting it'),
    steps([
      {
        text: 'On the request form, find **Mark this urgent** in the **Amount and timing** fieldset.',
        note: 'The hint beneath reads: *Urgent requests follow the same approval rules. Your approver is notified at once, and Accounts once it is approved.*',
      },
      {
        text: 'Tick the box.',
        note: 'A field appears below it: **Why is it urgent**, carrying a red asterisk.',
      },
      {
        text: 'Say why, in one line.',
        note: 'The placeholder shows the register expected: *Supply stops if this is not cleared by Monday.*',
      },
    ]),
    warning(
      `Leave the reason empty and the form comes back with \`Say why this is urgent.\` The reason is
       not decoration — it is what the approver reads before deciding whether to drop what they are
       doing.`,
    ),

    section('What it changes'),
    shot('requester/urgent-request', 'An urgent request. The red Urgent flag sits ahead of the status, and the reason is written into the Urgency row.'),
    table(
      ['Where', 'What urgency does'],
      [
        ['**My requests**, and the approver’s queue', 'Urgent requests sort to the top of the list, ahead of everything else, whatever their age.'],
        ['Each card in a list', 'A red **Urgent** pill appears in front of the status pill.'],
        ['The request itself', 'The same red **Urgent** pill sits before the status, and **Urgency** reads *Urgent —* followed by your reason, instead of *Normal*.'],
        ['Notifications', 'The urgent event has its own notification, addressed to the approver when you submit and to Accounts when the request is approved. Ticking the box later, on the edit form, sends your approver no urgent notification — only the ordinary one about the edit — though Accounts are still told when it is approved.'],
      ],
    ),
    note(
      `Whether that notification also arrives as an email depends on your administrator: every event
       writes an in-app notification unconditionally, and sends email only if that event has been
       switched on and a mail server is configured. See
       [Notification rules and email](page:admin/notification-rules).`,
    ),

    section('What it does not change'),
    prose(
      `Nothing about the decision. An urgent request needs the same approver, obeys the same
       validation, and can be returned or rejected exactly like any other. It does not raise the
       amount anybody may approve, and it does not let a request skip the accounts queue.`,
    ),
    tip(
      `If a request truly cannot wait, mark it urgent *and* talk to your approver. The flag moves it up
       a list; it does not make anybody read the list.`,
    ),

    section('Changing your mind'),
    prose(
      `While the request is still yours to edit, the edit form carries the same checkbox — labelled
       **Marked urgent** there — and the reason field beneath it. Untick it to drop the flag, or tick
       it to add one. The change is recorded in the request's history as *Urgency* moving between
       \`Urgent\` and \`Normal\`, so nobody has to guess whether it was always flagged.`,
    ),

    section('A verbal approval'),
    prose(
      `When your approver is away and has said yes by phone, in person or by message, you can record
       that on the urgent request with **Record verbal approval**: how they gave it and on which day.
       Accounts may then pay it before the approval is in the app, and your approver records it when
       they are back. The request keeps the name of the person who gave the verbal approval, whoever
       its approver is later.`,
    ),
    table(
      ['If you', 'What happens to the verbal approval'],
      [
        ['Change the amount, the vendor or payee, the approver, the project, the head, the type or the statutory project lines', 'It no longer stands: it was given for the request as it was. The history says so, under the edit, and Accounts can no longer pay on it. Ask your approver again.'],
        ['Change only the purpose, the dates or the documents', 'It is kept.'],
        ['Withdraw the request', 'The people who may pay on a verbal approval are told it was withdrawn and must not be paid.'],
        ['(Not you) Your approver is deactivated or loses the right to approve', 'It no longer counts: a verbal approval counts only from someone who may approve the request now. Accounts cannot pay on it, you cannot record another one, and the people told they may pay are told it no longer stands. The request waits for an administrator to reassign it, and then for an approval in the app: it is not paid on a verbal approval again, even if your approver is reactivated.'],
      ],
    ),
    prose(
      `A verbal approval also stops counting when something outside the request changes: an
       administrator switches urgency off, or your approver is deactivated or can no longer approve
       it. Accounts are told not to pay on it, the request's history says why, and it then waits for
       an approval in the app. This is for good: switching urgency back on or bringing the approver
       back does not make it payable on a verbal approval again, and no new verbal approval can be
       recorded on it. If your approver says they never gave the verbal approval, the request is never
       paid on a verbal approval again, and neither is a copy made with **Raise it again**.`,
    ),

    section('When urgency is switched off'),
    prose(
      `Urgency is configurable, and an administrator can set it three ways. You will only ever see one
       of them, so it is worth knowing which you are looking at.`,
    ),
    table(
      ['Setting', 'What you see on the form'],
      [
        ['**Requires a reason** — the default', '**Mark this urgent**, and a required **Why is it urgent** field once ticked.'],
        ['**Free to mark, no reason**', '**Mark this urgent** on its own, with no reason field.'],
        ['**Disabled**', 'No checkbox at all. A request submitted as urgent anyway is refused with `Urgent requests are switched off.`'],
      ],
      'Set on the [Configuration](page:admin/configuration) screen, under **Urgency** → **Marking a request urgent**.',
    ),

    faq([
      {
        q: 'Everything I raise is urgent. Should I tick it every time?',
        a: `No. Urgency works by contrast — when every request carries the flag, the flag stops telling
            anybody anything, and the approver is back to reading dates.`,
      },
      {
        q: 'I forgot to mark it urgent.',
        a: `Edit the request while it is still awaiting approval and tick the box. If it has already
            been approved, it is locked — talk to Accounts instead.`,
      },
      {
        q: 'Does urgent mean it gets paid first?',
        a: `It puts the request at the top of the queues people work from, which usually means sooner.
            It is not a rule the product enforces, and Accounts still work in the order they choose.`,
      },
    ]),
  ],
});
