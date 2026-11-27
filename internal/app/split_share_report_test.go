package app

import (
	"testing"

	"fervidbudget/internal/store"
)

// The report drill-down for one head shows a split EPF payment at that head's
// share, marked "share of ₹X split payment", never at the whole bank payment.
func TestReportDrilldownShowsSplitShare(t *testing.T) {
	s := newAppTestServer(t)
	actor, headA := s.seedHead("SiteShare")
	_, headB := s.seedHead("HQShare")
	pay, err := s.st.CreatePayment(s.ctx, actor, store.PaymentInput{HeadID: headA, PaidOn: "2026-04-15", Amount: 21230000, VendorPayee: "EPFO", PaymentMode: "neft"})
	if err != nil {
		t.Fatal(err)
	}
	// The rows a paid split EPF request leaves (writePaymentSplitsTx).
	if _, err := s.st.DB().Exec(`INSERT INTO payment_splits(payment_id,head_id,amount) VALUES(?,?,8200000),(?,?,13030000)`, pay, headA, pay, headB); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get(reportDetailURL(store.ReportRow{Period: "2026-04", HeadID: headB, ProjectID: projectOf(t, s, headB)}, ""))
	panel := between(t, body, "Payments behind these actuals", "</section>")
	mustContain(t, "the head's payments", panel, "EPFO", "₹1,30,300.00", "share of ₹2,12,300.00 split payment")
	mustNotContain(t, "the head's payments", panel, `data-label="Amount">₹2,12,300.00`)
}
