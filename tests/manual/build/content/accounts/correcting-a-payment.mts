import { page, prose, section, shot, steps, note, warning, table, fields, faq } from '../../schema.mts';

export default page({
  section: 'accounts',
  slug: 'correcting-a-payment',
  title: 'Correcting or voiding a payment',
  summary: 'What can still be changed after a payment is recorded, who can reverse one, and what is sealed.',
  blocks: [
    prose(`A payment that settled a request is the outcome of that request, and the requester and the
       approver were both told what it said. Nobody edits it in place. Two things can still be done,
       and only by an Admin or an Accounts Manager (the **Reverse a request's payment or correct its
       reference** permission), who neither raised nor approved the request and did not record, reserve or
       check a payment on it. They can **correct** a
       typo in its reference (UTR), payment mode or processing note, or **reverse** it when the
       amount, date or payee was wrong or the money did not go out, after which the request goes back
       to Accounts to be paid again. Both need a reason.

       The confirmation step tells the accountant that confirming saves the payment, that it cannot be
       edited afterwards, and that an Admin or Accounts Manager can reverse it if it was wrong. The saved payment's detail card
       carries a **Read-only** badge.`),

    warning(`The amount, date and payee of a saved payment are never rewritten. To change any of them,
       reverse the payment and pay the request again. Reversing is not a refund: it records that the
       payment no longer counts, not that money came back. Recoverable returns and referenced
       reconciliations have a separate [recovery recording
       workflow](page:accounts/the-recoverables-register).`, `A settled payment is changed only by reversing it`),

    section(`What can still be changed`),

    prose(`One kind of payment is still editable: a payment with no request behind it. These are the
       historical rows recorded before every payment had to belong to an approved request. They are
       still ledger entries, so they are still corrected the old way.`),

    shot('accounts/payments-ledger', 'The ledger for June 2026. Every row in this capture is settled against a request, so each offers only **View**.'),

    table(
      [`Kind of payment`, `View`, `Edit`, `Remove`],
      [
        [`Settled against a request`, `Yes`, `No — reference, mode and remarks can be corrected on its page`, `No — it is reversed on its page instead (Admin or Accounts Manager)`],
        [`No request behind it, month open, not already removed`, `Yes`, `Yes`, `Yes`],
        [`No request behind it, month locked`, `Yes`, `No — the ledger shows \`Locked\` in place of the controls, and the form itself opens read-only`, `No`],
        [`Already removed`, `Yes`, `No`, `No — the reason it was removed is shown instead`],
      ],
    ),

    note(`The Actions column is where you can tell the two kinds apart at a glance. Opening the edit
       address for a payment that settled a request takes you to the payment itself rather than to
       a form whose **Save** could only ever fail.`),

    section(`Editing a request-less payment`),

    shot('accounts/payment-edit', 'The edit form. This payment belongs to a locked or voided period, so the banner says it is read-only and **Save Payment** is unavailable.'),

    fields([
      { name: `Project / Head`, required: true, note: `What the spend is booked against, chosen from the active heads.` },
      { name: `Paid on`, required: true, note: `The date the money left the bank.` },
      { name: `Amount`, required: true, note: `In rupees. Commas and the ₹ sign are accepted.` },
      { name: `Vendor / Payee`, required: false, note: `Free text on this form — there is no request to take the payee from.` },
      { name: `Payment mode`, required: false, note: `The modes set under **Payment modes offered** on the configuration screen. The payment’s current mode stays on the list even if it has since been taken off.` },
      { name: `Invoice / Bill No`, required: false, note: `The supplier’s document number.` },
      { name: `Reference No`, required: false, note: `The bank’s reference for the transfer.` },
      { name: `Attachment`, required: false, note: `An optional bill, receipt or payment proof. Uploading one adds to what is there rather than replacing it.` },
      { name: `Remarks`, required: false, note: `Free text, recorded with the payment.` },
    ]),

    steps([
      { text: `Open **Payments ledger** and find the payment.` },
      { text: `Select **Edit** in its Actions column.` },
      { text: `Change what is wrong.` },
      { text: `Select **Save Payment**.`, note: `The change is written into the audit trail with the before and after values, so the correction is itself a record.` },
    ]),

    note(`**Back to grid** at the top right returns you to the variance grid for the month the payment
       belongs to.`),

    section(`Removing a payment`),

    prose(`Removing — voiding — takes a payment out of the actual totals without deleting it. The row
       stays in the ledger, marked \`Removed\`, and shows the reason it was removed. It is offered
       on the same rows **Edit** is: a payment with no request behind it, in a month that is not
       locked.`),

    steps([
      { text: `In the ledger, select **Remove** in the payment’s Actions column.` },
      { text: `Type a **Reason**. It is required.`, note: `The browser asks you to confirm removing the payment from actual totals before anything happens.` },
      { text: `Select **Remove**.` },
    ]),

    prose(`The payment’s own screen offers the same thing under **Void Payment**, with the same
       required reason. Switch the ledger’s **Status** filter to \`Removed / voided\` to list
       everything that has been taken out this way.`),

    section(`Correcting the reference, mode or remarks`),

    prose(`On the payment's own page, under **Put this payment right**, open **Correct the reference,
       mode or remarks**. Change the field that is wrong, type a **Reason for the correction** and
       select **Save correction**. The payment's trail and the request's own history both record the
       old and new values with your reason. The reference cannot be blanked or replaced with a
       placeholder such as \`N/A\`, and the mode is one the company offers (or the one the payment
       already has). The amount, date and payee are not on this form.`),

    section(`Reversing a payment`),

    steps([
      { text: `Open the payment from the ledger or from the request's payment history.` },
      { text: `Under **Put this payment right**, open **Reverse payment**.` },
      { text: `Type the **Reason for reversing**. It is required, and the requester and approver read it.` },
      { text: `Select **Reverse payment** and confirm.`, note: `In one step the payment is marked **Reversed** with your reason and stops counting in the grid, the reports, the vendor's spend and the TDS figures; the request goes back to **Approved** (or to **Accounts review** while that is switched on) with nobody holding it; and the TDS and other deductions the payment carried go back onto the request, so the next payment carries them again. The requester and the approver get an in-app notice, and so do the accountant who recorded the payment and whoever held the request (their reservation ends); with Accounts review on, the Accounts Managers are told the balance is back with them.` },
      { text: `Someone else in Accounts then takes the request from the queue and pays it again in the usual way. You may not pay it again yourself.` },
    ]),

    table(
      [`Situation`, `What happens`],
      [
        [`The request's balance had been written off (a shortfall accepted, or the balance closed)`, `The request goes back to its approver in partial review, who decides again: keep the balance payable, or accept what stays paid and close (only when something stays paid). The reverse form, the banner after it and every notice say it is back with the approver; the approver gets one notice asking them to decide again.`],
        [`It was paid on a verbal approval its approver has not yet recorded, and nothing else stays paid`, `It is not an ordinary approval, so it goes back to **Awaiting approval**, still urgent and with its verbal approval, in the **Urgent · verbal approval** tab: whoever pays it again must tick **I've checked this verbal approval** again. If the approver disputed that verbal approval, it goes back to them for an approval in the app instead, without the verbal approval, and can never be paid on one again. The reverse confirm, the banner after it and every notice say which.`],
        [`The request was paid in installments`, `Only the latest payment can be reversed. An earlier installment's page links to the later payment to reverse first instead of offering the form. Earlier installments stay paid, and the balance is payable on the same approval, exactly as after an installment.`],
        [`The month the payment was made in is locked`, `Neither form is offered; the page says the month must be unlocked first.`],
        [`You raised or approved the request, or recorded, reserved or checked a payment on it`, `Refused, and the forms are not offered. Someone else must reverse or correct it, as someone else must pay it or close its balance.`],
        [`The request's project or head (or one on a split line) has been retired since it was paid`, `Refused: the request could not be paid again. Reactivate it first, then reverse.`],
        [`Deductions were already set for the next payment when you reverse`, `They stay, and the reversed payment's deductions are added beside them: each covers a different part of the request, so paying it all again deducts each once.`],
        [`An accountant had the payment form open when you reversed`, `Their save is refused with a sentence saying a payment was reversed meanwhile; they take the request from the queue again.`],
        [`A recoverable advance on which more has been recovered than would stay paid`, `Refused, naming the amounts.`],
        [`It was paid on a verbal approval`, `The verbal approval stays on record; only the payment is undone.`],
        [`It was paid on a verbal approval its giver then disputed`, `Nothing more is paid on it, and it can be neither approved for payment nor sent back from Accounts review. The review list shows it apart, under **Waiting on an administrator to reverse a payment**, outside the waiting count and the badge, and the ledger marks the payment **Verbal approval disputed**. It cannot be put on hold either. Its waiting line reads **Waiting on an administrator to reverse its payments**, and Home lists it under the review list's heading for everyone who may reverse payments, and the review list shows it whether Accounts review is on or off. The payment page tells each reader whether they can reverse it, or that someone else must because they raised, approved or handled the request. An administrator reverses its payments; it then goes back to its approver for an approval in the app.`],
        [`You reversed a payment on it and then use **Pay on verbal approval**`, `Refused before the request is taken: someone else must pay it again.`],
      ],
    ),

    section(`When a settled payment is wrong`),

    prose(`Work out which of these it is, and the route follows.`),

    table(
      [`What is wrong`, `What to do`],
      [
        [`You paid less than approved and chose **Fully settled** when the rest is still owed`, `The request is closed as Completed, and the explanation you gave for the deduction is on the payment as its **Settlement reason**. Nothing reopens the request or changes the payment. Say what happened in the conversation on the request; the rest of the money needs a new request, approved in the usual way.`],
        [`The reference, mode or note is wrong`, `An Admin or Accounts Manager corrects it on the payment's page (above).`],
        [`The amount, date or payee is wrong, or the money did not go out`, `An Admin or Accounts Manager reverses the payment (above), and Accounts pays the request again.`],
        [`The approver disputes the shortfall`, `They raise a concern and the request stays in review — see [raising a concern](page:accounts/raising-a-concern).`],
        [`The money went to the wrong payee and must be recovered from them`, `Recovering it is an accounting step outside this product. Reverse the payment so it stops counting, record what happened in the conversation, and pay the right payee again.`],
      ],
    ),

    faq([
      { q: `Can an administrator edit a settled payment?`, a: `Not its amount, date or payee. An Admin or Accounts Manager can correct its reference, mode or remarks, or reverse it so the request is paid again. The rules sit in the store, under every screen.` },
      { q: `I attached the wrong bank advice.`, a: `A payment tied to a request stops accepting documents the moment it is saved. Post the right one’s details in the conversation on the request.` },
      { q: `The Edit form opened but everything is greyed out.`, a: `The payment belongs to a locked or voided period, and the banner at the top says so. A locked month is opened again by an administrator — see [monthly plans and locking](page:admin/monthly-plans-and-locking).` },
      { q: `Does removing a payment reopen the request?`, a: `Only a payment with no request behind it can be removed. A payment that settled a request is reversed instead, and that does reopen the request for payment.` },
    ]),
  ],
});
