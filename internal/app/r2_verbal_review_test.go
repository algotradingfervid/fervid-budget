package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// Round-2 VERBAL review fixes on the screens: Record approval bound to a
// revision, and the pay-on-verbal window naming a change on any redraw.

// A stale Record approval sheet is refused on the request page with a
// sentence, keeping the note; the page as shown again records it.
func TestR2VerbalRecordApprovalStaleSheetIsRefusedOnThePage(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _ := verbalRecordFixture(t, s, 61, "2026-11-18")
	s.login("kavita@example.test", "ApproverPass123")
	path := fmt.Sprintf("/requests/%d", id)
	page := s.get(path)
	mustContain(t, "sheet", page, `id="record-approval-sheet"`)
	shown := requestRevisionFromPage(t, between(t, page, `id="record-approval-sheet"`, "</form>"))

	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET verbal_note='Changed after the sheet opened' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"note": {"Confirmed on my return."}, "revision": {shown}}
	resp := s.postForm(path+"/record-approval", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("stale record: status = %d, want 400\n%s", resp.StatusCode, firstLines(body))
	}
	mustContain(t, "refused record", body, `class="alert error"`, "This request changed after you opened it. Your approval was not recorded.",
		"Changed after the sheet opened", ">Confirmed on my return.</textarea>")
	mustNotContain(t, "refused record", body, "error-state")
	if approvalRecordedAt(t, s, id).Valid {
		t.Fatal("a stale sheet recorded the approval")
	}
	// Positive control: the sheet as shown again records it.
	form.Set("revision", requestRevisionFromPage(t, between(t, body, `id="record-approval-sheet"`, "</form>")))
	requireStatus(t, s.postForm(path+"/record-approval", form), http.StatusSeeOther)
	if !approvalRecordedAt(t, s, id).Valid {
		t.Fatal("approval not recorded")
	}
}

// A blank revision is refused too.
func TestR2VerbalRecordApprovalWithoutARevisionIsRefused(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _ := verbalRecordFixture(t, s, 62, "2026-11-18")
	s.login("kavita@example.test", "ApproverPass123")
	resp := s.postForm(fmt.Sprintf("/requests/%d/record-approval", id), url.Values{"note": {"ok"}})
	requireStatus(t, resp, http.StatusBadRequest)
	resp.Body.Close()
	if approvalRecordedAt(t, s, id).Valid {
		t.Fatal("recorded without a revision")
	}
}

// The pay-on-verbal window redrawn for another reason (the tick was missing)
// says when the request changed since it was opened; it says nothing when it
// did not.
func TestR2VerbalWindowRedrawNamesAChange(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	s.login(f.accountant.Email, verbalAccountantPassword)
	path := fmt.Sprintf("/requests/%d/pay-verbal", f.id)
	shown := f.sheetRevision(t)

	// Positive control: unchanged, the redraw names only the missing tick.
	resp := s.postForm(path, url.Values{"revision": {shown}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "unchanged redraw", body, "checked this verbal approval")
	mustNotContain(t, "unchanged redraw", body, "This request changed since you opened it")

	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET purpose='Generator alternator and battery' WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
	resp = s.postForm(path, url.Values{"revision": {shown}})
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "changed redraw", body, "checked this verbal approval", "This request changed since you opened it")
}
