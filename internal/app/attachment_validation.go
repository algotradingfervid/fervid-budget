package app

// Checks and storage helpers for uploaded attachments (PDF, JPG, PNG): the
// configured size limit, content checks that do not trust the browser, image
// re-encoding, and cleanup of a staged file after a failed request.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/fault"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"fervidbudget/internal/store"
)

// Keep pdfcpu from creating a config directory (and user font folder) under
// the server account's home on first use; the built-in defaults are enough.
func init() { api.DisableConfigDir() }

// maxAttachmentMB is the largest attachment size limit an admin may set.
const maxAttachmentMB int64 = 20

// normalizedAttachmentLimit turns the attachment_max_mb setting into the
// limit in MiB used by both the form and the upload. A missing or out-of-range
// value (possible only in old data; Configuration refuses new ones) means the
// default of 10.
func normalizedAttachmentLimit(raw string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 1 || n > maxAttachmentMB {
		return 10
	}
	return n
}

// attachmentLimitMB reads the attachment size limit in MiB from settings.
func (a *App) attachmentLimitMB(r *http.Request) (int64, error) {
	raw, err := a.st.AppSetting(r.Context(), "attachment_max_mb")
	if err != nil {
		return 0, fmt.Errorf("read attachment size limit: %w", err)
	}
	return normalizedAttachmentLimit(raw), nil
}

// validatedAttachmentType checks an upload before it is stored and returns its
// MIME type. The browser's file filter and Content-Type are only hints, so the
// extension must be .pdf, .jpg, .jpeg or .png, the file's first bytes must
// match that type, an image must decode (at most 16 megapixels) and a PDF
// must pass pdfcpu validation within the bounds of checkPDF. Any failure is a
// validation error asking for a matching file. The file is rewound before
// returning.
func validatedAttachmentType(ctx context.Context, file io.ReadSeeker, filename string) (string, error) {
	expected := map[string]string{".pdf": "application/pdf", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png"}[strings.ToLower(filepath.Ext(filename))]
	invalid := func() (string, error) {
		return "", fmt.Errorf("%w: attach a PDF, JPG or PNG file whose contents match its extension. Choose the attachment again after correcting it", store.ErrValidation)
	}
	if expected == "" {
		return invalid()
	}
	var prefix [512]byte
	n, err := file.Read(prefix[:])
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read attachment content: %w", err)
	}
	actual := http.DetectContentType(prefix[:n])
	if actual != expected {
		return invalid()
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind attachment: %w", err)
	}
	if strings.HasPrefix(actual, "image/") {
		cfg, _, err := image.DecodeConfig(file)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16_000_000 {
			return invalid()
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", fmt.Errorf("rewind attachment: %w", err)
		}
		if _, _, err = image.Decode(file); err != nil {
			return invalid()
		}
	} else {
		data, err := io.ReadAll(io.LimitReader(file, (20<<20)+1))
		if err != nil || len(data) > 20<<20 || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
			return invalid()
		}
		if err = checkPDF(ctx, data); err != nil {
			if errors.Is(err, errPDFTooComplex) {
				return "", fmt.Errorf("%w: this PDF holds too much data to check (more than %d MiB in one part, %d MiB in all, or %d seconds of checking). Save or print it as a new PDF and attach that instead", store.ErrValidation, pdfMaxStreamBytes>>20, pdfMaxTotalBytes>>20, int(pdfCheckTime.Seconds()))
			}
			if errors.Is(err, errPDFTooManyPages) {
				return "", fmt.Errorf("%w: this PDF has more than %d pages, which is more than an attachment can have. Attach only the pages that are needed", store.ErrValidation, pdfMaxPages)
			}
			if errors.Is(err, errPDFTooManyObjects) {
				return "", fmt.Errorf("%w: this PDF is made of more than %d objects, far more than an invoice or statement has. Save or print only the pages that are needed as a new PDF and attach that instead", store.ErrValidation, pdfMaxObjects)
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", ctxErr
			}
			return invalid()
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind attachment: %w", err)
	}
	return actual, nil
}

// Bounds on checking one PDF (R3-11). A small file can hold streams that
// decode to gigabytes, and pdfcpu decodes every page's content while it
// validates, so without them one upload could use gigabytes of memory and
// minutes of work. Real invoices and statements are far inside all four.
const (
	pdfMaxStreamBytes int64 = 32 << 20  // decoded bytes in any one stream
	pdfMaxTotalBytes  int64 = 128 << 20 // decoded bytes in the whole file
	pdfCheckTime            = 10 * time.Second
	pdfMaxPages             = 500
	// pdfMaxObjects bounds the cross-reference table, so a file whose page
	// tree declares a false /Count cannot have pdfcpu validate 100,000
	// pages. Real invoices have a few hundred objects.
	pdfMaxObjects = 50_000
)

// errPDFTooComplex means a PDF passed the decode or time bounds above,
// errPDFTooManyPages that it declares more than pdfMaxPages pages, and
// errPDFTooManyObjects that it has more than pdfMaxObjects objects.
var (
	errPDFTooComplex     = errors.New("pdf passes the decode or time bounds")
	errPDFTooManyPages   = errors.New("pdf has too many pages")
	errPDFTooManyObjects = errors.New("pdf has too many objects")
)

// checkPDF validates a PDF with pdfcpu inside the bounds above. pdfcpu
// applies the per-stream limit (Limits.MaxDecodeBytes) to every decode it
// makes and stops when ctx ends, but its own running totals are at least
// 1 GiB. So after pdfcpu reads the file, and before it validates, every
// stream is decoded here under the 128 MiB total (decodePDFStreams);
// validation then reuses that decoded data instead of decoding again.
//
// It returns errPDFTooComplex, errPDFTooManyPages or errPDFTooManyObjects when a bound is passed,
// ctx's error when ctx is cancelled, and any other error for a file that is
// not a valid PDF.
func checkPDF(ctx context.Context, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, pdfCheckTime)
	defer cancel()
	// Start from pdfcpu's defaults: a bare Configuration has zero resource
	// limits and no PDF 1.5+ reader, so it refuses every real document.
	// Relaxed, not strict: strict refuses harmless deviations common in
	// bank and government PDFs (date formats, optional font entries).
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	conf.Offline = true
	conf.Limits.MaxDecodeBytes = pdfMaxStreamBytes
	// The object-number list at the head of each object stream is decoded
	// while reading, outside the total; 1 MiB holds tens of thousands of
	// entries, where real writers put a few hundred.
	conf.Limits.MaxObjectStreamFirst = 1 << 20
	err := func() (err error) {
		defer fault.Catch(&err) // pdfcpu reports some failures by panicking
		pctx, err := api.ReadContext(ctx, bytes.NewReader(data), conf)
		if err != nil {
			return err
		}
		if len(pctx.Table) > pdfMaxObjects {
			return errPDFTooManyObjects
		}
		if err := pctx.EnsurePageCount(); err != nil {
			return err
		}
		if pctx.PageCount > pdfMaxPages {
			return errPDFTooManyPages
		}
		if err := decodePDFStreams(ctx, pctx); err != nil {
			return err
		}
		return api.ValidateContext(ctx, pctx)
	}()
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return errPDFTooComplex
		}
		return ctxErr
	}
	if errors.Is(err, filter.ErrDecodeLimitExceeded) {
		return errPDFTooComplex
	}
	return err
}

// decodePDFStreams decodes every stream pdfcpu read, unless it is already
// decoded or is an image (pdfcpu never decodes an image to validate it),
// each under pdfMaxStreamBytes and all together under pdfMaxTotalBytes. It
// keeps each decoded stream in pctx so validation does not decode it again.
// An object stream is decoded on a copy, only to count it: pdfcpu decodes it
// once more, under the same per-stream limit, when it reads the objects
// inside. Already decoded streams (cross-reference streams, which pdfcpu
// decodes while reading) are counted too. Any decode error other than the
// limit is left for validation, which refuses or tolerates the stream as it
// always has.
func decodePDFStreams(ctx context.Context, pctx *model.Context) error {
	left := pdfMaxTotalBytes
	decode := func(sd *types.StreamDict) error {
		if sd.Content == nil && !sd.Image() {
			// Never 0: pdfcpu reads a limit of 0 as its 512 MiB default.
			err := sd.DecodeWithLimit(max(min(pdfMaxStreamBytes, left), 1))
			if errors.Is(err, filter.ErrDecodeLimitExceeded) {
				return errPDFTooComplex
			}
		}
		left -= int64(len(sd.Content))
		if left < 0 {
			return errPDFTooComplex
		}
		return nil
	}
	for _, entry := range pctx.Table {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry == nil || entry.Free {
			continue
		}
		switch o := entry.Object.(type) {
		case types.StreamDict:
			if err := decode(&o); err != nil {
				return err
			}
			entry.Object = o
		case types.ObjectStreamDict:
			sd := o.StreamDict
			sd.Content = nil
			if err := decode(&sd); err != nil {
				return err
			}
		case types.XRefStreamDict:
			if err := decode(&o.StreamDict); err != nil {
				return err
			}
		}
	}
	return nil
}

// jpegQualities are the qualities a JPEG is re-encoded at, best first.
var jpegQualities = []int{90, 75, 60, 45, 30, 15, 1}

// storedContent is what is stored for an upload, and its size. A PDF is
// stored as uploaded. An image is decoded and re-encoded, so metadata and any
// data hidden after the image never reach storage (R2-11):
//   - a JPEG at the first of jpegQualities whose file is no larger than the
//     upload; when none is, the smallest result is kept;
//   - a PNG, which is lossless, as best effort: the default encoding, or best
//     compression when the default is larger than the upload, whichever is
//     smaller.
//
// Nothing here refuses a file. The caller refuses it only when the size that
// would be stored is over the limit.
func storedContent(in io.ReadSeeker, mimeType string) (io.Reader, int64, error) {
	original, err := in.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, 0, err
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	if !strings.HasPrefix(mimeType, "image/") {
		return in, original, nil
	}
	img, _, err := image.Decode(in)
	if err != nil {
		return nil, 0, err
	}
	var encoders []func(io.Writer) error
	if mimeType == "image/png" {
		encoders = []func(io.Writer) error{
			func(w io.Writer) error { return png.Encode(w, img) },
			func(w io.Writer) error {
				return (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(w, img)
			},
		}
	} else {
		for _, quality := range jpegQualities {
			encoders = append(encoders, func(w io.Writer) error { return jpeg.Encode(w, img, &jpeg.Options{Quality: quality}) })
		}
	}
	// Try each encoding in order, stop at the first no larger than the
	// upload, and keep the smallest seen.
	var smallest []byte
	for _, encode := range encoders {
		var b bytes.Buffer
		if err := encode(&b); err != nil {
			return nil, 0, err
		}
		if smallest == nil || b.Len() < len(smallest) {
			smallest = b.Bytes()
		}
		if int64(b.Len()) <= original {
			break
		}
	}
	return bytes.NewReader(smallest), int64(len(smallest)), nil
}

// removeStagedAttachment deletes a file saved for a request that then
// failed. An empty path or an already missing file is fine; any other error
// is logged.
func removeStagedAttachment(logger *slog.Logger, r *http.Request, path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.ErrorContext(r.Context(), "attachment cleanup failed",
			"request_id", requestID(r),
			"path", path,
			"error", err,
		)
	}
}
