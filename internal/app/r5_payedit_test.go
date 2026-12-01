package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// Round 5, task PAYEDIT, through the real HTTP app.

// payeditSetup records a direct payment on a fresh head and adds a second,
// open head whose project sorts first, so a form that drops the payment's own
// head would select that one. It returns the payment, its head and the other.
func payeditSetup(t *testing.T, s *appTestServer) (payID, headID, otherID int64) {
	t.Helper()
	admin, headID := s.seedHead("Utilities")
	projectID, err := s.st.UpsertProject(s.ctx, 0, "Aaa First Project", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherID, err = s.st.UpsertHead(s.ctx, 0, projectID, "Aaa Office Rent", "5", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	payID, err = s.st.CreatePayment(s.ctx, admin, store.PaymentInput{HeadID: headID, PaidOn: "2026-11-02", Amount: 1000, VendorPayee: "Electricity Board", PaymentMode: "cash"})
	if err != nil {
		t.Fatal(err)
	}
	return payID, headID, otherID
}

// payeditRetireHead retires head id (keeping its project, name and order).
func payeditRetireHead(t *testing.T, s *appTestServer, id int64) {
	t.Helper()
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE heads SET active=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
}

// payeditSelectedHead is the head_id option the edit form selects, or "" when
// none is selected (the browser then sends the first option).
func payeditSelectedHead(t *testing.T, body string) (value, label string) {
	t.Helper()
	start := strings.Index(body, `<select name="head_id"`)
	if start < 0 {
		t.Fatalf("no head select on the edit form:\n%s", body)
	}
	sel := body[start:]
	sel = sel[:strings.Index(sel, "</select>")]
	m := regexp.MustCompile(`<option value="(\d+)" selected>([^<]*)</option>`).FindStringSubmatch(sel)
	if m == nil {
		return "", ""
	}
	return m[1], m[2]
}

// payeditHeadOf is the head a payment is stored on.
func payeditHeadOf(t *testing.T, s *appTestServer, payID int64) int64 {
	t.Helper()
	p, err := s.st.Payment(s.ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	return p.HeadID
}

// payeditForm is the edit form as the browser sends it with head headID.
func payeditForm(headID int64, ref string) url.Values {
	return url.Values{"head_id": {fmt.Sprint(headID)}, "paid_on": {"2026-11-02"}, "amount": {"₹10.00"},
		"vendor_payee": {"Electricity Board"}, "payment_mode": {"cash"}, "reference_no": {ref}}
}

// QUA-01 (R5-3): the edit form of a payment whose head was retired shows that
// head, selected and marked retired, with a warning. Saving it unchanged is
// refused with the retired-head reason, on the same form, and the payment
// stays on its head. It is never moved to whichever head sorts first.
func TestPayeditRetiredHeadIsShownAndNeverSwapped(t *testing.T) {
	s := newAppTestServer(t)
	payID, headID, _ := payeditSetup(t, s)
	payeditRetireHead(t, s, headID)
	s.loginAdmin()

	body := s.get(fmt.Sprintf("/payments/%d/edit", payID))
	value, label := payeditSelectedHead(t, body)
	if value != fmt.Sprint(headID) {
		t.Fatalf("edit form selects head %q (%s), want the payment's own retired head %d", value, label, headID)
	}
	if !strings.Contains(label, "(retired)") {
		t.Errorf("the retired head is not marked retired: %q", label)
	}
	mustContain(t, "retired head warning", body, "This payment charges a head that has since been retired", "Rent Utilities")

	// The form as the browser sends it: the selected head, a new reference.
	resp := s.postForm(fmt.Sprintf("/payments/%d/edit", payID), payeditForm(headID, "UTR-PAYEDIT-1"))
	requireStatus(t, resp, http.StatusBadRequest)
	refused := responseBody(t, resp)
	mustContain(t, "refusal", strings.ToLower(refused), "rent utilities was retired. ask an administrator to reactivate it before paying.")
	mustContain(t, "typed values kept", refused, "UTR-PAYEDIT-1")
	if value, _ := payeditSelectedHead(t, refused); value != fmt.Sprint(headID) {
		t.Fatalf("the refused form selects head %q, want the retired head %d", value, headID)
	}
	if got := payeditHeadOf(t, s, payID); got != headID {
		t.Fatalf("payment moved to head %d, want it kept on %d", got, headID)
	}
}

// QUA-01: a head whose project was retired counts as retired too.
func TestPayeditRetiredProjectHeadIsShown(t *testing.T) {
	s := newAppTestServer(t)
	payID, headID, _ := payeditSetup(t, s)
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE projects SET active=0 WHERE id=(SELECT project_id FROM heads WHERE id=?)`, headID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get(fmt.Sprintf("/payments/%d/edit", payID))
	value, label := payeditSelectedHead(t, body)
	if value != fmt.Sprint(headID) || !strings.Contains(label, "(retired)") {
		t.Fatalf("edit form selects %q (%s), want head %d marked retired", value, label, headID)
	}
	mustContain(t, "retired project warning", body, "This payment charges a head that has since been retired")
}

// QUA-01: a crafted POST naming a second retired head is refused, and the
// form drawn again lists both retired heads, marked, under one warning that
// speaks of them in the plural. The payment stays on its own head.
func TestPayeditTwoRetiredHeadsWarnInThePlural(t *testing.T) {
	s := newAppTestServer(t)
	payID, headID, otherID := payeditSetup(t, s)
	payeditRetireHead(t, s, headID)
	payeditRetireHead(t, s, otherID)
	s.loginAdmin()

	resp := s.postForm(fmt.Sprintf("/payments/%d/edit", payID), payeditForm(otherID, "UTR-PAYEDIT-3"))
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refusal", strings.ToLower(body), "aaa office rent was retired. ask an administrator to reactivate it before paying.")
	mustContain(t, "both heads marked", body, "Rent Utilities (retired)", "Aaa Office Rent (retired)")
	mustContain(t, "plural warning", body, "The heads ", " were retired, or their projects were,")
	mustNotContain(t, "plural warning", body, " was retired, or its project was,")
	if value, _ := payeditSelectedHead(t, body); value != fmt.Sprint(otherID) {
		t.Fatalf("the refused form selects head %q, want the posted head %d", value, otherID)
	}
	if got := payeditHeadOf(t, s, payID); got != headID {
		t.Fatalf("payment moved to head %d, want it kept on %d", got, headID)
	}
}

// Positive control: choosing an open head on purpose moves the payment, and a
// payment on an open head shows no retired mark or warning.
func TestPayeditChoosingAnOpenHeadStillSaves(t *testing.T) {
	s := newAppTestServer(t)
	payID, headID, otherID := payeditSetup(t, s)
	s.loginAdmin()
	body := s.get(fmt.Sprintf("/payments/%d/edit", payID))
	if value, _ := payeditSelectedHead(t, body); value != fmt.Sprint(headID) {
		t.Fatalf("edit form selects head %q, want %d", value, headID)
	}
	mustNotContain(t, "open head form", body, "(retired)", "has since been retired")

	payeditRetireHead(t, s, headID)
	requireStatus(t, s.postForm(fmt.Sprintf("/payments/%d/edit", payID), payeditForm(otherID, "UTR-PAYEDIT-2")), http.StatusSeeOther)
	if got := payeditHeadOf(t, s, payID); got != otherID {
		t.Fatalf("payment on head %d after choosing head %d", got, otherID)
	}
}

// QUA-04: "Recently paid by you" lists the payer's most recently ENTERED
// linked payments. A linked payment entered just now for an older date is
// listed even when 200 newer-dated direct payments were entered before it.
func TestPayeditRecentPaidRanksByEntryNotPaymentDate(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Recent5")
	linked := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
	s.accountsR3LoginPayer()
	payscreenPay(t, s, linked, headID, "1000.00", "settled", "", "UTR-PAYEDIT-R")
	if _, err := s.st.DB().ExecContext(s.ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<201)
		INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,created_at,updated_at)
		SELECT ?, '2026-11-0'||(1+(i%9)), 1000*i, 'Electricity Board', (SELECT entered_by FROM payments WHERE request_id=?), '2026-01-01 08:00:00', '2026-01-01 08:00:00' FROM n`,
		headID, linked); err != nil {
		t.Fatal(err)
	}
	recent := payscreenRecentPaid(t, s.get("/payments/new"))
	mustContain(t, "recently paid", recent, requestNumber(1))
	mustNotContain(t, "recently paid", recent, "You have not")
}

// QUA-04: newest entry first, at most five, and a payer with only direct
// payments is told they have not paid a request, not that they have recorded
// nothing.
func TestPayeditRecentPaidOrderAndEmptyText(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Recent6")
	payer := s.accountsR3LoginPayer()
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by)
		VALUES(?, '2026-11-02', 1000, 'Electricity Board', ?)`, headID, payer.ID); err != nil {
		t.Fatal(err)
	}
	empty := payscreenRecentPaid(t, s.get("/payments/new"))
	mustContain(t, "empty text", empty, "You have not paid a request yet.")

	var ids []int64
	for seq := 1; seq <= 6; seq++ {
		id := s.seedApprovedRequest(seq, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 100000)
		payscreenPay(t, s, id, headID, "1000.00", "settled", "", fmt.Sprintf("UTR-PAYEDIT-%d", seq))
		ids = append(ids, id)
	}
	// Entry times one minute apart, the oldest entry carrying the newest date.
	for i, id := range ids {
		if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payments SET created_at=datetime('2026-11-01 10:00:00', ?), paid_on=? WHERE request_id=?`,
			fmt.Sprintf("+%d minutes", i), fmt.Sprintf("2026-10-%02d", 20-i), id); err != nil {
			t.Fatal(err)
		}
	}
	// 200 direct payments entered long before, dated between the linked ones
	// (after seq 4-6, before seq 1-3). Ranking by payment date first, the
	// panel would see seq 1-3 only: the oldest entries, not the newest five.
	if _, err := s.st.DB().ExecContext(s.ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<200)
		INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,created_at,updated_at)
		SELECT ?, '2026-10-17', 1000*i, 'Electricity Board', ?, '2026-01-01 08:00:00', '2026-01-01 08:00:00' FROM n`,
		headID, payer.ID); err != nil {
		t.Fatal(err)
	}
	recent := payscreenRecentPaid(t, s.get("/payments/new"))
	mustNotContain(t, "sixth-newest entry", recent, requestNumber(1))
	last := -1
	for seq := 6; seq >= 2; seq-- {
		at := strings.Index(recent, requestNumber(seq))
		if at < 0 || at < last {
			t.Fatalf("%s missing or out of entry order in:\n%s", requestNumber(seq), recent)
		}
		last = at
	}
}
