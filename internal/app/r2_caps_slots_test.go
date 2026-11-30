package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// Decoding and re-encoding run outside uploadMu, but at most two at a time
// (decodeSlots), so at most two 50-megapixel images are in memory at once.
// With both slots taken, three uploads wait rather than fail; once the slots
// are free all three succeed.
func TestR2CapsImageDecodesAreBoundedAndWait(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	scan := r2CapsNoiseJPEG(t, 400, 80)
	for range cap(decodeSlots) {
		decodeSlots <- struct{}{}
	}
	released := false
	release := func() {
		if !released {
			released = true
			for range cap(decodeSlots) {
				<-decodeSlots
			}
		}
	}
	defer release()
	type result struct {
		att *store.AttachmentInput
		err error
	}
	done := make(chan result, 3)
	for i := range 3 {
		body, ct := attachmentMultipart(t, nil, fmt.Sprintf("scan%d.jpg", i), scan)
		go func() {
			r := httptest.NewRequest(http.MethodPost, "/requests", body)
			r.Header.Set("Content-Type", ct)
			att, _, err := a.stageUploadedAttachment(r)
			if r.MultipartForm != nil {
				r.MultipartForm.RemoveAll()
			}
			done <- result{att, err}
		}()
	}
	select {
	case got := <-done:
		t.Fatalf("an upload finished while both decode slots were taken: %+v %v", got.att, got.err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	for range 3 {
		select {
		case got := <-done:
			if got.err != nil || got.att == nil {
				t.Fatalf("an upload that waited for a slot failed: %v", got.err)
			}
			os.Remove(got.att.StoredPath)
		case <-time.After(30 * time.Second):
			t.Fatal("uploads still waiting after the slots were freed")
		}
	}
	if n := len(decodeSlots); n != 0 {
		t.Fatalf("%d decode slots still held after the uploads", n)
	}
}
