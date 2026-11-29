package app

// Checks and storage helpers for uploaded attachments (PDF, JPG, PNG): the
// configured size limit, content checks that do not trust the browser, image
// re-encoding, and cleanup of a staged file after a failed request.

import (
	"bytes"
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

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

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
// must pass pdfcpu validation. Any failure is a validation error asking for a
// matching file. The file is rewound before returning.
func validatedAttachmentType(file io.ReadSeeker, filename string) (string, error) {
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
		// Start from pdfcpu's defaults: a bare Configuration has zero resource
		// limits and no PDF 1.5+ reader, so it refuses every real document.
		// Relaxed, not strict: strict refuses harmless deviations common in
		// bank and government PDFs (date formats, optional font entries).
		conf := model.NewDefaultConfiguration()
		conf.ValidationMode = model.ValidationRelaxed
		conf.Offline = true
		if err = api.Validate(bytes.NewReader(data), conf); err != nil {
			return invalid()
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind attachment: %w", err)
	}
	return actual, nil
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
