/**
 * Video 23 (Accounts review) — the extra story values it needs beyond
 * story.ts. state-23.ts puts these requests into Accounts review off camera;
 * the spec reviews them on camera as Suresh Menon.
 */

export type ReviewInvoice = {
  key: string;
  raisedBy: string; // story person key
  approvedBy: string; // their default approver's key
  project: string;
  head: string;
  vendor: string;
  shortTitle: string;
  purpose: string;
  invoiceNo: string;
  invoiceDaysAgo: number;
  amount: number;
  attachmentName: string;
};

/** Raised and approved off camera, in this order, so the oldest is first in the list. */
export const reviewInvoices: ReviewInvoice[] = [
  {
    key: 'excavator',
    raisedBy: 'farhan',
    approvedBy: 'rajesh',
    project: 'Nashik Highway Widening',
    head: 'Machinery hire',
    vendor: 'Sahyadri Earthmovers',
    shortTitle: 'Excavator hire, chainage 12 to 14 km',
    purpose: 'Two excavators for 20 days for the cutting work between chainage 12 and 14 km.',
    invoiceNo: 'SE/2026/0412',
    invoiceDaysAgo: 4,
    amount: 120000,
    attachmentName: 'Sahyadri invoice SE-2026-0412.pdf'
  },
  {
    key: 'steel',
    raisedBy: 'vikram',
    approvedBy: 'anita',
    project: 'Pune Metro Package 4',
    head: 'Cement and steel',
    vendor: 'Deccan Cement and Steel Traders',
    shortTitle: 'TMT steel bars for pier P-15',
    purpose: '12 tonnes of 16 mm TMT bars for the P-15 pier cage.',
    invoiceNo: 'DCST/2026/1243',
    invoiceDaysAgo: 2,
    amount: 340000,
    attachmentName: 'Deccan invoice DCST-2026-1243.pdf'
  },
  {
    key: 'audit',
    raisedBy: 'kavya',
    approvedBy: 'rajesh',
    project: 'Head Office',
    head: 'Professional fees',
    vendor: 'Kulkarni and Associates',
    shortTitle: 'Internal audit fees, first half',
    purpose: 'Internal audit for April to September, as per the engagement letter.',
    invoiceNo: 'KA/26-27/088',
    invoiceDaysAgo: 1,
    amount: 90000,
    attachmentName: 'Kulkarni invoice KA-26-27-088.pdf'
  }
];

/** The send-back comment Suresh types on camera for the excavator request. */
export const sendBackComment =
  'The invoice says ₹1,12,000, not ₹1,20,000. Please check with Sahyadri.';

/** The note Suresh leaves for Meera when he approves the steel request. */
export const noteToMeera = 'Pay by NEFT before Friday.';

/**
 * Raised off camera by Suresh (the Accounts Manager raises statutory
 * payments) and approved by Rajesh: last month's TDS. Its period and due
 * date are worked out at recording time in state-23.ts.
 */
export const statutoryTds = {
  raisedBy: 'suresh',
  approvedBy: 'rajesh',
  category: 'TDS — tax deducted at source',
  categoryValue: 'tds',
  amount: 48500,
  purpose: 'TDS deducted on vendor payments last month, to be deposited with the Income Tax Department.',
  attachmentName: 'TDS working.pdf'
};

/** Suresh has no default approver in story.ts; state-23.ts gives him Rajesh, who approves his statutory requests. */
export const sureshApprover = 'rajesh';
