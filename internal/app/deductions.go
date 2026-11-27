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
// Pending is true while no live payment has carried them yet (the next
// payment will); then Net is the net to transfer. Once paid, Payment is the
// payment that carried them and Bank is what left the bank across the
// request's live payments.
type DeductionsView struct {
	Gross   int64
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
	// Outcome is what the payment being confirmed settles: bank plus
	// deductions.
	Outcome int64

	deductions []store.Deduction
}

// deductionsView builds the view for req, or nil when the request carries no
// deductions (the screens then show exactly what they did before). payments
// are the request's payments in any order, voided ones included.
func (a *App) deductionsView(r *http.Request, req store.Request, payments []store.Payment) (*DeductionsView, error) {
	var live []store.Payment
	for _, p := range payments {
		if p.VoidedAt == nil {
			live = append(live, p)
		}
	}
	v := &DeductionsView{Gross: approvedOf(req), SetBy: req.AccountsReviewedByName, SetOn: longDateOf(req.AccountsReviewedAt)}
	var ds []store.Deduction
	var err error
	if len(live) == 0 {
		v.Pending = true
		ds, err = a.st.RequestDeductions(r.Context(), req.ID)
	} else {
		for _, p := range live {
			if p.DeductionsTotal > 0 {
				v.Payment = p
				ds, err = a.st.PaymentDeductions(r.Context(), p.ID)
				break
			}
		}
		for _, p := range live {
			v.Bank += p.BankAmount()
		}
		if len(live) == 1 {
			v.Month = monthLongOf(live[0].PaidOn)
		}
	}
	if err != nil || len(ds) == 0 {
		return nil, err
	}
	for _, d := range ds {
		v.Lines = append(v.Lines, DeductionLine{Label: store.DeductionLabel(d), Amount: d.Amount})
	}
	v.deductions = ds
	v.Total = store.DeductionsTotal(ds)
	v.Net = v.Gross - v.Total
	if v.Pending {
		v.Breakdown = store.BankPlusDeductions(v.Net, ds)
	} else {
		v.Breakdown = store.BankPlusDeductions(v.Bank, ds)
	}
	return v, nil
}

// requestDeductionsView loads req's payments and builds its view.
func (a *App) requestDeductionsView(r *http.Request, req store.Request) (*DeductionsView, error) {
	payments, err := a.st.RequestPayments(r.Context(), req.ID)
	if err != nil {
		return nil, err
	}
	return a.deductionsView(r, req, payments)
}

// pendingDeductionsView is the view for payment entry and its confirm
// window: only deductions the next payment will carry.
func (a *App) pendingDeductionsView(r *http.Request, req store.Request) (*DeductionsView, error) {
	v, err := a.requestDeductionsView(r, req)
	if err != nil || v == nil || !v.Pending {
		return nil, err
	}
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

// requestDetailDeductions is the view for the request page: the deductions
// once a payment carried them, or, before that, the ones the assignee will
// apply while the request is with Accounts. A draft left on a request that
// went back for review is not shown here (Accounts review shows it).
func (a *App) requestDetailDeductions(r *http.Request, req store.Request) (*DeductionsView, error) {
	v, err := a.requestDeductionsView(r, req)
	if err != nil || v == nil {
		return nil, err
	}
	if v.Pending && req.Status != "processing" && req.Status != "approved" {
		return nil, nil
	}
	return v, nil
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
	v.Outcome = p.Paid + v.Total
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

// monthLongOf is "November 2026" for a YYYY-MM-DD day.
func monthLongOf(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	return t.Format("January 2006")
}
