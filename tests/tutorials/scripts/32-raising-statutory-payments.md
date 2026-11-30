# Video 32 — Raising statutory payments

Series: *Using DOSA day to day* (video 12 of 16) · Spec: `tests/tutorials/32-raising-statutory-payments.spec.ts`
Output: `output/tutorials/videos/32-raising-statutory-payments.*` · Target length: 5–6 minutes
Viewer: the accounts manager (Suresh Menon, role Accounts Manager).

**Starting state** (`companyFor32` in `state-32.ts`, on top of `companyAfter(page, 8)`; values in `story-32.ts`):
- Last month (locked "before go-live" in video 5) opened again with a reason and budgeted by copying this month.
- Accounts review before payment switched on; Suresh's default approver is Rajesh Iyer (as video 23).
- A head **Staff salaries and PF** added to Pune Metro Package 4, Nashik Highway Widening and Head Office.
- Four vendor bills last month, each raised by its requester, approved by their approver, reviewed by
  Suresh (keeping the TDS DOSA suggests from the vendor's record) and paid by Meera on its day last month:
  Deccan ₹22,40,000 (194Q 0.1% = ₹2,240), Sahyadri ₹5,40,000 (194C 1% = ₹5,400), Sahyadri ₹4,12,000
  (₹4,120), Kulkarni ₹1,18,000 (194J 10% = ₹11,800). TDS kept back: **₹23,560**. Their raise and approval
  dates are moved to before their bank dates (no screen enters history; a payment can't precede approval).
- GST for the month before last, due the 20th of last month, ₹1,86,900 including ₹1,400 interest:
  raised by Suresh, approved by Rajesh, assigned to Meera, paid today → **Paid late**.

**Ending state:** TDS for last month paid by Meera (Paid on time); EPF ₹68,400 split Pune Metro ₹41,600 /
Nashik Highway ₹26,800, waiting for Rajesh (Due). Nothing later depends on it.

Facts checked in the running app (port 4242), not only the manual:
- Seven categories (`statutoryCategorySeed`): TDS, TCS, GST, Income tax are *outside* the budget; EPF, ESI,
  Professional tax are *split* across projects. The admin edits name, default authority and active flag
  under **Statutory categories** on Configuration (Suresh cannot open Configuration: 403).
- New request → **Statutory payment** card. Form: **Category**, **Period** (month; "The month the tax
  belongs to, not the month you pay"), **Due by**, **Paid to (authority)** filled from the category
  ("Income Tax Department (TDS)", "EPFO"), **Challan or reference** optional ("Left empty, it takes the bank
  reference after payment"), **Amount**, **Of which interest or penalty**. TDS shows **Charge to · Outside
  the budget**; EPF shows **Split across projects** with Project / Head / Amount lines, **＋ Add project**,
  and a bar "Lines total … of …" → "Fully split". The approver select is fixed to the default approver
  (approver choice is off); the note reads "Goes to Rajesh Iyer for approval, then to Accounts review."
  Button: **Submit for approval**; then "Submitted. Rajesh Iyer has been notified."
- The due date may be in the past: the store accepts any date (CLAUDE.md: a statutory `needed_by` is a due
  date and may be past); the register marks a payment made after it **Paid late**.
- With Accounts review on, the approved TDS comes back to Suresh, who cannot assign it to himself (he
  raised it); Meera finds it in **Accounts queue → Assigned to me**, **Resume** → **Record the payment**,
  **Payment mode**, **Transaction / UTR reference**, **Payment settled →**, **Confirm and save payment** →
  "Payment saved. The request is completed."
- **Reports → Statutory**: **Register** (tiles Due in <month>, Overdue, Paid late this year, Interest and
  penalties; Status pills Due / Overdue / Paid late / Paid on time) and **TDS/TCS comparison** (deducted on
  vendor payments vs paid to government, "Not due yet" before the due date, "deducted and paid match").
- No month names are spoken, so the video stays right whenever it is recorded ("last month", "the 7th").

---

## Title card (narrated)

Bullets: See how much TDS to deposit, and raise it · Split provident fund across projects · Follow it to
payment, and read the statutory register.

> Welcome to Using DOSA day to day.
> This video is for the accounts manager, who pays the company’s taxes and contributions to the government.
> You will raise last month’s TDS and provident fund, and follow them to the statutory register.

## Step 1 — What a statutory payment is

Card: "Seven categories, in two kinds" — Outside the budget · Split across projects · Raise, approve, pay.

> A statutory payment is a tax or contribution owed to the government. DOSA has seven categories, in two kinds.

*(first item lit)*
> TDS, TCS, GST and income tax sit outside the budget. The vendor bills were already counted in full.

*(second item lit)*
> EPF, ESI and professional tax count on the budgets, so you split them across projects.

*(third item lit)*
> Either way, you raise it, management approves it, and the accounts team pays it.

## Step 2 — How much TDS to deposit

Under the card: signed in as Suresh (Home).

> You are signed in as Suresh Menon, the finance controller.
> To see how much TDS to deposit, open Reports, then Statutory, then the TDS and TCS comparison.

*(Reports → Statutory tab → TDS/TCS comparison; ring last month's TDS row)*
> Last month, ₹23,560 of TDS was kept back from four vendor payments. It is due on the 7th, and nothing is paid yet.

## Step 3 — Raising last month’s TDS

Under the card: Home.

> Now raise it. Select New request, then Statutory payment.

*(＋ New request → Statutory payment → Category: TDS; ring Paid to (authority))*
> Choose the category. DOSA fills in whom you pay: here, the Income Tax Department.

*(Period: last month; Due by: the 7th of this month)*
> Period is the month the tax belongs to: last month. Due by is the legal due date, the 7th.
> If you are paying late, enter the real due date anyway, even though it has passed.

*(ring Challan or reference)*
> No challan number yet? Leave it empty. The bank reference takes its place.

*(type 23560; ring the interest box and "Outside the budget")*
> The amount is ₹23,560. Any interest or penalty is part of it, and shown in the next box.
> TDS is outside the budget, so no project is charged.

*(type the purpose, attach "TDS working.pdf"; ring the approver and the note above the buttons)*
> Add the purpose and your TDS working. The approver is set for you: Rajesh Iyer, the managing director.
> It goes to him, then to Accounts review. Select Submit for approval.

*(Submit for approval; ring "Submitted. Rajesh Iyer has been notified.")*
> Submitted, and Rajesh has been told.

## Step 4 — Splitting provident fund across projects

Under the card: a new statutory form.

> Provident fund has one extra step. Choose EPF, the period, the due date, and the amount: ₹68,400.

*(EPF, last month, the 15th, 68400; ring Split across projects)*
> Now Split across projects appears. Charge each project’s staff cost head with its share.

*(line 1: Pune Metro Package 4 / Staff salaries and PF / 41600; ring the total bar)*
> Pune Metro, Staff salaries and PF: ₹41,600. The bar shows what is left to split.

*(＋ Add project; line 2: Nashik Highway Widening / Staff salaries and PF / 26800; "Fully split")*
> Nashik Highway gets the other ₹26,800. Fully split: DOSA only accepts the request when the lines add up.

*(purpose, "EPF ECR working.pdf", Submit for approval)*
> Add the purpose and the working, and it goes to Rajesh too.

## Step 5 — Approved and paid

Under the card, off camera: Rajesh approves the TDS; Suresh, in Accounts review, assigns it to Meera; the
window signs in as Meera and opens Accounts queue → Assigned to me.

> Rajesh approved the TDS. It came back to you in Accounts review, and you assigned it to Meera Nair.
> You can never pay a request you raised yourself.

*(ring the TDS row)*
> In Meera’s Accounts queue, it waits under Assigned to me.

*(Resume → Record the payment)*
> She pays the Income Tax Department from the bank, then records the date, the mode and the bank’s reference.

*(NEFT, HDFCN26120104735, Payment settled →, Confirm and save payment)*
> Payment settled, then Confirm and save payment. The TDS is paid.

## Step 6 — The statutory register

Under the card: signed in as Suresh, Reports → Statutory (Register).

> Back as Suresh, the register lists every statutory payment, its due date, and the day it was paid.

> The TDS went before the 7th: Paid on time.

> EPF waits for Rajesh. It is Due until its due date, then Overdue.

> This GST was due on the 20th of last month and paid today: Paid late, with ₹1,400 of interest in the Penalty column.

*(TDS/TCS comparison; ring the three tiles)*
> And the TDS and TCS comparison now shows deducted and paid match.

## Recap card (narrated)

Ticks: Checked how much TDS was kept back last month · Raised the TDS, outside the budget, with its period
and due date · Split EPF across two projects’ staff cost heads · Followed the TDS through approval to
Meera’s payment · Read the register: Due, Paid on time and Paid late. Next: 33 — When someone is away or leaves.

> In this video, you raised TDS and provident fund, followed the TDS to payment, and read the statutory register.
> Next: when someone is away, or leaves. See you there.
