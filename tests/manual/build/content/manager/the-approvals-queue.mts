import { page, prose, section, shot, table, note, tip, faq } from '../../schema.mts';

export default page({
  section: 'manager',
  slug: 'the-approvals-queue',
  title: 'The approvals queue',
  summary: 'Everything waiting on you, split by the kind of decision it needs.',
  blocks: [
    prose(
      `**Approvals** in the sidebar opens your queue. The number beside it is the sum of the three
       numbers on the line under the queue's heading: requests to approve, cancellations to
       decide and partial payments to review. So the sidebar tells you whether there is anything
       to do without your opening the screen.

       The queue is headed *Waiting on you*, and the line under the heading counts three kinds of
       work separately — how many there are to approve, how many cancellations there are to decide,
       and how many partial payments there are to review.`,
    ),
    shot('manager/approvals-to-approve', 'The queue on its first tab. Each row is one request, urgent ones first.'),

    section('The four tabs'),
    prose(
      `The tabs divide the queue by what has already happened to the request, not by project or
       amount. The count beside each tab is live and honours whatever you have typed into the search
       box.`,
    ),
    table(
      ['Tab', 'What it holds', 'The statuses behind it'],
      [
        ['**To approve**', 'Requests waiting on your decision. This is where the work is.', '`pending`'],
        ['**Cancellations**', 'Approved requests whose raiser has asked you to cancel them.', '`cancellation_requested`'],
        ['**Partial review**', 'Requests Accounts paid less than you approved, waiting for your decision on the balance.', '`partial_review`'],
        ['**Decided**', 'Your history: every request you approved, rejected, returned or cancelled, whatever has happened to it since.', 'Any status. Each card shows where the request is now'],
      ],
    ),
    shot('manager/approvals-cancellations', 'The Cancellations tab. Each row is somebody asking you to undo an approval.'),
    shot('manager/approvals-decided', 'The Decided tab: what you approved, what you rejected, what was cancelled.'),
    note(
      `**Decided** keeps a request once you have decided it, even after Accounts takes it, pays it
       or sends it back to someone else, and even after you return it to its requester. A request
       you approved on a verbal approval joins it once you record your approval. The only requests
       left out are those waiting on you again: those are on the other tabs, so nothing is listed
       twice.`,
    ),

    section('Paid on your verbal approval'),
    prose(
      `When Accounts pays an urgent request on a verbal approval in your name, it appears on
       **To approve** with *Paid on … on your verbal approval. Record your approval.* Open it and
       choose one of two things.`,
    ),
    table(
      ['Choose', 'What happens'],
      [
        ['**Record approval**', 'Your approval goes on the history, with how many days after payment it was recorded.'],
        ['**I did not approve this**', 'Say what happened (the note is required). The request is marked **Verbal approval disputed**, and Accounts, the Accounts Managers and the administrators are told at once. If nothing is paid on it, it comes straight back to you as an ordinary request awaiting your approval in the app. If money was paid, that stays recorded, nothing more is paid on it, and reversing the payment brings it back to you. Either way it can never be paid on a verbal approval again, by anyone, and the dispute stays on the request.'],
      ],
    ),
    note(
      `Only the person who gave a verbal approval can record it, so its approval cannot be
       reassigned to somebody else: the refusal reads *… gave the verbal approval this request was
       paid on, so only … can record it. It cannot be reassigned.* If that person has left and their
       account is deactivated, an administrator can reassign it, and the new approver records it in
       their place. If the payment was reversed, the request reads *Verbal approval given; payment
       reversed* until it is paid again.`,
    ),

    section('Partial reviews'),
    prose(
      `When Accounts pays less than you approved, the request lands on the **Partial review** tab.
       Selecting the row opens the request; the control there reads **Decide the partial payment**.
       You can also follow the notification the product sends you.
       [Reviewing a shortfall](page:manager/shortfall-review) covers the decision.`,
    ),

    section('Only your rows'),
    prose(
      `The queue is scoped to you by name — it lists requests whose approver is you, and nothing
       else. This is not a matter of how much of the product your account can otherwise see: an
       administrator with the run of every screen still sees only their own rows on this one.

       If a colleague says a request is waiting and it is not in your queue, it was routed to
       somebody else. Open it from **My requests** and read the **Approver** field.`,
    ),

    section('Reading a row'),
    prose(
      `The queue is a list of cards rather than a table, so each row carries the same handful of
       facts rather than a grid of columns.`,
    ),
    table(
      ['On the card', 'What it is'],
      [
        ['`PR-2026-000287`', 'The request number. It never changes, whatever happens to the request.'],
        ['The amount on the right', 'The amount that was *asked for*. Once you approve a smaller figure the card still shows what was requested.'],
        ['The bold line', 'The short title the requester gave it.'],
        ['**! Urgent**', 'Present only when the requester flagged it. Urgent rows sort to the top.'],
        ['**Recoverable**', 'Present only when the money is expected back, followed by the category where there is one.'],
        ['The grey line', 'The request type, then project and head, then the invoice number where there is one.'],
        ['The status pill', 'Where the request stands: **Awaiting approval**, **Cancellation requested**, **Partial — manager review** (or **Partial — under discussion** once you have raised a concern), **Approved — awaiting payment**, **Rejected — final** or **Cancelled**. An approved request Accounts has put on hold still shows **Approved — awaiting payment** here.'],
        ['The line on the right', 'Who is holding it up. On the first three tabs that reads **Waiting on you** (or *Waiting on you and Accounts* while a concern you raised is unanswered); on **Decided** it names whoever acts next.'],
      ],
    ),
    prose(
      `Within a tab, urgent requests come first and then the oldest, so the row at the top is the one
       that has been waiting longest. Select any row to open the request in full.`,
    ),

    section('Searching and exporting'),
    prose(
      `The **Search** box matches the request number, the payee, the invoice number, the purpose,
       the requester's name, and the project and head (every head of a split request). Type and select **Apply**; the tab counts change with it, so you can see
       at a glance how many of each kind match.

       **Export CSV** at the top right downloads a spreadsheet of the open requests routed to you —
       every open status, not only the tab you are on — narrowed by your search. It also includes
       any open requests you raised yourself. The columns are Number, Status, Type, Title, Amount,
       Approved amount, Payee, Requester, Approver and Created.`,
    ),
    note(
      `The list draws at most 200 rows, while the counts beside the tabs are not capped. If a tab
       claims more than the page shows, narrow it with the search box.`,
    ),

    section('When there is nothing to do'),
    prose(
      `An empty tab says *Nothing is waiting on you here.* — which is the whole message. Check the
       other tabs before you conclude your day is clear.`,
    ),
    tip(
      `The foot of the queue reads *Every approval is a decision made after opening the request.
       There is no bulk approval, by design.* There is no tick-box column and no **Approve
       selected** button to look for; every decision starts by opening the request.`,
    ),

    faq([
      {
        q: 'The sidebar badge says 19 but the To approve tab says 14. Which is right?',
        a: `Both. The sidebar badge adds the **To approve**, **Cancellations** and **Partial review**
            tabs together, the same three numbers as the line under the heading. A request can sit
            in two of them, such as a partial payment made on a verbal approval you have still to
            record, and then it counts in both.`,
      },
      {
        q: 'A request I approved has vanished from Decided.',
        a: `It is waiting on you again, so it is on another tab. Accounts may have sent it back to
            you, or the requester may have asked you to cancel it. Once you decide it again it
            returns to **Decided**.`,
      },
      {
        q: 'Can I approve several requests at once?',
        a: 'No. Each decision is taken on the request itself, after you have read it.',
      },
    ]),
  ],
});
