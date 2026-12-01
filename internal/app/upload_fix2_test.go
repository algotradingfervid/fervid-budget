package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// uploadFixture reads one of the real PDFs in testdata/upload: a LibreOffice
// Writer export (00) and a macOS Quartz export (01), and variants of them
// made by the journey verifier (V-adm-07 to 09).
func uploadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "upload", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// uploadStored runs the upload check and the storage step on data, as
// checkAndEncodeAttachment does, and returns the type and the bytes that
// would be stored.
func uploadStored(t *testing.T, data []byte, name string) (string, []byte, error) {
	t.Helper()
	file := bytes.NewReader(data)
	mimeType, img, err := validatedAttachmentType(context.Background(), file, name)
	if err != nil {
		return "", nil, err
	}
	content, size, err := storedContent(file, mimeType, img)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := io.ReadAll(io.LimitReader(content, size))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(stored)) != size {
		t.Fatalf("stored %d bytes, size says %d", len(stored), size)
	}
	return mimeType, stored, nil
}

// V-adm-07 and V-adm-08: genuine PDFs with data after %%EOF (a portal's HTML
// page, NUL padding, footer text) or bytes before %PDF- (a printer's PJL
// header, a UTF-8 BOM, a blank line) are accepted, because pdfcpu validates
// them. What is stored starts at %PDF-, so nothing put in front of a PDF is
// ever kept; what follows it is kept as uploaded.
func TestUploadRealPDFsWithExtraBytesAreAccepted(t *testing.T) {
	for _, tc := range []struct {
		file string
		lead int // bytes before %PDF-
	}{
		{"00-control-writer.pdf", 0},
		{"01-control-quartz.pdf", 0},
		{"10-trail-portal-html.pdf", 0},
		{"11-trail-nul-4k.pdf", 0},
		{"12-trail-text-2k.pdf", 0},
		{"14-quartz-trail-nul-1500.pdf", 0},
		{"20-lead-pjl.pdf", len("\x1b%-12345X@PJL JOB NAME=\"invoice\"\r\n@PJL SET RESOLUTION=600\r\n@PJL ENTER LANGUAGE=PDF\r\n")},
		{"21-lead-bom.pdf", 3},
		{"22-lead-crlf.pdf", 2},
		{"31-enc-owner-only-rc4.pdf", 0},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data := uploadFixture(t, tc.file)
			mimeType, stored, err := uploadStored(t, data, tc.file)
			if err != nil || mimeType != "application/pdf" {
				t.Fatalf("genuine PDF refused: %q %v", mimeType, err)
			}
			if !bytes.Equal(stored, data[tc.lead:]) {
				t.Fatalf("stored %d bytes starting %q; want the upload from byte %d", len(stored), stored[:min(len(stored), 8)], tc.lead)
			}
			// What is stored is itself a PDF that passes the check.
			if _, _, err := uploadStored(t, stored, tc.file); err != nil {
				t.Fatalf("stored copy refused: %v", err)
			}
		})
	}
}

// What a PDF reader would not open is still refused: no %PDF- in the first
// 1 KiB, a web page named .pdf, and a PDF cut off halfway. (One cut off after
// its last object but before its cross-reference table still has every page,
// and pdfcpu rebuilds the table as readers do.)
func TestUploadBrokenPDFsAreStillRefused(t *testing.T) {
	writer := uploadFixture(t, "00-control-writer.pdf")
	for name, data := range map[string][]byte{
		"%PDF- after 1 KiB":       append(bytes.Repeat([]byte(" "), pdfHeaderWindow), writer...),
		"an HTML page named .pdf": []byte("<!DOCTYPE html><html><body>Download complete</body></html>"),
		"cut off halfway":         writer[:len(writer)/2],
		"header only":             []byte("%PDF-1.4\nnot a document\n%%EOF"),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := validatedAttachmentType(context.Background(), bytes.NewReader(data), "invoice.pdf")
			if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "contents match its extension") {
				t.Fatalf("want the generic refusal, got %v", err)
			}
		})
	}
}

// V-adm-09: a PDF that needs a password to open, and an empty file, each get
// a sentence of their own instead of "contents don't match its extension".
func TestUploadPasswordPDFGetsItsOwnSentence(t *testing.T) {
	_, _, err := validatedAttachmentType(context.Background(), bytes.NewReader(uploadFixture(t, "30-enc-open-rc4.pdf")), "statement.pdf")
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "this PDF needs a password to open") {
		t.Fatalf("password-protected PDF: %v", err)
	}
}

func TestUploadEmptyFileGetsItsOwnSentence(t *testing.T) {
	for _, name := range []string{"invoice.pdf", "photo.jpg", "scan.png"} {
		_, _, err := validatedAttachmentType(context.Background(), bytes.NewReader(nil), name)
		if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "the file is empty. Choose the file again") {
			t.Fatalf("empty %s: %v", name, err)
		}
	}
}

// uploadStage runs stageUploadedAttachment for one file as user 0 and
// removes anything it saved.
func uploadStage(t *testing.T, a *App, name string, data []byte) error {
	t.Helper()
	body, ct := attachmentMultipart(t, nil, name, data)
	r := httptest.NewRequest(http.MethodPost, "/requests", body)
	r.Header.Set("Content-Type", ct)
	_, path, err := a.stageUploadedAttachment(r)
	if r.MultipartForm != nil {
		r.MultipartForm.RemoveAll()
	}
	removeStagedAttachment(a.log, r, path)
	return err
}

// V-adm-10: ordinary refusals (a wrong or damaged file, an empty one, a
// password, a file over the size limit) are cheap to check and are not
// counted, so however often someone retries them a valid file still goes
// through and no administrator is needed.
func TestUploadOrdinaryRefusalsDoNotLockOut(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	writer := uploadFixture(t, "00-control-writer.pdf")
	bad := map[string][]byte{
		"notes.pdf":     []byte("not a pdf"),
		"cut.pdf":       writer[:len(writer)/2],
		"locked.pdf":    uploadFixture(t, "30-enc-open-rc4.pdf"),
		"empty.pdf":     nil,
		"photo.png":     []byte("GIF89a not a png"),
		"oversized.pdf": append(append([]byte{}, writer...), make([]byte, 11<<20)...),
	}
	for round := range 5 {
		for name, data := range bad {
			if err := uploadStage(t, a, name, data); !errors.Is(err, store.ErrValidation) || strings.Contains(err.Error(), "refused in the last hour") {
				t.Fatalf("round %d, %s: %v", round+1, name, err)
			}
		}
	}
	if err := uploadStage(t, a, "invoice.pdf", writer); err != nil {
		t.Fatalf("valid PDF after %d ordinary refusals: %v", 5*len(bad), err)
	}
}

// Refusals that look abusive, files that run into a checking bound (here a
// stream that decodes past 32 MiB), still count: from the 15th the refusal
// says how many are left, and after refusedUploadLimit even a valid file waits.
func TestUploadCostlyRefusalsAreStillLimited(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	bomb := pdfR3Pages([][]byte{pdfR3Zeros(t, 40)})
	for i := range refusedUploadLimit {
		err := uploadStage(t, a, "bomb.pdf", bomb)
		if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "too much data to check") {
			t.Fatalf("bomb %d: %v", i+1, err)
		}
		left := refusedUploadLimit - (i + 1)
		warned := strings.Contains(err.Error(), "more files like this")
		if (i+1 >= refusedUploadWarnAt) != warned {
			t.Fatalf("bomb %d (%d left): warning shown %v: %v", i+1, left, warned, err)
		}
	}
	var valid bytes.Buffer
	if err := png.Encode(&valid, image.NewRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	if err := uploadStage(t, a, "fine.png", valid.Bytes()); !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "refused in the last hour") {
		t.Fatalf("upload after %d costly refusals: %v", refusedUploadLimit, err)
	}
}

// uploadOversizeBody is a new-request form with the fields before and after
// a file of fileBytes bytes, as a browser sends it.
func uploadOversizeBody(t *testing.T, p r2ReqinParty, fileBytes int) (*bytes.Buffer, string) {
	t.Helper()
	fields := p.form()
	fields.Set("csrf", p.s.csrf())
	fields.Set("purpose", "Typed before the file was chosen")
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for key, values := range fields {
		if key == "manager_id" {
			continue // sent after the file
		}
		for _, v := range values {
			if err := mw.WriteField(key, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	part, err := mw.CreateFormFile("attachment", "scan-25mib.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(append([]byte("%PDF-1.4\n"), make([]byte, fileBytes)...)); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("manager_id", fields.Get("manager_id")); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, mw.FormDataContentType()
}

// V-adm-11: a file over the body cap used to answer a bare 413 page and lose
// the form. Now a file up to maxRequestBodyBytes is cut off while the form
// is read and refused by the form itself, which is drawn again with what was
// typed. Nothing is stored.
func TestUploadOversizeFileRedrawsTheForm(t *testing.T) {
	p := newR2ReqinParty(t)
	before := p.requestCount(t)
	body, ct := uploadOversizeBody(t, p, 25<<20)
	resp := p.s.request(http.MethodPost, "/requests", body, ct)
	page := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("25 MiB file got %d, want 400 with the form", resp.StatusCode)
	}
	for _, want := range []string{"Files must be 10 MiB or smaller", "Typed before the file was chosen", `name="short_title"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("redrawn form lacks %q", want)
		}
	}
	if got := p.requestCount(t); got != before {
		t.Fatalf("%d requests saved", got-before)
	}
	entries, err := os.ReadDir(p.s.cfg.AttachmentDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%d files left behind", len(entries))
	}
}

// Past maxRequestBodyBytes the form cannot be read, so the answer is still
// 413, but the page names the limit and offers the way back.
func TestUploadBodyOverTheCapNamesTheLimit(t *testing.T) {
	p := newR2ReqinParty(t)
	body, ct := uploadOversizeBody(t, p, int(maxRequestBodyBytes))
	resp := p.s.request(http.MethodPost, "/requests", body, ct)
	page := responseBody(t, resp)
	requireStatus(t, resp, http.StatusRequestEntityTooLarge)
	for _, want := range []string{"The file you attached is too large", "Files must be 10 MiB or smaller", "Go back"} {
		if !strings.Contains(page, want) {
			t.Fatalf("413 page lacks %q", want)
		}
	}
}
