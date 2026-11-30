/**
 * Video 34 only: the values for changing budgets during the year. story.ts
 * stays the single source for the company; these are what this video adds.
 *
 * Months are worked out at recording time (state.ts monthKey): LAST month is
 * paid into and locked off camera; THIS month and NEXT month are budgeted (video
 * 5); the month after next is made on camera by copying next month.
 */

/** Paid last month, off camera, so the locked month has real spending. */
export type Spend = {
  month: 'last' | 'this';
  day: number;
  raisedBy: string;
  project: string;
  head: string;
  vendor: string;
  title: string;
  amount: number;
  invoice: string;
};

export const spends: Spend[] = [
  { month: 'last', day: 4, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', title: 'TMT steel for piers P-9 to P-12', amount: 1640000, invoice: 'DCST/2026/1021' },
  { month: 'last', day: 8, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Equipment hire', vendor: 'Sahyadri Earthmovers', title: 'Crane hire, first fortnight', amount: 350000, invoice: 'SE/2026/341' },
  { month: 'last', day: 23, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Equipment hire', vendor: 'Sahyadri Earthmovers', title: 'Crane hire, second fortnight', amount: 390000, invoice: 'SE/2026/366' },
  { month: 'last', day: 16, raisedBy: 'farhan', project: 'Nashik Highway Widening', head: 'Machinery hire', vendor: 'Sahyadri Earthmovers', title: 'Motor grader and roller hire', amount: 410000, invoice: 'SE/2026/352' },
  { month: 'last', day: 18, raisedBy: 'kavya', project: 'Head Office', head: 'Professional fees', vendor: 'Kulkarni and Associates', title: 'Monthly accounts and GST filing', amount: 95000, invoice: 'KA/2026/208' },
  { month: 'this', day: 1, raisedBy: 'vikram', project: 'Pune Metro Package 4', head: 'Cement and steel', vendor: 'Deccan Cement and Steel Traders', title: 'Cement for pier foundations P-14', amount: 185000, invoice: 'DCST/2026/1187' }
];

/** Last month is locked with this reason off camera, after its month-end review. */
export const closeReason = 'Month-end review done. Accounts closed for the month.';

/** Scene 1: this month's budget line raised, because the viaduct work grew. */
export const revision = { project: 'Pune Metro Package 4', head: 'Subcontractor bills', from: 1500000, to: 1800000 };

/** Scene 2: a head added mid-year, then budgeted this month and next month. */
export const newHead = { project: 'Pune Metro Package 4', name: 'Site safety equipment', dueDay: 12, budget: 80000 };

/** Scene 4: the survey work on the highway is finished, so its head is retired. */
export const retired = { project: 'Nashik Highway Widening', head: 'Survey and testing' };

/** Scene 5: last month's crane hire went over; the extra was approved, so the budget is corrected. */
export const correction = {
  project: 'Pune Metro Package 4',
  head: 'Equipment hire',
  from: 600000,
  to: 750000,
  unlockReason: 'Extra crane hire approved by the MD.',
  relockReason: 'Correction made. Month closed again.'
};
