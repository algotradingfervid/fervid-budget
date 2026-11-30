package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

func TestAttachmentValidationMatchesContentAndConfiguredLimit(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	pdf := []byte(validTestPDF)
	var pngBody, jpgBody bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	if err := png.Encode(&pngBody, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgBody, img, nil); err != nil {
		t.Fatal(err)
	}
	boundary := append(append([]byte{}, pdf...), bytes.Repeat([]byte(" "), (10<<20)-len(pdf))...)
	for _, tc := range []struct {
		name, filename, mime string
		data                 []byte
		valid                bool
	}{
		{"pdf", "receipt.PDF", "application/pdf", pdf, true},
		{"jpg", "receipt.jpg", "image/jpeg", jpgBody.Bytes(), true},
		{"jpeg", "receipt.jpeg", "image/jpeg", jpgBody.Bytes(), true},
		{"png", "receipt.png", "image/png", pngBody.Bytes(), true},
		{"text", "receipt.txt", "", []byte("receipt"), false},
		{"text disguised as pdf", "receipt.pdf", "", []byte("receipt"), false},
		{"pdf disguised as jpg", "receipt.jpg", "", pdf, false},
		{"truncated png", "receipt.png", "", []byte("\x89PNG\r\n\x1a\n"), false},
		{"empty pdf", "receipt.pdf", "", nil, false},
		{"exact limit", "receipt.pdf", "application/pdf", boundary, true},
		{"one byte over limit", "receipt.pdf", "", append(append([]byte{}, boundary...), ' '), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, ct := attachmentMultipart(t, nil, tc.filename, tc.data)
			r := httptest.NewRequest(http.MethodPost, "/requests", body)
			r.Header.Set("Content-Type", ct)
			att, path, err := a.stageUploadedAttachment(r)
			if r.MultipartForm != nil {
				defer r.MultipartForm.RemoveAll()
			}
			if tc.valid {
				if err != nil || att == nil {
					t.Fatalf("valid attachment rejected: %v", err)
				}
				if att.MimeType != tc.mime || att.SizeBytes != int64(len(tc.data)) {
					t.Fatalf("incorrect attachment metadata: %+v", att)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, store.ErrValidation) || att != nil || path != "" {
				t.Fatalf("invalid attachment accepted: %+v %s %v", att, path, err)
			}
			files, err := os.ReadDir(s.cfg.AttachmentDir)
			if err != nil || len(files) != 0 {
				t.Fatalf("orphan files: %v %v", files, err)
			}
		})
	}
	admin := mustUser(t, s, 1)
	if err := s.st.SetAppSetting(s.ctx, admin, "attachment_max_mb", "1"); err != nil {
		t.Fatal(err)
	}
	body, ct := attachmentMultipart(t, nil, "large.pdf", boundary[:(1<<20)+1])
	r := httptest.NewRequest(http.MethodPost, "/requests", body)
	r.Header.Set("Content-Type", ct)
	_, _, err := a.stageUploadedAttachment(r)
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("configured lower limit ignored: %v", err)
	}
	if r.MultipartForm != nil {
		r.MultipartForm.RemoveAll()
	}
}

func TestRejectedRequestAttachmentRetainsInputWithoutSavingChanges(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Attachment validation")
	manager := seedSecondApprover(t, s)
	requester := s.seedRequester("upload@example.test", "Upload Requester", "RequesterPass123")
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Original request", ProjectID: 1, HeadID: headID, Amount: 12000, Purpose: "original purpose", ExpenseDate: "2026-07-17", ManagerID: manager})
	if err != nil {
		t.Fatal(err)
	}
	s.login("upload@example.test", "RequesterPass123")
	fields := url.Values{"csrf": {s.csrf()}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Retained attachment correction"}, "project_id": {"1"}, "head_id": {strconvFormat(headID)}, "amount": {"234.56"}, "purpose": {"Keep this typed purpose"}, "expense_date": {"2026-07-18"}, "manager_id": {strconvFormat(manager)}}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"bad.txt", []byte("unsupported")},
		{"oversized.pdf", append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte(" "), 11<<20)...)},
	} {
		for _, path := range []string{fmt.Sprintf("/requests/%d/edit", id), "/requests"} {
			if strings.HasSuffix(path, "/edit") {
				fields.Set("revision", requestRevisionFromPage(t, s.get(path)))
			}
			body, ct := attachmentMultipart(t, fields, tc.name, tc.data)
			resp := s.request(http.MethodPost, path, body, ct)
			requireStatus(t, resp, http.StatusBadRequest)
			page := responseBody(t, resp)
			mustContain(t, "rejection", page, "Retained attachment correction", "Keep this typed purpose", `value="234.56"`, "Choose the attachment again")
			current, err := s.st.Request(s.ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if current.Amount != 12000 || current.ShortTitle != "Original request" || current.Purpose != "original purpose" {
				t.Fatalf("invalid upload partially saved edit: %+v", current)
			}
			var count int
			if err := s.st.DB().QueryRow(`SELECT count(*) FROM payment_requests`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("invalid upload created request: %d %v", count, err)
			}
			if err := s.st.DB().QueryRow(`SELECT count(*) FROM request_attachments`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("invalid upload attached file: %d %v", count, err)
			}
			files, err := os.ReadDir(s.cfg.AttachmentDir)
			if err != nil || len(files) != 0 {
				t.Fatalf("invalid upload left orphan: %v %v", files, err)
			}
		}
	}
	page := s.get(fmt.Sprintf("/requests/%d/edit", id))
	if !strings.Contains(page, "up to 10 MiB") || !strings.Contains(page, `accept=".pdf,.jpg,.jpeg,.png"`) {
		t.Fatal("upload control does not advertise the enforced policy")
	}
}

func TestAttachmentLimitConfigurationRejectsUnsupportedValues(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for _, raw := range []string{"0", "-1", "21", "1.5", "invalid", ""} {
		resp := s.postForm("/configuration", url.Values{"attachment_max_mb": {raw}, "number_prefix": {"Must not save"}})
		requireStatus(t, resp, http.StatusBadRequest)
		_ = responseBody(t, resp)
		got, err := s.st.AppSetting(s.ctx, "attachment_max_mb")
		if err != nil || got != "10" {
			t.Fatalf("invalid config persisted: %q %v", got, err)
		}
		prefix, err := s.st.AppSetting(s.ctx, "number_prefix")
		if err != nil || prefix == "Must not save" {
			t.Fatalf("invalid config partially saved: %q %v", prefix, err)
		}
	}
	resp := s.postForm("/configuration", url.Values{"attachment_max_mb": {"20"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	a := s.probeApp()
	body, ct := attachmentMultipart(t, nil, "allowed.pdf", append([]byte(validTestPDF), bytes.Repeat([]byte(" "), 11<<20)...))
	r := httptest.NewRequest(http.MethodPost, "/requests", body)
	r.Header.Set("Content-Type", ct)
	att, path, err := a.stageUploadedAttachment(r)
	if err != nil || att == nil {
		t.Fatalf("configured larger file limit ignored: %v", err)
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// With attachments compulsory, a submit with no document and no reason is
// refused, and a written reason unblocks it. This proves the rule is enforced on
// the real POST, not only that the form asks.
func TestCompulsoryAttachmentsAreEnforcedOnSubmit(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Att")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	approver := seedSecondApprover(t, s)
	if err := s.st.SetAppSetting(s.ctx, admin, "require_attachments", "1"); err != nil {
		t.Fatal(err)
	}
	projectID := projectOf(t, s, headID)
	_ = requester
	s.login("rhea@example.test", "RheaPass12345")
	body := func(reason string) url.Values {
		return url.Values{
			"type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Team lunch"},
			"amount": {"500"}, "purpose": {"team lunch"}, "expense_date": {"2026-07-21"},
			"project_id": {strconvFormat(projectID)}, "head_id": {strconvFormat(headID)}, "manager_id": {strconvFormat(approver)},
			"attachment_exception_reason": {reason},
		}
	}
	refused := s.postForm("/requests", body(""))
	requireStatus(t, refused, http.StatusBadRequest)
	if page := responseBody(t, refused); !strings.Contains(page, "say why you cannot") {
		t.Fatalf("a fileless, reasonless submit was not refused for the attachment policy: %s", firstLines(page))
	}
	accepted := s.postForm("/requests", body("Receipt arrives with the card statement on Monday"))
	requireStatus(t, accepted, http.StatusSeeOther)
	_ = responseBody(t, accepted)
}

// REQ-ATT-01: every real PDF was refused because pdfcpu was handed a bare
// Configuration whose resource limits were all zero (any stream "too long")
// and which could not read PDF 1.5+. Strict mode then also refused common,
// harmless deviations such as the dates Indian government portals write.
func TestValidatedAttachmentTypeAcceptsRealWorldPDFs(t *testing.T) {
	for _, tc := range []struct{ name, version, info string }{
		{"content stream", "1.4", "/Producer (Scanner)"},
		{"pdf 1.7", "1.7", "/Producer (Microsoft Word)"},
		{"portal date with trailing quote", "1.4", "/CreationDate (D:20260727140350Z')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mime, _, err := validatedAttachmentType(context.Background(), bytes.NewReader(buildTestPDF(tc.version, tc.info)), "invoice.pdf")
			if err != nil || mime != "application/pdf" {
				t.Fatalf("real-world PDF rejected: mime=%q err=%v", mime, err)
			}
		})
	}
}
