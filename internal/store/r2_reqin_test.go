package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// r2ReqinInput is a valid reimbursement for the fixtures of this file.
func r2ReqinInput(managerID, headID int64) RequestInput {
	return RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Cab fare", ProjectID: 1, HeadID: headID,
		Amount: 12345, Purpose: "Cab to the client", ManagerID: managerID, ExpenseDate: time.Now().AddDate(0, 0, -3).Format("2006-01-02")}
}

// r2ReqinInvoice is a valid vendor invoice for the fixtures of this file.
func r2ReqinInvoice(t *testing.T, s *Store, managerID, headID int64) RequestInput {
	t.Helper()
	in := r2ReqinInput(managerID, headID)
	in.Type, in.ExpenseDate = "vendor_invoice", ""
	in.VendorID = seedTestVendor(t, s, "Ravi Traders")
	in.InvoiceNo, in.InvoiceDate = "INV-1", time.Now().Format("2006-01-02")
	return in
}

func r2ReqinWantRefusal(t *testing.T, err error, want string) {
	t.Helper()
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want a validation refusal containing %q", err, want)
	}
}

// INP-03 / R2-7: request text is capped in characters (runes), not bytes, so a
// Telugu title of exactly 200 letters (600 bytes) is accepted and 201 is not.
// A textarea's CRLF is one character, as the browser's maxlength counts it.
func TestR2ReqinRequestTextLimits(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	for _, tc := range []struct {
		name   string
		change func(*RequestInput)
		want   string // "" = accepted
	}{
		{"title at limit (Telugu)", func(in *RequestInput) { in.ShortTitle = strings.Repeat("అ", 200) }, ""},
		{"title over limit", func(in *RequestInput) { in.ShortTitle = strings.Repeat("అ", 201) }, "short title within 200 characters"},
		{"purpose at limit with CRLF", func(in *RequestInput) { in.Purpose = strings.Repeat("ab\r\n", 1000) }, ""},
		{"purpose over limit", func(in *RequestInput) { in.Purpose = strings.Repeat("p", 4001) }, "purpose within 4000 characters"},
		{"urgency reason over limit", func(in *RequestInput) { in.Urgent, in.UrgencyReason = true, strings.Repeat("u", 2001) }, "within 2000 characters"},
		{"attachment reason over limit", func(in *RequestInput) { in.AttachmentExceptionReason = strings.Repeat("a", 2001) }, "within 2000 characters"},
		{"duplicate reason over limit", func(in *RequestInput) { in.DuplicateReason = strings.Repeat("d", 2001) }, "within 2000 characters"},
		{"payee over limit", func(in *RequestInput) {
			in.Type, in.Treatment, in.RecoverableCategory = "recoverable", "recoverable", "other"
			in.ExpectedReturnDate, in.RepaymentNotes, in.ExpenseDate = r4TextReturnDate, "Refunded on exit", ""
			in.VendorPayee = strings.Repeat("v", 201)
		}, "within 200 characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := r2ReqinInput(manager.ID, head)
			tc.change(&in)
			_, err := s.CreateRequest(ctx, requester, in)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("a value inside the limit was refused: %v", err)
				}
				return
			}
			r2ReqinWantRefusal(t, err, tc.want)
		})
	}
	t.Run("invoice number", func(t *testing.T) {
		in := r2ReqinInvoice(t, s, manager.ID, head)
		in.InvoiceNo = strings.Repeat("9", 65)
		_, err := s.CreateRequest(ctx, requester, in)
		r2ReqinWantRefusal(t, err, "invoice number within 64 characters")
		in.InvoiceNo = strings.Repeat("9", 64)
		if _, err := s.CreateRequest(ctx, requester, in); err != nil {
			t.Fatalf("a 64-character invoice number was refused: %v", err)
		}
	})
	t.Run("edit is held to the same limits", func(t *testing.T) {
		id, err := s.CreateRequest(ctx, requester, r2ReqinInput(manager.ID, head))
		if err != nil {
			t.Fatal(err)
		}
		in := r2ReqinInput(manager.ID, head)
		in.Purpose = strings.Repeat("p", 4001)
		r2ReqinWantRefusal(t, s.EditRequest(ctx, requester, id, RequestEdit{Input: in}), "purpose within 4000 characters")
		in.Purpose = strings.Repeat("p", 4000)
		if err := s.EditRequest(ctx, requester, id, RequestEdit{Input: in}); err != nil {
			t.Fatalf("a 4000-character purpose was refused on edit: %v", err)
		}
	})
}

// INP-03 / R2-7: comments are capped at 4,000 characters, and an approver's
// note or reason at 2,000.
func TestR2ReqinCommentAndDecisionLimits(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	id, err := s.CreateRequest(ctx, requester, r2ReqinInput(manager.ID, head))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.AddRequestComment(ctx, requester, id, strings.Repeat("c", 4001))
	r2ReqinWantRefusal(t, err, "comment within 4000 characters")
	if _, err := s.AddRequestComment(ctx, requester, id, strings.Repeat("c", 4000)); err != nil {
		t.Fatalf("a 4000-character comment was refused: %v", err)
	}
	r2ReqinWantRefusal(t, s.ApproveRequest(ctx, manager, id, 12345, strings.Repeat("n", 2001)), "within 2000 characters")
	r2ReqinWantRefusal(t, s.ReturnRequest(ctx, manager, id, strings.Repeat("r", 2001)), "within 2000 characters")
	r2ReqinWantRefusal(t, s.RejectRequest(ctx, manager, id, strings.Repeat("r", 2001)), "within 2000 characters")
	if err := s.ApproveRequest(ctx, manager, id, 12345, strings.Repeat("n", 2000)); err != nil {
		t.Fatalf("a 2000-character approval note was refused: %v", err)
	}
}

// INP-11 / R2-8: invoice and expense dates run from 2000-01-01 to today, and
// the required-by date from today to five years ahead, all in local time.
func TestR2ReqinDateRanges(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	now := time.Now()
	day := func(t time.Time) string { return t.Format("2006-01-02") }
	for _, tc := range []struct {
		name   string
		change func(*RequestInput)
		want   string
	}{
		{"expense on 2000-01-01", func(in *RequestInput) { in.ExpenseDate = "2000-01-01" }, ""},
		{"expense today", func(in *RequestInput) { in.ExpenseDate = day(now) }, ""},
		{"expense in 1999", func(in *RequestInput) { in.ExpenseDate = "1999-12-31" }, "expense date"},
		{"expense in year 1", func(in *RequestInput) { in.ExpenseDate = "0001-01-01" }, "expense date"},
		{"expense tomorrow", func(in *RequestInput) { in.ExpenseDate = day(now.AddDate(0, 0, 1)) }, "expense date"},
		{"required-by today", func(in *RequestInput) { in.NeededBy = day(now) }, ""},
		{"required-by in five years", func(in *RequestInput) { in.NeededBy = day(now.AddDate(5, 0, 0)) }, ""},
		{"required-by yesterday", func(in *RequestInput) { in.NeededBy = day(now.AddDate(0, 0, -1)) }, "needed-by date"},
		{"required-by past five years", func(in *RequestInput) { in.NeededBy = day(now.AddDate(5, 0, 1)) }, "needed-by date"},
		{"required-by in 9999", func(in *RequestInput) { in.NeededBy = "9999-12-31" }, "needed-by date"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := r2ReqinInput(manager.ID, head)
			tc.change(&in)
			_, err := s.CreateRequest(ctx, requester, in)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("a date inside the range was refused: %v", err)
				}
				return
			}
			r2ReqinWantRefusal(t, err, tc.want)
		})
	}
	t.Run("invoice date", func(t *testing.T) {
		in := r2ReqinInvoice(t, s, manager.ID, head)
		in.InvoiceDate = day(now.AddDate(0, 0, 1))
		_, err := s.CreateRequest(ctx, requester, in)
		r2ReqinWantRefusal(t, err, "invoice date")
		in.InvoiceDate = "2000-01-01"
		if _, err := s.CreateRequest(ctx, requester, in); err != nil {
			t.Fatalf("an invoice dated 2000-01-01 was refused: %v", err)
		}
	})
}

// INP-12 / R2-9: an invoice number of invisible characters is blank, and the
// stored number has its format characters stripped and its spaces folded.
func TestR2ReqinInvisibleCharactersInInvoiceNumber(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	in := r2ReqinInvoice(t, s, manager.ID, head)
	in.InvoiceNo = "\u200b\u2060\ufeff"
	_, err := s.CreateRequest(ctx, requester, in)
	r2ReqinWantRefusal(t, err, "invoice number is required")
	in.InvoiceNo = " INV\u200b-7\u00a0\u00a0A\t"
	id, err := s.CreateRequest(ctx, requester, in)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Request(ctx, id)
	if got.InvoiceNo != "INV-7 A" {
		t.Fatalf("stored invoice number = %q, want %q", got.InvoiceNo, "INV-7 A")
	}
	// The duplicate check now sees the same number, so it asks for a reason.
	in.InvoiceNo = "INV-7 A\u200b"
	_, err = s.CreateRequest(ctx, requester, in)
	r2ReqinWantRefusal(t, err, "already exists")
}

// INP-12 / R2-9: an email that differs from an existing one only by invisible
// characters is the same email.
func TestR2ReqinInvisibleCharactersInEmail(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if _, err := s.CreateUser(ctx, "mgr@x.in", "Manager", "hash", "data_entry", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, "mgr@x.in\u200b", "Dup", "hash", "data_entry", true); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("an email with a trailing zero-width space made a second account: err=%v", err)
	}
	if _, err := s.CreateUser(ctx, "other@x.in\u200b", "Other", "hash", "data_entry", true); err != nil {
		t.Fatalf("a new email with a stray invisible character was refused: %v", err)
	}
	if _, err := s.UserByEmail(ctx, "other@x.in"); err != nil {
		t.Fatalf("the email was not stored cleaned: %v", err)
	}
	// An email stored before emails were cleaned still holds its invisible
	// character; a new account whose email is that one cleaned is the same
	// person, so it is refused as a duplicate too.
	if _, err := s.DB().Exec(`INSERT INTO users(email,name,password_hash,role,active) VALUES(?,'Bob','hash','data_entry',1)`, "bob​@x.in"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, "Bob@X.in", "Bob again", "hash", "data_entry", true); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("an email equal to a stored one once cleaned made a second account: err=%v", err)
	}
	// Sign-in reads the email the same way, so a pasted invisible character
	// neither hides the account nor escapes the failed-attempt count.
	if _, err := s.UserByEmail(ctx, "​mgr@x.in "); err != nil {
		t.Fatalf("sign-in lookup with an invisible character: %v", err)
	}
	if err := s.RecordFailedLogin(ctx, "mgr@x.in​"); err != nil {
		t.Fatal(err)
	}
	var attempts int
	s.DB().QueryRow(`SELECT attempt_count FROM users WHERE email='mgr@x.in'`).Scan(&attempts)
	if attempts != 1 {
		t.Fatalf("failed attempt with an invisible character counted %d, want 1", attempts)
	}
	if err := s.ResetLoginFailures(ctx, "mgr@x.in​"); err != nil {
		t.Fatal(err)
	}
	s.DB().QueryRow(`SELECT attempt_count FROM users WHERE email='mgr@x.in'`).Scan(&attempts)
	if attempts != 0 {
		t.Fatalf("reset with an invisible character left %d attempts", attempts)
	}
}

// DAT-03: with documents required, an edit of a pending request may not leave
// it with neither a document nor a reason.
func TestR2ReqinPendingEditKeepsAttachmentRule(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	if _, err := s.DB().Exec(`INSERT INTO app_settings(key,value) VALUES('require_attachments','1') ON CONFLICT(key) DO UPDATE SET value='1'`); err != nil {
		t.Fatal(err)
	}
	in := r2ReqinInput(manager.ID, head)
	in.AttachmentExceptionReason = "Vendor gave no bill"
	id, err := s.CreateRequest(ctx, requester, in)
	if err != nil {
		t.Fatal(err)
	}
	cleared := in
	cleared.AttachmentExceptionReason = ""
	r2ReqinWantRefusal(t, s.EditRequest(ctx, requester, id, RequestEdit{Input: cleared}), "say why you cannot")
	r2ReqinWantRefusal(t, s.UpdateRequest(ctx, requester, id, cleared), "say why you cannot")
	if got, _ := s.Request(ctx, id); got.AttachmentExceptionReason != "Vendor gave no bill" {
		t.Fatalf("the refused edit was saved: reason=%q", got.AttachmentExceptionReason)
	}
	// Positive controls: keeping the reason, or adding a document with the
	// edit, is allowed.
	kept := in
	kept.Purpose = "Cab to the client and back"
	if err := s.EditRequest(ctx, requester, id, RequestEdit{Input: kept}); err != nil {
		t.Fatalf("an edit that keeps the reason was refused: %v", err)
	}
	doc := &AttachmentInput{OriginalName: "bill.pdf", StoredPath: "/tmp/r2-reqin-bill.pdf", MimeType: "application/pdf", SizeBytes: 9}
	if err := s.EditRequest(ctx, requester, id, RequestEdit{Input: cleared, Attachment: doc}); err != nil {
		t.Fatalf("an edit that adds the document and drops the reason was refused: %v", err)
	}
}

// DAT-01: one submission key makes one request, however often or however
// concurrently the form is posted. Different keys make different requests.
func TestR2ReqinSubmissionKeyMakesOneRequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	in := r2ReqinInput(manager.ID, head)
	in.SubmissionKey = "r2-reqin-key-aaaaaaaaaaaaaaaa"
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.CreateRequest(ctx, requester, in)
		}()
	}
	wg.Wait()
	var made int
	for _, err := range errs {
		switch {
		case err == nil:
			made++
		case !errors.Is(err, ErrAlreadySubmitted):
			t.Fatalf("a repeated submit failed with %v, want ErrAlreadySubmitted", err)
		}
	}
	var rows int
	s.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests WHERE short_title='Cab fare'`).Scan(&rows)
	if made != 1 || rows != 1 {
		t.Fatalf("three posts of one form made %d requests (%d rows), want 1", made, rows)
	}
	first, err := s.RequestBySubmission(ctx, requester.ID, in.SubmissionKey)
	if err != nil {
		t.Fatal(err)
	}
	// Another requester's key is not theirs to find.
	if _, err := s.RequestBySubmission(ctx, manager.ID, in.SubmissionKey); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user found the request by its key: %v", err)
	}
	// Positive control: a new form (new key) raises a second request once the
	// requester confirms it is a separate one (V-req-07).
	in.SubmissionKey = "r2-reqin-key-bbbbbbbbbbbbbbbb"
	in.RepeatConfirmed = true
	second, err := s.CreateRequest(ctx, requester, in)
	if err != nil || second == first {
		t.Fatalf("a fresh form did not make a new request: id=%d first=%d err=%v", second, first, err)
	}
}

// R2-7: the Accounts queue's reasons and notes are capped at 2,000
// characters, checked before anything is read. A note at the limit gets past
// that check (here to the request not existing).
func TestR2ReqinQueueReasonLimits(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := seedUser(t, s, "acc@example.com", "Asha Accounts", "data_entry")
	for _, tc := range []struct {
		name string
		call func(text string) error
	}{
		{"release", func(x string) error { _, err := s.ReleaseRequest(ctx, actor, 999, x, true, true); return err }},
		{"reassign", func(x string) error { return s.ReassignReservation(ctx, actor, 999, actor.ID, x, true, true) }},
		{"accept partial", func(x string) error { return s.AcceptPartial(ctx, actor, 999, x) }},
		{"concern", func(x string) error { return s.RaiseConcern(ctx, actor, 999, x) }},
		{"hold", func(x string) error { return s.HoldRequest(ctx, actor, 999, x) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r2ReqinWantRefusal(t, tc.call(strings.Repeat("r", 2001)), "within 2000 characters")
			if err := tc.call(strings.Repeat("r", 2000)); err != nil && strings.Contains(err.Error(), "within 2000 characters") {
				t.Fatalf("a 2000-character text was refused for length: %v", err)
			}
		})
	}
}

// R2-8, lead ruling: a re-raise copies the rejected request as it is, so a
// required-by date that has since passed does not block it. A new request with
// that date is still refused.
func TestR2ReqinReraiseIgnoresAPassedRequiredByDate(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	in := r2ReqinInput(manager.ID, head)
	in.NeededBy = time.Now().Format("2006-01-02")
	id, err := s.CreateRequest(ctx, requester, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RejectRequest(ctx, manager, id, "Wrong head"); err != nil {
		t.Fatal(err)
	}
	past := time.Now().AddDate(0, 0, -10).Format("2006-01-02")
	if _, err := s.DB().Exec(`UPDATE payment_requests SET needed_by=? WHERE id=?`, past, id); err != nil {
		t.Fatal(err)
	}
	copyID, created, err := s.ReraiseRequest(ctx, requester, id, 0, "")
	if err != nil || !created {
		t.Fatalf("a re-raise with a passed required-by date was refused: created=%v err=%v", created, err)
	}
	if got, _ := s.Request(ctx, copyID); got.NeededBy != past {
		t.Fatalf("the copy's required-by = %q, want the original %q", got.NeededBy, past)
	}
	// Positive control: a new request with the same date is still refused.
	in.NeededBy = past
	_, err = s.CreateRequest(ctx, requester, in)
	r2ReqinWantRefusal(t, err, "needed-by date")

	t.Run("statutory", func(t *testing.T) {
		p := seedStatutoryParty(t, s)
		st := p.tdsInput()
		st.NeededBy = past
		id, err := s.CreateRequest(ctx, p.am, st)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB().Exec(`UPDATE payment_requests SET status='rejected' WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
		copyID, created, err := s.ReraiseRequest(ctx, p.am, id, 0, "")
		if err != nil || !created {
			t.Fatalf("a statutory re-raise with a passed due date was refused: created=%v err=%v", created, err)
		}
		if got, _ := s.Request(ctx, copyID); got.NeededBy != past {
			t.Fatalf("the statutory copy's due date = %q, want %q", got.NeededBy, past)
		}
	})
}

// R2-8a: a statutory request's required-by is the statutory due date, which
// may have passed (it is paid late, with a penalty). The five-year upper bound
// still applies.
func TestR2ReqinStatutoryDueDateMayBePast(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	in := p.tdsInput()
	in.NeededBy = time.Now().AddDate(0, -2, 0).Format("2006-01-02")
	if _, err := s.CreateRequest(ctx, p.am, in); err != nil {
		t.Fatalf("a statutory request with a past due date was refused: %v", err)
	}
	in.NeededBy = time.Now().AddDate(5, 0, 1).Format("2006-01-02")
	in.StatutoryPeriod = "2026-09"
	_, err := s.CreateRequest(ctx, p.am, in)
	r2ReqinWantRefusal(t, err, "needed-by date")
}
