package store

import (
	"strings"
	"testing"
)

// R2-12 (INP-05): uploads are capped per user per rolling 24 hours. The store
// answers how many bytes a user has uploaded in that window.
func TestR2CapsRecentUploadBytes(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	in := w.reimbursement(w.def.ID)
	in.Attachments = []AttachmentInput{{OriginalName: "a.pdf", StoredPath: "/att/a", MimeType: "application/pdf", SizeBytes: 1000}}
	rejected := w.rejected(t, in)
	in.Attachments = []AttachmentInput{{OriginalName: "b.pdf", StoredPath: "/att/b", MimeType: "application/pdf", SizeBytes: 200}}
	if _, err := w.s.CreateRequest(ctx, w.requester, in); err != nil {
		t.Fatal(err)
	}
	execSQL(t, w.s, `INSERT INTO payments(head_id,paid_on,amount,entered_by) VALUES(?, '2026-02-01', 100, ?)`, w.headID, w.def.ID)
	execSQL(t, w.s, `INSERT INTO payment_attachments(payment_id,original_name,stored_path,mime_type,size_bytes,uploaded_by)
		SELECT MAX(id),'c.pdf','/att/c','application/pdf',30,? FROM payments`, w.requester.ID)
	// A file uploaded more than 24 hours ago no longer counts.
	execSQL(t, w.s, `INSERT INTO request_attachments(request_id,original_name,stored_path,mime_type,size_bytes,uploaded_by,created_at)
		VALUES(?,'old.pdf','/att/old','application/pdf',5000,?,datetime('now','-25 hours'))`, rejected, w.requester.ID)
	// A re-raise copies the attachment rows, pointing at the same files; the
	// copies are not new uploads.
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, rejected, 0, ""); err != nil {
		t.Fatal(err)
	}
	got, err := w.s.RecentUploadBytes(ctx, w.requester.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != 1230 {
		t.Fatalf("recent upload bytes %d, want 1230", got)
	}
	// Positive control: another user's uploads are their own.
	if got, err := w.s.RecentUploadBytes(ctx, w.other.ID); err != nil || got != 0 {
		t.Fatalf("other user: %d %v", got, err)
	}
	for _, part := range []string{recentRequestUploadsSQL, recentPaymentUploadsSQL} {
		if plan := r2CapsQueryPlan(t, w.s, part, w.requester.ID, "2000-01-01 00:00:00"); !strings.Contains(plan, "uploaded_by") {
			t.Fatalf("upload window plan does not use the uploader index: %s", plan)
		}
	}
}
