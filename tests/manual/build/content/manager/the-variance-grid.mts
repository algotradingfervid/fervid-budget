import { page, prose, section, shot, note, warning, tip, table, faq } from '../../schema.mts';

export default page({
  section: 'manager',
  slug: 'the-variance-grid',
  title: 'The variance grid',
  summary: 'Budget against actual for every head in a month, and how to read the colours.',
  blocks: [
    prose(`**Variance grid** in the sidebar opens the widest screen in the product: one row for every
       expense head in every project, for one month, with what was budgeted beside what was spent.
       It is the screen to consult before approving something large against a head you do not know
       well.

       The line under the heading states the arithmetic the whole page rests on — *remaining =
       budget - actual*.

       The note above the table says the same thing the Due column’s **Payment recorded** label
       means: a payment has been recorded against that head, not that every request charged to it
       is settled. Installments and balances you kept payable may still be owed. Read the request to
       check its remaining obligation.`),

    shot('manager/grid', 'The variance grid for one month, grouped by project.'),

    section(`The four figures at the top`),

    table(
      [`Figure`, `What it is`],
      [
        [`**Budget**`, `Everything budgeted across every head, for the month shown.`],
        [`**Actual**`, `Everything paid in that month.`],
        [`**Remaining**`, `Budget minus actual. Shown in red when spend has gone past budget.`],
        [`**Used**`, `Actual as a percentage of budget.`],
      ],
    ),

    prose(`Large figures are abbreviated here — *₹10.34 Cr* — while the table below carries them in
       full.`),

    section(`What counts as actual`),

    warning(`The grid counts money that has been paid, not money you have approved. A request you
       approved this morning changes nothing on this screen until the accounts team settles it. A
       head can look comfortable and still have a queue of approvals waiting behind it.`, `Approvals are invisible here`),

    prose(`Three further rules decide what lands in the **Actual** column. A payment counts in the
       month it was paid in, not the month the request was raised. A payment that has been voided
       does not count at all. And a payment against a request marked as recoverable does not count
       either — money you expect back is a deposit rather than an expense.`),

    section(`Reading a row`),

    prose(`Rows are grouped by project. The project line is a running total for the heads beneath it
       and can be collapsed; each head then carries its own figures.`),

    table(
      [`Column`, `What it holds`],
      [
        [`**Project** / **Head**`, `The budget line. The project row totals the heads under it.`],
        [`**Due**`, `A pill saying where the head stands against its due day: **Payment recorded**, **Overdue**, **Due today**, **Upcoming**, or **No due day**. In a locked month that has ended, a head that was never paid reads **Not paid (closed)** in grey rather than a red **Overdue**, since nothing more can be paid into it; in a locked month that is still running it reads **Locked**. A head with no budget and no spend reads **Usual day …** or **No planned spend** instead. The small number under the pill is the due day as it falls in the month (day 31 is the 28th in February).`],
        [`**Budget**`, `What was set for this head this month.`],
        [`**Actual**`, `What was paid against it this month.`],
        [`**Remaining ₹**`, `Budget minus actual. Shown in red once it is negative.`],
        [`**Used**`, `A bar and a percentage: actual as a share of budget.`],
      ],
      `The first columns of the grid, left to right. Status and Action, the last two, are described below.`,
    ),

    prose(`The final columns remain beside the financial comparison. **Status** repeats the head's
       standing as a pill — **Not paid**, **Unbudgeted spend**, **Under budget**, **On track**,
       **Over budget** or **No activity**. **Action** offers a control to record a payment, which
       the approver role does not carry, so for you that column is empty except for *Locked* in a
       locked month and *Retired* against a head or project that has been retired. The table ends
       with **Company total** when unfiltered or **Filtered subtotal** when search/status filters
       apply. A filtered view also shows visible-versus-total head counts and separately labelled
       full-month figures.`),

    section(`The six statuses, and the legend`),

    prose(`The row of swatches under the filters is a legend and a count in one: it names each status
       and says how many heads are in it this month.`),

    table(
      [`Status`, `What it means`],
      [
        [`**No activity**`, `Both budget and actual are zero. These heads are left out of the unpaid count.`],
        [`**Not paid**`, `A budget exists but no actual payment is recorded this month.`],
        [`**Unbudgeted**`, `Money has been paid against a head with no budget set for the month.`],
        [`**Under**`, `Spend is below budget.`],
        [`**On track**`, `Spend equals the budget exactly.`],
        [`**Over**`, `Spend has gone past the budget.`],
      ],
    ),

    note(`**On track** is narrower than it sounds — it is spend equal to budget to the rupee, not
       spend that is roughly on plan. Most healthy heads read **Under**.`),

    section(`Filtering`),

    prose(`Three filters sit above the table. The grid refreshes as you change them; **Apply** runs
       them together if it does not.`),

    table(
      [`Control`, `What it does`],
      [
        [`**Month**`, `Which month to show. The grid always shows one month at a time.`],
        [`**Status**`, `Narrows to one of *Unbudgeted spend*, *Over budget*, *Under budget*, *On track*, *No activity* or *Not paid*, or leaves it at *All*.`],
        [`**Search**`, `Matches on head or project name.`],
      ],
    ),

    prose(`A month an administrator has closed carries a **Locked** pill beside the project count, and
       a line saying who locked it and why. A locked month refuses new budget and payment changes;
       see [Monthly plans and locking](page:admin/monthly-plans-and-locking).`),

    section(`No payment list for approvers`),

    prose(`Colleagues whose role can open the payments ledger see a **Recent Payments for** list under
       the grid; a statutory payment split over several heads reads **Split across N heads** there. It needs payment access, which the approver role does not carry, so your grid ends
       with the table. The figures in the **Actual** column are the whole of what the grid shows you.`),

    tip(`Before approving against a head that is already **Over**, check whether the overspend is
       real or an accounting artefact — a payment booked to the wrong head shows up the same way as
       a genuine overspend. Ask the accounts team, who can see the payments behind the figure.`),

    section(`Exporting`),

    prose(`There is a CSV export of the grid, but it is gated on a separate permission that the
       approver role does not carry, so the control is not drawn for you.
       [Reports](page:manager/reports) covers the same figures at three levels of detail, though its
       export needs a permission you do not hold either. For a spreadsheet, ask the accounts team or
       an administrator.`),

    faq([
      { q: `A head shows zero actual but I know I approved something for it.`, a: `Approval is not spend. The figure moves only when Accounts records the payment.` },
      { q: `A row is marked Unbudgeted. Is that an error?`, a: `It means money was paid against a head with no budget for the month. It may be a missing budget line or a payment booked to the wrong head. Either way it is worth raising with an administrator.` },
      { q: `A colleague sees a list of recent payments under the grid and I do not.`, a: `That list needs payment access, which the approver role does not carry. See [What an approver cannot see](page:manager/limits-of-the-role).` },
    ]),
  ],
});
