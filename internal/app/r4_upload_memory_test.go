package app

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r4UploadPNG describes a PNG for r4UploadFlatPNG.
type r4UploadPNG struct {
	w, h, colorType, depth int
	interlaced, trns       bool
	// chunkFirst puts a text chunk before IHDR; truncated ends the file in a
	// chunk between IHDR and IDAT.
	chunkFirst, truncated bool
}

// r4UploadFlatPNG is a PNG of the given kind whose samples are all zero: a
// small file whatever its size. It is written row by row, so building it
// never holds the decoded image.
func r4UploadFlatPNG(t *testing.T, p r4UploadPNG) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(data)))
		b.Write(n[:])
		crc := crc32.NewIEEE()
		crc.Write([]byte(kind))
		crc.Write(data)
		b.WriteString(kind)
		b.Write(data)
		binary.BigEndian.PutUint32(n[:], crc.Sum32())
		b.Write(n[:])
	}
	if p.chunkFirst {
		chunk("tEXt", []byte("Comment\x00written before IHDR"))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(p.w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(p.h))
	ihdr[8], ihdr[9] = byte(p.depth), byte(p.colorType)
	// Each pass is {x offset, y offset, x step, y step}; without interlacing
	// there is one pass over every pixel.
	passes := [][4]int{{0, 0, 1, 1}}
	if p.interlaced {
		ihdr[12] = 1
		passes = [][4]int{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}
	}
	chunk("IHDR", ihdr)
	if p.truncated {
		b.Write([]byte{0, 0, 0x10, 0, 't', 'E', 'X', 't'}) // 4 KiB promised, none sent
		return b.Bytes()
	}
	if p.colorType == 3 {
		chunk("PLTE", []byte{0, 0, 0})
	}
	if p.trns {
		chunk("tRNS", make([]byte, map[int]int{0: 2, 2: 6}[p.colorType]))
	}
	channels := map[int]int{0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[p.colorType]
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	for _, pass := range passes {
		pw, ph := (p.w-pass[0]+pass[2]-1)/pass[2], (p.h-pass[1]+pass[3]-1)/pass[3]
		if pw <= 0 || ph <= 0 {
			continue
		}
		row := make([]byte, 1+(channels*p.depth*pw+7)/8)
		for range ph {
			if _, err := zw.Write(row); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return b.Bytes()
}

// r4UploadFlatJPEG is a w×h JPEG of one flat colour, built by hand, since
// image/jpeg writes only baseline YCbCr 4:2:0 or grey. sampling holds each
// component's sampling byte (0x22 for 2×2): one byte for grey, three for
// YCbCr, four for CMYK (which gets the Adobe marker image/jpeg requires).
// Every Huffman table holds one code, "0", for a zero DC difference or an
// end of block, so a baseline block is two zero bits. A progressive JPEG
// has one DC scan, which image/jpeg accepts: one zero bit a block.
func r4UploadFlatJPEG(t *testing.T, w, h int, sampling []byte, progressive bool) []byte {
	t.Helper()
	var b bytes.Buffer
	segment := func(marker byte, data ...byte) {
		b.Write([]byte{0xFF, marker, byte((len(data) + 2) >> 8), byte(len(data) + 2)})
		b.Write(data)
	}
	b.Write([]byte{0xFF, 0xD8})
	if len(sampling) == 4 {
		segment(0xEE, append([]byte("Adobe"), 0, 100, 0, 0, 0, 0, 0)...) // transform 0: CMYK
	}
	segment(0xDB, append([]byte{0}, bytes.Repeat([]byte{1}, 64)...)...)
	sof := []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), byte(len(sampling))}
	for i, s := range sampling {
		sof = append(sof, byte(i+1), s, 0)
	}
	marker := byte(0xC0)
	if progressive {
		marker = 0xC2
	}
	segment(marker, sof...)
	oneCode := append([]byte{1}, make([]byte, 15)...) // one code of length 1
	segment(0xC4, append(append([]byte{0x00}, oneCode...), 0)...)
	segment(0xC4, append(append([]byte{0x10}, oneCode...), 0)...)
	sos := []byte{byte(len(sampling))}
	for i := range sampling {
		sos = append(sos, byte(i+1), 0)
	}
	bitsPerBlock := 2
	if progressive {
		sos = append(sos, 0, 0, 0) // DC only
		bitsPerBlock = 1
	} else {
		sos = append(sos, 0, 63, 0)
	}
	segment(0xDA, sos...)
	// Blocks in the scan: whole MCUs, each holding h×v blocks of every
	// component; a lone component is coded block by block.
	maxH, maxV, perMCU := 1, 1, 0
	for _, s := range sampling {
		maxH, maxV, perMCU = max(maxH, int(s>>4)), max(maxV, int(s&15)), perMCU+int(s>>4)*int(s&15)
	}
	if len(sampling) == 1 {
		maxH, maxV, perMCU = 1, 1, 1
	}
	bits := ((w + 8*maxH - 1) / (8 * maxH)) * ((h + 8*maxV - 1) / (8 * maxV)) * perMCU * bitsPerBlock
	data := make([]byte, (bits+7)/8)
	if bits%8 != 0 {
		data[len(data)-1] = byte(1<<(8-bits%8)) - 1 // pad with 1 bits
	}
	b.Write(data)
	b.Write([]byte{0xFF, 0xD9})
	return b.Bytes()
}

// r4UploadPeakHeap runs checkAndEncodeAttachment on data and returns the
// highest heap allocation seen, in MiB, above the heap before it, and the
// call's error. The collector runs at GOGC=1 meanwhile, so the heap follows
// what is live (what the upload needs) rather than garbage awaiting collection.
func r4UploadPeakHeap(t *testing.T, name string, data []byte) (float64, error) {
	t.Helper()
	defer debug.SetGCPercent(debug.SetGCPercent(1))
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc
	var peak atomic.Uint64
	peak.Store(base)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var s runtime.MemStats
		for {
			runtime.ReadMemStats(&s)
			if s.HeapAlloc > peak.Load() {
				peak.Store(s.HeapAlloc)
			}
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	r := httptest.NewRequest(http.MethodPost, "/requests", nil)
	_, _, _, err := checkAndEncodeAttachment(r, bytes.NewReader(data), name)
	close(stop)
	<-done
	return float64(peak.Load()-base) / (1 << 20), err
}

// r4UploadEstimateMB is estimatedDecodeBytes for data's header, in MiB.
func r4UploadEstimateMB(t *testing.T, name string, data []byte) float64 {
	t.Helper()
	mimeType := "image/png"
	if strings.HasSuffix(name, ".jpg") {
		mimeType = "image/jpeg"
	}
	header, err := readImageHeader(bytes.NewReader(data), mimeType)
	if err != nil {
		t.Fatalf("%s: header: %v", name, err)
	}
	return float64(estimatedDecodeBytes(header)) / (1 << 20)
}

// r4UploadProbes are the image kinds the R4-5 reviews measured, on both
// sides of maxDecodeBytes, with the bound each accepted one must stay under.
func r4UploadProbes(t *testing.T) []struct {
	name    string
	data    []byte
	limitMB float64 // 0: refused for memory
} {
	jpg := func(w, h int, sampling []byte, progressive bool) []byte {
		return r4UploadFlatJPEG(t, w, h, sampling, progressive)
	}
	png := func(p r4UploadPNG) []byte { return r4UploadFlatPNG(t, p) }
	yuv420, yuv444, grey, cmyk, flex := []byte{0x22, 0x11, 0x11}, []byte{0x11, 0x11, 0x11}, []byte{0x11}, []byte{0x11, 0x11, 0x11, 0x11}, []byte{0x11, 0x22, 0x22}
	return []struct {
		name    string
		data    []byte
		limitMB float64
	}{
		// Phone photos: baseline 4:2:0 up to 50 MP, as built by image/jpeg too.
		{"phone-50mp.jpg", r4UploadPhotoJPEG(t, 8160, 6120), 300},
		{"baseline420-50mp.jpg", jpg(8160, 6120, yuv420, false), 300},
		{"baseline444-50mp.jpg", jpg(7071, 7071, yuv444, false), 300},
		{"grey-50mp.jpg", jpg(7071, 7071, grey, false), 300},
		{"cmyk-16mp.jpg", jpg(4000, 4000, cmyk, false), 300},
		{"cmyk-50mp.jpg", jpg(7071, 7071, cmyk, false), 0},
		{"progressive420-12mp.jpg", jpg(4000, 3000, yuv420, true), 300},
		{"progressive420-50mp.jpg", jpg(8160, 6120, yuv420, true), 0},
		{"progressive444-16mp.jpg", jpg(4000, 4000, yuv444, true), 300},
		{"progressive444-50mp.jpg", jpg(7071, 7071, yuv444, true), 0},
		{"progressive-grey-36mp.jpg", jpg(6000, 6000, grey, true), 300},
		{"progressive-grey-50mp.jpg", jpg(7071, 7071, grey, true), 0},
		{"progressive-cmyk-4mp.jpg", jpg(2000, 2000, cmyk, true), 300},
		{"progressive-cmyk-16mp.jpg", jpg(4000, 4000, cmyk, true), 0},
		// Y at 1×1 under 2×2 chroma: image/jpeg's flex mode, all three
		// planes at the top factors.
		{"flex-50mp.jpg", jpg(7071, 7071, flex, false), 300},
		{"flex-turned-50mp.jpg", r4UploadWithOrientation(t, jpg(7071, 7071, flex, false), 6, binary.LittleEndian), 300},
		{"flex-progressive-20mp.jpg", jpg(4472, 4472, flex, true), 0}, // estimated 302 MiB, just over
		// PNG: 8-bit screenshots up to 50 MP, the reviewer's 330 MiB bound.
		{"rgba-50mp.png", png(r4UploadPNG{w: 8193, h: 6102, colorType: 6, depth: 8}), 330},
		{"rgb-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 2, depth: 8}), 300},
		{"rgba16-16mp.png", png(r4UploadPNG{w: 4000, h: 4000, colorType: 6, depth: 16}), 300},
		{"rgba16-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 6, depth: 16}), 0},
		{"grey-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 0, depth: 8}), 300},
		{"grey16-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 0, depth: 16}), 300},
		{"paletted-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 3, depth: 8}), 300},
		{"rgb-trns-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 2, depth: 8, trns: true}), 300},
		{"grey16-trns-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 0, depth: 16, trns: true}), 0},
		{"interlaced-16mp.png", png(r4UploadPNG{w: 4000, h: 4000, colorType: 6, depth: 8, interlaced: true}), 300},
		{"interlaced-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 6, depth: 8, interlaced: true}), 0},
		// A chunk before IHDR no longer hides interlacing.
		{"chunk-first-interlaced-50mp.png", png(r4UploadPNG{w: 7071, h: 7071, colorType: 6, depth: 8, interlaced: true, chunkFirst: true}), 0},
		{"chunk-first-4mp.png", png(r4UploadPNG{w: 2000, h: 2000, colorType: 6, depth: 8, chunkFirst: true}), 300},
	}
}

// R4-5 review: one rule bounds the memory an image may need. Every accepted
// probe stays under its bound, and estimatedDecodeBytes never counts less
// than it measured; every refused one is refused from its header, before it
// is decoded, with a sentence naming its kind.
func TestR4UploadDecodeMemoryEstimateBoundsEveryProbe(t *testing.T) {
	for _, tc := range r4UploadProbes(t) {
		estimate := r4UploadEstimateMB(t, tc.name, tc.data)
		peak, err := r4UploadPeakHeap(t, tc.name, tc.data)
		t.Logf("%-32s estimate %4.0f MiB, peak %4.0f MiB, accepted %v", tc.name, estimate, peak, err == nil)
		if tc.limitMB == 0 {
			if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "MiB of memory to process") {
				t.Errorf("%s: not refused for memory: %v", tc.name, err)
			}
			if peak > 16 {
				t.Errorf("%s: refusing it took %.0f MiB; it should not be decoded", tc.name, peak)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: refused: %v", tc.name, err)
			continue
		}
		if peak > tc.limitMB {
			t.Errorf("%s: peak heap %.0f MiB, over its %.0f MiB bound", tc.name, peak, tc.limitMB)
		}
		if estimate < peak {
			t.Errorf("%s: estimate %.0f MiB is under the measured peak %.0f MiB", tc.name, estimate, peak)
		}
	}
}

// R4-5 review: the refusal names the kind of image and the numbers; a PNG
// that ends inside a chunk before IDAT is refused as unreadable.
func TestR4UploadMemoryRefusalNamesTheImage(t *testing.T) {
	_, err := r4UploadPeakHeap(t, "scan.jpg", r4UploadFlatJPEG(t, 4000, 4000, []byte{0x11, 0x11, 0x11, 0x11}, true))
	want := "this image (a progressive CMYK JPEG of 4000 × 4000 pixels) needs about"
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "more than the 300 MiB an attachment may use") {
		t.Fatalf("refusal: %v", err)
	}
	_, err = r4UploadPeakHeap(t, "scan.png", r4UploadFlatPNG(t, r4UploadPNG{w: 100, h: 100, colorType: 6, depth: 8, truncated: true}))
	if !errors.Is(err, store.ErrValidation) || !strings.Contains(err.Error(), "match its extension") {
		t.Fatalf("truncated PNG: %v", err)
	}
	// Positive control: the same PNG, whole, is accepted.
	if _, err := r4UploadPeakHeap(t, "scan.png", r4UploadFlatPNG(t, r4UploadPNG{w: 100, h: 100, colorType: 6, depth: 8})); err != nil {
		t.Fatalf("whole PNG: %v", err)
	}
}

// r4UploadCountingReader counts Read calls, each a system call when the
// upload is a file on disk.
type r4UploadCountingReader struct {
	*bytes.Reader
	reads int
}

func (r *r4UploadCountingReader) Read(p []byte) (int, error) {
	r.reads++
	return r.Reader.Read(p)
}

// R4-5 review: a PNG of 1.5 million empty chunks before IDAT (17 MiB) has
// its header walked through a buffer: a few hundred reads, not one or two a
// chunk, and well within a generous time.
func TestR4UploadPNGHeaderWalkIsBuffered(t *testing.T) {
	whole := r4UploadFlatPNG(t, r4UploadPNG{w: 16, h: 16, colorType: 6, depth: 8})
	ihdrEnd := 8 + 12 + 13 // signature, then IHDR's length, type, data and CRC
	var b bytes.Buffer
	b.Write(whole[:ihdrEnd])
	empty := []byte{0, 0, 0, 0, 't', 'E', 'X', 't', 0, 0, 0, 0}
	for range 1_500_000 {
		b.Write(empty)
	}
	b.Write(whole[ihdrEnd:])
	r := &r4UploadCountingReader{Reader: bytes.NewReader(b.Bytes())}
	start := time.Now()
	header, err := readImageHeader(r, "image/png")
	elapsed := time.Since(start)
	if err != nil || header.width != 16 || header.height != 16 {
		t.Fatalf("header %+v, %v", header, err)
	}
	t.Logf("%d MiB walked in %v with %d reads", b.Len()>>20, elapsed, r.reads)
	if limit := b.Len()/(32<<10) + 16; r.reads > limit {
		t.Errorf("%d reads to walk %d bytes, more than %d", r.reads, b.Len(), limit)
	}
	if elapsed > 5*time.Second {
		t.Errorf("walking the header took %v", elapsed)
	}
}
