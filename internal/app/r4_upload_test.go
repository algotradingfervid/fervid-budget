package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// r4UploadPhotoJPEG is a w×h 4:2:0 JPEG, the layout phone cameras write.
func r4UploadPhotoJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = byte(i % 251)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// r4UploadWithOrientation inserts an EXIF APP1 segment holding only an
// Orientation tag right after the JPEG's SOI marker, in the given byte order.
func r4UploadWithOrientation(t *testing.T, data []byte, orientation uint16, order binary.ByteOrder) []byte {
	t.Helper()
	if !bytes.HasPrefix(data, []byte{0xFF, 0xD8}) {
		t.Fatal("fixture is not a JPEG")
	}
	var tiff bytes.Buffer
	if order == binary.BigEndian {
		tiff.WriteString("MM")
	} else {
		tiff.WriteString("II")
	}
	put16 := func(v uint16) { b := make([]byte, 2); order.PutUint16(b, v); tiff.Write(b) }
	put32 := func(v uint32) { b := make([]byte, 4); order.PutUint32(b, v); tiff.Write(b) }
	put16(42)
	put32(8)
	put16(1)      // one IFD0 entry
	put16(0x0112) // Orientation
	put16(3)      // SHORT
	put32(1)
	put16(orientation)
	put16(0)
	put32(0) // no next IFD
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	out := append([]byte{0xFF, 0xD8}, seg...)
	out = append(out, payload...)
	return append(out, data[2:]...)
}

// r4UploadStoredImage decodes the file an accepted upload was stored as.
func r4UploadStoredImage(t *testing.T, att *store.AttachmentInput) image.Image {
	t.Helper()
	f, err := os.Open(att.StoredPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// R4-5 (INP-01): photos from phone cameras, up to 50 megapixels, are
// accepted and stored with their long side scaled down to 4096 px.
func TestR4UploadPhonePhotosUpTo50MegapixelsAreAccepted(t *testing.T) {
	s := newAppTestServer(t)
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "attachment_max_mb", "20"); err != nil {
		t.Fatal(err)
	}
	a := s.probeApp()
	for _, tc := range []struct {
		name           string
		w, h           int
		wantW, wantH   int
		filename, mime string
	}{
		{"12 MP stays as taken", 4000, 3000, 4000, 3000, "photo.jpg", "image/jpeg"},
		{"24 MP iPhone default", 5712, 4284, 4096, 3072, "photo.jpg", "image/jpeg"},
		{"50 MP Android mode, portrait", 6120, 8160, 3072, 4096, "photo.jpeg", "image/jpeg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			att, err := r2CapsStage(t, a, tc.filename, r4UploadPhotoJPEG(t, tc.w, tc.h))
			if err != nil || att == nil {
				t.Fatalf("a %d×%d photo was refused: %v", tc.w, tc.h, err)
			}
			b := r4UploadStoredImage(t, att).Bounds()
			if b.Dx() != tc.wantW || b.Dy() != tc.wantH || att.MimeType != tc.mime {
				t.Fatalf("stored %d×%d %s, want %d×%d %s", b.Dx(), b.Dy(), att.MimeType, tc.wantW, tc.wantH, tc.mime)
			}
		})
	}
	// A large PNG (a screenshot of a long statement) is scaled the same way.
	var big bytes.Buffer
	if err := png.Encode(&big, image.NewGray(image.Rect(0, 0, 1200, 9000))); err != nil {
		t.Fatal(err)
	}
	att, err := r2CapsStage(t, a, "statement.png", big.Bytes())
	if err != nil || att == nil {
		t.Fatalf("tall PNG refused: %v", err)
	}
	if b := r4UploadStoredImage(t, att).Bounds(); b.Dy() != 4096 || b.Dx() != 546 {
		t.Fatalf("tall PNG stored at %v, want 546×4096", b)
	}
}

// r4UploadHeaderOnlyJPEG is a small JPEG whose frame header claims w×h, so
// the pixel check sees a huge photo without one being built.
func r4UploadHeaderOnlyJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	data := r4UploadPhotoJPEG(t, 16, 16)
	i := bytes.Index(data, []byte{0xFF, 0xC0})
	if i < 0 {
		t.Fatal("no SOF0 marker")
	}
	binary.BigEndian.PutUint16(data[i+5:], uint16(h))
	binary.BigEndian.PutUint16(data[i+7:], uint16(w))
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != w || cfg.Height != h {
		t.Fatalf("patched header reads %+v %v", cfg, err)
	}
	return data
}

// R4-5 (INP-01): above 50 megapixels the refusal says so in its own
// sentence, not that the file doesn't match its extension; the form is drawn
// again with what the person typed.
func TestR4UploadOver50MegapixelsIsRefusedWithItsOwnSentence(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	_, err := r2CapsStage(t, a, "huge.jpg", r4UploadHeaderOnlyJPEG(t, 8200, 6200))
	if !errors.Is(err, store.ErrValidation) {
		t.Fatalf("a 50.8 MP photo was not refused as a validation error: %v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "larger than 50 megapixels") || !strings.Contains(msg, "8200 × 6200") || strings.Contains(msg, "match its extension") {
		t.Fatalf("refusal does not name the real reason: %s", msg)
	}
	files, err := os.ReadDir(s.cfg.AttachmentDir)
	if err != nil || len(files) != 0 {
		t.Fatalf("refused photo left files: %v %v", files, err)
	}

	// Through the form: a 400 with the typed fields kept and the sentence shown.
	_, headID := s.seedHead("Huge photo")
	manager := seedSecondApprover(t, s)
	s.seedRequester("photo@example.test", "Photo Requester", "RequesterPass123")
	s.login("photo@example.test", "RequesterPass123")
	fields := map[string][]string{"csrf": {s.csrf()}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Taxi receipt photo"}, "project_id": {"1"}, "head_id": {strconvFormat(headID)}, "amount": {"345.00"}, "purpose": {"Typed purpose kept"}, "expense_date": {"2026-07-18"}, "manager_id": {strconvFormat(manager)}}
	body, ct := attachmentMultipart(t, fields, "huge.jpg", r4UploadHeaderOnlyJPEG(t, 8200, 6200))
	resp := s.request(http.MethodPost, "/requests", body, ct)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "huge photo refusal", responseBody(t, resp), "Taxi receipt photo", "Typed purpose kept", "larger than 50 megapixels")
}

// r4UploadGrid is a 3×2 image whose pixels are a b c / d e f, each a
// different grey.
func r4UploadGrid() *image.Gray {
	g := image.NewGray(image.Rect(0, 0, 3, 2))
	copy(g.Pix, []byte{10, 50, 90, 130, 170, 210})
	return g
}

// R4-5 (INP-02): every EXIF orientation turns the stored pixels the way a
// viewer shows the photo. Expected layouts are from the EXIF specification:
// 2 mirrors, 3 turns 180°, 4 flips, 5 transposes, 6 turns clockwise,
// 7 transverses, 8 turns anticlockwise.
func TestR4UploadOrientationTurnsPixelsLikeAViewer(t *testing.T) {
	a, b, c, d, e, f := byte(10), byte(50), byte(90), byte(130), byte(170), byte(210)
	for _, tc := range []struct {
		orientation int
		w           int
		want        []byte
	}{
		{1, 3, []byte{a, b, c, d, e, f}},
		{2, 3, []byte{c, b, a, f, e, d}},
		{3, 3, []byte{f, e, d, c, b, a}},
		{4, 3, []byte{d, e, f, a, b, c}},
		{5, 2, []byte{a, d, b, e, c, f}},
		{6, 2, []byte{d, a, e, b, f, c}},
		{7, 2, []byte{f, c, e, b, d, a}},
		{8, 2, []byte{c, f, b, e, a, d}},
	} {
		got := orientedImage(r4UploadGrid(), tc.orientation)
		bounds := got.Bounds()
		if bounds.Dx() != tc.w || bounds.Dx()*bounds.Dy() != 6 {
			t.Fatalf("orientation %d: bounds %v", tc.orientation, bounds)
		}
		var pix []byte
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				pix = append(pix, color.GrayModel.Convert(got.At(x, y)).(color.Gray).Y)
			}
		}
		if !bytes.Equal(pix, tc.want) {
			t.Fatalf("orientation %d: got %v, want %v", tc.orientation, pix, tc.want)
		}
	}
}

// R4-5 (INP-02): a portrait phone photo (landscape pixels with Orientation 6)
// is stored upright, in either EXIF byte order. The left half is dark and the
// right half light, so upright the top is dark and the bottom light.
func TestR4UploadPortraitPhotoIsStoredUpright(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	img := image.NewGray(image.Rect(0, 0, 400, 200))
	for y := range 200 {
		for x := range 400 {
			if x >= 200 {
				img.SetGray(x, y, color.Gray{Y: 240})
			}
		}
	}
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		att, err := r2CapsStage(t, a, "portrait.jpg", r4UploadWithOrientation(t, plain.Bytes(), 6, order))
		if err != nil || att == nil {
			t.Fatalf("%v: portrait photo refused: %v", order, err)
		}
		stored := r4UploadStoredImage(t, att)
		b := stored.Bounds()
		top := color.GrayModel.Convert(stored.At(100, 50)).(color.Gray).Y
		bottom := color.GrayModel.Convert(stored.At(100, 350)).(color.Gray).Y
		if b.Dx() != 200 || b.Dy() != 400 || top > 40 || bottom < 200 {
			t.Fatalf("%v: stored %v with top %d and bottom %d, want an upright 200×400 photo", order, b, top, bottom)
		}
	}
	// Positive control: with no orientation tag the photo is stored as it is.
	att, err := r2CapsStage(t, a, "landscape.jpg", plain.Bytes())
	if err != nil || att == nil {
		t.Fatalf("plain photo refused: %v", err)
	}
	if b := r4UploadStoredImage(t, att).Bounds(); b.Dx() != 400 || b.Dy() != 200 {
		t.Fatalf("untagged photo stored at %v", b)
	}
}

// R4-5 (INP-10): a PDF is accepted with bytes after %%EOF, as scanners and
// mail gateways leave it (NUL padding, a stray 0x1A). Since V-adm-07 there is
// no window: pdfcpu finds the last startxref itself, so a longer tail, or no
// %%EOF at all, is accepted too. A PDF cut off in its objects is refused.
func TestR4UploadPDFWithBytesAfterEOFIsAccepted(t *testing.T) {
	pdf := []byte(validTestPDF)
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"plain", pdf, true},
		{"16 NUL bytes", append(append([]byte{}, pdf...), make([]byte, 16)...), true},
		{"one 0x1A byte", append(append([]byte{}, pdf...), 0x1A), true},
		{"1 KiB tail", append(append([]byte{}, pdf...), bytes.Repeat([]byte{'x'}, 1024-len("%%EOF\n"))...), true},
		{"trailing whitespace past 1 KiB", append(append([]byte{}, pdf...), bytes.Repeat([]byte(" \n"), 4096)...), true},
		{"tail past 1 KiB", append(append([]byte{}, pdf...), bytes.Repeat([]byte{'x'}, 1024)...), true},
		{"no %%EOF", bytes.TrimSuffix(bytes.TrimSpace(pdf), []byte("%%EOF")), true},
		{"cut off in its first object", pdf[:40], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mime, _, err := validatedAttachmentType(context.Background(), bytes.NewReader(tc.data), "scan.pdf")
			if tc.valid && (err != nil || mime != "application/pdf") {
				t.Fatalf("valid PDF refused: %v", err)
			}
			if !tc.valid && !errors.Is(err, store.ErrValidation) {
				t.Fatalf("PDF accepted or not a validation error: %q %v", mime, err)
			}
		})
	}
}
