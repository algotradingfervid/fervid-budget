package app

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r2CapsNoiseJPEG is a w×w random-noise JPEG at quality q. Noise does not
// compress, so re-encoding it at a higher quality makes it larger.
func r2CapsNoiseJPEG(t *testing.T, w, q int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, w))
	rand.New(rand.NewSource(1)).Read(img.Pix)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// r2CapsStage runs stageUploadedAttachment on a multipart body holding one file.
func r2CapsStage(t *testing.T, a *App, name string, data []byte) (*store.AttachmentInput, error) {
	t.Helper()
	body, ct := attachmentMultipart(t, nil, name, data)
	r := httptest.NewRequest(http.MethodPost, "/requests", body)
	r.Header.Set("Content-Type", ct)
	att, path, err := a.stageUploadedAttachment(r)
	if r.MultipartForm != nil {
		r.MultipartForm.RemoveAll()
	}
	if path != "" {
		t.Cleanup(func() { os.Remove(path) })
	}
	return att, err
}

// R2-11 (INP-04): a JPEG within the stated limit is accepted. The hunter's
// t_upload2.py sent a 4.79 MiB quality-35 scan under a 5 MiB limit; quality 90
// made it larger than the limit and the upload failed with a 500.
func TestR2CapsJPEGWithinLimitIsAccepted(t *testing.T) {
	s := newAppTestServer(t)
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "attachment_max_mb", "1"); err != nil {
		t.Fatal(err)
	}
	a := s.probeApp()
	scan := r2CapsNoiseJPEG(t, 1700, 35)
	if len(scan) > 1<<20 {
		t.Fatalf("fixture is %d bytes, over the 1 MiB limit", len(scan))
	}
	att, err := r2CapsStage(t, a, "scan.jpg", scan)
	if err != nil || att == nil {
		t.Fatalf("a %d-byte JPEG under the 1 MiB limit was refused: %v", len(scan), err)
	}
	if att.SizeBytes > int64(len(scan)) {
		t.Fatalf("stored %d bytes, more than the %d uploaded", att.SizeBytes, len(scan))
	}
	// Positive control: a small, ordinary JPEG keeps the quality-90 encoding
	// (its stored copy decodes and is no larger than the upload).
	small := r2CapsNoiseJPEG(t, 64, 95)
	att, err = r2CapsStage(t, a, "small.jpg", small)
	if err != nil || att == nil || att.SizeBytes > int64(len(small)) {
		t.Fatalf("small JPEG: %+v %v", att, err)
	}
}

// r2CapsOneBitPNG is a w×w one-bit greyscale PNG of random bits. Go decodes it
// to 8-bit grey and can only write it back as 8-bit grey, so every re-encode
// is larger than the upload: the case where no setting keeps the file as
// small as it came.
func r2CapsOneBitPNG(t *testing.T, w int) []byte {
	t.Helper()
	chunk := func(b *bytes.Buffer, typ string, data []byte) {
		binary.Write(b, binary.BigEndian, uint32(len(data)))
		b.WriteString(typ)
		b.Write(data)
		c := crc32.NewIEEE()
		c.Write([]byte(typ))
		c.Write(data)
		binary.Write(b, binary.BigEndian, c.Sum32())
	}
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(w))
	ihdr[8] = 1 // bit depth 1, colour type 0 (grey)
	chunk(&b, "IHDR", ihdr)
	r := rand.New(rand.NewSource(3))
	var raw bytes.Buffer
	row := make([]byte, (w+7)/8)
	for range w {
		raw.WriteByte(0)
		r.Read(row)
		raw.Write(row)
	}
	var z bytes.Buffer
	zw, err := zlib.NewWriterLevel(&z, zlib.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	zw.Write(raw.Bytes())
	zw.Close()
	chunk(&b, "IDAT", z.Bytes())
	chunk(&b, "IEND", nil)
	return b.Bytes()
}

// When no setting keeps an image as small as the upload, the smallest
// re-encode is kept (for PNG, best compression).
func TestR2CapsReencodeKeepsTheSmallestWhenNoneIsSmaller(t *testing.T) {
	upload := r2CapsOneBitPNG(t, 300)
	img, _, err := image.Decode(bytes.NewReader(upload))
	if err != nil {
		t.Fatal(err)
	}
	var plain, best bytes.Buffer
	if err := png.Encode(&plain, img); err != nil {
		t.Fatal(err)
	}
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&best, img); err != nil {
		t.Fatal(err)
	}
	if best.Len() <= len(upload) || best.Len() >= plain.Len() {
		t.Fatalf("fixture: upload %d, default %d, best %d", len(upload), plain.Len(), best.Len())
	}
	content, size, err := storedContent(bytes.NewReader(upload), "image/png", img)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := io.ReadAll(content)
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(best.Len()) || len(stored) != best.Len() {
		t.Fatalf("kept %d bytes (size %d), want the smallest re-encode, %d", len(stored), size, best.Len())
	}
}

// R2-11: an image within the limit that is still over it once re-encoded is
// refused through the staging path as a validation error, a 400 with the form
// kept, and leaves nothing in the attachment directory.
func TestR2CapsOverLimitReencodeIsRefusedThroughStaging(t *testing.T) {
	s := newAppTestServer(t)
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "attachment_max_mb", "1"); err != nil {
		t.Fatal(err)
	}
	upload := r2CapsOneBitPNG(t, 2800)
	if len(upload) > 1<<20 {
		t.Fatalf("fixture is %d bytes, over the 1 MiB limit", len(upload))
	}
	requireEmptyDir := func(what string) {
		t.Helper()
		files, err := os.ReadDir(s.cfg.AttachmentDir)
		if err != nil || len(files) != 0 {
			t.Fatalf("%s left files in the attachment directory: %v %v", what, files, err)
		}
	}
	a := s.probeApp()
	if _, err := r2CapsStage(t, a, "scan.png", upload); !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("staging an over-limit re-encode: %v", err)
	}
	requireEmptyDir("staging")

	_, headID := s.seedHead("Reencode")
	manager := seedSecondApprover(t, s)
	s.seedRequester("scan@example.test", "Scan Requester", "RequesterPass123")
	s.login("scan@example.test", "RequesterPass123")
	fields := url.Values{"csrf": {s.csrf()}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Scanned receipt kept"},
		"project_id": {strconvFormat(projectOf(t, s, headID))}, "head_id": {strconvFormat(headID)}, "amount": {"234.56"},
		"purpose": {"Purpose kept after the refusal"}, "expense_date": {"2026-07-18"}, "manager_id": {strconvFormat(manager)}}
	body, ct := attachmentMultipart(t, fields, "scan.png", upload)
	resp := s.request(http.MethodPost, "/requests", body, ct)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "over-limit re-encode", responseBody(t, resp), "1 MiB", "Scanned receipt kept", "Purpose kept after the refusal", `value="234.56"`)
	requireEmptyDir("the refused request")
}

// R2-1: a throttled new request is refused on the form, with what was typed.
func TestR2CapsThrottleRefusalKeepsTheCreateForm(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Throttle")
	manager := seedSecondApprover(t, s)
	s.seedRequester("busy@example.test", "Busy Requester", "RequesterPass123")
	s.st.SetRequestCreateLimit(1)
	s.login("busy@example.test", "RequesterPass123")
	post := func(title string) *http.Response {
		return s.postForm("/requests", url.Values{"type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {title},
			"project_id": {strconvFormat(projectOf(t, s, headID))}, "head_id": {strconvFormat(headID)}, "amount": {"876.54"},
			"purpose": {"Purpose typed before the throttle"}, "expense_date": {"2026-07-18"}, "manager_id": {strconvFormat(manager)}})
	}
	first := post("First request")
	requireStatus(t, first, http.StatusSeeOther)
	_ = responseBody(t, first)
	resp := post("Second request kept")
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "throttled create", responseBody(t, resp), "1 requests in the last 10 minutes",
		"Second request kept", "Purpose typed before the throttle", `value="876.54"`)
}

// R2-1: a throttled re-raise is shown as a banner on the request's own page,
// not on the error page, and writes nothing.
func TestR2CapsThrottledReraiseShowsOnTheRequestPage(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Throttle reraise")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	rejected := s.seedPendingRequest(951, requester.ID, admin.ID, headID, 130000)
	s.loginAdmin()
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/reject", rejected),
		url.Values{"reason": {"Wrong month"}}), http.StatusSeeOther)
	req, err := s.st.Request(s.ctx, rejected)
	if err != nil {
		t.Fatal(err)
	}
	s.st.SetRequestCreateLimit(1) // the rejected request itself is the one
	s.login("rhea@example.test", "RheaPass12345")
	resp := s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	requireStatus(t, resp, http.StatusBadRequest)
	page := responseBody(t, resp)
	mustContain(t, "throttled re-raise", page, "1 requests in the last 10 minutes", req.Number, req.ShortTitle, "Wrong month")
	var n int
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT COUNT(*) FROM payment_requests`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("throttled re-raise left %d requests (%v)", n, err)
	}
	// Positive control: with room under the limit the re-raise goes through.
	s.st.SetRequestCreateLimit(2)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{}), http.StatusSeeOther)
}

// R2-12 (INP-05): uploads are capped per user at 200 MiB per rolling 24
// hours. The hunter's t_quota.py filled the shared quota as one requester and
// then nobody could attach anything.
func TestR2CapsPerUserUploadCap(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Caps")
	manager := seedSecondApprover(t, s)
	requester := s.seedRequester("flood@example.test", "Flood Requester", "RequesterPass123")
	s.seedRequester("normal@example.test", "Normal Requester", "RequesterPass456")
	in := store.RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Earlier", ProjectID: projectOf(t, s, headID), HeadID: headID,
		Amount: 12000, Purpose: "earlier", ExpenseDate: "2026-07-17", ManagerID: manager}
	earlier, err := s.st.CreateRequest(s.ctx, requester, in)
	if err != nil {
		t.Fatal(err)
	}
	// 200 MiB less 10 bytes already uploaded today.
	if _, err := s.st.DB().Exec(`INSERT INTO request_attachments(request_id,original_name,stored_path,mime_type,size_bytes,uploaded_by) VALUES(?,?,?,?,?,?)`,
		earlier, "big.pdf", "/nowhere/big", "application/pdf", userUploadQuota-10, requester.ID); err != nil {
		t.Fatal(err)
	}
	fields := url.Values{"type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Typed title kept"},
		"project_id": {strconvFormat(projectOf(t, s, headID))}, "head_id": {strconvFormat(headID)}, "amount": {"234.56"},
		"purpose": {"Typed purpose kept"}, "expense_date": {"2026-07-18"}, "manager_id": {strconvFormat(manager)}}
	post := func(c *appTestServer) *http.Response {
		f := cloneForm(fields)
		f.Set("csrf", c.csrf())
		body, ct := attachmentMultipart(t, f, "receipt.pdf", []byte(validTestPDF))
		return c.request(http.MethodPost, "/requests", body, ct)
	}
	s.login("flood@example.test", "RequesterPass123")
	resp := post(s)
	requireStatus(t, resp, http.StatusBadRequest)
	page := responseBody(t, resp)
	mustContain(t, "per-user cap", page, "200 MiB", "24 hours", "Typed title kept", "Typed purpose kept", `value="234.56"`)
	// Positive controls: someone else can still attach, and the requester can
	// again once the earlier upload is more than 24 hours old.
	c := newAppTestClient(t, s)
	c.login("normal@example.test", "RequesterPass456")
	requireStatus(t, post(c), http.StatusSeeOther)
	if _, err := s.st.DB().Exec(`UPDATE request_attachments SET created_at=datetime('now','-25 hours') WHERE stored_path='/nowhere/big'`); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, post(s), http.StatusSeeOther)
}

// The shared quota's message gives the limit.
func TestR2CapsSharedQuotaMessageGivesTheLimit(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	a.cfg.AttachmentQuotaBytes = 3 << 20
	if err := os.WriteFile(a.cfg.AttachmentDir+"/filler", bytes.Repeat([]byte{1}, 3<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := r2CapsStage(t, a, "receipt.pdf", []byte(validTestPDF))
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "3 MiB") {
		t.Fatalf("shared quota message: %v", err)
	}
}

// R2-6 (ADM-01): Configuration refuses a numbering format that would repeat
// issued numbers, says which, and keeps what the admin typed. The hunter's
// adm01_numbering.py saved prefix "PR-<year>" with no year segment.
func TestR2CapsConfigurationRefusesARepeatingNumberFormat(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Numbering")
	manager := seedSecondApprover(t, s)
	requester := s.seedRequester("numbers@example.test", "Number Requester", "RequesterPass123")
	in := store.RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Numbered", ProjectID: projectOf(t, s, headID), HeadID: headID,
		Amount: 12000, Purpose: "numbered", ExpenseDate: "2026-07-17", ManagerID: manager}
	for range 2 {
		if _, err := s.st.CreateRequest(s.ctx, requester, in); err != nil {
			t.Fatal(err)
		}
	}
	year := time.Now().Format("2006")
	s.loginAdmin()
	resp := s.postForm("/configuration", url.Values{"number_prefix": {"PR-" + year}, "number_year_mode": {"none"}, "number_width": {"6"}, "attachment_max_mb": {"7"}})
	requireStatus(t, resp, http.StatusBadRequest)
	page := responseBody(t, resp)
	mustContain(t, "refused numbering", page, "PR-"+year+"-000001", "already", `value="PR-`+year+`"`, `value="7"`)
	if got, _ := s.st.AppSetting(s.ctx, "number_prefix"); got == "PR-"+year {
		t.Fatal("repeating format saved")
	}
	if got, _ := s.st.AppSetting(s.ctx, "attachment_max_mb"); got == "7" {
		t.Fatal("refused save partly applied")
	}
	// Positive control: a format whose numbers are all new is saved.
	resp = s.postForm("/configuration", url.Values{"number_prefix": {"INV"}, "number_year_mode": {"none"}, "number_width": {"6"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if got, _ := s.st.AppSetting(s.ctx, "number_prefix"); got != "INV" {
		t.Fatalf("new prefix not saved: %q", got)
	}
}
