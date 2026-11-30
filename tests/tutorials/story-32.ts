/**
 * Video 32 (Raising statutory payments) — the extra story values it needs
 * beyond story.ts. state-32.ts builds the history off camera; the spec raises
 * last month's TDS and EPF on camera as Suresh Menon, and Meera pays the TDS.
 */

/** Suresh has no default approver in story.ts; state-32.ts gives him Rajesh, as video 23 does. */
export const sureshApprover = 'rajesh';

/** Last month was locked "before go-live" in video 5; it is opened again to record the bank's payments. */
export const unlockReason32 = 'Opened to record vendor payments made by bank last month.';

export type VendorBill32 = {
  raisedBy: string;
  project: string;
  head: string;
  vendor: string;
  vendorSearch: string;
  title: string;
  purpose: string;
  invoiceNo: string;
  amount: number;
  /** Day of last month the bank transfer went out. */
  paidDay: number;
  mode: 'NEFT' | 'RTGS';
  utr: string;
};

/**
 * Last month's vendor bills, each with TDS kept back at the vendor's rate when
 * Suresh reviewed it: 0.1% on Deccan (194Q), 1% on Sahyadri (194C), 10% on
 * Kulkarni (194J). TDS in all: ₹2,240 + ₹5,400 + ₹4,120 + ₹11,800 = ₹23,560.
 */
export const lastMonthBills: VendorBill32[] = [
  { raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', vendorSearch: 'Deccan', title: 'Cement and TMT bars for piers P-9 to P-12', purpose: 'OPC 53 cement and TMT steel for the P-9 to P-12 pier pours.', invoiceNo: 'DCST/2026/1042', amount: 2240000, paidDay: 6, mode: 'RTGS', utr: 'HDFCR52026110604412' },
  { raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Equipment hire', vendor: 'Sahyadri Earthmovers', vendorSearch: 'Sahyadri', title: 'Crane hire for the viaduct', purpose: 'Crawler crane for the viaduct stretch, one month.', invoiceNo: 'SE/26/318', amount: 540000, paidDay: 12, mode: 'RTGS', utr: 'HDFCR52026111204587' },
  { raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Machinery hire', vendor: 'Sahyadri Earthmovers', vendorSearch: 'Sahyadri', title: 'Graders and rollers hire', purpose: 'Motor grader and two vibratory rollers for the km 12 to 18 stretch.', invoiceNo: 'SE/26/322', amount: 412000, paidDay: 16, mode: 'NEFT', utr: 'HDFCN26111604623' },
  { raisedBy: 'kavya', project: 'Head Office', head: 'Professional fees', vendor: 'Kulkarni and Associates', vendorSearch: 'Kulkarni', title: 'Statutory audit fees', purpose: 'Statutory audit fieldwork for the half-year.', invoiceNo: 'KA/2026/0911', amount: 118000, paidDay: 20, mode: 'NEFT', utr: 'HDFCN26112004658' }
];

/** The TDS deducted on lastMonthBills, which Suresh deposits on camera. */
export const tdsLastMonth = 23560;

/**
 * Paid late, off camera: GST for the month before last, due on the 20th of
 * last month, deposited today with interest. Raised by Suresh, approved by
 * Rajesh, paid by Meera.
 */
export const lateGst = {
  categoryValue: 'gst',
  dueDay: 20,
  amount: 186900,
  interest: 1400,
  purpose: 'GST payable for the month, from the GSTR-3B, with interest for the late deposit.',
  attachmentName: 'GSTR-3B working.pdf',
  mode: 'NEFT',
  utr: 'HDFCN26120104701'
};

/** On camera: last month's TDS, due on the 7th of this month. */
export const tds = {
  category: 'TDS — tax deducted at source',
  dueDay: 7,
  purpose: 'TDS deducted on last month’s vendor bills.',
  attachmentName: 'TDS working.pdf',
  /** Meera's bank transfer on camera. */
  mode: 'NEFT',
  utr: 'HDFCN26120104735'
};

/**
 * On camera: last month's EPF, split across the projects whose staff it
 * covers. The staff-cost heads are added off camera (state-32.ts).
 */
export const staffHead = 'Staff salaries and PF';
export const epf = {
  category: 'EPF — provident fund',
  dueDay: 15,
  purpose: 'EPF for site and office staff.',
  attachmentName: 'EPF ECR working.pdf',
  lines: [
    { project: 'Pune Metro Package 4', amount: 41600 },
    { project: 'Nashik Highway Widening', amount: 26800 }
  ]
};
export const epfTotal = epf.lines.reduce((s, l) => s + l.amount, 0); // ₹68,400

/** The projects that get a staff-cost head off camera. */
export const staffHeadProjects = ['Pune Metro Package 4', 'Nashik Highway Widening', 'Head Office'];
