package app

// Checks and storage helpers for uploaded attachments (PDF, JPG, PNG): the
// configured size limit, content checks that do not trust the browser, image
// re-encoding, and cleanup of a staged file after a failed request.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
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
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/fault"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"golang.org/x/image/draw"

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

// Image bounds (R4-5). Phone cameras take photos of up to 50 megapixels;
// each is stored with its long side at most maxStoredImageSide pixels, which
// keeps a receipt readable at a fraction of the size. Within the pixel cap,
// an image is decoded only when estimatedDecodeBytes says decoding, scaling
// and turning it fit in maxDecodeBytes: a progressive or CMYK JPEG, or a
// 16-bit or interlaced PNG, needs several times the memory of a phone photo
// of the same size.
const (
	maxImagePixels     = 50_000_000
	maxDecodeBytes     = 300 << 20
	maxStoredImageSide = 4096
)

// pdfHeaderWindow is how far into a file %PDF- may start (V-adm-08). PDF
// readers accept bytes before it there: a printer's PJL header, a UTF-8 BOM,
// a blank line.
const pdfHeaderWindow = 1 << 10

// costlyRefusal marks a refusal of a file that ran into one of checkPDF's
// bounds (too much data or time, too many pages or objects). Only such
// refusals count towards refusedUploadLimit (V-adm-10).
type costlyRefusal struct{ error }

func (e costlyRefusal) Unwrap() error { return e.error }

// validatedAttachmentType checks an upload before it is stored and returns its
// MIME type and, for an image, the decoded image, so it is decoded only once.
// The browser's file filter and Content-Type are only hints, so the
// extension must be .pdf, .jpg, .jpeg or .png and the file must not be
// empty. An image's first bytes must match its type and it must decode (at
// most maxImagePixels, and within maxDecodeBytes by its header). A PDF must
// have %PDF- in its first pdfHeaderWindow bytes, and from there pass pdfcpu
// validation within the bounds of checkPDF; bytes after %%EOF are left to
// pdfcpu, which finds the last startxref by itself (V-adm-07). An image over
// either bound, a PDF over a checkPDF bound, a PDF that needs a password and
// an empty file are each refused with their own sentence; any other failure
// is a validation error asking for a matching file. A refusal for a checkPDF
// bound is marked costly. The file is rewound before returning.
func validatedAttachmentType(ctx context.Context, file io.ReadSeeker, filename string) (string, image.Image, error) {
	expected := map[string]string{".pdf": "application/pdf", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png"}[strings.ToLower(filepath.Ext(filename))]
	invalid := func() (string, image.Image, error) {
		return "", nil, fmt.Errorf("%w: attach a PDF, JPG or PNG file whose contents match its extension. Choose the attachment again after correcting it", store.ErrValidation)
	}
	if expected == "" {
		return invalid()
	}
	var prefix [512]byte
	n, err := io.ReadFull(file, prefix[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", nil, fmt.Errorf("read attachment content: %w", err)
	}
	if n == 0 {
		return "", nil, fmt.Errorf("%w: the file is empty. Choose the file again", store.ErrValidation)
	}
	var img image.Image
	if expected != "application/pdf" {
		if http.DetectContentType(prefix[:n]) != expected {
			return invalid()
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", nil, fmt.Errorf("rewind attachment: %w", err)
		}
		cfg, _, err := image.DecodeConfig(file)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return invalid()
		}
		pixels := int64(cfg.Width) * int64(cfg.Height)
		if pixels > maxImagePixels {
			return "", nil, fmt.Errorf("%w: this image is %d × %d pixels, which is larger than %d megapixels. Take the photo at a lower resolution, or attach a screenshot or PDF of it instead", store.ErrValidation, cfg.Width, cfg.Height, maxImagePixels/1_000_000)
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", nil, fmt.Errorf("rewind attachment: %w", err)
		}
		header, err := readImageHeader(file, expected)
		if errors.Is(err, errImageHeader) {
			return invalid()
		}
		if err != nil {
			return "", nil, fmt.Errorf("read image header: %w", err)
		}
		if need := estimatedDecodeBytes(header); need > maxDecodeBytes {
			return "", nil, fmt.Errorf("%w: this image (%s of %d × %d pixels) needs about %d MiB of memory to process, more than the %d MiB an attachment may use. Save it as an ordinary JPEG or PNG, at a lower resolution if need be, or attach a PDF", store.ErrValidation, header.kind(), cfg.Width, cfg.Height, need>>20, maxDecodeBytes>>20)
		}
		if img, _, err = image.Decode(file); err != nil {
			return invalid()
		}
	} else {
		start, err := pdfStart(file)
		if err != nil {
			return "", nil, err
		}
		if start < 0 {
			return invalid()
		}
		data, err := io.ReadAll(io.LimitReader(file, (20<<20)+1))
		if err != nil || len(data) > 20<<20 {
			return invalid()
		}
		if err = checkPDF(ctx, data); err != nil {
			if errors.Is(err, errPDFTooComplex) {
				return "", nil, costlyRefusal{fmt.Errorf("%w: this PDF holds too much data to check (more than %d MiB in one part, %d MiB in all, or %d seconds of checking). Save or print it as a new PDF and attach that instead", store.ErrValidation, pdfMaxStreamBytes>>20, pdfMaxTotalBytes>>20, int(pdfCheckTime.Seconds()))}
			}
			if errors.Is(err, errPDFTooManyPages) {
				return "", nil, costlyRefusal{fmt.Errorf("%w: this PDF has more than %d pages, which is more than an attachment can have. Attach only the pages that are needed", store.ErrValidation, pdfMaxPages)}
			}
			if errors.Is(err, errPDFTooManyObjects) {
				return "", nil, costlyRefusal{fmt.Errorf("%w: this PDF is made of more than %d objects, far more than an invoice or statement has. Save or print only the pages that are needed as a new PDF and attach that instead", store.ErrValidation, pdfMaxObjects)}
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", nil, ctxErr
			}
			// pdfcpu's own named error for a file it cannot open without
			// the user (open) password (V-adm-09).
			if errors.Is(err, pdfcpu.ErrWrongPassword) {
				return "", nil, fmt.Errorf("%w: this PDF needs a password to open. Save or print it without the password (for example Print → Save as PDF) and attach that copy", store.ErrValidation)
			}
			return invalid()
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", nil, fmt.Errorf("rewind attachment: %w", err)
	}
	return expected, img, nil
}

// pdfStart is the offset of %PDF- in the first pdfHeaderWindow bytes of
// file, or -1 when it is not there. It leaves file at that offset (at the
// start when there is none). What is checked and stored begins there, so
// nothing put in front of a PDF is ever stored or served: a stored PDF always
// starts with %PDF-, whatever a content sniffer makes of it.
func pdfStart(file io.ReadSeeker) (int64, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, fmt.Errorf("rewind attachment: %w", err)
	}
	head := make([]byte, pdfHeaderWindow)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, fmt.Errorf("read attachment content: %w", err)
	}
	start := int64(bytes.Index(head[:n], []byte("%PDF-")))
	if _, err := file.Seek(max(start, 0), io.SeekStart); err != nil {
		return 0, fmt.Errorf("rewind attachment: %w", err)
	}
	return start, nil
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
// stored as uploaded, from its %PDF- on. An image is re-encoded, so metadata
// and any data hidden after the image never reach storage (R2-11). Before it is
// re-encoded, a JPEG is turned upright by its EXIF Orientation tag, which
// re-encoding would drop, and an image is scaled so its long side is at most
// maxStoredImageSide (R4-5). It is stored:
//   - a JPEG at the first of jpegQualities whose file is no larger than the
//     upload; when none is, the smallest result is kept;
//   - a PNG, which is lossless, as best effort: the default encoding, or best
//     compression when the default is larger than the upload, whichever is
//     smaller.
//
// img is the image validatedAttachmentType decoded (nil for a PDF), so the
// upload is not decoded a second time.
//
// Nothing here refuses a file. The caller refuses it only when the size that
// would be stored is over the limit.
func storedContent(in io.ReadSeeker, mimeType string, img image.Image) (io.Reader, int64, error) {
	original, err := in.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, 0, err
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	if !strings.HasPrefix(mimeType, "image/") {
		// A PDF is stored from its %PDF- (V-adm-08), as it was checked.
		start, err := pdfStart(in)
		if err != nil {
			return nil, 0, err
		}
		if start < 0 {
			return nil, 0, errors.New("stored PDF has no %PDF- header")
		}
		return in, original - start, nil
	}
	orientation := 1
	if mimeType == "image/jpeg" {
		orientation = jpegOrientation(in)
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return nil, 0, err
		}
	}
	// The encoders below capture out, not img, so the full-size decoded
	// image can be collected while it is scaled.
	out := orientedImage(fittedImage(img), orientation)
	var encoders []func(io.Writer) error
	if mimeType == "image/png" {
		encoders = []func(io.Writer) error{
			func(w io.Writer) error { return png.Encode(w, out) },
			func(w io.Writer) error {
				return (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(w, out)
			},
		}
	} else {
		for _, quality := range jpegQualities {
			encoders = append(encoders, func(w io.Writer) error { return jpeg.Encode(w, out, &jpeg.Options{Quality: quality}) })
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

// fittedImage is img scaled so its long side is at most maxStoredImageSide,
// as 8-bit RGBA, or img itself when it already fits. It takes the steps
// scaleSteps gives. Each step is bilinear, which at an exact half is a 2×2
// average; a kernel filter such as CatmullRom keeps a float buffer of the
// target width times the source height (about 900 MiB for a 50-megapixel
// photo).
func fittedImage(img image.Image) image.Image {
	for _, size := range scaleSteps(img.Bounds().Dx(), img.Bounds().Dy()) {
		dst := image.NewRGBA(image.Rectangle{Max: size})
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = dst
	}
	return img
}

// scaleSteps is the size of each RGBA image fittedImage makes for a w×h
// image: halves until the image is within twice the target, then the target,
// whose long side is maxStoredImageSide. It is empty when the image fits.
func scaleSteps(w, h int) []image.Point {
	long := max(w, h)
	if long <= maxStoredImageSide {
		return nil
	}
	fit := func(side int) int { return max(1, (side*maxStoredImageSide+long/2)/long) }
	var steps []image.Point
	for sw, sh := w, h; max(sw, sh) > 2*maxStoredImageSide; {
		sw, sh = (sw+1)/2, (sh+1)/2
		steps = append(steps, image.Pt(sw, sh))
	}
	return append(steps, image.Pt(fit(w), fit(h)))
}

// orientedImage is img turned the way a viewer shows a photo with the given
// EXIF Orientation (1 to 8). Orientation 1, or any value outside 1 to 8, is
// img itself.
func orientedImage(img image.Image, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return img
	}
	b := img.Bounds()
	src, ok := img.(*image.RGBA)
	if !ok {
		src = image.NewRGBA(b)
		draw.Draw(src, b, img, b.Min, draw.Src)
	}
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		row := src.Pix[src.PixOffset(b.Min.X, b.Min.Y+y):]
		for x := range w {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(dst.Pix[dst.PixOffset(dx, dy):dst.PixOffset(dx, dy)+4], row[4*x:4*x+4])
		}
	}
	return dst
}

// jpegOrientation is the EXIF Orientation tag of a JPEG, or 1 (as taken)
// when it has none or its header cannot be read.
func jpegOrientation(r io.Reader) int {
	header, err := readJPEGHeader(r)
	if err != nil {
		return 1
	}
	return header.orientation
}

// exifOrientation reads the Orientation tag (0x0112) from the first image
// directory of an EXIF TIFF block, or returns 1 when there is none.
func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	if order.Uint16(tiff[2:]) != 42 {
		return 1
	}
	off := uint64(order.Uint32(tiff[4:]))
	if off+2 > uint64(len(tiff)) {
		return 1
	}
	count := uint64(order.Uint16(tiff[off:]))
	for i := range count {
		e := off + 2 + 12*i
		if e+12 > uint64(len(tiff)) {
			return 1
		}
		if order.Uint16(tiff[e:]) != 0x0112 {
			continue
		}
		if v := order.Uint16(tiff[e+8:]); order.Uint16(tiff[e+2:]) == 3 && v >= 1 && v <= 8 {
			return int(v)
		}
		return 1
	}
	return 1
}

// imageHeader is what estimatedDecodeBytes needs from an image, read from
// its header before it is decoded.
type imageHeader struct {
	width, height int
	fileSize      int64
	jpeg          bool
	// JPEG: each component's sampling factors, in frame order; whether it is
	// progressive; whether a three-component image is RGB (which image/jpeg
	// converts to RGBA); and its EXIF orientation.
	components  []jpegComponent
	progressive bool
	rgb         bool
	orientation int
	// PNG: bytes a pixel once decoded (image/png promotes grey or RGB with a
	// tRNS chunk to NRGBA), bit depth and interlacing.
	pixelBytes int
	depth      int
	interlaced bool
}

// jpegComponent is one component's horizontal and vertical sampling factors.
type jpegComponent struct{ h, v int }

// errImageHeader means an image's header could not be read.
var errImageHeader = errors.New("image header cannot be read")

// readImageHeader reads the header of a JPEG or PNG (by mimeType) from the
// start of file, and rewinds it.
func readImageHeader(file io.ReadSeeker, mimeType string) (imageHeader, error) {
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return imageHeader{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return imageHeader{}, err
	}
	var header imageHeader
	if mimeType == "image/jpeg" {
		header, err = readJPEGHeader(file)
	} else {
		header, err = readPNGHeader(file)
	}
	header.fileSize = size
	if _, serr := file.Seek(0, io.SeekStart); err == nil {
		err = serr
	}
	return header, err
}

// readJPEGHeader walks a JPEG's segments up to its first scan and reads its
// frame (SOF0, SOF1 or SOF2: the kinds image/jpeg decodes), its JFIF and
// Adobe markers and its first EXIF orientation.
func readJPEGHeader(r io.Reader) (imageHeader, error) {
	header := imageHeader{jpeg: true, orientation: 1}
	br := bufio.NewReader(r)
	var b [2]byte
	if _, err := io.ReadFull(br, b[:]); err != nil || b != [2]byte{0xFF, 0xD8} {
		return header, errImageHeader
	}
	var ids []byte
	jfif, adobe, transform, exif := false, false, byte(0), false
	for {
		if _, err := io.ReadFull(br, b[:]); err != nil || b[0] != 0xFF {
			return header, errImageHeader
		}
		marker := b[1]
		for marker == 0xFF { // fill bytes
			m, err := br.ReadByte()
			if err != nil {
				return header, errImageHeader
			}
			marker = m
		}
		if marker == 0x01 || 0xD0 <= marker && marker <= 0xD7 { // no length
			continue
		}
		if marker == 0xD9 { // end of image before any scan
			return header, errImageHeader
		}
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return header, errImageHeader
		}
		n := int(binary.BigEndian.Uint16(b[:])) - 2
		if n < 0 {
			return header, errImageHeader
		}
		if marker == 0xDA { // start of scan
			break
		}
		switch marker {
		case 0xC0, 0xC1, 0xC2, 0xE0, 0xE1, 0xEE:
		default:
			if _, err := br.Discard(n); err != nil {
				return header, errImageHeader
			}
			continue
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(br, seg); err != nil {
			return header, errImageHeader
		}
		switch marker {
		case 0xC0, 0xC1, 0xC2:
			if header.components != nil || len(seg) < 6 {
				return header, errImageHeader
			}
			nc := int(seg[5])
			if nc != 1 && nc != 3 && nc != 4 || len(seg) < 6+3*nc {
				return header, errImageHeader
			}
			header.height = int(binary.BigEndian.Uint16(seg[1:]))
			header.width = int(binary.BigEndian.Uint16(seg[3:]))
			header.progressive = marker == 0xC2
			for i := range nc {
				id, h, v := seg[6+3*i], int(seg[7+3*i]>>4), int(seg[7+3*i]&0x0F)
				if h < 1 || h > 4 || v < 1 || v > 4 {
					return header, errImageHeader
				}
				if nc == 1 { // image/jpeg treats a lone component as 1×1
					h, v = 1, 1
				}
				ids = append(ids, id)
				header.components = append(header.components, jpegComponent{h, v})
			}
		case 0xE0:
			jfif = jfif || bytes.HasPrefix(seg, []byte("JFIF\x00"))
		case 0xE1:
			if tiff, ok := bytes.CutPrefix(seg, []byte("Exif\x00\x00")); ok && !exif {
				exif = true
				header.orientation = exifOrientation(tiff)
			}
		case 0xEE:
			if len(seg) >= 12 && bytes.HasPrefix(seg, []byte("Adobe")) {
				adobe, transform = true, seg[11]
			}
		}
	}
	if header.components == nil {
		return header, errImageHeader
	}
	// As image/jpeg's isRGB decides.
	header.rgb = len(ids) == 3 && !jfif && (adobe && transform == 0 || string(ids) == "RGB")
	return header, nil
}

// readPNGHeader walks a PNG's chunks up to its first IDAT and reads its IHDR
// and whether it has a tRNS chunk. A chunk may come before IHDR; a file with
// no IHDR before IDAT, or that ends first, cannot be read. It reads through
// a buffer, so a file of many small chunks is not a read call per chunk.
func readPNGHeader(r io.Reader) (imageHeader, error) {
	header := imageHeader{orientation: 1}
	br := bufio.NewReaderSize(r, 64<<10)
	var b [8]byte
	if _, err := io.ReadFull(br, b[:]); err != nil || string(b[:]) != "\x89PNG\r\n\x1a\n" {
		return header, errImageHeader
	}
	var ihdr []byte
	trns := false
	for {
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return header, errImageHeader
		}
		n := binary.BigEndian.Uint32(b[:4])
		if n > 0x7fffffff {
			return header, errImageHeader
		}
		kind := string(b[4:])
		if kind == "IDAT" {
			break
		}
		if kind == "IHDR" {
			if ihdr != nil || n != 13 {
				return header, errImageHeader
			}
			ihdr = make([]byte, 13)
			if _, err := io.ReadFull(br, ihdr); err != nil {
				return header, errImageHeader
			}
			n = 0
		}
		trns = trns || kind == "tRNS"
		if _, err := br.Discard(int(n) + 4); err != nil { // data and CRC
			return header, errImageHeader
		}
	}
	if ihdr == nil || ihdr[12] > 1 {
		return header, errImageHeader
	}
	header.width = int(binary.BigEndian.Uint32(ihdr[0:]))
	header.height = int(binary.BigEndian.Uint32(ihdr[4:]))
	header.depth, header.interlaced = int(ihdr[8]), ihdr[12] == 1
	// The image type image/png decodes into, by colour type.
	switch ihdr[9] {
	case 0: // grey: Gray or Gray16, or NRGBA or NRGBA64 with tRNS
		header.pixelBytes = 1
		if trns {
			header.pixelBytes = 4
		}
	case 3: // palette: Paletted
		header.pixelBytes = 1
	case 2, 4, 6: // RGB, grey with alpha, RGBA: RGBA or NRGBA
		header.pixelBytes = 4
	default:
		return header, errImageHeader
	}
	if header.depth == 16 { // the 64-bit (or Gray16) types
		header.pixelBytes *= 2
	}
	return header, nil
}

// estimatedDecodeBytes is the most memory, in bytes, that decoding, scaling
// (fittedImage) and turning (orientedImage) an image with this header can
// take, from how image/jpeg and image/png allocate:
//   - JPEG: each component's plane, padded to whole MCUs (image/jpeg makes
//     the chroma planes full size for unusual subsampling, and a fourth
//     plane for K); for a progressive JPEG, every coefficient as an int32,
//     4 bytes a sample, held to the end; for CMYK, YCCK or RGB, the
//     4-byte-a-pixel image it converts into;
//   - PNG: the decoded image at its pixel size, twice over when interlaced
//     (each pass is decoded into an image of its own and then merged);
//   - each RGBA image of scaleSteps; for a JPEG with an EXIF orientation,
//     the turned copy, and the RGBA copy made first when it was not scaled;
//   - 4 times the file for the re-encoded output's buffers, and 8 MiB for
//     the decoders' and encoders' own buffers.
//
// Everything is counted as if held at once, so the estimate does not depend
// on when the collector runs.
func estimatedDecodeBytes(header imageHeader) int64 {
	w, h := int64(header.width), int64(header.height)
	var need int64
	if header.jpeg {
		comps := header.components
		maxH, maxV := 1, 1
		for _, c := range comps {
			maxH, maxV = max(maxH, c.h), max(maxV, c.v)
		}
		top := jpegComponent{maxH, maxV}
		mcus := ((w + 8*int64(maxH) - 1) / (8 * int64(maxH))) * ((h + 8*int64(maxV) - 1) / (8 * int64(maxV)))
		samples := func(c jpegComponent) int64 { return mcus * int64(c.h*c.v) * 64 }
		// image/jpeg's flex mode makes a 4:4:4 YCbCr at the top factors, so
		// all three planes full size, when Cb and Cr differ, Y is not at the
		// top factors, or the ratio is not one image.YCbCr has.
		flex := false
		if len(comps) >= 3 {
			c := comps[1]
			ratio := [2]int{maxH / c.h, maxV / c.v}
			standard := maxH%c.h == 0 && maxV%c.v == 0 &&
				(ratio == [2]int{1, 1} || ratio == [2]int{1, 2} || ratio == [2]int{2, 1} || ratio == [2]int{2, 2} || ratio == [2]int{4, 1} || ratio == [2]int{4, 2})
			flex = comps[1] != comps[2] || comps[0] != top || !standard
		}
		for i, c := range comps {
			if flex && i < 3 {
				need += samples(top)
			} else {
				need += samples(c)
			}
			if header.progressive {
				need += 4 * samples(c)
			}
		}
		if len(comps) == 4 || header.rgb {
			need += 4 * w * h
		}
	} else {
		need = int64(header.pixelBytes) * w * h
		if header.interlaced {
			need *= 2
		}
	}
	scaled := false
	out := w * h
	for _, size := range scaleSteps(header.width, header.height) {
		out = int64(size.X) * int64(size.Y)
		need += 4 * out
		scaled = true
	}
	if header.orientation >= 2 && header.orientation <= 8 {
		need += 4 * out
		if !scaled {
			need += 4 * out
		}
	}
	return need + 4*header.fileSize + 8<<20
}

// kind names the image's format for a refusal, such as "a progressive CMYK
// JPEG" or "an interlaced 16-bit PNG".
func (h imageHeader) kind() string {
	var words []string
	if h.jpeg {
		if h.progressive {
			words = append(words, "progressive")
		}
		if len(h.components) == 4 {
			words = append(words, "CMYK")
		}
		words = append(words, "JPEG")
	} else {
		if h.interlaced {
			words = append(words, "interlaced")
		}
		words = append(words, strconv.Itoa(h.depth)+"-bit", "PNG")
	}
	article := "a"
	if words[0] == "interlaced" || words[0] == "8-bit" {
		article = "an"
	}
	return article + " " + strings.Join(words, " ")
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
