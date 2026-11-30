/**
 * The one story the whole series tells: Sunrise Infra Projects Pvt Ltd, from
 * an empty DOSA to its first paid request. Every video, on camera or
 * off (state.ts), uses these names and figures, so the company looks the same
 * from video 1 to video 8. Change a value here, never in a spec.
 *
 * Amounts are whole rupees. Months are worked out at recording time (see
 * state.ts), because the go-live payment in video 8 is dated today and must
 * land in a month that has a budget.
 */

export const series = {
  title: 'Setting up DOSA for a new company',
  company: 'Sunrise Infra Projects Pvt Ltd',
  companyShort: 'Sunrise Infra'
};

/**
 * The video series. A spec picks one with `series` in defineTutorial; without
 * it, the number decides: 1–19 setup, 21–39 using. `first` and `count` give
 * the "Video 1 of 8" numbering on screen (video 21 is shown as video 1).
 */
export const allSeries = {
  setup: { key: 'setup', title: series.title, first: 1, count: 8 },
  using: { key: 'using', title: 'Using DOSA day to day', first: 21, count: 16 }
} as const;
export type SeriesKey = keyof typeof allSeries;
export type Series = (typeof allSeries)[SeriesKey];

export function seriesFor(n: number, key?: SeriesKey): Series {
  if (key) return allSeries[key];
  if (n >= 1 && n <= 19) return allSeries.setup;
  if (n >= 21 && n <= 39) return allSeries.using;
  throw new Error(`story: video ${n} is in no series; pass series: 'setup' | 'using'`);
}

/** The eight videos, in order. `slug` names the output files. */
export const videos = [
  { n: 1, slug: '01-welcome-and-first-sign-in', title: 'Welcome, first sign-in and the setup roadmap' },
  { n: 2, slug: '02-company-rules', title: 'Company rules' },
  { n: 3, slug: '03-roles-and-people', title: 'Roles and people' },
  { n: 4, slug: '04-projects-and-expense-heads', title: 'Projects and expense heads' },
  { n: 5, slug: '05-budgets-and-monthly-plans', title: 'Budgets and monthly plans' },
  { n: 6, slug: '06-vendors-and-bank-details', title: 'Vendors and their bank details' },
  { n: 7, slug: '07-recoverables-and-notifications', title: 'Recoverable categories and notifications' },
  { n: 8, slug: '08-go-live-check', title: 'Go-live check: the first request, end to end' }
] as const;

/**
 * The first administrator. serve.sh creates her with `firstPassword` (what
 * the person who installed the app hands over); video 1 changes it to
 * `password`, which every later video signs in with.
 */
export const admin = {
  name: 'Priya Sharma',
  title: 'Finance and Administration Lead',
  email: 'priya.sharma@sunriseinfra.example',
  firstPassword: 'Sunrise@Start2026',
  password: 'Priya#Sunrise2026'
};

/** Starting password for everybody Priya adds in video 3. */
export const teamPassword = 'Sunrise@Team2026';

/** Role names exactly as the Users screen labels them (the part before " — "). */
export type RoleName = 'Requester' | 'Manager' | 'Accounts' | 'Admin' | 'Accounts Manager';

export type Person = {
  key: string;
  name: string;
  title: string;
  email: string;
  roles: RoleName[];
  /** key of their default approver, if they raise requests. */
  approver?: string;
};

/** Video 3 — the people. Listed in the order Priya adds them (approvers first). */
export const people: Person[] = [
  { key: 'rajesh', name: 'Rajesh Iyer', title: 'Managing Director', email: 'rajesh.iyer@sunriseinfra.example', roles: ['Manager'] },
  { key: 'anita', name: 'Anita Desai', title: 'Project Manager, Pune Metro', email: 'anita.desai@sunriseinfra.example', roles: ['Requester', 'Manager'], approver: 'rajesh' },
  { key: 'farhan', name: 'Farhan Qureshi', title: 'Project Manager, Nashik Highway', email: 'farhan.qureshi@sunriseinfra.example', roles: ['Requester', 'Manager'], approver: 'rajesh' },
  { key: 'vikram', name: 'Vikram Singh', title: 'Site Engineer, Pune Metro', email: 'vikram.singh@sunriseinfra.example', roles: ['Requester'], approver: 'anita' },
  { key: 'kavya', name: 'Kavya Reddy', title: 'Office Administrator', email: 'kavya.reddy@sunriseinfra.example', roles: ['Requester'], approver: 'rajesh' },
  { key: 'meera', name: 'Meera Nair', title: 'Accounts Executive', email: 'meera.nair@sunriseinfra.example', roles: ['Accounts'] },
  { key: 'suresh', name: 'Suresh Menon', title: 'Finance Controller', email: 'suresh.menon@sunriseinfra.example', roles: ['Accounts Manager'] }
];

export const person = (key: string): Person => {
  const p = people.find((x) => x.key === key);
  if (!p) throw new Error(`story: no person "${key}"`);
  return p;
};

/** Video 2 — company rules, as saved on the Configuration screen. */
export const configuration = {
  numberPrefix: 'SIP',
  yearSegment: 'financial' as 'calendar' | 'financial' | 'none', // April to March
  numberWidth: 5,
  requireAttachments: true,
  attachmentMaxMb: 10,
  urgencyMode: 'reason' as 'reason' | 'free' | 'disabled',
  allowApproverChoice: false, // requests always go to the person's default approver
  paymentModes: 'NEFT, RTGS, UPI, Cheque',
  reminderPendingDays: 3,
  reminderRepeatDays: 2,
  reminderStaleDays: 5,
  accountsReview: false
};

export type Head = { name: string; dueDay: number; monthlyBudget: number };
export type Project = { name: string; heads: Head[] };

/** Video 4 — projects and their expense heads; video 5 — the monthly budget of each head. */
export const projects: Project[] = [
  {
    name: 'Pune Metro Package 4',
    heads: [
      { name: 'Cement and steel', dueDay: 10, monthlyBudget: 2500000 },
      { name: 'Equipment hire', dueDay: 15, monthlyBudget: 600000 },
      { name: 'Subcontractor bills', dueDay: 20, monthlyBudget: 1500000 },
      { name: 'Site travel and lodging', dueDay: 25, monthlyBudget: 150000 }
    ]
  },
  {
    name: 'Nashik Highway Widening',
    heads: [
      { name: 'Bitumen and aggregates', dueDay: 10, monthlyBudget: 1800000 },
      { name: 'Machinery hire', dueDay: 15, monthlyBudget: 450000 },
      { name: 'Survey and testing', dueDay: 22, monthlyBudget: 200000 }
    ]
  },
  {
    name: 'Head Office',
    heads: [
      { name: 'Office rent', dueDay: 5, monthlyBudget: 350000 },
      { name: 'Electricity and internet', dueDay: 10, monthlyBudget: 60000 },
      { name: 'Professional fees', dueDay: 18, monthlyBudget: 120000 }
    ]
  }
];

/**
 * Video 4 — on camera, the first project is added under its short name and
 * renamed to projects[0].name once its heads exist; one head is switched off
 * and straight back on, to show deactivating. Both end as the story values.
 */
export const projectFirstName = 'Pune Metro';
export const headSwitchedOff = 'Survey and testing';

/** Video 5 budgets the current month and the next `budgetMonthsAhead` months. */
export const budgetMonthsAhead = 1;

/**
 * Video 5 — this month is typed in on Budgets; each later month is made with
 * Create budget, copying this month. Last month (before go-live, never used)
 * is locked on camera with this reason. No month a payment is dated in
 * (video 8 pays today) is ever locked.
 */
export const lockReason = 'Before go-live: no spending is recorded in this month.';

export type Vendor = {
  name: string;
  shortName: string;
  type: 'company' | 'proprietor' | 'individual';
  categories: string;
  gstin: string;
  pan: string;
  tdsSection: '' | '194C' | '194J' | '194Q';
  tdsRate: string;
  contactPerson: string;
  phone: string;
  email: string;
  address: string;
  city: string;
  state: string;
  stateCode: string;
  bank: { accountName: string; accountNumber: string; ifsc: string; bankName: string; branch: string };
  defaultMode: 'NEFT' | 'RTGS' | 'UPI' | 'Cheque';
  paymentTermsDays: number;
};

/** Video 6 — vendors. All identifiers are made up but pass the app's format checks. */
export const vendors: Vendor[] = [
  {
    name: 'Deccan Cement and Steel Traders',
    shortName: 'Deccan Cement',
    type: 'company',
    categories: 'Cement, Steel',
    gstin: '27AAFCD4821K1Z3',
    pan: 'AAFCD4821K',
    tdsSection: '194Q',
    tdsRate: '0.1',
    contactPerson: 'Sanjay Patil',
    phone: '9822012345',
    email: 'accounts@deccancement.example',
    address: 'Plot 14, Market Yard Road',
    city: 'Pune',
    state: 'Maharashtra',
    stateCode: '27',
    bank: { accountName: 'Deccan Cement and Steel Traders', accountNumber: '50200012345678', ifsc: 'HDFC0001234', bankName: 'HDFC Bank', branch: 'Pune Camp' },
    defaultMode: 'NEFT',
    paymentTermsDays: 30
  },
  {
    name: 'Sahyadri Earthmovers',
    shortName: 'Sahyadri',
    type: 'proprietor',
    categories: 'Equipment hire',
    gstin: '27BQXPS5678L1Z2',
    pan: 'BQXPS5678L',
    tdsSection: '194C',
    tdsRate: '1',
    contactPerson: 'Ganesh Shinde',
    phone: '9763045678',
    email: 'sahyadri.earthmovers@example.in',
    address: 'Gat No. 112, Ambad MIDC',
    city: 'Nashik',
    state: 'Maharashtra',
    stateCode: '27',
    bank: { accountName: 'Sahyadri Earthmovers', accountNumber: '025105004321', ifsc: 'ICIC0000251', bankName: 'ICICI Bank', branch: 'Nashik Road' },
    defaultMode: 'RTGS',
    paymentTermsDays: 15
  },
  {
    name: 'Kulkarni and Associates',
    shortName: 'Kulkarni CA',
    type: 'company',
    categories: 'Professional services',
    gstin: '27AAKFK9012M1Z8',
    pan: 'AAKFK9012M',
    tdsSection: '194J',
    tdsRate: '10',
    contactPerson: 'Neha Kulkarni',
    phone: '9850098765',
    email: 'office@kulkarniassociates.example',
    address: '3rd Floor, Prabhat Road',
    city: 'Pune',
    state: 'Maharashtra',
    stateCode: '27',
    bank: { accountName: 'Kulkarni and Associates', accountNumber: '38765432109', ifsc: 'SBIN0005678', bankName: 'State Bank of India', branch: 'Deccan Gymkhana' },
    defaultMode: 'NEFT',
    paymentTermsDays: 7
  }
];

/**
 * Video 7 — recoverable categories. The app ships six (Employee advance, EMD,
 * PBG, ICD, Security deposit, Other); Sunrise adds one of its own.
 */
export const recoverableCategoryAdded = { name: 'Site rental deposit', requires: 'project' as 'none' | 'project' | 'counterparty' | 'both' };

/** Video 7 — the email settings on Notification rules. */
export const notifications = {
  smtpHost: 'smtp.sunriseinfra.example',
  smtpPort: 587,
  smtpUsername: 'budget@sunriseinfra.example',
  fromName: 'Sunrise Infra — DOSA',
  fromAddress: 'budget@sunriseinfra.example',
  baseUrl: 'https://budget.sunriseinfra.example',
  managementCopy: 'rajesh.iyer@sunriseinfra.example'
};

/** Video 8 — the first request, raised on camera by Vikram, approved by Anita, paid by Meera. */
export const firstRequest = {
  raisedBy: 'vikram',
  approvedBy: 'anita',
  paidBy: 'meera',
  project: 'Pune Metro Package 4',
  head: 'Cement and steel',
  vendor: 'Deccan Cement and Steel Traders',
  shortTitle: 'Cement for pier foundations P-14',
  purpose: '400 bags of OPC 53 grade cement for the P-14 pier foundation pour.',
  invoiceNo: 'DCST/2026/1187',
  amount: 185000,
  paymentMode: 'NEFT',
  /** Video 8 only: the bank's transaction reference Meera types, and the invoice's age in days on recording day. */
  utrReference: 'HDFCN26334081187',
  invoiceDaysAgo: 3,
  attachmentName: 'Deccan invoice DCST-2026-1187.pdf'
};
