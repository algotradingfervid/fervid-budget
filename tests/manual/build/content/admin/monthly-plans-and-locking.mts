import { page, prose, section, subsection, shot, steps, note, warning, tip, table, faq } from '../../schema.mts';

export default page({
  section: 'admin',
  slug: 'monthly-plans-and-locking',
  title: 'Monthly plans and locking',
  summary: 'Opening a month, closing it, and what a locked month refuses.',
  blocks: [
    prose(
      'Budgets live per month. Use **Create budget** to build and save a monthly plan, then use this ' +
      'list to review its totals and open related screens. Once the figures are settled and reported, ' +
      'lock the month from its variance grid to stop accidental changes.',
    ),

    section('The monthly plans screen'),
    shot('admin/months', 'The monthly plans screen: **Create budget** at the top, then every month with its totals and shortcuts.'),
    table(
      ['Column', 'What it shows'],
      [
        ['Month', 'The month, with the number of heads it covers underneath.'],
        ['Status', '`Draft`, `Published`, `Locked` or `No plan`. A draft is a budget that is not live yet (see [Publishing a month](#publishing-a-month)). A locked month also shows the date and time it was locked. `No plan` marks a month listed only because payments (or imported budgets) fall in it, with no plan created for it. The number beside **Monthly plans** in the menu counts the `Draft` and `Published` months, the ones not yet locked.'],
        ['Source', 'The month its budgets were copied from, or `Manual` if it was started blank.'],
        ['Budget', 'The total budgeted across every head in the month.'],
        ['Actual', 'The total actually paid in the month.'],
        ['Remaining', 'Budget minus actual.'],
        ['Used', 'Actual as a percentage of budget, or No budget when actual spending is positive and budget is zero.'],
        ['Created', 'When the plan was opened, or `Imported history` for a month that has no recorded creation date.'],
        ['Actions', '**Grid**, **Budget**, **Payments** and **Report** — the same month, on four different screens.'],
      ],
    ),

    section('Opening a month'),
    steps([
      { text: 'Select **Create budget** to open the guided planner.' },
      {
        text: 'Choose **Budget month**, then **Start with a blank budget** or **Copy an existing budget**.',
        note: 'Blank starts with no projects, heads, or lines. For a copy, choose a saved source in **Copy from**. The copy includes active projects, heads, lines, and amounts; it excludes retired items and does not copy payments.',
      },
      {
        text: 'Select **Continue to amounts →** and build or adjust the plan.',
        note: 'Add existing or new projects and expense heads, then add described budget lines. Projects and heads start collapsed. Expand them as needed; the totals update while you type.',
      },
      {
        text: 'Select **Review budget →**, check the month and totals, then **Save as draft**.',
        note: 'Only this final save creates the month, any new projects and heads, and its budget lines. They are saved together; an invalid plan does not partially create the month. The saved month is a **Draft**: nobody outside the budget screens sees its figures until you publish it.',
      },
    ]),
    tip(
      'Use a copy when the next month has similar planned spending. You can change its lines before ' +
      'saving without changing the source. A locked source can still be copied into a different ' +
      'month. See [Budgets](page:admin/budgets) for the complete creation and editing workflow.',
    ),
    note(
      'A month that already exists cannot be created again. Open its budget and select **Edit budget ' +
      'lines** instead. If that month is locked, an authorized user must unlock it with a reason ' +
      'before any budget changes can be saved.',
    ),

    section('Publishing a month'),
    prose(
      'A new month starts as a **Draft**, whether it was made with **Create budget**, copied from ' +
      'another month. Until it is published, the ' +
      'variance grid, reports and exports, Home and approvers treat the month as having no budget; ' +
      'payments in it still count as actual spending. Budgets and the planner show the draft with a ' +
      '**Draft — not published** banner, and the variance grid says the budget is not published yet. ' +
      'The **Create budget** form never adds to a month that already has a budget: it is refused with ' +
      '"A budget already exists for March 2027." Open that month and edit it instead.',
    ),
    steps([
      { text: 'Open the month on **Budgets** (or in the planner) and enter at least one budget above ₹0.' },
      {
        text: 'Select **Publish** in the **Draft — not published** banner and confirm.',
        note: 'A panel asks "Publish the March 2026 budget?" and says that, once published, it can be edited but not deleted. When the draft created new projects or heads, the panel lists them under "Goes live with it", each head with its budget; a head at ₹0 still goes live, as a ₹0 line (₹0 does not take it out of the budget). Tick the box, then select **Publish budget**. **Delete draft** asks the same way. A month with no budget above ₹0 on an active head is refused: "Enter at least one budget on an active head before publishing." So is a draft with a budget on a head (or project) retired since: "Events is retired. Remove its budget or reactivate it before publishing." Release that budget to ₹0 on Budgets, or reactivate the head, then publish. A planner page opened before the month was published, deleted or locked cannot save over it: "This budget changed since you opened it. Reload to see the change." Publishing is recorded in the audit trail and on the Home budget events tile.',
      },
    ]),
    prose(
      'A published month can still be edited, as before, but it can no longer be deleted. While it is ' +
      'a draft, **Delete draft** in the same banner removes that month’s plan, budgets and budget lines ' +
      '(and nothing else: payments and requests are never touched), after a confirmation. A project or ' +
      'head created in the planner for a draft belongs to that draft until a draft that includes it is ' +
      'published: until then nobody can raise a request or pay against it, it is not on the grid, and ' +
      'only people who can edit budgets see it on Projects and Heads, marked "Only in the draft March ' +
      '2027". Until then only its name can be changed there (**Save name**); anything else is changed in the planner. ' +
      'A second draft cannot create a project or head with the same name: the planner refuses with "Project "SRM Chennai" is new in the draft January 2027, and can\'t be used in another month until that draft is published." ' +
      'Publishing makes it a normal active project or ' +
      'head. **Delete draft** removes the ones no other draft uses, and its panel lists them first ' +
      '("Removes: SRM Chennai, Procurement"); each removal has an audit line, its name is free to use ' +
      'again, and its number is never given to anything else. One that another draft (a copy) still ' +
      'uses stays with that draft. A published ' +
      'month refuses deletion: "This month\'s budget is published. It can be edited, but not deleted." ' +
      'After a delete you land on this screen with "The draft January 2027 budget was deleted.", and the ' +
      'month is gone from the list; its Budgets screen says "There is no budget for January 2027." ' +
      'Publishing and deleting need the same permission as creating a month. There is no unpublish. ' +
      'So a draft is not forgotten, the **Budget events** tile on Home lists each draft from this month ' +
      'to two months ahead ("February 2027 is a draft — Publish it so it counts"), this month first, ' +
      'then any draft left in a past month ("November 2026 is still a draft — Its spending has no budget"), ' +
      'to people who can edit budgets. People who cannot edit budgets (the Accounts Manager, for one) never ' +
      'see a draft: to them it is a month with no budget, on Budgets and on this list. **Copy from** marks ' +
      'draft months "(draft)", and a plan copied from a draft deleted since shows "(deleted draft)" as its source ' +
      'here and "Copied from a deleted draft" in the planner. On the variance grid they see "There is no ' +
      'budget for February 2027.", as on Budgets.',
    ),

    section('Locking a month'),
    prose(
      'The lock control is not on the monthly plans screen. It lives in a **Month Close** panel at the ' +
      'foot of the variance grid for that month, and it is drawn only for somebody whose role carries ' +
      'the month lock permission — the **Process** column of the Budgets & variance grid row on ' +
      '[Roles and permissions](page:admin/roles-and-permissions).',
    ),
    shot(
      'admin/grid-earlier-month',
      'The variance grid for 2026-03 — the screen the lock lives on. The Month Close panel sits below the grid, past the foot of this capture.',
    ),
    steps([
      { text: 'Open **Variance grid** and pick the month you want to close.', note: 'A draft month cannot be locked: the panel says "Publish this month\'s budget before locking it." Publish it first.' },
      {
        text: 'Scroll to the **Month Close** panel at the foot of the screen.',
        note: 'The line above the form counts what you might want to look at first: how many heads are unpaid, how many have unbudgeted spend, and how many are over budget.',
      },
      {
        text: 'Type a **Lock reason**.',
        note: 'It is required. The reason goes into the audit trail and is shown on the grid while the month stays locked.',
      },
      {
        text: 'Select **Lock Month** and confirm.',
        note: 'The browser asks "Lock 2026-03? Budgets and payments will become read-only." first. With JavaScript off, tick the confirmation box under the reason instead. Locking this month or a later one is allowed, with a second warning that counts the approved requests still waiting for payment; while this month is locked, the Accounts queue tells Accounts so, and heads not yet due read **Locked** rather than **Not paid (closed)**. A month before January 2000 or more than five years ahead cannot be locked.',
      },
    ]),
    prose(
      'The month’s row on the monthly plans screen changes to a `Locked` pill with the time it was ' +
      'locked underneath.',
    ),
    shot('admin/months-locked', 'The same list with 2026-03 closed. The lock is stamped with its date and time.'),

    subsection('What a locked month refuses'),
    table(
      ['Attempt', 'What happens'],
      [
        ['Saving budgets for that month', 'Refused. The screen disables every box and says so before you try.'],
        ['Recording a payment dated in that month', 'Refused, and the payment form warns before you fill it in.'],
        ['Editing a payment dated in that month', 'Refused.'],
        ['Adding an attachment to a payment dated in that month', 'Refused.'],
        ['Voiding a payment dated in that month', 'Refused.'],
        ['Opening a month plan for that month', 'Refused.'],
        ['Approving a request whose required-by date falls in that month', 'Allowed. An approval writes nothing into that month; the payment is dated the day it is paid, and that date must be in an open month.'],
        ['Recording a recovery dated in that month', 'Refused.'],
      ],
    ),
    prose(
      'The general refusal reads "This month is locked. Unlock it with a reason before changing ' +
      'budgets or payments."',
    ),
    note(
      'A lock stops writes, not reads. Every screen still shows the month, the grid still totals it, ' +
      'and the reports still cover it. The variance grid marks the month with a `Locked` pill and a ' +
      'bar naming who locked it and why. A locked month\'s grid, its CSV and the reports keep the heads that ' +
      'existed when it was locked; a project or head made live later shows there only if it has a budget or ' +
      'spending in that month. On Home, a locked month with no budget reads "December 2026 is locked with no budget".',
    ),

    section('Unlocking a month'),
    steps([
      { text: 'Open the variance grid for the locked month.' },
      { text: 'Scroll to the **Month Close** panel, which now offers **Unlock Month**.' },
      {
        text: 'Type an **Unlock reason**.',
        note: 'It is required, exactly as the lock reason is. An empty reason is refused — the product will not let a closed period be reopened anonymously.',
      },
      { text: 'Select **Unlock Month** and confirm the "Unlock 2026-03 and allow changes again?" prompt.' },
    ]),
    warning(
      'Reopening a closed month reopens it for everything at once — budgets, new payments, payment ' +
      'edits and voids. If you only needed to correct one figure, lock the month again as soon as the ' +
      'correction is in.',
      'Unlocking is not selective',
    ),
    note(
      'Both halves are recorded. [The audit trail](page:admin/the-audit-trail) carries a `Month Lock` ' +
      'entry for each, reading "Locked 2026-03: …" and "Unlocked 2026-03: …" with your reason after ' +
      'the colon, and the month and reason listed under it.',
      'The reason is the record',
    ),

    faq([
      {
        q: 'Where is the Lock button on the monthly plans screen?',
        a: 'There is not one. The **Actions** column offers **Grid**, **Budget**, **Payments** and **Report** only; locking is done from the **Month Close** panel at the foot of the variance grid.',
      },
      {
        q: 'I cannot see the Month Close panel at all.',
        a: 'It is drawn only for a role that holds the month lock permission. Check the **Process** column on the Budgets & variance grid row of [Roles and permissions](page:admin/roles-and-permissions).',
      },
      {
        q: 'An accountant says they cannot record a payment for last month.',
        a: 'Check the month’s status on this screen. If it reads `Locked`, either the payment belongs in an open month or the month has to be reopened with a reason.',
      },
      {
        q: 'Does locking a month stop the reports?',
        a: 'No. Reading is untouched. A lock only refuses writes.',
      },
      {
        q: 'Can I lock a month that was never opened?',
        a: 'Yes — locking opens the month plan first if it is missing, then locks it. In practice you will have opened it long before, to budget in it.',
      },
    ]),
  ],
});
