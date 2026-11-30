/**
 * Video 25 only: the spending a few weeks after go-live, so the variance grid
 * has every kind of row to explain. state-25.ts builds it off camera through
 * the app's own screens. story.ts stays the single source for the company;
 * these are the extra values this video adds on top of it.
 *
 * Two months carry spending: LAST month (a full month, closed and locked after
 * the month-end review) and THIS month (only what is paid so far, never dated
 * after today). Days are clipped to the month's real length and to today.
 */

/** Two heads added off camera: one with no budget and no spend, one paid without a budget. */
export const extraHeads = [
  { project: 'Pune Metro Package 4', name: 'Site safety equipment', dueDay: '' },
  { project: 'Head Office', name: 'Legal and registration', dueDay: '' }
];

/** Vendors added off camera, next to the three from video 6. */
export const extraVendors = [
  { name: 'Shree Ganesh Civil Contractors', shortName: 'Shree Ganesh', type: 'company', categories: 'Civil subcontracting', mode: 'NEFT' },
  { name: 'Godavari Bitumen Suppliers', shortName: 'Godavari Bitumen', type: 'company', categories: 'Bitumen, Aggregates', mode: 'RTGS' },
  { name: 'Hotel Shivneri Residency', shortName: 'Shivneri Residency', type: 'company', categories: 'Lodging', mode: 'NEFT' },
  { name: 'Prabhat Road Estates LLP', shortName: 'Prabhat Estates', type: 'company', categories: 'Office rent', mode: 'NEFT' },
  { name: 'Skyline Power and Broadband', shortName: 'Skyline', type: 'company', categories: 'Utilities', mode: 'NEFT' },
  { name: 'Precision Geo Surveys', shortName: 'Precision Geo', type: 'company', categories: 'Survey, Testing', mode: 'NEFT' }
] as const;

/** The reason last month is locked with, after its spending is in. */
export const closeReason = 'Month-end review done. Accounts closed for the month.';

export type Spend = {
  /** 'last' = last month (paid, then the month is locked); 'this' = this month. */
  month: 'last' | 'this';
  /** Day of the month it was paid (clipped to the month and to today). */
  day: number;
  raisedBy: string;
  project: string;
  head: string;
  vendor: string;
  title: string;
  amount: number;
  invoice: string;
  /** Where the request stops: paid (default), approved but not paid, or waiting for approval. */
  stage?: 'paid' | 'approved' | 'pending';
};

export const spends: Spend[] = [
  // ---- last month: a full month ----
  { month: 'last', day: 4, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', title: 'TMT steel for piers P-9 to P-12', amount: 1640000, invoice: 'DCST/2026/1021' },
  { month: 'last', day: 19, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', title: 'Cement for deck slab casting', amount: 1020000, invoice: 'DCST/2026/1094' },
  { month: 'last', day: 8, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Equipment hire', vendor: 'Sahyadri Earthmovers', title: 'Crane hire, first fortnight', amount: 350000, invoice: 'SE/2026/341' },
  { month: 'last', day: 23, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Equipment hire', vendor: 'Sahyadri Earthmovers', title: 'Crane hire, second fortnight', amount: 250000, invoice: 'SE/2026/366' },
  { month: 'last', day: 20, raisedBy: 'anita', project: 'Pune Metro Package 4', head: 'Subcontractor bills', vendor: 'Shree Ganesh Civil Contractors', title: 'Running bill 6, viaduct formwork', amount: 875000, invoice: 'SGCC/RB-06' },
  { month: 'last', day: 26, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Site travel and lodging', vendor: 'Hotel Shivneri Residency', title: 'Site team lodging for the month', amount: 142500, invoice: 'HSR/2026/882' },
  { month: 'last', day: 9, raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Bitumen and aggregates', vendor: 'Godavari Bitumen Suppliers', title: 'VG-30 bitumen, 40 tonnes', amount: 1120000, invoice: 'GBS/2026/517' },
  { month: 'last', day: 24, raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Bitumen and aggregates', vendor: 'Godavari Bitumen Suppliers', title: '20 mm aggregates for km 14 to 18', amount: 640000, invoice: 'GBS/2026/561' },
  { month: 'last', day: 16, raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Machinery hire', vendor: 'Sahyadri Earthmovers', title: 'Motor grader and roller hire', amount: 512000, invoice: 'SE/2026/352' },
  { month: 'last', day: 5, raisedBy: 'kavya', project: 'Head Office', head: 'Office rent', vendor: 'Prabhat Road Estates LLP', title: 'Head office rent for the month', amount: 350000, invoice: 'PRE/2026/11' },
  { month: 'last', day: 11, raisedBy: 'kavya', project: 'Head Office', head: 'Electricity and internet', vendor: 'Skyline Power and Broadband', title: 'Electricity and leased line', amount: 58420, invoice: 'SPB/2026/7781' },
  { month: 'last', day: 18, raisedBy: 'kavya', project: 'Head Office', head: 'Professional fees', vendor: 'Kulkarni and Associates', title: 'Monthly accounts and GST filing', amount: 95000, invoice: 'KA/2026/208' },
  { month: 'last', day: 27, raisedBy: 'kavya', project: 'Head Office', head: 'Legal and registration', vendor: 'Kulkarni and Associates', title: 'Company registration renewal', amount: 45000, invoice: 'KA/2026/221' },
  // ---- this month: so far ----
  { month: 'this', day: 3, raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Machinery hire', vendor: 'Sahyadri Earthmovers', title: 'Paver hire, first week', amount: 120000, invoice: 'SE/2026/389' },
  { month: 'this', day: 5, raisedBy: 'kavya', project: 'Head Office', head: 'Office rent', vendor: 'Prabhat Road Estates LLP', title: 'Head office rent for the month', amount: 350000, invoice: 'PRE/2026/12' },
  { month: 'this', day: 31, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', title: 'Cement for pier foundations P-14', amount: 185000, invoice: 'DCST/2026/1187' },
  { month: 'this', day: 31, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Subcontractor bills', vendor: 'Shree Ganesh Civil Contractors', title: 'Running bill 7, viaduct formwork', amount: 640000, invoice: 'SGCC/RB-07', stage: 'approved' },
  { month: 'this', day: 31, raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Bitumen and aggregates', vendor: 'Godavari Bitumen Suppliers', title: 'VG-30 bitumen, 28 tonnes', amount: 780000, invoice: 'GBS/2026/602', stage: 'pending' },
  { month: 'this', day: 31, raisedBy: 'kavya', project: 'Head Office', head: 'Professional fees', vendor: 'Kulkarni and Associates', title: 'Statutory audit, first instalment', amount: 110000, invoice: 'KA/2026/233', stage: 'pending' }
];
