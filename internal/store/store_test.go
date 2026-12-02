package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestOpenCreatesSchemaBasics(t *testing.T) {
	s := newTestStore(t)

	wantTables := []string{
		"users",
		"projects",
		"heads",
		"budgets",
		"budget_months",
		"payments",
		"payment_attachments",
		"month_locks",
		"audit_log",
	}
	for _, table := range wantTables {
		t.Run(table, func(t *testing.T) {
			var name string
			err := s.DB().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
			if err != nil {
				t.Fatalf("table %q missing: %v", table, err)
			}
		})
	}

	var foreignKeys int
	if err := s.DB().QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}
}

func TestProjectAndHeadUniqueness(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	projectID, err := s.UpsertProject(ctx, 0, "Operations", true, 1)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := s.UpsertProject(ctx, 0, "Operations", true, 2); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate project error = %v, want %v", err, ErrDuplicate)
	}

	if _, err := s.UpsertHead(ctx, 0, projectID, "Rent", "5", true, 1); err != nil {
		t.Fatalf("create head: %v", err)
	}
	if _, err := s.UpsertHead(ctx, 0, projectID, "Rent", "10", true, 2); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate head in same project error = %v, want %v", err, ErrDuplicate)
	}

	otherProjectID, err := s.UpsertProject(ctx, 0, "Field", true, 2)
	if err != nil {
		t.Fatalf("create other project: %v", err)
	}
	if _, err := s.UpsertHead(ctx, 0, otherProjectID, "Rent", "15", true, 1); err != nil {
		t.Fatalf("same head name in different project should be allowed: %v", err)
	}
}

func TestCaseInsensitiveIdentifiersAndDueDayValidation(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if _, err := s.CreateUser(ctx, "ADMIN@example.com", "Admin", "hash", "admin", true); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := s.CreateUser(ctx, "admin@example.com", "Second", "hash", "admin", true); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("case-insensitive email duplicate = %v, want %v", err, ErrDuplicate)
	}
	projectID, err := s.UpsertProject(ctx, 0, "Operations", true, 1)
	if err != nil {
		t.Fatalf("UpsertProject: %v", err)
	}
	if _, err := s.UpsertProject(ctx, 0, "operations", true, 2); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("case-insensitive project duplicate = %v, want %v", err, ErrDuplicate)
	}
	if _, err := s.UpsertHead(ctx, 0, projectID, "Rent", "31", true, 1); err != nil {
		t.Fatalf("UpsertHead: %v", err)
	}
	if _, err := s.UpsertHead(ctx, 0, projectID, "rent", "1", true, 2); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("case-insensitive head duplicate = %v, want %v", err, ErrDuplicate)
	}
	if _, err := s.UpsertHead(ctx, 0, projectID, "Utilities", "32", true, 2); !errors.Is(err, ErrValidation) {
		t.Fatalf("invalid due day = %v, want %v", err, ErrValidation)
	}
}

func TestSetBudgetsIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	err := draftSetBudgets(s, ctx, actor, "2026-08", []BudgetInput{{HeadID: headID, Amount: 10000}, {HeadID: 999999, Amount: 20000}})
	if err == nil {
		t.Fatal("SetBudgets succeeded with a nonexistent head")
	}
	if _, err := s.Budget(ctx, headID, "2026-08"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("budget persisted despite failed batch: %v", err)
	}
	var budgets int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM budgets WHERE month='2026-08'`).Scan(&budgets); err != nil {
		t.Fatal(err)
	}
	if budgets != 0 {
		t.Fatalf("budgets persisted despite failed batch: %d", budgets)
	}
}

// The lockout was removed (sign-in throttling replaced it): failures are
// counted and a reset clears the count, but the account is never locked.
func TestLoginAttemptCountAndReset(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	userID, err := s.CreateUser(ctx, "login@example.com", "Login User", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := s.RecordFailedLogin(ctx, "login@example.com"); err != nil {
			t.Fatalf("failure %d: %v", i+1, err)
		}
	}
	count := func() int {
		t.Helper()
		var n int
		if err := s.DB().QueryRowContext(ctx, `SELECT attempt_count FROM users WHERE id=?`, userID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(); got != 5 {
		t.Fatalf("attempt_count = %d, want 5", got)
	}
	if err := s.ResetLoginAttempts(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 0 {
		t.Fatalf("attempt_count after reset = %d, want 0", got)
	}
}

func TestLastActiveAdminAndAttachmentInvariants(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	if err := s.UpdateUser(ctx, actor.ID, actor.Name, "data_entry", true, ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("demoting final admin = %v, want %v", err, ErrValidation)
	}
	paymentID, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-03-02", Amount: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddAttachment(ctx, actor, paymentID, "receipt.txt", "/tmp/receipt.txt", "text/plain", 12); err != nil {
		t.Fatalf("AddAttachment: %v", err)
	}
	attachments, err := s.Attachments(ctx, paymentID)
	if err != nil || len(attachments) != 1 {
		t.Fatalf("Attachments = %+v, %v", attachments, err)
	}
	if got, err := s.AttachmentByID(ctx, attachments[0].ID); err != nil || got.PaymentID != paymentID {
		t.Fatalf("AttachmentByID = %+v, %v", got, err)
	}
	if err := s.LockMonth(ctx, actor, "2026-03", "close"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAttachment(ctx, actor, paymentID, "second.txt", "/tmp/second.txt", "text/plain", 1); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("locked AddAttachment = %v, want %v", err, ErrLockedMonth)
	}
	if err := s.UnlockMonth(ctx, actor, "2026-03", "correction"); err != nil {
		t.Fatal(err)
	}
	if err := s.VoidPayment(ctx, actor, paymentID, "duplicate"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAttachment(ctx, actor, paymentID, "third.txt", "/tmp/third.txt", "text/plain", 1); !errors.Is(err, ErrValidation) {
		t.Fatalf("voided AddAttachment = %v, want %v", err, ErrValidation)
	}
	audit, err := s.Audit(ctx, "payment", paymentID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var attached bool
	for _, entry := range audit {
		attached = attached || entry.Action == "attach"
	}
	if !attached {
		t.Fatalf("attachment was not recorded on the payment timeline: %+v", audit)
	}
}

func TestCreatePaymentWithAttachmentIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	_, err := s.CreatePaymentWithAttachment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-04-02", Amount: 5000}, &AttachmentInput{OriginalName: "", StoredPath: "/tmp/nope", SizeBytes: 1})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("invalid attachment = %v, want %v", err, ErrValidation)
	}
	payments, err := s.ListPayments(ctx, PaymentListOptions{Month: "2026-04", Limit: 10, Scope: ScopeAll, RequestScope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if len(payments) != 0 {
		t.Fatalf("payment was written despite rejected attachment: %+v", payments)
	}
	id, err := s.CreatePaymentWithAttachment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-04-02", Amount: 5000}, &AttachmentInput{OriginalName: "receipt.pdf", StoredPath: "/tmp/receipt.pdf", MimeType: "application/pdf", SizeBytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	attachments, err := s.Attachments(ctx, id)
	if err != nil || len(attachments) != 1 {
		t.Fatalf("atomic attachment = %+v, %v", attachments, err)
	}
}

func TestPaymentMutationsRollBackWhenAuditFails(t *testing.T) {
	ctx := context.Background()
	t.Run("create", func(t *testing.T) {
		s := newTestStore(t)
		actor, headID := seedActorAndHead(t, s)
		abortAuditAction(t, s, "create")
		if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-05-02", Amount: 1000}); err == nil {
			t.Fatal("CreatePayment succeeded despite audit failure")
		}
		if got := paymentCount(t, s); got != 0 {
			t.Fatalf("payment persisted after failed audit: %d", got)
		}
	})
	t.Run("update_with_attachment", func(t *testing.T) {
		s := newTestStore(t)
		actor, headID := seedActorAndHead(t, s)
		paymentID, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-05-02", Amount: 1000, VendorPayee: "Original"})
		if err != nil {
			t.Fatal(err)
		}
		abortAuditAction(t, s, "update")
		err = s.UpdatePaymentWithAttachment(ctx, actor, paymentID, PaymentInput{HeadID: headID, PaidOn: "2026-05-03", Amount: 2000, VendorPayee: "Changed"}, &AttachmentInput{OriginalName: "receipt.pdf", StoredPath: "/tmp/receipt.pdf", SizeBytes: 1})
		if err == nil {
			t.Fatal("UpdatePaymentWithAttachment succeeded despite audit failure")
		}
		payment, err := s.Payment(ctx, paymentID)
		if err != nil || payment.Amount != 1000 || payment.VendorPayee != "Original" {
			t.Fatalf("payment changed after failed audit: %+v, %v", payment, err)
		}
		attachments, err := s.Attachments(ctx, paymentID)
		if err != nil || len(attachments) != 0 {
			t.Fatalf("attachment persisted after failed audit: %+v, %v", attachments, err)
		}
	})
	t.Run("void", func(t *testing.T) {
		s := newTestStore(t)
		actor, headID := seedActorAndHead(t, s)
		paymentID, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-05-02", Amount: 1000})
		if err != nil {
			t.Fatal(err)
		}
		abortAuditAction(t, s, "void")
		if err := s.VoidPayment(ctx, actor, paymentID, "duplicate"); err == nil {
			t.Fatal("VoidPayment succeeded despite audit failure")
		}
		payment, err := s.Payment(ctx, paymentID)
		if err != nil || payment.VoidedAt != nil {
			t.Fatalf("payment was voided after failed audit: %+v, %v", payment, err)
		}
	})
	t.Run("attachment", func(t *testing.T) {
		s := newTestStore(t)
		actor, headID := seedActorAndHead(t, s)
		paymentID, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-05-02", Amount: 1000})
		if err != nil {
			t.Fatal(err)
		}
		abortAuditAction(t, s, "attach")
		if err := s.AddAttachment(ctx, actor, paymentID, "receipt.pdf", "/tmp/receipt.pdf", "application/pdf", 1); err == nil {
			t.Fatal("AddAttachment succeeded despite audit failure")
		}
		attachments, err := s.Attachments(ctx, paymentID)
		if err != nil || len(attachments) != 0 {
			t.Fatalf("attachment persisted after failed audit: %+v, %v", attachments, err)
		}
	})
}

func TestUpdatePaymentWithAttachmentCommitsTogether(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	paymentID, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-06-01", Amount: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePaymentWithAttachment(ctx, actor, paymentID, PaymentInput{HeadID: headID, PaidOn: "2026-06-02", Amount: 2000}, &AttachmentInput{OriginalName: "receipt.pdf", StoredPath: "/tmp/receipt.pdf", SizeBytes: 1}); err != nil {
		t.Fatal(err)
	}
	payment, err := s.Payment(ctx, paymentID)
	if err != nil || payment.Amount != 2000 {
		t.Fatalf("updated payment = %+v, %v", payment, err)
	}
	attachments, err := s.Attachments(ctx, paymentID)
	if err != nil || len(attachments) != 1 {
		t.Fatalf("updated attachment = %+v, %v", attachments, err)
	}
}

func abortAuditAction(t *testing.T, s *Store, action string) {
	t.Helper()
	if _, err := s.DB().Exec(`CREATE TRIGGER abort_audit BEFORE INSERT ON audit_log WHEN NEW.action = '` + action + `' BEGIN SELECT RAISE(ABORT, 'audit blocked'); END`); err != nil {
		t.Fatalf("create audit trigger: %v", err)
	}
}

func paymentCount(t *testing.T, s *Store) int {
	t.Helper()
	var count int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM payments`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestCreateMonthPlanCopiesOnlyActiveHeads(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	userID, err := s.CreateUser(ctx, "planner@example.com", "Planner", "hash", "admin", true)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	actor, err := s.UserByID(ctx, userID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	projectID, err := s.UpsertProject(ctx, 0, "Operations", true, 1)
	if err != nil {
		t.Fatalf("UpsertProject: %v", err)
	}
	activeHeadID, err := s.UpsertHead(ctx, 0, projectID, "Rent", "5", true, 1)
	if err != nil {
		t.Fatalf("create active head: %v", err)
	}
	retiredHeadID, err := s.UpsertHead(ctx, 0, projectID, "Old Lease", "10", true, 2)
	if err != nil {
		t.Fatalf("create retiring head: %v", err)
	}
	if err := draftSetBudget(s, ctx, actor, activeHeadID, "2026-06", 100000); err != nil {
		t.Fatalf("SetBudget active source: %v", err)
	}
	if err := draftSetBudget(s, ctx, actor, retiredHeadID, "2026-06", 50000); err != nil {
		t.Fatalf("SetBudget retired source: %v", err)
	}
	if _, err := s.UpsertHead(ctx, retiredHeadID, projectID, "Old Lease", "10", false, 2); err != nil {
		t.Fatalf("retire head: %v", err)
	}

	if err := s.CreateMonthPlan(ctx, actor, "2026-07", "2026-06"); err != nil {
		t.Fatalf("CreateMonthPlan: %v", err)
	}
	if b, err := s.Budget(ctx, activeHeadID, "2026-07"); err != nil || b.Amount != 100000 {
		t.Fatalf("copied active budget = %+v, err=%v", b, err)
	}
	if _, err := s.Budget(ctx, retiredHeadID, "2026-07"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("retired head copied into new month, err=%v", err)
	}

	plans, _, _, err := s.ListMonthPlans(ctx, 0)
	if err != nil {
		t.Fatalf("ListMonthPlans: %v", err)
	}
	var found bool
	for _, plan := range plans {
		if plan.Month == "2026-07" {
			found = true
			if plan.SourceMonth != "2026-06" || plan.Budget != 100000 || plan.Status != "draft" {
				t.Fatalf("new month plan = %+v", plan)
			}
		}
	}
	if !found {
		t.Fatalf("2026-07 plan not listed: %+v", plans)
	}
}

func TestHistoricalGridAndReportsIncludeRetiredHeads(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)

	if err := draftSetBudget(s, ctx, actor, headID, "2026-06", 100000); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	draftPublishAll(t, s)
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-06-12", Amount: 25000, VendorPayee: "Legacy Vendor"}); err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if _, err := s.UpsertHead(ctx, headID, 1, "Rent", "5", false, 1); err != nil {
		t.Fatalf("retire head: %v", err)
	}

	june, err := s.Grid(ctx, "2026-06", "", "")
	if err != nil {
		t.Fatalf("Grid June: %v", err)
	}
	if len(june.Rows) != 1 {
		t.Fatalf("June rows = %+v, want retired historical row", june.Rows)
	}
	if june.Rows[0].Active || june.Rows[0].Budget != 100000 || june.Rows[0].Actual != 25000 {
		t.Fatalf("June historical row = %+v", june.Rows[0])
	}

	july, err := s.Grid(ctx, "2026-07", "", "")
	if err != nil {
		t.Fatalf("Grid July: %v", err)
	}
	if len(july.Rows) != 0 {
		t.Fatalf("July rows = %+v, want retired unused head hidden", july.Rows)
	}

	rows, err := s.Report(ctx, "2026-06", "2026-06", "heads")
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	if len(rows) != 1 || rows[0].Budget != 100000 || rows[0].Actual != 25000 {
		t.Fatalf("historical report rows = %+v", rows)
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-07-01", Amount: 10000, VendorPayee: "Should Fail"}); !errors.Is(err, ErrInactiveHead) {
		t.Fatalf("CreatePayment inactive head error = %v, want %v", err, ErrInactiveHead)
	}
}

func TestPaymentCreateEditVoidAndAudit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)

	paymentID, err := s.CreatePayment(ctx, actor, PaymentInput{
		HeadID:      headID,
		PaidOn:      "2026-01-15",
		Amount:      125000,
		VendorPayee: "Acme Supplies",
		PaymentMode: "NEFT",
		InvoiceNo:   "INV-1",
		ReferenceNo: "REF-1",
		Remarks:     "first payment",
	})
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	p, err := s.Payment(ctx, paymentID)
	if err != nil {
		t.Fatalf("Payment after create: %v", err)
	}
	if p.Amount != 125000 || p.VendorPayee != "Acme Supplies" || p.EnteredBy != actor.ID || p.VoidedAt != nil {
		t.Fatalf("created payment = %+v", p)
	}

	err = s.UpdatePayment(ctx, actor, paymentID, PaymentInput{
		HeadID:      headID,
		PaidOn:      "2026-01-20",
		Amount:      150000,
		VendorPayee: "Acme Supplies Pvt Ltd",
		PaymentMode: "UPI",
		InvoiceNo:   "INV-2",
		ReferenceNo: "REF-2",
		Remarks:     "edited payment",
	})
	if err != nil {
		t.Fatalf("UpdatePayment: %v", err)
	}
	p, err = s.Payment(ctx, paymentID)
	if err != nil {
		t.Fatalf("Payment after update: %v", err)
	}
	if p.Amount != 150000 || p.PaymentMode != "UPI" || p.UpdatedBy == nil || *p.UpdatedBy != actor.ID {
		t.Fatalf("updated payment = %+v", p)
	}

	if err := s.VoidPayment(ctx, actor, paymentID, "duplicate entry"); err != nil {
		t.Fatalf("VoidPayment: %v", err)
	}
	p, err = s.Payment(ctx, paymentID)
	if err != nil {
		t.Fatalf("Payment after void: %v", err)
	}
	if p.VoidedAt == nil || p.VoidedBy == nil || *p.VoidedBy != actor.ID || p.VoidReason != "duplicate entry" {
		t.Fatalf("voided payment = %+v", p)
	}

	audits, err := s.Audit(ctx, "payment", paymentID, 10)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	assertAuditActions(t, audits, []string{"create", "update", "void"})
	assertAuditPayloads(t, audits, paymentID)

	recent, err := s.RecentPayments(ctx, 10)
	if err != nil {
		t.Fatalf("RecentPayments: %v", err)
	}
	for _, payment := range recent {
		if payment.ID == paymentID {
			t.Fatalf("voided payment %d appeared in recent payments: %+v", paymentID, recent)
		}
	}
}

func TestLockedMonthRejectsBudgetAndPaymentMutations(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)

	oldMonthPaymentID, err := s.CreatePayment(ctx, actor, PaymentInput{
		HeadID:      headID,
		PaidOn:      "2026-02-10",
		Amount:      100000,
		VendorPayee: "Before Lock",
	})
	if err != nil {
		t.Fatalf("CreatePayment before lock: %v", err)
	}
	voidPaymentID, err := s.CreatePayment(ctx, actor, PaymentInput{
		HeadID:      headID,
		PaidOn:      "2026-02-11",
		Amount:      200000,
		VendorPayee: "Void Candidate",
	})
	if err != nil {
		t.Fatalf("CreatePayment void candidate before lock: %v", err)
	}

	if err := s.LockMonth(ctx, actor, "2026-02", "month close"); err != nil {
		t.Fatalf("LockMonth: %v", err)
	}
	if !s.IsLocked(ctx, "2026-02") {
		t.Fatalf("IsLocked(2026-02) = false, want true")
	}

	if err := draftSetBudget(s, ctx, actor, headID, "2026-02", 300000); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("SetBudget locked month error = %v, want %v", err, ErrLockedMonth)
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{
		HeadID:      headID,
		PaidOn:      "2026-02-12",
		Amount:      400000,
		VendorPayee: "After Lock",
	}); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("CreatePayment locked month error = %v, want %v", err, ErrLockedMonth)
	}
	if err := s.UpdatePayment(ctx, actor, oldMonthPaymentID, PaymentInput{
		HeadID:      headID,
		PaidOn:      "2026-03-01",
		Amount:      110000,
		VendorPayee: "Move Out",
	}); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("UpdatePayment locked original month error = %v, want %v", err, ErrLockedMonth)
	}
	if err := s.VoidPayment(ctx, actor, voidPaymentID, "late void"); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("VoidPayment locked month error = %v, want %v", err, ErrLockedMonth)
	}

	p, err := s.Payment(ctx, voidPaymentID)
	if err != nil {
		t.Fatalf("Payment after rejected void: %v", err)
	}
	if p.VoidedAt != nil {
		t.Fatalf("payment was voided despite locked month: %+v", p)
	}
}

func TestRecordAuditCreatesQueryableEntry(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	entityID := int64(42)

	err := s.RecordAudit(ctx, AuditInput{
		ActorID:    &actor.ID,
		ActorName:  actor.Name,
		Action:     "create",
		EntityType: "project",
		EntityID:   &entityID,
		Summary:    "Created project",
		Before:     nil,
		After:      map[string]any{"id": entityID, "name": "Operations"},
		IP:         "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("RecordAudit: %v", err)
	}

	audits, err := s.Audit(ctx, "project", entityID, 1)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(audits) != 1 {
		t.Fatalf("audit count = %d, want 1", len(audits))
	}
	a := audits[0]
	if a.ActorID == nil || *a.ActorID != actor.ID || a.ActorName != actor.Name || a.Action != "create" || a.EntityType != "project" || a.EntityID == nil || *a.EntityID != entityID {
		t.Fatalf("audit entry = %+v", a)
	}
	if a.BeforeJSON != "" {
		t.Fatalf("BeforeJSON = %q, want empty for nil before", a.BeforeJSON)
	}
	if !strings.Contains(a.AfterJSON, `"name":"Operations"`) || a.IP != "127.0.0.1" {
		t.Fatalf("audit payload = %+v", a)
	}
}

// A linked payment takes its head, payee and invoice from the approved request
// and ignores the form's copies, so a forged head_id cannot charge the payment
// to a head nobody approved.
func TestRecordPaymentDerivesHeadPayeeAndInvoiceFromRequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	otherProjectID, err := s.UpsertProject(ctx, 0, "People", true, 2)
	if err != nil {
		t.Fatal(err)
	}
	otherHeadID, err := s.UpsertHead(ctx, 0, otherProjectID, "Payroll", "1", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	reqID := seedApprovedRequest(t, s, 1, req.ID, mgrID, headID, 440000, 440000)
	if err := s.ReserveRequest(ctx, acc, reqID); err != nil {
		t.Fatal(err)
	}
	payID, err := historicalSettlement(ctx, s, acc, reqID, PaymentInput{
		HeadID:      otherHeadID, // forged: another project's head
		PaidOn:      "2026-06-15",
		Amount:      440000,
		VendorPayee: "NOT THE APPROVED PAYEE",
		InvoiceNo:   "FORGED-INV-1",
	}, "settled", "", nil)
	if err != nil {
		t.Fatalf("record with forged snapshot fields: %v", err)
	}
	p, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if p.HeadID != headID || p.Project != "Operations" || p.Head != "Rent" {
		t.Fatalf("payment charged to %d (%s / %s), want the request's head %d (Operations / Rent)", p.HeadID, p.Project, p.Head, headID)
	}
	if p.VendorPayee != "Acme Landlord" {
		t.Fatalf("payee = %q, want the request's payee Acme Landlord", p.VendorPayee)
	}
	if p.InvoiceNo != "" {
		t.Fatalf("invoice = %q, want the request's (empty) invoice", p.InvoiceNo)
	}
	// The audit's after blob records what was written, not what was posted.
	audits, err := s.Audit(ctx, "payment", payID, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range audits {
		if strings.Contains(a.AfterJSON, "NOT THE APPROVED PAYEE") || strings.Contains(a.AfterJSON, "FORGED-INV-1") {
			t.Fatalf("audit blob carries the forged values: %s", a.AfterJSON)
		}
	}
}

// A recoverable is settled without a head, for every category, through the
// real write path: CreateRequest (no head for a recoverable), ApproveRequest,
// ReserveRequest, then RecordPaymentForRequest posting head_id=0 exactly as the
// entry screen's hidden input does.
func TestRecoverableSettlementNeedsNoHead(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s) // budget head for the grid contrast
	mgrRow, err := s.CreateUser(ctx, "approver@example.com", "Approver", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	mgr, _ := s.UserByID(ctx, mgrRow)
	reqID, err := s.CreateRequest(ctx, actor, RequestInput{
		Treatment:           "recoverable",
		Type:                "employee_advance",
		RecoverableCategory: "employee_advance",
		ShortTitle:          "Site travel advance",
		Amount:              500000,
		Purpose:             "Advance for site travel",
		AdvanceReason:       "Travel to the Pune site",
		ExpectedReturnDate:  r4TextReturnDate,
		RepaymentNotes:      "Deducted from salary",
		ManagerID:           mgr.ID,
	})
	if err != nil {
		t.Fatalf("CreateRequest through the real path: %v", err)
	}
	if err := s.ApproveRequest(ctx, mgr, reqID, 500000, ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
	// Accounts pays it: nobody pays a request they raised or approved (ruling
	// R3-5).
	payer := seedUser(t, s, "payer@example.com", "Pat Payer", "admin")
	if err := s.ReserveRequest(ctx, payer, reqID); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	// A budget payment in the same month, so the grid assertion below has a
	// number to keep.
	if err := draftSetBudget(s, ctx, actor, headID, "2026-07", 1000000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-07-10", Amount: 100000, VendorPayee: "Budget Vendor"}); err != nil {
		t.Fatal(err)
	}
	// head_id=0 is exactly what the entry screen's hidden input posts.
	payID, err := historicalSettlement(ctx, s, payer, reqID, PaymentInput{
		HeadID: 0, PaidOn: "2026-07-20", Amount: 500000, VendorPayee: "whatever the form carried",
	}, "settled", "", nil)
	if err != nil {
		t.Fatalf("settling a recoverable must not need a head: %v", err)
	}
	// The row stores NULL, not 0 — heads has no row 0 and the FK survives v8.
	var storedHead sql.NullInt64
	if err := s.DB().QueryRowContext(ctx, `SELECT head_id FROM payments WHERE id=?`, payID).Scan(&storedHead); err != nil {
		t.Fatal(err)
	}
	if storedHead.Valid {
		t.Fatalf("recoverable payment stored head_id=%d, want NULL", storedHead.Int64)
	}
	// Every reader still resolves the row.
	p, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatalf("Payment() must resolve a NULL-head row: %v", err)
	}
	if p.HeadID != 0 || p.Project != "" || p.Head != "" {
		t.Fatalf("NULL-head payment read back as %+v", p)
	}
	// An employee advance pays the requester (forcesRequesterPayee), and the
	// derived payee proves the form's value was ignored here too.
	if p.VendorPayee != actor.Name {
		t.Fatalf("payee = %q, want the requester %q", p.VendorPayee, actor.Name)
	}
	if _, err := s.PaymentForRequest(ctx, reqID); err != nil {
		t.Fatalf("PaymentForRequest() must resolve a NULL-head row: %v", err)
	}
	list, err := s.ListPayments(ctx, PaymentListOptions{Month: "2026-07", Scope: ScopeAll, RequestScope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	var listed bool
	for _, row := range list {
		listed = listed || row.ID == payID
	}
	if !listed {
		t.Fatalf("NULL-head payment missing from the ledger: %+v", list)
	}
	recent, err := s.RecentPayments(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var inRecent bool
	for _, row := range recent {
		inRecent = inRecent || row.ID == payID
	}
	if !inRecent {
		t.Fatalf("NULL-head payment missing from recent payments")
	}
	// The request closed and kept its classification.
	var status, treatment string
	if err := s.DB().QueryRowContext(ctx, `SELECT status, treatment FROM payment_requests WHERE id=?`, reqID).Scan(&status, &treatment); err != nil {
		t.Fatal(err)
	}
	if status != "completed" || treatment != "recoverable" {
		t.Fatalf("request after settle = %s/%s, want completed/recoverable", status, treatment)
	}
	// And the grid and monthly report never see it: a NULL head matches no
	// head row, so only the budget payment counts.
	grid, err := s.Grid(ctx, "2026-07", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if grid.Total.Actual != 100000 {
		t.Fatalf("grid actual = %d, want 100000 (recoverable with NULL head excluded)", grid.Total.Actual)
	}
	rows, err := s.Report(ctx, "2026-07", "2026-07", "heads")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Actual != 100000 {
		t.Fatalf("report rows = %+v, want one row with actual 100000", rows)
	}
}

// The three reasons a reservation can be refused arrive as three distinct
// errors, each still an ErrForbidden so every handler branch keeps working.
func TestReserveRequestNamesEachRefusalCause(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	otherID, err := s.CreateUser(ctx, "other-acc@example.com", "Other Accountant", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.UserByID(ctx, otherID)

	held := seedApprovedRequest(t, s, 1, req.ID, mgrID, headID, 100000, 100000)
	if err := s.HoldRequest(ctx, acc, held, "waiting on the requester"); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, acc, held); !errors.Is(err, ErrRequestOnHold) || !errors.Is(err, ErrForbidden) {
		t.Fatalf("reserve held = %v, want ErrRequestOnHold (wrapping ErrForbidden)", err)
	}

	taken := seedApprovedRequest(t, s, 2, req.ID, mgrID, headID, 200000, 200000)
	if err := s.ReserveRequest(ctx, other, taken); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, acc, taken); !errors.Is(err, ErrAlreadyReserved) || !errors.Is(err, ErrForbidden) {
		t.Fatalf("reserve taken = %v, want ErrAlreadyReserved (wrapping ErrForbidden)", err)
	}

	done := seedApprovedRequest(t, s, 3, req.ID, mgrID, headID, 300000, 300000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='completed' WHERE id=?`, done); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, acc, done); !errors.Is(err, ErrRequestNotApproved) || !errors.Is(err, ErrForbidden) {
		t.Fatalf("reserve completed = %v, want ErrRequestNotApproved (wrapping ErrForbidden)", err)
	}

	if err := s.ReserveRequest(ctx, acc, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reserve missing = %v, want ErrNotFound", err)
	}
}

// A forged foreign id is a client error: it surfaces as a validation error
// (a 400 that keeps the typed form), and the driver's text never travels.
func TestClassifyTurnsForeignKeyViolationsIntoValidation(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	raw := fmt.Errorf("constraint failed: FOREIGN KEY constraint failed (787)")
	got := classify(raw)
	if !errors.Is(got, ErrValidation) {
		t.Fatalf("classify(FK) = %v, want ErrValidation", got)
	}
	if strings.Contains(got.Error(), "787") || strings.Contains(got.Error(), "constraint failed") {
		t.Fatalf("classify(FK) echoes driver text: %q", got.Error())
	}

	// And through a real write: a request naming a vendor that does not exist.
	actor, headID := seedActorAndHead(t, s)
	mgrRow, err := s.CreateUser(ctx, "fk-approver@example.com", "FK Approver", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	projectID := projectOfHead(t, s, headID)
	_, err = s.CreateRequest(ctx, actor, RequestInput{
		Treatment: "budget", Type: "vendor_invoice", ProjectID: projectID, HeadID: headID,
		VendorID: 999999, ShortTitle: "Forged vendor", Amount: 5000, Purpose: "probe",
		InvoiceNo: "INV-9", InvoiceDate: "2026-07-01", ManagerID: mgrRow,
	})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("forged vendor_id = %v, want ErrValidation", err)
	}
}

// The `payment` data scope narrows the ledger. "own" (and "assigned", which has
// no routed-to meaning on the ledger) narrow to rows the viewer entered; "all"
// is unrestricted and "" — the role editor's "None" — reads nothing, like the
// request list.
func TestListPaymentsScopeNarrowsToEnteredBy(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	otherID, err := s.CreateUser(ctx, "second-entry@example.com", "Second Entry", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.UserByID(ctx, otherID)
	mine, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-05-05", Amount: 1100, VendorPayee: "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := s.CreatePayment(ctx, other, PaymentInput{HeadID: headID, PaidOn: "2026-05-06", Amount: 2200, VendorPayee: "Theirs"})
	if err != nil {
		t.Fatal(err)
	}
	ids := func(rows []Payment) map[int64]bool {
		out := map[int64]bool{}
		for _, p := range rows {
			out[p.ID] = true
		}
		return out
	}
	for _, scope := range []string{"own", "assigned"} {
		rows, err := s.ListPayments(ctx, PaymentListOptions{Month: "2026-05", Scope: scope, RequestScope: ScopeAll, ViewerID: actor.ID})
		if err != nil {
			t.Fatal(err)
		}
		got := ids(rows)
		if !got[mine] || got[theirs] || len(rows) != 1 {
			t.Fatalf("scope %q for actor = %+v, want only their own payment", scope, got)
		}
	}
	rows, err := s.ListPayments(ctx, PaymentListOptions{Month: "2026-05", Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: actor.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(rows); !got[mine] || !got[theirs] {
		t.Fatalf("scope all = %+v, want both payments", got)
	}
	rows, err = s.ListPayments(ctx, PaymentListOptions{Month: "2026-05", Scope: "", RequestScope: ScopeAll, ViewerID: actor.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("empty scope = %+v, want no payments at all", ids(rows))
	}
}

// A payment cannot be dated in the future. The rule reads the injected clock
// when the caller supplies one, so a test can pin the day, and falls back to the
// server's local day when it does not, so the rule holds whether or not a clock
// was wired.
func TestValidatePaymentRefusesFutureDateAgainstInjectedClock(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	clock := time.Date(2026, 7, 27, 10, 0, 0, 0, time.UTC)

	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-07-28", Amount: 1000, Now: clock}); !errors.Is(err, ErrValidation) {
		t.Fatalf("tomorrow's payment = %v, want ErrValidation", err)
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2029-12-31", Amount: 1000, Now: clock}); !errors.Is(err, ErrValidation) {
		t.Fatalf("far-future payment = %v, want ErrValidation", err)
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-07-27", Amount: 1000, Now: clock}); err != nil {
		t.Fatalf("today's payment: %v", err)
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-07-26", Amount: 1000, Now: clock}); err != nil {
		t.Fatalf("yesterday's payment: %v", err)
	}
	// The settlement path enforces the same rule and leaves the reservation
	// standing so the accountant can correct the date.
	mgrID, err := s.CreateUser(ctx, "clock-mgr@example.com", "Clock Manager", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	reqRow, err := s.CreateUser(ctx, "clock-req@example.com", "Clock Requester", "hash", "data_entry", true)
	if err != nil {
		t.Fatal(err)
	}
	reqID := seedApprovedRequest(t, s, 41, reqRow, mgrID, headID, 5000, 5000)
	if err := s.ReserveRequest(ctx, actor, reqID); err != nil {
		t.Fatal(err)
	}
	if _, err := historicalSettlement(ctx, s, actor, reqID, PaymentInput{HeadID: headID, PaidOn: "2027-01-01", Amount: 5000, Now: clock}, "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("future-dated settlement = %v, want ErrValidation", err)
	}
	// No clock at all — the shape every production caller uses. The rule must
	// still apply. Both dates are relative to the real day, so this cannot rot into a test
	// that passes only until the calendar catches up with a literal.
	localToday := time.Now()
	tomorrow := localToday.AddDate(0, 0, 1).Format("2006-01-02")
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: tomorrow, Amount: 1000}); !errors.Is(err, ErrValidation) {
		t.Fatalf("clockless payment dated %s = %v, want ErrValidation — the default must be enforcement, not a skip", tomorrow, err)
	}
	yesterday := localToday.AddDate(0, 0, -1).Format("2006-01-02")
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: yesterday, Amount: 1000}); err != nil {
		t.Fatalf("clockless payment dated %s = %v; the past is not what this rule refuses", yesterday, err)
	}
}

// A linked payment is the request's outcome and is read-only: like edit and
// void, adding a document to it is refused.
func TestAddAttachmentRefusesLinkedPayment(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	reqID := seedApprovedRequest(t, s, 1, req.ID, mgrID, headID, 500000, 500000)
	if err := s.ReserveRequest(ctx, acc, reqID); err != nil {
		t.Fatal(err)
	}
	payID, err := historicalSettlement(ctx, s, acc, reqID, PaymentInput{HeadID: headID, PaidOn: "2026-06-15", Amount: 500000}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = s.AddAttachment(ctx, acc, payID, "late-advice.pdf", "/tmp/late-advice.pdf", "application/pdf", 9)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "linked") {
		t.Fatalf("attachment on linked payment = %v, want ErrValidation naming the linkage", err)
	}
	atts, err := s.Attachments(ctx, payID)
	if err != nil || len(atts) != 0 {
		t.Fatalf("attachment written despite refusal: %+v, %v", atts, err)
	}
}

// The attachment lookups the download ownership checks rely on: request
// documents resolve from their own table, and a payment attachment resolves to
// its payment (and through Payment.RequestID to its request) in one call.
func TestRequestAttachmentByIDAndAttachmentWithPayment(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	reqID := seedApprovedRequest(t, s, 1, req.ID, mgrID, headID, 500000, 500000)

	docID, err := s.AddRequestAttachment(ctx, req, reqID, AttachmentInput{OriginalName: "invoice-mine.txt", StoredPath: "/tmp/invoice-mine.txt", MimeType: "text/plain", SizeBytes: 12})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := s.RequestAttachmentByID(ctx, docID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.ID != docID || doc.RequestID != reqID || doc.OriginalName != "invoice-mine.txt" || doc.StoredPath != "/tmp/invoice-mine.txt" {
		t.Fatalf("request attachment = %+v", doc)
	}
	if _, err := s.RequestAttachmentByID(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing request attachment = %v, want ErrNotFound", err)
	}

	if err := s.ReserveRequest(ctx, acc, reqID); err != nil {
		t.Fatal(err)
	}
	payID, err := historicalSettlement(ctx, s, acc, reqID, PaymentInput{HeadID: headID, PaidOn: "2026-06-15", Amount: 500000},
		"settled", "", &AttachmentInput{OriginalName: "advice.pdf", StoredPath: "/tmp/advice.pdf", MimeType: "application/pdf", SizeBytes: 9})
	if err != nil {
		t.Fatal(err)
	}
	atts, err := s.Attachments(ctx, payID)
	if err != nil || len(atts) != 1 {
		t.Fatalf("attachments = %+v, %v", atts, err)
	}
	att, pay, err := s.AttachmentWithPayment(ctx, atts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if att.ID != atts[0].ID || att.PaymentID != payID || pay.ID != payID {
		t.Fatalf("AttachmentWithPayment = %+v / %+v", att, pay)
	}
	if pay.RequestID == nil || *pay.RequestID != reqID {
		t.Fatalf("payment behind the attachment lost its request: %+v", pay)
	}
	if _, _, err := s.AttachmentWithPayment(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing payment attachment = %v, want ErrNotFound", err)
	}
}

func assertAuditActions(t *testing.T, audits []AuditEntry, want []string) {
	t.Helper()
	if len(audits) != len(want) {
		t.Fatalf("audit count = %d, want %d: %+v", len(audits), len(want), audits)
	}
	got := make([]string, 0, len(audits))
	for _, audit := range audits {
		got = append(got, audit.Action)
	}
	sort.Strings(got)
	sort.Strings(want)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("audit actions = %v, want %v", got, want)
		}
	}
}

func assertAuditPayloads(t *testing.T, audits []AuditEntry, paymentID int64) {
	t.Helper()
	for _, audit := range audits {
		if audit.EntityID == nil || *audit.EntityID != paymentID {
			t.Fatalf("audit entity = %+v, want payment %d", audit, paymentID)
		}
		switch audit.Action {
		case "create":
			if audit.BeforeJSON != "" || !strings.Contains(audit.AfterJSON, `"VendorPayee":"Acme Supplies"`) {
				t.Fatalf("create audit payload = %+v", audit)
			}
		case "update":
			if !strings.Contains(audit.BeforeJSON, `"Amount":125000`) || !strings.Contains(audit.AfterJSON, `"Amount":150000`) {
				t.Fatalf("update audit payload = %+v", audit)
			}
		case "void":
			if !strings.Contains(audit.BeforeJSON, `"VoidReason":""`) || !strings.Contains(audit.AfterJSON, `"VoidReason":"duplicate entry"`) {
				t.Fatalf("void audit payload = %+v", audit)
			}
		default:
			t.Fatalf("unexpected audit action %q", audit.Action)
		}
	}
}

// Saving a user is one transaction across the profile, the role assignment and
// the default approver: a save refused part-way leaves nothing committed.
func TestSaveUserIsAtomicAcrossProfileRolesAndApprover(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := newRoleActor(t, s)
	subject, err := s.CreateUser(ctx, "envelope@example.com", "Original Name", "hash", "data_entry", true)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	roleID, err := s.CreateRole(ctx, actor, "Envelope", "")
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	before, err := s.UserRoles(ctx, subject)
	if err != nil {
		t.Fatal(err)
	}

	// A role id that does not exist must roll the whole save back.
	err = s.SaveUser(ctx, actor, UserSaveInput{ID: subject, Name: "Renamed By A Failure",
		Role: "data_entry", Active: true, RoleIDs: []int64{roleID, 999999}})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("SaveUser with an unknown role = %v, want ErrValidation", err)
	}
	u, err := s.UserByID(ctx, subject)
	if err != nil {
		t.Fatal(err)
	}
	if u.Name != "Original Name" {
		t.Fatalf("a refused save committed the rename: %q", u.Name)
	}
	after, err := s.UserRoles(ctx, subject)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("a refused save changed the role assignment: %d roles, was %d", len(after), len(before))
	}

	// Self-approval is refused before anything is written, as it was by
	// SetUserDefaultApprover.
	err = s.SaveUser(ctx, actor, UserSaveInput{ID: subject, Name: "Also Not Renamed",
		Role: "data_entry", Active: true, DefaultApproverID: subject})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("SaveUser with a self-approver = %v, want ErrValidation", err)
	}
	if u, _ := s.UserByID(ctx, subject); u.Name != "Original Name" {
		t.Fatalf("a refused self-approver save committed the rename: %q", u.Name)
	}

	// And the accepted save applies all three parts together.
	if err := s.SaveUser(ctx, actor, UserSaveInput{ID: subject, Name: "Renamed On Purpose",
		Role: "data_entry", Active: true, RoleIDs: []int64{roleID}, DefaultApproverID: actor.ID}); err != nil {
		t.Fatalf("SaveUser: %v", err)
	}
	u, err = s.UserByID(ctx, subject)
	if err != nil {
		t.Fatal(err)
	}
	if u.Name != "Renamed On Purpose" || u.DefaultApproverID != actor.ID {
		t.Fatalf("SaveUser did not apply the profile and approver: %+v", u)
	}
	roles, err := s.UserRoles(ctx, subject)
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0].ID != roleID {
		t.Fatalf("SaveUser did not replace the role assignment: %+v", roles)
	}
	// One audit row for one submit, and it names both sides.
	trail, err := s.Audit(ctx, "user", subject, 20)
	if err != nil {
		t.Fatal(err)
	}
	var saved int
	for _, entry := range trail {
		if entry.Action == "update" && strings.Contains(entry.Summary, "Renamed On Purpose") {
			saved++
		}
	}
	if saved != 1 {
		t.Fatalf("audit rows for one user save = %d, want 1: %+v", saved, trail)
	}
}

// SaveUser must keep the guard UpdateUser had: the last active administrator
// cannot demote or deactivate themselves through the new envelope either.
func TestSaveUserKeepsTheLastAdministrator(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := newRoleActor(t, s)
	err := s.SaveUser(ctx, actor, UserSaveInput{ID: actor.ID, Name: actor.Name, Role: "data_entry", Active: true})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("demoting the last administrator = %v, want ErrValidation", err)
	}
	if u, _ := s.UserByID(ctx, actor.ID); u.Role != "admin" {
		t.Fatalf("the last administrator was demoted anyway: %+v", u)
	}
}
