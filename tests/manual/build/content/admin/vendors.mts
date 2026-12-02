import { page, prose, section, subsection, shot, steps, note, warning, tip, table, fields, faq } from '../../schema.mts';

export default page({
  section: 'admin',
  slug: 'vendors',
  title: 'Vendors',
  summary: 'The vendor master, and the payment history behind each one.',
  blocks: [
    prose(`The vendor master is the list of everybody the company pays that is not an employee. A
       requester picks from it rather than typing a name, so the same supplier is spelt the same
       way on every request, and the reporting can add them up.

       A vendor record has four ordinary parts — identity, statutory numbers, contact details and
       notes — and one restricted part, the bank block, which is covered on its own page: [Vendor
       bank details](page:admin/vendor-bank-details).`),

    section(`The vendor list`),

    shot('admin/vendors', 'The vendor list. The sub-line under the heading counts what is there and what is missing.'),

    prose(`The line under the heading is a summary of the master itself: how many vendors are active,
       how many active vendors are missing a GSTIN, and the reminder that bank details are visible only with
       permission.`),

    table(
      [`Column`, `What it shows`],
      [
        [`Vendor`, `The short name if the vendor has one, otherwise the full name, linking to the record. When a short name is shown, the full name sits underneath, followed by the categories, if any.`],
        [`Type`, `\`Company\`, \`Proprietor\` or \`Individual\`.`],
        [`GSTIN`, `The number, or a \`Missing\` pill.`],
        [`City`, `From the contact block, or an em dash.`],
        [`Paid this year`, `What has actually gone out to this vendor this calendar year, voided payments excluded. It reads \`Restricted\` unless your role can view every payment, not only some.`],
        [`Open requests`, `How many requests naming this vendor are still in flight. It reads \`Restricted\` unless your role can view every request, not only some.`],
        [`Status`, `\`Active\` or \`Inactive\`.`],
      ],
    ),

    prose(`The row across the foot totals the two figures for whatever the filters left on screen, and
       says how many of the whole master you are looking at. The list is sorted by name and shows at
       most 300 vendors; narrow the filters if the one you want is not there.`),

    subsection(`The GSTIN banner`),

    prose(`When any active vendor has no GSTIN, a banner appears above the filters counting them. It is a
       nudge, not a block — the wording is explicit that "They can still be paid. The gap shows up
       in vendor reporting until someone fills it in." **Show them** filters the list down to
       exactly those vendors, and **Show all** puts it back.`),

    subsection(`Finding a vendor`),

    fields([
      { name: `Search`, required: false, note: `Matches any part of the name, short name, GSTIN, PAN or city.` },
      { name: `Type`, required: false, note: `\`All types\`, \`Company\`, \`Proprietor\` or \`Individual\`.` },
      { name: `Category`, required: false, note: `The categories that exist in the master, offered as a list.` },
      { name: `Status`, required: false, note: `\`Active\` by default, or \`Inactive\`, or \`All\`. An inactive vendor will not appear until you change this.` },
    ]),

    steps([
      { text: `Fill in whichever filters narrow things down.` },
      { text: `Select **Apply**.` },
    ]),

    section(`Adding a vendor`),

    shot('admin/vendor-new', 'The blank vendor form. Only two fields carry the required marker.'),

    steps([
      { text: `Select **＋ Add vendor**.` },
      { text: `Type the **Vendor name**. It must be unique across the master.` },
      { text: `Choose a **Type**.` },
      { text: `Fill in whatever else you have to hand.` },
      { text: `Select **Save vendor**.`, note: `You land on the vendor’s own record. The note beside the buttons on the blank form says it plainly: the name must be unique, and everything else can be filled in later.` },
    ]),

    subsection(`The fields`),

    fields([
      { name: `Vendor name`, required: true, note: `The full legal name. Marked required on the form.` },
      { name: `Short name`, required: false, note: `Used in lists and dropdowns when the full name is unwieldy.` },
      { name: `Type`, required: true, note: `\`Company\`, \`Proprietor\` or \`Individual\`. A new vendor starts as \`Company\`.` },
      { name: `Categories`, required: false, note: `Comma separated. Used for vendor reporting, and it is what fills the Category filter on the list.` },
      { name: `Status`, required: false, note: `\`Active\` or \`Inactive\`. Inactive vendors disappear from new requests but stay on old ones.` },
      { name: `GSTIN`, required: false, note: `15 characters in the GSTIN shape (two state digits, a PAN, an entity code, Z and a check character), or blank. Anything else is refused with \`a GSTIN is 15 characters in the form 29AABCS1429B1ZQ; leave it blank if the vendor has none\`. It is stored upper-case. Special registrations that do not follow the PAN shape (a TAN-based GSTIN for a TDS deductor, a 9917… OIDAR number, a UN body's number) are not accepted; leave the GSTIN blank and record the number in the notes.` },
      { name: `PAN`, required: false, note: `Five letters, four digits and a letter, such as \`AABCS1429B\`, or blank. Stored upper-case.` },
      { name: `MSME / Udyam number`, required: false, note: `Recorded as given.` },
      { name: `TDS section`, required: false, note: `\`Not applicable\`, \`194C — contractors\`, \`194J — professional\` or \`194Q — purchase of goods\`.` },
      { name: `Default TDS rate`, required: false, note: `A percentage from 0 to 100, such as \`2\` or \`1.5\` (a trailing \`%\` is accepted), or blank. A rate for reference. The product never computes tax from it.` },
      { name: `Contact person`, required: false, note: `Who to speak to.` },
      { name: `Phone`, required: false, note: `Recorded as given.` },
      { name: `Email`, required: false, note: `One email address, or blank. Anything else is refused with \`enter one email address, such as accounts@example.com\`.` },
      { name: `Billing address`, required: false, note: `Free text.` },
      { name: `City`, required: false, note: `Shown on the vendor list and searchable.` },
      { name: `State`, required: false, note: `Free text.` },
      { name: `State code`, required: false, note: `The first two digits of the GSTIN.` },
      { name: `Internal notes`, required: false, note: `For your own team. Nothing outside this screen shows it.` },
    ]),

    note(`The statutory block is a record, not a calculator. The hint beside it says so: the numbers
       are recorded for reference only, this system never computes tax, and Accounts confirms
       deductions outside it.`, `TDS is recorded, not calculated`),

    section(`One vendor in detail`),

    shot('admin/vendor-detail', 'A vendor record. The same form as the blank one, with a bar of tabs above it — **Record**, **Requests**, **Payments** and **History** — and the created and last-edited dates at the foot.'),

    prose(`The record is the form. There is no read-only view and no separate edit screen — if your
       role carries the vendor edit permission you can change what you are looking at and select
       **Save vendor**; if it does not, every box is disabled and the only control is **Back to
       vendors**. The foot of the form carries the record’s dates: when it was created, and when it
       was last edited.`),

    warning(`**Requests**, **Payments** and **History** are working links to this vendor’s supporting
       records. Each needs its corresponding request, payment or audit permission, and record lists
       obey your data scope. Open a linked record and use the contextual back link to return to the
       vendor.

       Vendor Payments contains the payments made to this vendor: those settling its requests, and
       older direct payments recorded against it. A payment is linked to the vendor record, not
       matched by name, so renaming the vendor keeps its payments and a new vendor with the same
       name as a payee starts with none. Deposits, statutory payments and employee reimbursements
       are not vendor payments. They are the same payments that make up its **Paid this year** on
       the list.`, `The Requests, Payments and History tabs`),

    prose(`A GSTIN, PAN, TDS rate or bank value in the wrong format is refused. Each error appears
       beside its field and in a linked summary while preserving the rest of the form. A value
       stored before these checks existed is shown as it is, and must be corrected before the
       record can be saved again. The bank default-payment-mode options follow the configured
       enabled modes and retain an existing legacy value, but never offer a configured mode the product does not know.`),

    section(`Retiring a vendor`),

    steps([
      { text: `Open the vendor.` },
      { text: `Change **Status** to \`Inactive\`.` },
      { text: `Select **Save vendor**.` },
    ]),

    prose(`The hint under the field is the whole rule: inactive vendors disappear from new requests but
       stay on old ones. Nothing already raised, approved or paid is touched, and the vendor is
       still reachable from the list once you set the Status filter to \`Inactive\` or \`All\`.`),

    tip(`A vendor cannot be deleted. If a record was created twice by mistake, retire the wrong one
       and note in **Internal notes** which record replaced it — the requests already pointing at
       it keep pointing at it.`),

    faq([
      { q: `A requester says a vendor is missing from their picker.`, a: `The picker offers active vendors only. Check the record’s **Status**, and check the spelling — the picker matches on name, short name, GSTIN and city, not PAN.` },
      { q: `Can a requester add a vendor themselves?`, a: `Only if their role carries the vendor create permission. The picker offers **＋ Add a new vendor** to somebody who could actually complete it, and to nobody else. It opens the vendor form with the name already typed; **Save and return to the request** brings them back to the request form with the new vendor chosen and what they had typed put back. Nothing is submitted until they submit the request; any document they had chosen must be chosen again.` },
      { q: `Two vendors have the same name.`, a: `They cannot. The name is unique across the master and the check ignores case, so a duplicate save is refused with \`A record with this name already exists.\`` },
      { q: `Why can I not see the bank block on a vendor?`, a: `It is a separate permission from the rest of the record. See [Vendor bank details](page:admin/vendor-bank-details).` },
    ]),
  ],
});
