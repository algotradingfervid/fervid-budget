# Video 6 — Vendors and their bank details

Series: *Setting up Fervid Budget for a new company* · Spec: `tests/tutorials/06-vendors.spec.ts`
Output: `output/tutorials/videos/06-vendors-and-bank-details.*` · Port 4226 · Length: 5:22

**Starting state:** `companyAfter(page, 5)`: rules, people, projects, heads and two months of budgets. No vendors.
**Ending state** (what `companyAfter(page, 6)` reproduces, unchanged `afterVideo6`): the three vendors of
`story.vendors`, all Active, every field from the story filled in, MSME, UPI ID and notes left blank.
The refused first save (wrong IFSC) creates nothing.

Facts checked against the running app (port 4226, 2026-11-30) and the code:
- Vendors is under **Masters**; the empty list reads "0 active · 0 missing a GSTIN · bank details visible only
  with permission"; the button is **+ Add vendor**; the form's foot says "The name must be unique. Everything else
  can be filled in later." Only **Vendor name** and **Type** carry the required mark. Type options: Company,
  Proprietor, Individual (new vendor starts as Company).
- **TDS section** options: Not applicable, 194C — contractors, 194J — professional, 194Q — purchase of goods.
  The hint beside it: "Recorded for reference only. This system never computes tax — Accounts confirms deductions
  outside it."
- The bank block is headed **Payment details — restricted**, with a padlocked banner "Visible only with vendor
  bank permission. They are deliberately kept off the employee request form — an employee raising a request never
  sees or types them."
- Out of the box only the **Admin** role holds Vendor bank details view/edit (checked in `role_permissions` of a
  fresh tutorial company; Accounts, Manager, Requester and Accounts Manager hold neither). It is set on the
  **Vendor bank details** row of Roles & permissions.
- Checks on bank details (`internal/store/vendors.go:747-748`): account number 9 to 18 digits; IFSC four letters,
  a zero and six letters or digits. A wrong IFSC is refused with "Correct this field · an IFSC is four letters, a
  zero and six letters or digits, such as HDFC0000521"; every other value typed is kept (tried: `HDFC001234`).
- There is **no second-person approval** of a bank change (no such flow in the code). A later bank change shows on
  the vendor's **History** tab as "Payment details changed. Bank and UPI values are kept out of the audit log."
  (tried with an edit on the running app).
- Default mode offers the payment modes from Configuration (NEFT, RTGS, UPI, Cheque) or Not set.
- Inactive vendors "disappear from new requests but stay on old ones, which can still be paid" (Status hint).
- A missing GSTIN does not block payment (manual, vendors page).

---

## Title card (narrated)

Bullets: Understand why vendors are set up once, in one place · Add Sunrise Infra's three vendors, with their tax
details · Add bank details, and see how the app guards them

> Welcome back to Setting up Fervid Budget for a new company.
> In this video, you add the companies Sunrise Infra pays, with their tax details and their bank details.

## Step 1 — Why vendors are set up once

Card "The vendor master — Set up once, used everywhere": Picked from a list · Bank details kept safe · Retire, don't delete.

> A vendor is anyone the company pays who is not an employee: a supplier, a contractor, or a consultant.
> You set up each vendor once, here, instead of typing their details into every request.
*Light 1.* > Your team then picks the vendor from a list, so the name is the same every time, and reports can add up what you paid.
*Light 2.* > The bank details stay here, off the request form. Nobody raising a request ever sees an account number.
*Light 3.* > And a vendor you stop using is marked inactive. Old requests keep the name.

## Step 2 — Adding your first vendor

Under the card: the sign-in page (the recorded window starts signed out).

> Sign in, then open Vendors, under Masters in the menu.
*Sign in on camera with `admin.password`; click Vendors in the menu; ring the sub-line "0 active · 0 missing a GSTIN …".*
> The list is empty, so select Add vendor.
*Click + Add vendor; ring Vendor name and Type.*
> Only the vendor name and the type are required. Everything else can be filled in later.
*Type Deccan Cement and Steel Traders; fill Deccan Cement and Cement, Steel; ring Type.*
> Deccan Cement is a company, so Type stays at Company.
> Next, the GSTIN and the PAN, from their invoice.
*Fill GSTIN and PAN; ring TDS section.*
> TDS means tax deducted at source: the part of a payment the company holds back for the government.
> Cement is a purchase of goods, so the section is 194Q, at 0.1 per cent.
*Select 194Q — purchase of goods; type 0.1; ring "Recorded for reference only…".*
> The rate is only a reminder for accounts. The app never works out the tax itself.
> Then fill in the contact details.
*Fill contact person, phone, email, billing address, city, state, state code.*

## Step 3 — Bank details, and who can see them

Under the card: scroll to Payment details — restricted.

*Ring the padlocked banner.*
> The bank details have a padlock: they need their own permission. Out of the box, only administrators can see or change them.
> You choose who else may, on Roles & permissions.
> Type the account details exactly as on the vendor's bank letter.
*Fill account name; type the account number and IFSC `HDFC001234` (one zero missing); ring IFSC.*
> This IFSC is missing a zero. Let us save, and see what happens.
*Fill Bank, Branch, Default mode NEFT, Payment terms 30; click Save vendor → refused; ring the alert.*
> The app refuses, says exactly what is wrong, and keeps everything else you typed.
> An IFSC has a fixed shape, and an account number must be nine to eighteen digits, so typing slips are caught before any money moves.
*Scroll to IFSC, type HDFC0001234, click Save vendor → the vendor's record; ring the History tab.*
> Saved. No second person approves bank details, so keep this permission to a few people you trust.
> Any later change to them shows in History: who, and when, but never the numbers.

## Step 4 — A contractor: Sahyadri Earthmovers

Under the card: a blank Add vendor form, filled with every story value except Type, TDS section and rate
(stated in the narration: "already filled in, the same way").

*Ring Type, TDS section and Default TDS rate.*
> Sahyadri Earthmovers is already filled in, the same way. Only the type and the tax section differ.
> It has one owner, so it is a Proprietor. Machine hire with operators is contract work: section 194C, at one per cent.
*Select Proprietor, 194C — contractors, type 1, click Save vendor.*

## Step 5 — A professional firm: Kulkarni and Associates

Under the card: as step 4, for Kulkarni and Associates (Type stays Company).

*Ring TDS section and rate.*
> Last, the chartered accountants, Kulkarni and Associates. Their fees are professional fees: section 194J, at ten per cent.
*Select 194J — professional, type 10, click Save vendor.*

## Step 6 — Your vendor list

Under the card: open Vendors.

*Ring the three rows.*
> All three vendors are now listed, with their type, GSTIN and city.
*Ring the sub-line "3 active · 0 missing a GSTIN".*
> The line at the top counts them: three active, none missing a GSTIN.
*Ring the Status column.*
> To retire a vendor later, set Status to Inactive. They leave new requests, and stay on old ones.

## Recap (closing card, narrated)

Ticks: Saw why vendors are set up once, not typed into every request · Added three vendors, with their type, TDS
section and default rate · Added bank details, and saw the checks that catch typing slips · Learned who can see bank
details, and where that is decided

> In this video, you added three vendors, with their tax and bank details, and saw how the app guards them.
> Next: recoverable categories and notifications. See you there.
