package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// R3-15 (INP-02, INP-10, QUA-03): invisible, control and bidi characters
// never count as content, single-line fields are stored without them, and
// every free-text writer has its length limit.

// textAInvisible is text with no visible content: zero-width space, word
// joiner, BOM, a bidi override and NUL.
const textAInvisible = "\u200b\u2060\ufeff\u202e\x00"

func textAWantValidation(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("%s: err = %v, want a validation refusal", what, err)
	}
}

func textAWantOK(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s was refused: %v", what, err)
	}
}

func TestTextAIsBlankAndCleanLine(t *testing.T) {
	for _, s := range []string{"", " ", textAInvisible, "\u200b \u00a0\t\n", "\u2066\u2069\u200e\u200f"} {
		if !IsBlank(s) {
			t.Errorf("IsBlank(%q) = false", s)
		}
	}
	for _, s := range []string{"a", "\u200bx", "₹", "తెలుగు"} {
		if IsBlank(s) {
			t.Errorf("IsBlank(%q) = true", s)
		}
	}
	for in, want := range map[string]string{
		"a\x00b":       "ab",
		"\u202eevil":   "evil",
		"line1\nline2": "line1 line2",
		" Cab\tfare ":  "Cab fare",
		"తెలుగు":       "తెలుగు",
	} {
		if got := CleanLine(in); got != want {
			t.Errorf("CleanLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every "required" text check on a request refuses invisible-only text, and
// accepts real text in the same field.
func TestTextARequestRequiredTextIgnoresInvisible(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	recoverable := func(in *RequestInput) {
		in.Type, in.Treatment, in.RecoverableCategory = "recoverable", "recoverable", "other"
		in.ExpectedReturnDate, in.RepaymentNotes, in.ExpenseDate = time.Now().AddDate(0, 6, 0).Format("2006-01-02"), "Refunded on exit", ""
		in.VendorPayee = "Ravi Traders"
	}
	for _, tc := range []struct {
		name string
		set  func(in *RequestInput, text string)
	}{
		{"short title", func(in *RequestInput, v string) { in.ShortTitle = v }},
		{"purpose", func(in *RequestInput, v string) { in.Purpose = v }},
		{"urgency reason", func(in *RequestInput, v string) { in.Urgent, in.UrgencyReason = true, v }},
		{"recoverable payee", func(in *RequestInput, v string) { recoverable(in); in.VendorPayee = v }},
		{"repayment terms", func(in *RequestInput, v string) { recoverable(in); in.RepaymentNotes = v }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := r2ReqinInput(manager.ID, head)
			tc.set(&in, textAInvisible)
			_, err := s.CreateRequest(ctx, requester, in)
			textAWantValidation(t, tc.name+" of invisible characters", err)
			in = r2ReqinInput(manager.ID, head)
			tc.set(&in, "Visible text")
			_, err = s.CreateRequest(ctx, requester, in)
			textAWantOK(t, tc.name+" with real text", err)
		})
	}

	t.Run("duplicate override reason", func(t *testing.T) {
		vendorID := seedTestVendor(t, s, "Kaveri Logistics")
		_, err := s.CreateRequest(ctx, requester, r2DupinvInvoice(manager, head, vendorID, "DUPX-1001", ""))
		textAWantOK(t, "the first invoice", err)
		_, err = s.CreateRequest(ctx, requester, r2DupinvInvoice(manager, head, vendorID, "DUPX-1001", strings.Repeat("\u200b", 10)))
		if !errors.Is(err, ErrDuplicateInvoice) {
			t.Fatalf("ten zero-width spaces overrode the duplicate warning: %v", err)
		}
		_, err = s.CreateRequest(ctx, requester, r2DupinvInvoice(manager, head, vendorID, "DUPX-1001", "Second instalment of the same bill"))
		textAWantOK(t, "a real override reason", err)
	})

	id, err := s.CreateRequest(ctx, requester, r2ReqinInput(manager.ID, head))
	textAWantOK(t, "a plain request", err)
	t.Run("comment", func(t *testing.T) {
		_, err := s.AddRequestComment(ctx, requester, id, "\u200b\u2060")
		textAWantValidation(t, "an invisible comment", err)
		_, err = s.AddRequestComment(ctx, requester, id, "Receipt attached")
		textAWantOK(t, "a real comment", err)
	})
	t.Run("reject reason", func(t *testing.T) {
		textAWantValidation(t, "an invisible reject reason", s.RejectRequest(ctx, manager, id, "\u200b"))
		textAWantValidation(t, "an invisible return comment", s.ReturnRequest(ctx, manager, id, textAInvisible))
		textAWantOK(t, "a real reject reason", s.RejectRequest(ctx, manager, id, "Not this month"))
	})
}

// A request's single-line fields are stored without control, bidi or
// invisible characters, so neither the page nor the CSV carries them.
func TestTextARequestSingleLineFieldsAreStripped(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	for title, want := range map[string]string{
		"a\x00b":       "ab",
		"\u202eevil":   "evil",
		"line1\nline2": "line1 line2",
	} {
		in := r2ReqinInput(manager.ID, head)
		in.ShortTitle = title
		id, err := s.CreateRequest(ctx, requester, in)
		textAWantOK(t, "title "+title, err)
		req, err := s.Request(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if req.ShortTitle != want {
			t.Errorf("title %q stored as %q, want %q", title, req.ShortTitle, want)
		}
	}
}

func TestTextAStatutoryAuthorityIgnoresInvisible(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	in := p.tdsInput()
	in.VendorPayee = "\u200b"
	_, err := s.CreateRequest(t.Context(), p.am, in)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "authority") {
		t.Fatalf("an invisible authority: err = %v, want the authority refusal", err)
	}
	_, err = s.CreateRequest(t.Context(), p.am, p.tdsInput())
	textAWantOK(t, "a named authority", err)
}

// The month lock and unlock reasons: invisible text is no reason, a reason is
// stored as one clean line, and both are capped at 2,000 characters.
func TestTextALockReason(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	u, _ := seedActorAndHead(t, s)
	if err := s.LockMonth(ctx, u, "2027-01", "\u200b"); !errors.Is(err, ErrLockReasonRequired) {
		t.Fatalf("an invisible lock reason: %v", err)
	}
	textAWantValidation(t, "a 2,001-character lock reason", s.LockMonth(ctx, u, "2027-01", strings.Repeat("r", 2001)))
	textAWantOK(t, "a 2,000-character lock reason", s.LockMonth(ctx, u, "2027-01", strings.Repeat("r", 2000)))
	textAWantValidation(t, "a 2,001-character unlock reason", s.UnlockMonth(ctx, u, "2027-01", strings.Repeat("r", 2001)))
	textAWantOK(t, "an unlock with a reason", s.UnlockMonth(ctx, u, "2027-01", "Correction needed"))
	textAWantOK(t, "a lock with control characters", s.LockMonth(ctx, u, "2027-02", "Final\x00 accounts\u202e"))
	var reason string
	if err := s.DB().QueryRowContext(ctx, `SELECT reason FROM month_locks WHERE month='2027-02'`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != "Final accounts" {
		t.Errorf("lock reason stored as %q", reason)
	}
}

// The void reason: invisible text is no reason, a reason is stored as one
// clean line, and it is capped at 2,000 characters.
func TestTextAVoidReason(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	u, head := seedActorAndHead(t, s)
	id, err := s.CreatePayment(ctx, u, PaymentInput{HeadID: head, PaidOn: time.Now().Format("2006-01-02"), Amount: 50000, VendorPayee: "Ravi Traders", PaymentMode: "bank_transfer"})
	textAWantOK(t, "a payment", err)
	textAWantValidation(t, "an invisible void reason", s.VoidPayment(ctx, u, id, textAInvisible))
	textAWantValidation(t, "a 2,001-character void reason", s.VoidPayment(ctx, u, id, strings.Repeat("v", 2001)))
	textAWantOK(t, "a real void reason", s.VoidPayment(ctx, u, id, "Duplicate\x00 entry\u202e"))
	var reason string
	if err := s.DB().QueryRowContext(ctx, `SELECT void_reason FROM payments WHERE id=?`, id).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != "Duplicate entry" {
		t.Errorf("void reason stored as %q", reason)
	}
}

// Accounts review: the send-back comment counts visible characters and is
// capped, and the assign note and deduction lines are capped too.
func TestTextAAccountsReviewText(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()

	back := f.inReview(t, nil)
	textAWantValidation(t, "a send-back of twelve invisible characters",
		f.s.AccountsSendBack(ctx, f.am, back, strings.Repeat("\u200b", 12), f.revision(t, back), 0, true))
	textAWantValidation(t, "a 2,001-character send-back",
		f.s.AccountsSendBack(ctx, f.am, back, strings.Repeat("s", 2001), f.revision(t, back), 0, true))
	textAWantOK(t, "a 2,000-character send-back",
		f.s.AccountsSendBack(ctx, f.am, back, strings.Repeat("s", 2000), f.revision(t, back), 0, true))

	id := f.inReview(t, nil)
	tds := func(section, note string) []Deduction {
		return []Deduction{{Kind: "tds", Section: section, Rate: "2", Amount: 200000, Note: note}}
	}
	for _, tc := range []struct {
		name string
		d    AccountsDecision
	}{
		{"a 2,001-character note", AccountsDecision{Note: strings.Repeat("n", 2001)}},
		{"a 121-character deduction section", AccountsDecision{Deductions: tds(strings.Repeat("1", 121), "")}},
		{"a 2,001-character deduction note", AccountsDecision{Deductions: tds("194C", strings.Repeat("n", 2001))}},
	} {
		tc.d.AssigneeID, tc.d.Revision = f.acc1.ID, f.revision(t, id)
		textAWantValidation(t, tc.name, f.s.AccountsApprove(ctx, f.am, id, tc.d, true))
	}
	textAWantOK(t, "notes at their limits", f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{
		AssigneeID: f.acc1.ID, Revision: f.revision(t, id), Note: strings.Repeat("n", 2000),
		Deductions: tds(strings.Repeat("1", 120)+"\u202e", strings.Repeat("n", 2000)),
	}, true))
	ds, err := f.s.RequestDeductions(ctx, id)
	if err != nil || len(ds) != 1 || ds[0].Section != strings.Repeat("1", 120) {
		t.Fatalf("deductions = %+v, %v; want the section stored without its bidi override", ds, err)
	}
}

// The vendor master's free text has the name and reason limits.
func TestTextAVendorTextLimits(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	actor := vendorActor(t, s)
	for _, tc := range []struct {
		name string
		set  func(in *VendorInput, n int)
		max  int
	}{
		{"name", func(in *VendorInput, n int) { in.Name = strings.Repeat("v", n) }, 120},
		{"display name", func(in *VendorInput, n int) { in.DisplayName = strings.Repeat("d", n) }, 120},
		{"contact person", func(in *VendorInput, n int) { in.ContactPerson = strings.Repeat("c", n) }, 120},
		{"address", func(in *VendorInput, n int) { in.Address = strings.Repeat("a", n) }, 2000},
		{"notes", func(in *VendorInput, n int) { in.Notes = strings.Repeat("n", n) }, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := VendorInput{Name: "Texta Vendor " + tc.name}
			tc.set(&in, tc.max+1)
			_, err := s.CreateVendor(ctx, actor, in)
			textAWantValidation(t, "a "+tc.name+" over the limit", err)
			in = VendorInput{Name: "Texta Vendor " + tc.name}
			tc.set(&in, tc.max)
			_, err = s.CreateVendor(ctx, actor, in)
			textAWantOK(t, "a "+tc.name+" at the limit", err)
		})
	}
}
