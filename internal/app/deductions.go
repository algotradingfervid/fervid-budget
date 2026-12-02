package app

// Deductions on payments (CR-03/05, mock-up screens D and E): what the
// assignee transfers (approved gross less the deductions the Accounts Manager
// set), the confirm window's outcome, and the request page's payment outcome.
// The figures are worked out here so every screen reads them the same way.

import (
	"net/http"
	"time"

	"fervidbudget/internal/store"
)

// DeductionLine is one deduction as the screens show it.
type DeductionLine struct {
	Label  string // "TDS 194C at 2%"
	Amount int64
}

// DeductionsView is a request's deductions with the figures around them.
// Pending is true for the lines the next payment will carry; then Gross is
// what is left to pay (the approved amount less Earlier, the earlier
// payments, ruling R1-10) and Net is the net to transfer. Once paid, Payment
// is the first payment that carried deductions, Lines are those of every
// live payment, and Bank is what left the bank across them.
type DeductionsView struct {
	Gross    int64
	Approved int64 // the approved amount the request completes at
	Earlier  int64 // settled by earlier payments, while Pending
	// Applied are the lines earlier payments carried, shown read-only on the
	// request page while Pending (ruling R1-10).
	Applied []DeductionSummaryLine
	Lines   []DeductionLine
	Total   int64
	Net     int64
	SetBy   string // the Accounts Manager who set them
	SetOn   string // "4 November 2026", or ""
	Pending bool
	Payment store.Payment
	Bank    int64
	// Breakdown is "₹98,000.00 bank + ₹2,000.00 TDS" for the bank amount in
	// question: the net while pending, what was paid afterwards.
	Breakdown string
	// Month is "November 2026" when one payment settled it.
	Month string
	// Outcome is what the request has settled once the payment being
	// confirmed is recorded: earlier payments, bank and deductions.
	Outcome int64

	deductions []store.Deduction
}

// newDeductionsView fills the figures every view shares from ds, or returns
// nil when ds is empty (the screens then show exactly what they did before).
func newDeductionsView(req store.Request, ds []store.Deduction) *DeductionsView {
	if len(ds) == 0 {
		return nil
	}
	v := &DeductionsView{Gross: approvedOf(req), Approved: approvedOf(req), SetBy: req.AccountsReviewedByName,
		SetOn: longDateOf(req.AccountsReviewedAt), deductions: ds, Total: store.DeductionsTotal(ds)}
	for _, d := range ds {
		v.Lines = append(v.Lines, DeductionLine{Label: store.DeductionLabel(d), Amount: d.Amount})
	}
	return v
}

// pendingDeductionsView is the view for payment entry and its confirm
// window: the deductions the next payment will carry, taken off what is left
// to pay, or nil when there are none.
func (a *App) pendingDeductionsView(r *http.Request, req store.Request) (*DeductionsView, error) {
	ds, err := a.st.RequestDeductions(r.Context(), req.ID)
	v := newDeductionsView(req, ds)
	if err != nil || v == nil {
		return nil, err
	}
	v.Pending = true
	v.Earlier = req.PaidAmount
	v.Gross -= v.Earlier
	v.Net = v.Gross - v.Total
	v.Breakdown = store.BankPlusDeductions(v.Net, ds)
	return v, nil
}

// paidDeductionsView is the payment outcome: the deductions the request's
// live payments carried, or nil when none carried any.
func (a *App) paidDeductionsView(r *http.Request, req store.Request) (*DeductionsView, error) {
	payments, err := a.st.RequestPayments(r.Context(), req.ID)
	if err != nil {
		return nil, err
	}
	var live []store.Payment
	var first store.Payment
	var ds []store.Deduction
	for _, p := range payments {
		if p.VoidedAt != nil {
			continue
		}
		live = append(live, p)
		if p.DeductionsTotal > 0 {
			lines, err := a.st.PaymentDeductions(r.Context(), p.ID)
			if err != nil {
				return nil, err
			}
			ds = append(ds, lines...)
			if first.ID == 0 || p.ID < first.ID {
				first = p
			}
		}
	}
	v := newDeductionsView(req, ds)
	if v == nil {
		return nil, nil
	}
	v.Payment = first
	for _, p := range live {
		v.Bank += p.BankAmount()
	}
	if len(live) == 1 {
		v.Month = monthLongOf(live[0].PaidOn)
	}
	v.Net = v.Gross - v.Total
	v.Breakdown = store.BankPlusDeductions(v.Bank, ds)
	return v, nil
}

// paymentDeductionsView is the view for one payment's page: the lines that
// payment carried, or nil.
func (a *App) paymentDeductionsView(r *http.Request, p store.Payment) (*DeductionsView, error) {
	if p.DeductionsTotal == 0 {
		return nil, nil
	}
	ds, err := a.st.PaymentDeductions(r.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	v := &DeductionsView{Payment: p, Bank: p.BankAmount(), Total: p.DeductionsTotal, Breakdown: store.BankPlusDeductions(p.BankAmount(), ds)}
	for _, d := range ds {
		v.Lines = append(v.Lines, DeductionLine{Label: store.DeductionLabel(d), Amount: d.Amount})
	}
	return v, nil
}

// requestDetailDeductions is the view for the request page: the ones the
// assignee will apply while the request is with Accounts for payment, else
// the deductions payments carried. A draft left on a request that went back
// for review is not shown here (Accounts review shows it).
func (a *App) requestDetailDeductions(r *http.Request, req store.Request) (*DeductionsView, error) {
	if req.Status == "processing" || req.Status == "approved" {
		v, err := a.pendingDeductionsView(r, req)
		if err != nil {
			return nil, err
		}
		if v != nil {
			// Earlier payments' lines stay visible above the new ones (R1-10).
			v.Applied, err = a.appliedDeductions(r, req)
			return v, err
		}
	}
	return a.paidDeductionsView(r, req)
}

// settlementDeductions loads the deductions the payment being confirmed will
// carry and, when there are some, compares the bank amount typed with the net
// to transfer instead of the approved balance: a bank amount equal to the net
// settles in full.
func (a *App) settlementDeductions(r *http.Request, req store.Request, p *SettlementPreview) (*DeductionsView, error) {
	v, err := a.pendingDeductionsView(r, req)
	if err != nil || v == nil {
		return nil, err
	}
	p.Approved = v.Net
	p.Difference = v.Net - p.Paid
	p.Match = p.Difference == 0
	if p.Match && p.Settlement == "" {
		p.Settlement = "settled"
	}
	v.Bank = p.Paid
	v.Outcome = v.Earlier + p.Paid + v.Total
	v.Breakdown = store.BankPlusDeductions(p.Paid, v.deductions)
	return v, nil
}

// longDateOf is the local calendar day of a stored UTC timestamp
// ("2026-11-04 10:02:00" or RFC 3339) as a person says it, or "".
func longDateOf(ts string) string {
	for _, layout := range []string{time.DateTime, time.RFC3339} {
		if t, err := time.Parse(layout, ts); err == nil {
			return t.In(time.Local).Format("2 January 2006")
		}
	}
	if len(ts) < 10 {
		return ""
	}
	return formatLongDate(ts[:10])
}

// monthLong is "November 2026" for a YYYY-MM month, or the text as given
// when it is not one.
// monthKey is the month's audit key (store.MonthKey), or 0 for a month that
// is not "YYYY-MM".
func monthKey(month string) int64 {
	if k := store.MonthKey(month); k != nil {
		return *k
	}
	return 0
}

func monthLong(month string) string {
	if long := monthLongOf(month + "-01"); long != "" {
		return long
	}
	return month
}

// monthLongOf is "November 2026" for a YYYY-MM-DD day.
func monthLongOf(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	return t.Format("January 2006")
}
