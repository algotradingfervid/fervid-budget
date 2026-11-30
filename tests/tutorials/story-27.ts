/**
 * Video 27 — everyday recoverables. The extra story values this video needs:
 * the recoverables Sunrise Infra has paid out before the video starts
 * (state-27.ts raises, approves and pays them off camera), the advance Vikram
 * raises on camera, and the recoveries recorded on camera.
 *
 * Dates are days from recording day, worked out at recording time, because
 * "overdue" and "due in 30 days" are measured against today.
 */

export type Recoverable27 = {
  key: string;
  /** Who raises it (story person key); their default approver approves it. */
  raisedBy: string;
  /** 'employee_advance' is the Employee advance form; anything else is a Deposit or guarantee, by category label. */
  kind: 'employee_advance' | 'deposit';
  category: string;
  shortTitle: string;
  project?: string;
  /** Deposit or guarantee only: Paid to. */
  payee?: string;
  counterparty?: string;
  /** Employee advance only: What the money is for. */
  advanceFor?: string;
  amount: number;
  purpose: string;
  terms: string;
  /** Expected return date, in days from today. Raised in the future, then backdated when negative. */
  returnInDays: number;
  attachmentName: string;
  utr: string;
};

/** Paid by Meera off camera, in this order (so their numbers are SIP/…/00001 to 00004). */
export const paidRecoverables: Recoverable27[] = [
  {
    key: 'emd',
    raisedBy: 'farhan',
    kind: 'deposit',
    category: 'EMD',
    shortTitle: 'EMD for Sinnar bypass service road tender',
    project: 'Nashik Highway Widening',
    payee: 'Executive Engineer, PWD Nashik Division',
    amount: 150000,
    purpose: 'Earnest money deposit for the Sinnar bypass service road tender.',
    terms: 'PWD refunds the EMD by RTGS within 30 days of the tender result.',
    returnInDays: -12,
    attachmentName: 'PWD tender notice Sinnar bypass.pdf',
    utr: 'ICICR26330150001'
  },
  {
    key: 'advance',
    raisedBy: 'farhan',
    kind: 'employee_advance',
    category: 'Employee advance',
    shortTitle: 'Advance for survey team lodging, Nashik',
    project: 'Nashik Highway Widening',
    advanceFor: 'Lodging and meals for the four-person survey team',
    amount: 40000,
    purpose: 'Survey team stays near the Sinnar stretch for two weeks of levelling work.',
    terms: 'Settled with hotel bills within a week of return; any balance is paid back in cash.',
    returnInDays: 20,
    attachmentName: 'Survey team lodging estimate.pdf',
    utr: 'HDFCN26331040002'
  },
  {
    key: 'site',
    raisedBy: 'anita',
    kind: 'deposit',
    category: 'Site rental deposit',
    shortTitle: 'Deposit for casting yard land, Hinjewadi',
    project: 'Pune Metro Package 4',
    payee: 'Shinde Agro Farms',
    amount: 60000,
    purpose: 'Refundable deposit for the land next to pier P-14, used as a casting yard.',
    terms: 'Refunded when the land is handed back, less any agreed damages.',
    returnInDays: -5,
    attachmentName: 'Shinde land lease agreement.pdf',
    utr: 'HDFCN26331060003'
  },
  {
    key: 'office',
    raisedBy: 'kavya',
    kind: 'deposit',
    category: 'Security deposit',
    shortTitle: 'Security deposit for the new records room',
    project: 'Head Office',
    payee: 'Lakshmi Commercial Estates',
    counterparty: 'Lakshmi Commercial Estates',
    amount: 250000,
    purpose: 'Refundable security deposit for the records room on the second floor.',
    terms: 'Refunded in full when the lease ends, after the handover inspection.',
    returnInDays: 330,
    attachmentName: 'Records room lease deed.pdf',
    utr: 'HDFCN26331250004'
  }
];

/** Off camera: Shinde Agro Farms has already handed back most of the site deposit. */
export const siteReturnedEarlier = {
  amount: 55000,
  reference: 'HDFC credit 26331-55000',
  note: 'Land handed back. Shinde Agro Farms refunded ₹55,000 by NEFT; receipt filed with the lease.'
};

/** On camera: Vikram raises an advance for a site visit. */
export const vikramAdvance = {
  shortTitle: 'Advance for site visit to Nashik',
  advanceFor: 'Travel and stay for the joint inspection',
  amount: 15000,
  purpose: 'Two-day joint inspection of the Nashik highway girders with the client.',
  terms: 'Settled with bills within a week of return.',
  returnInDays: 14,
  attachmentName: 'Nashik inspection notice.pdf'
};

/** On camera: the recoveries. */
export const emdReturn = {
  amount: 150000,
  reference: 'PWD RTGS UTR SBINR26334012345',
  note: 'Tender decided. PWD refunded the full EMD by RTGS; bank statement filed.'
};

export const advanceBills = {
  amount: 32600,
  reference: 'Expense report ER-114',
  note: 'Hotel and meal bills for the survey team, checked and filed with ER-114.'
};

export const siteAdjustment = {
  amount: 5000,
  reference: 'Journal JV-2611',
  note: 'Kept by Shinde Agro Farms for crop damage, as agreed. Authorised by Rajesh Iyer.'
};
