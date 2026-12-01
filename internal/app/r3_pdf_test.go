package app

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"fervidbudget/internal/store"
)

// pdfR3Zeros returns mib MiB of zero bytes compressed with zlib: about 1 KiB
// per MiB, so a few hundred KiB of file decode to hundreds of MiB.
func pdfR3Zeros(t *testing.T, mib int) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := zlib.NewWriterLevel(&b, zlib.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 1<<20)
	for range mib {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pdfR3Flate compresses s with zlib.
func pdfR3Flate(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pdfR3Pages builds a PDF 1.4 with one page per stream; each stream is a
// page's FlateDecode content.
func pdfR3Pages(streams [][]byte) []byte {
	objects := [][]byte{[]byte("<< /Type /Catalog /Pages 2 0 R >>")}
	var kids []string
	for i := range streams {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+2*i))
	}
	objects = append(objects,
		fmt.Appendf(nil, "<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(streams)),
		[]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))
	for i, s := range streams {
		objects = append(objects,
			fmt.Appendf(nil, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R /Resources << /Font << /F1 3 0 R >> >> >>", 5+2*i),
			append(append(fmt.Appendf(nil, "<< /Length %d /Filter /FlateDecode >>\nstream\n", len(s)), s...), "\nendstream"...))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

// pdfR3ZlibPadded compresses head followed by padMiB MiB of spaces.
func pdfR3ZlibPadded(t *testing.T, head string, padMiB int) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := zlib.NewWriterLevel(&b, zlib.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(head))
	pad := bytes.Repeat([]byte(" "), 1<<20)
	for range padMiB {
		w.Write(pad)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pdfR3XRefRows encodes cross-reference stream rows with /W [1 4 2].
func pdfR3XRefRows(rows [][3]int) []byte {
	var b bytes.Buffer
	for _, r := range rows {
		b.WriteByte(byte(r[0]))
		binary.Write(&b, binary.BigEndian, uint32(r[1]))
		binary.Write(&b, binary.BigEndian, uint16(r[2]))
	}
	return b.Bytes()
}

// pdfR3ObjStm builds a PDF 1.5 whose page tree root (obj 5) lives in an
// object stream (obj 3) followed by padMiB MiB of padding, reached through a
// cross-reference stream (obj 4). pdfcpu must decode the whole object stream
// to read the page tree.
func pdfR3ObjStm(t *testing.T, padMiB int) []byte {
	t.Helper()
	objstm := pdfR3ZlibPadded(t, "5 0 << /Type /Pages /Kids [] /Count 0 >>", padMiB)
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	catalog := b.Len()
	b.WriteString("1 0 obj\n<< /Type /Catalog /Pages 5 0 R >>\nendobj\n")
	stm := b.Len()
	fmt.Fprintf(&b, "3 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length %d /Filter /FlateDecode >>\nstream\n", len(objstm))
	b.Write(objstm)
	b.WriteString("\nendstream\nendobj\n")
	xoff := b.Len()
	rows := pdfR3XRefRows([][3]int{{0, 0, 255}, {1, catalog, 0}, {0, 0, 1}, {1, stm, 0}, {1, xoff, 0}, {2, 3, 0}})
	fmt.Fprintf(&b, "4 0 obj\n<< /Type /XRef /Size 6 /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", len(rows))
	b.Write(rows)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xoff)
	return b.Bytes()
}

// pdfR3XRefBomb builds a PDF 1.5 whose cross-reference stream (obj 3) holds
// valid rows followed by padMiB MiB of padding; pdfcpu decodes it while
// reading, before any validation. header is how obj 3 is introduced, so the
// reviewer's NUL and \v separators can be used. With lie set, a dummy stream
// object before it declares a /Length that runs past the whole
// cross-reference stream (the reviewer's /Length lie).
func pdfR3XRefBomb(t *testing.T, padMiB int, header string, lie bool) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	catalog := b.Len()
	b.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	pages := b.Len()
	b.WriteString("2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n")
	if lie {
		b.WriteString("9 0 obj\n<< /Length 99999999 >>\nstream\nx\nendstream\nendobj\n")
	}
	xoff := b.Len()
	rows := pdfR3XRefRows([][3]int{{0, 0, 255}, {1, catalog, 0}, {1, pages, 0}, {1, xoff, 0}})
	xref := pdfR3ZlibPadded(t, string(rows), padMiB)
	fmt.Fprintf(&b, "%s\n<< /Type /XRef /Size 4 /W [1 4 2] /Root 1 0 R /Filter /FlateDecode /Length %d >>\nstream\n", header, len(xref))
	b.Write(xref)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xoff)
	return b.Bytes()
}

// pdfR3Check runs the PDF check on data and reports how long it took and
// how many bytes it allocated.
func pdfR3Check(t *testing.T, ctx context.Context, data []byte) (error, time.Duration, uint64) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	_, _, err := validatedAttachmentType(ctx, bytes.NewReader(data), "statement.pdf")
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	return err, took, after.TotalAlloc - before.TotalAlloc
}

// pdfR3RequireTooMuchData fails unless err is the "too much data to check"
// refusal, a validation error shown to the user as a sentence.
func pdfR3RequireTooMuchData(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "too much data to check") {
		t.Fatalf("want the too-much-data refusal, got %v", err)
	}
}

// The hunter's bomb, scaled down: page content streams that decode to 200 MiB
// each. Before R3-11 pdfcpu decoded every one (gigabytes, tens of seconds);
// now the first stream stops at 32 MiB, so the check is quick and allocates
// a bounded amount.
func TestPDFR3ContentBombRefusedQuicklyWithBoundedMemory(t *testing.T) {
	bomb := pdfR3Zeros(t, 200)
	data := pdfR3Pages([][]byte{bomb, bomb, bomb, bomb})
	t.Logf("file %d KiB, decodes to %d MiB", len(data)>>10, 4*200)
	err, took, alloc := pdfR3Check(t, context.Background(), data)
	t.Logf("refused in %v, allocated %d MiB", took, alloc>>20)
	pdfR3RequireTooMuchData(t, err)
	if took > 3*time.Second {
		t.Fatalf("bomb took %v to refuse", took)
	}
	if alloc > 300<<20 {
		t.Fatalf("bomb check allocated %d MiB", alloc>>20)
	}
}

// Each stream is under 32 MiB but together they pass 128 MiB: refused. Four
// of them (120 MiB) are inside both bounds and accepted.
func TestPDFR3TotalDecodedBound(t *testing.T) {
	stream := pdfR3Zeros(t, 30)
	five := pdfR3Pages([][]byte{stream, stream, stream, stream, stream})
	err, _, _ := pdfR3Check(t, context.Background(), five)
	pdfR3RequireTooMuchData(t, err)
	four := pdfR3Pages([][]byte{stream, stream, stream, stream})
	if err, took, _ := pdfR3Check(t, context.Background(), four); err != nil {
		t.Fatalf("120 MiB in four streams refused: %v", err)
	} else {
		t.Logf("120 MiB accepted in %v", took)
	}
}

// One stream just over 32 MiB is refused; one at 32 MiB exactly is accepted.
func TestPDFR3PerStreamBound(t *testing.T) {
	err, _, _ := pdfR3Check(t, context.Background(), pdfR3Pages([][]byte{pdfR3Zeros(t, 33)}))
	pdfR3RequireTooMuchData(t, err)
	if err, _, _ := pdfR3Check(t, context.Background(), pdfR3Pages([][]byte{pdfR3Zeros(t, 32)})); err != nil {
		t.Fatalf("32 MiB stream refused: %v", err)
	}
}

// pdfcpu decodes a cross-reference stream while reading, and an object
// stream when it reads the objects inside. Both are bounded, however the
// object header is written (the reviewer's NUL and \v separators) and
// whatever /Length another object claims. The same files with small padding
// are accepted.
func TestPDFR3XRefAndObjectStreamBombsRefused(t *testing.T) {
	for name, build := range map[string]func(padMiB int) []byte{
		"xref stream":              func(n int) []byte { return pdfR3XRefBomb(t, n, "3 0 obj", false) },
		"xref stream, NUL":         func(n int) []byte { return pdfR3XRefBomb(t, n, "3\x000\x00obj", false) },
		"xref stream, \\v":         func(n int) []byte { return pdfR3XRefBomb(t, n, "3\v0\vobj", false) },
		"xref stream, /Length lie": func(n int) []byte { return pdfR3XRefBomb(t, n, "3 0 obj", true) },
		"object stream":            func(n int) []byte { return pdfR3ObjStm(t, n) },
	} {
		t.Run(name, func(t *testing.T) {
			err, took, alloc := pdfR3Check(t, context.Background(), build(400))
			t.Logf("400 MiB refused in %v, allocated %d MiB", took, alloc>>20)
			pdfR3RequireTooMuchData(t, err)
			if alloc > 300<<20 {
				t.Fatalf("check allocated %d MiB", alloc>>20)
			}
			if err, _, _ := pdfR3Check(t, context.Background(), build(1)); err != nil {
				t.Fatalf("same file with 1 MiB of padding refused: %v", err)
			}
		})
	}
}

// The check stops at its deadline. A context whose deadline has passed
// stands in for 10 seconds of work.
func TestPDFR3DeadlineRefuses(t *testing.T) {
	data := pdfR3Pages([][]byte{pdfR3Flate(t, "BT /F1 12 Tf 10 50 Td (Page one) Tj ET")})
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err, _, _ := pdfR3Check(t, ctx, data)
	pdfR3RequireTooMuchData(t, err)
	if err, _, _ := pdfR3Check(t, context.Background(), data); err != nil {
		t.Fatalf("ordinary PDF refused without a deadline: %v", err)
	}
}

// Positive controls: ordinary PDFs are still accepted, including a
// multi-page one, and the same document rewritten by pdfcpu with object
// streams and a cross-reference stream (as PDF 1.5+ writers produce).
func TestPDFR3OrdinaryPDFsAccepted(t *testing.T) {
	var pages [][]byte
	for i := range 3 {
		pages = append(pages, pdfR3Flate(t, fmt.Sprintf("BT /F1 12 Tf 72 720 Td (Statement page %d) Tj ET", i+1)))
	}
	multi := pdfR3Pages(pages)
	conf := model.NewDefaultConfiguration()
	conf.WriteObjectStream = true
	conf.WriteXRefStream = true
	var rewritten bytes.Buffer
	if err := api.Optimize(context.Background(), bytes.NewReader(multi), &rewritten, conf, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(rewritten.Bytes(), []byte("/ObjStm")) || !bytes.Contains(rewritten.Bytes(), []byte("/XRef")) {
		t.Fatal("rewritten PDF has no object or cross-reference stream")
	}
	for name, data := range map[string][]byte{
		"skeleton":                []byte(validTestPDF),
		"one page":                buildTestPDF("1.4", "/Producer (Scanner)"),
		"three pages":             multi,
		"object and xref streams": rewritten.Bytes(),
	} {
		t.Run(name, func(t *testing.T) {
			if err, _, _ := pdfR3Check(t, context.Background(), data); err != nil {
				t.Fatalf("ordinary PDF refused: %v", err)
			}
		})
	}
}

// After refusedUploadLimit costly refused uploads in an hour (here a PDF
// past the decode bound), the next upload is refused before it is checked,
// even a valid one. Another user, and the same user an hour later, may still
// upload. (Since V-adm-10 an ordinary refusal does not count.)
func TestPDFR3RefusedUploadLimit(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	stage := func(name string, data []byte) error {
		t.Helper()
		body, ct := attachmentMultipart(t, nil, name, data)
		r := httptest.NewRequest(http.MethodPost, "/requests", body)
		r.Header.Set("Content-Type", ct)
		_, _, err := a.stageUploadedAttachment(r)
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
		return err
	}
	var valid bytes.Buffer
	if err := png.Encode(&valid, image.NewRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	bomb := pdfR3Pages([][]byte{pdfR3Zeros(t, 40)})
	for i := range refusedUploadLimit {
		if err := stage("bad.pdf", bomb); !errors.Is(err, store.ErrValidation) || strings.Contains(err.Error(), "refused in the last hour") {
			t.Fatalf("refusal %d: %v", i+1, err)
		}
	}
	err := stage("fine.png", valid.Bytes())
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "20 of your attachments were refused in the last hour") {
		t.Fatalf("upload after %d refusals: %v", refusedUploadLimit, err)
	}
	// Counted per user and per hour.
	now := time.Now()
	if _, ok := a.refusedUploads.reserve(99, now); !ok {
		t.Fatal("another user is limited")
	}
	if _, ok := a.refusedUploads.reserve(0, now.Add(time.Hour+time.Second)); !ok {
		t.Fatal("refusals older than an hour still count")
	}
}

// pdfR3StageAsync starts stageUploadedAttachment for one upload of data
// under ctx and sends its error on the returned channel.
func pdfR3StageAsync(t *testing.T, a *App, ctx context.Context, data []byte) <-chan error {
	t.Helper()
	body, ct := attachmentMultipart(t, nil, "bad.pdf", data)
	done := make(chan error, 1)
	go func() {
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/requests", body)
		r.Header.Set("Content-Type", ct)
		_, path, err := a.stageUploadedAttachment(r)
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
		removeStagedAttachment(a.log, r, path)
		done <- err
	}()
	return done
}

// pdfR3TakeSlots holds every decode slot until the returned func is called.
func pdfR3TakeSlots() func() {
	for range cap(decodeSlots) {
		decodeSlots <- struct{}{}
	}
	return sync.OnceFunc(func() {
		for range cap(decodeSlots) {
			<-decodeSlots
		}
	})
}

// Parallel uploads cannot get past the limit: each takes its place before
// waiting for a decode slot. With both slots held, 60 parallel uploads by
// one user get 40 limit refusals at once; the other 20 wait, and are
// refused by the content check once the slots are free.
func TestPDFR3RefusedUploadLimitHoldsInParallel(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	release := pdfR3TakeSlots()
	defer release()
	var results []<-chan error
	for range 60 {
		results = append(results, pdfR3StageAsync(t, a, context.Background(), []byte("%PDF-1.4 not a pdf")))
	}
	limited, checked := 0, 0
	timeout := time.After(30 * time.Second)
	for limited < 40 {
		select {
		case <-timeout:
			t.Fatalf("only %d limit refusals while the slots were held", limited)
		default:
		}
		for i := 0; i < len(results); i++ {
			select {
			case err := <-results[i]:
				if !strings.Contains(err.Error(), "refused in the last hour") {
					t.Fatalf("an upload was checked while the slots were held: %v", err)
				}
				limited++
				results = append(results[:i], results[i+1:]...)
				i--
			default:
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	release()
	for _, done := range results {
		select {
		case err := <-done:
			if !errors.Is(err, store.ErrValidation) || strings.Contains(err.Error(), "refused in the last hour") {
				t.Fatalf("waiting upload: %v", err)
			}
			checked++
		case <-time.After(30 * time.Second):
			t.Fatal("a waiting upload never finished")
		}
	}
	if limited != 40 || checked != refusedUploadLimit {
		t.Fatalf("%d limited, %d checked; want 40 and %d", limited, checked, refusedUploadLimit)
	}
}

// An upload cut short while it waits (the client gone) still counts as
// refused; one whose file passes the checks does not.
func TestPDFR3CancelledUploadCounts(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	release := pdfR3TakeSlots()
	ctx, cancel := context.WithCancel(context.Background())
	done := pdfR3StageAsync(t, a, ctx, []byte(validTestPDF))
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled upload: %v", err)
	}
	release()
	if got := len(a.refusedUploads.times[0]); got != 1 {
		t.Fatalf("cancelled upload counted %d times, want 1", got)
	}
	if err := <-pdfR3StageAsync(t, a, context.Background(), []byte(validTestPDF)); err != nil {
		t.Fatalf("valid upload refused: %v", err)
	}
	if got := len(a.refusedUploads.times[0]); got != 1 {
		t.Fatalf("after a valid upload %d refusals are counted, want 1", got)
	}
}

// A PDF declaring more than pdfMaxPages pages is refused with a sentence; one
// with exactly pdfMaxPages is accepted.
func TestPDFR3PageCap(t *testing.T) {
	page := pdfR3Flate(t, "BT /F1 12 Tf 72 720 Td (Line) Tj ET")
	pages := func(n int) []byte {
		streams := make([][]byte, n)
		for i := range streams {
			streams[i] = page
		}
		return pdfR3Pages(streams)
	}
	err, _, _ := pdfR3Check(t, context.Background(), pages(pdfMaxPages+1))
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "more than 500 pages") {
		t.Fatalf("%d pages: %v", pdfMaxPages+1, err)
	}
	if err, _, _ := pdfR3Check(t, context.Background(), pages(pdfMaxPages)); err != nil {
		t.Fatalf("%d pages refused: %v", pdfMaxPages, err)
	}
}

// The reviewer's shape: many real pages under a page tree that declares
// /Count 1, which the page cap alone lets through. More than pdfMaxObjects
// objects are refused with a sentence; the same lie over 3 pages is not an
// object problem and is left to validation as before.
func TestPDFR3ObjectCap(t *testing.T) {
	page := pdfR3Flate(t, "BT /F1 12 Tf 72 720 Td (Line) Tj ET")
	lying := func(n int) []byte {
		streams := make([][]byte, n)
		for i := range streams {
			streams[i] = page
		}
		return bytes.Replace(pdfR3Pages(streams), fmt.Appendf(nil, "/Count %d >>", n), []byte("/Count 1 >>"), 1)
	}
	err, took, alloc := pdfR3Check(t, context.Background(), lying(pdfMaxObjects/2+1)) // 2 objects per page
	t.Logf("%d pages declared as 1: %v, %d MiB allocated", pdfMaxObjects/2+1, took, alloc>>20)
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "more than 50000 objects") {
		t.Fatalf("too many objects: %v", err)
	}
	if err, _, _ := pdfR3Check(t, context.Background(), lying(3)); err != nil && strings.Contains(err.Error(), "objects") {
		t.Fatalf("3 pages refused by the object cap: %v", err)
	}
}

// Positive control for the limit: accepted uploads are never counted, so a
// user who uploads many valid files is not limited.
func TestPDFR3AcceptedUploadsNotCounted(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	data := []byte(validTestPDF)
	for i := range refusedUploadLimit + 5 {
		body, ct := attachmentMultipart(t, nil, "ok.pdf", data)
		r := httptest.NewRequest(http.MethodPost, "/requests", body)
		r.Header.Set("Content-Type", ct)
		_, path, err := a.stageUploadedAttachment(r)
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
		if err != nil {
			t.Fatalf("valid upload %d refused: %v", i+1, err)
		}
		removeStagedAttachment(a.log, r, path)
	}
}

// pdfR3Encrypt encrypts data with an owner password only, as banks send
// statements: it opens without a password, but its streams are encrypted.
func pdfR3Encrypt(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := api.Encrypt(context.Background(), bytes.NewReader(data), &out, model.NewAESConfiguration("", "owner-secret", 256)); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// The raw scan cannot decode encrypted streams, so the bounds on what pdfcpu
// read (after decrypting) refuse an encrypted bomb. An ordinary encrypted
// multi-page PDF is still accepted.
func TestPDFR3EncryptedPDFs(t *testing.T) {
	stream := pdfR3Zeros(t, 40)
	bomb := pdfR3Encrypt(t, pdfR3Pages([][]byte{stream}))
	if bytes.Contains(bomb, stream) {
		t.Fatal("bomb stream not encrypted")
	}
	err, _, _ := pdfR3Check(t, context.Background(), bomb)
	pdfR3RequireTooMuchData(t, err)
	var pages [][]byte
	for i := range 2 {
		pages = append(pages, pdfR3Flate(t, fmt.Sprintf("BT /F1 12 Tf 72 720 Td (Statement page %d) Tj ET", i+1)))
	}
	if err, _, _ := pdfR3Check(t, context.Background(), pdfR3Encrypt(t, pdfR3Pages(pages))); err != nil {
		t.Fatalf("ordinary encrypted PDF refused: %v", err)
	}
}
