package app

import (
	"bytes"
	"fmt"
	"html"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// r2ReqinParty is a requester (signed in) with an approver and a head.
type r2ReqinParty struct {
	s                    *appTestServer
	approver, head       int64
	project, requesterID int64
}

func newR2ReqinParty(t *testing.T) r2ReqinParty {
	t.Helper()
	s := newAppTestServer(t)
	_, head := s.seedHead("R2 REQIN")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	approver := seedSecondApprover(t, s)
	s.login("rhea@example.test", "RheaPass12345")
	return r2ReqinParty{s: s, approver: approver, head: head, project: projectOf(t, s, head), requesterID: requester.ID}
}

// form is a valid reimbursement as the new-request form posts it.
func (p r2ReqinParty) form() url.Values {
	return url.Values{
		"type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Cab fare"},
		"amount": {"500"}, "purpose": {"Cab to the client"}, "expense_date": {time.Now().AddDate(0, 0, -2).Format("2006-01-02")},
		"project_id": {strconvFormat(p.project)}, "head_id": {strconvFormat(p.head)}, "manager_id": {strconvFormat(p.approver)},
	}
}

func (p r2ReqinParty) postMultipart(t *testing.T, path string, fields url.Values, file string, contents []byte) *http.Response {
	t.Helper()
	fields = cloneForm(fields)
	fields.Set("csrf", p.s.csrf())
	body, contentType := attachmentMultipart(t, fields, file, contents)
	return p.s.request(http.MethodPost, path, body, contentType)
}

func (p r2ReqinParty) requestCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := p.s.st.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// INP-03 / R2-7: a multipart post gets the large cap for its file only; its
// text parts are held to the ordinary 64 KiB form cap.
func TestR2ReqinMultipartTextIsCapped(t *testing.T) {
	p := newR2ReqinParty(t)
	pdf := buildTestPDF("1.4", "/Producer (Scanner)")
	big := p.form()
	big.Set("purpose", strings.Repeat("P", 70<<10))
	resp := p.postMultipart(t, "/requests", big, "bill.pdf", pdf)
	requireStatus(t, resp, http.StatusRequestEntityTooLarge)
	if n := p.requestCount(t); n != 0 {
		t.Fatalf("an over-cap multipart post saved %d requests", n)
	}
	// Positive control: a full-length Telugu purpose (12 KB) and a document go through.
	ok := p.form()
	ok.Set("purpose", strings.Repeat("అ", 4000))
	resp = p.postMultipart(t, "/requests", ok, "bill.pdf", pdf)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
}

// INP-03 / R2-7: an over-long field is refused with a sentence on the form,
// which keeps what was typed.
func TestR2ReqinOverLongTitleIsRefusedOnTheForm(t *testing.T) {
	p := newR2ReqinParty(t)
	form := p.form()
	form.Set("short_title", strings.Repeat("T", 201))
	resp := p.s.postForm("/requests", form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "title refusal", body, "Keep the short title within 200 characters.", `value="`+strings.Repeat("T", 201)+`"`, `maxlength="200"`)
}

// INP-10: a refused amount says why, not only "enter the amount".
func TestR2ReqinAmountRefusalSaysWhy(t *testing.T) {
	p := newR2ReqinParty(t)
	for _, tc := range []struct{ amount, want string }{
		{"10.123", "at most two decimal places"},
		{"2000000000", "maximum 100 crore rupees"},
	} {
		form := p.form()
		form.Set("amount", tc.amount)
		resp := p.s.postForm("/requests", form)
		requireStatus(t, resp, http.StatusBadRequest)
		body := html.UnescapeString(responseBody(t, resp))
		mustContain(t, tc.amount, body, "Enter the amount you are requesting: amount", tc.want)
		mustNotContain(t, tc.amount+" field", body, "Enter an amount greater than zero.")
	}
	form := p.form()
	form.Set("amount", "10.12")
	requireStatus(t, p.s.postForm("/requests", form), http.StatusSeeOther)
}

// INP-13: the approve sheet shows the store's refusal as a sentence.
func TestR2ReqinApprovalSheetRefusalIsASentence(t *testing.T) {
	p := newR2ReqinParty(t)
	resp := p.s.postForm("/requests", p.form())
	requireStatus(t, resp, http.StatusSeeOther)
	id := r2ReqinIDFrom(t, resp.Header.Get("Location"))
	p.s.login("kavita@example.test", "ApproverPass123")
	resp = p.s.submitScreen(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"600"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "approve sheet", body, `role="alert">You cannot approve more than the ₹500.00 that was requested`)
	requireStatus(t, p.s.submitScreen(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"500"}}), http.StatusSeeOther)
}

func r2ReqinIDFrom(t *testing.T, location string) int64 {
	t.Helper()
	m := regexp.MustCompile(`/requests/(\d+)`).FindStringSubmatch(location)
	if len(m) != 2 {
		t.Fatalf("no request id in %q", location)
	}
	return parseID(m[1])
}

// INP-12 / R2-9: a payment reference of invisible characters is blank, and a
// real one is stored without them.
func TestR2ReqinInvisibleReferenceIsRefused(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("R2 REQIN reference")
	s.loginAdmin()
	id := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), head, 101)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{}), http.StatusSeeOther)
	form := url.Values{"request_id": {strconvFormat(id)}, "amount": {"1.01"}, "paid_on": {"2026-06-15"}, "payment_mode": {"neft"}, "settlement": {"settled"}, "reference_no": {"\u200b\u200b"}}
	resp := s.postPayment(form)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "zero-width reference", responseBody(t, resp), "spaces alone are not a reference")
	form.Set("reference_no", "UTR\u200b-77\u00a0")
	requireStatus(t, s.postPayment(form), http.StatusSeeOther)
	rows, err := s.st.RequestPayments(s.ctx, id)
	if err != nil || len(rows) != 1 || rows[0].ReferenceNo != "UTR-77" {
		t.Fatalf("reference not stored cleaned: %+v %v", rows, err)
	}
}

// DAT-01: posting one new-request form twice raises one request, and both
// presses land on its confirmation. A new form raises a new request.
func TestR2ReqinDoubleSubmitMakesOneRequest(t *testing.T) {
	p := newR2ReqinParty(t)
	key := func() string {
		m := regexp.MustCompile(`name="submission_key" value="([0-9a-f]{48})"`).FindStringSubmatch(p.s.get("/requests/new?type=reimbursement"))
		if len(m) != 2 {
			t.Fatal("the new-request form carries no submission key")
		}
		return m[1]
	}
	form := p.form()
	form.Set("submission_key", key())
	first := p.s.postForm("/requests", form)
	second := p.s.postForm("/requests", form)
	requireStatus(t, first, http.StatusSeeOther)
	requireStatus(t, second, http.StatusSeeOther)
	a, b := first.Header.Get("Location"), second.Header.Get("Location")
	if !strings.HasSuffix(a, "/submitted") || b != a+"?again=1" {
		t.Fatalf("the second press went to %q, the first to %q", b, a)
	}
	mustContain(t, "repeat press", html.UnescapeString(p.s.get(b)), "This form was already submitted; this is the request it raised.")
	mustNotContain(t, "first press", html.UnescapeString(p.s.get(a)), "This form was already submitted")
	if n := p.requestCount(t); n != 1 {
		t.Fatalf("two presses of one form made %d requests", n)
	}
	// A second form with the same request needs the requester to say it is a
	// separate one (V-req-07).
	form.Set("submission_key", key())
	form.Set("repeat_confirmed", "1")
	requireStatus(t, p.s.postForm("/requests", form), http.StatusSeeOther)
	if n := p.requestCount(t); n != 2 {
		t.Fatalf("a second form made %d requests in all, want 2", n)
	}
}

// DAT-01: a refused form keeps its key, so pressing it again after a fix is
// still the same submission.
func TestR2ReqinRefusedFormKeepsItsSubmissionKey(t *testing.T) {
	p := newR2ReqinParty(t)
	form := p.form()
	form.Set("purpose", "")
	form.Set("submission_key", "r2reqin-kept-key-0123456789")
	resp := p.s.postForm("/requests", form)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused form", responseBody(t, resp), `name="submission_key" value="r2reqin-kept-key-0123456789"`)
}

// DAT-01 review: a submission key that is not one the server could have made
// is refused as an expired form, and the form shown again gets a fresh key.
func TestR2ReqinMalformedSubmissionKeyIsRefused(t *testing.T) {
	p := newR2ReqinParty(t)
	for _, key := range []string{"bad key!", "short", strings.Repeat("k", 129)} {
		form := p.form()
		form.Set("submission_key", key)
		resp := p.s.postForm("/requests", form)
		requireStatus(t, resp, http.StatusBadRequest)
		body := responseBody(t, resp)
		mustContain(t, key, body, "This form has expired")
		if !regexp.MustCompile(`name="submission_key" value="[0-9a-f]{48}"`).MatchString(body) {
			t.Fatalf("key %q: the refused form did not get a fresh key", key)
		}
	}
	if n := p.requestCount(t); n != 0 {
		t.Fatalf("a malformed key raised %d requests", n)
	}
}

// R2-8 review: a date refusal highlights its field.
func TestR2ReqinDateRefusalHighlightsItsField(t *testing.T) {
	p := newR2ReqinParty(t)
	for field, id := range map[string]string{"needed_by": "needed-by", "expense_date": "expense-date"} {
		form := p.form()
		form.Set(field, "1999-01-01")
		resp := p.s.postForm("/requests", form)
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, field, responseBody(t, resp), `id="error-`+id+`"`, `aria-describedby="error-`+id+`"`)
	}
}

// INP-03 review: the multipart text cap is applied while the body streams, so
// 11 MiB of text (past even ReadForm's own 10 MiB allowance) is a 413, and the
// query string counts towards the cap.
func TestR2ReqinMultipartTextCapStreams(t *testing.T) {
	p := newR2ReqinParty(t)
	pdf := buildTestPDF("1.4", "/Producer (Scanner)")
	huge := p.form()
	huge.Set("purpose", strings.Repeat("P", 11<<20+1))
	resp := p.postMultipart(t, "/requests", huge, "bill.pdf", pdf)
	requireStatus(t, resp, http.StatusRequestEntityTooLarge)
	_ = responseBody(t, resp)

	near := p.form()
	near.Set("repayment_notes", strings.Repeat("n", 40<<10)) // dropped by the type, but still posted text
	fields := cloneForm(near)
	fields.Set("csrf", p.s.csrf())
	body, contentType := attachmentMultipart(t, fields, "bill.pdf", pdf)
	resp = p.s.request(http.MethodPost, "/requests?pad="+strings.Repeat("q", 30<<10), body, contentType)
	requireStatus(t, resp, http.StatusRequestEntityTooLarge)
	_ = responseBody(t, resp)
	// Positive control: the same text without the long query is under the cap.
	resp = p.postMultipart(t, "/requests", near, "bill.pdf", pdf)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
}

// USR-04 review: when the file itself was refused, its own message already
// asks for it again, so no second note is added.
func TestR2ReqinRefusedFileGetsNoSecondNote(t *testing.T) {
	p := newR2ReqinParty(t)
	resp := p.postMultipart(t, "/requests", p.form(), "bill.pdf", []byte("this is not a PDF"))
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "file refusal", body, "Choose the attachment again")
	mustNotContain(t, "file refusal", body, "was not saved, because the form was not accepted")
}

// USR-04: a refused form that had a file chosen says the file was not kept.
func TestR2ReqinRefusedFormNamesTheDroppedFile(t *testing.T) {
	p := newR2ReqinParty(t)
	pdf := buildTestPDF("1.4", "/Producer (Scanner)")
	refused := p.form()
	refused.Set("purpose", "")
	resp := p.postMultipart(t, "/requests", refused, "bill.pdf", pdf)
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "dropped file", body, "“bill.pdf” was not saved, because the form was not accepted. Choose the file again")
	// Positive control: with no file chosen there is nothing to warn about.
	resp = p.s.postForm("/requests", refused)
	requireStatus(t, resp, http.StatusBadRequest)
	mustNotContain(t, "no file", responseBody(t, resp), "was not saved, because the form")

	// The edit form says the same.
	resp = p.s.postForm("/requests", p.form())
	requireStatus(t, resp, http.StatusSeeOther)
	id := r2ReqinIDFrom(t, resp.Header.Get("Location"))
	page := p.s.get(fmt.Sprintf("/requests/%d/edit", id))
	edit := p.form()
	edit.Set("purpose", "")
	edit.Set("revision", regexp.MustCompile(`name="revision" value="([^"]+)"`).FindStringSubmatch(page)[1])
	resp = p.postMultipart(t, fmt.Sprintf("/requests/%d/edit", id), edit, "bill.pdf", pdf)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "dropped file on edit", html.UnescapeString(responseBody(t, resp)), "“bill.pdf” was not saved")
}

// INP-03 / R2-7: an over-long comment is refused on the request page, which
// keeps the comment.
func TestR2ReqinRefusedCommentKeepsTheText(t *testing.T) {
	p := newR2ReqinParty(t)
	resp := p.s.postForm("/requests", p.form())
	requireStatus(t, resp, http.StatusSeeOther)
	id := r2ReqinIDFrom(t, resp.Header.Get("Location"))
	long := strings.Repeat("c", 4001)
	resp = p.s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {long}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "comment refusal", body, "Keep the comment within 4000 characters.", `maxlength="4000">`+long+`</textarea>`)
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {long[:4000]}}), http.StatusSeeOther)
}

// r2ReqinSignIn posts the sign-in form on a fresh client and reports whether
// it signed in (303).
func r2ReqinSignIn(t *testing.T, s *appTestServer, email, password string) bool {
	t.Helper()
	c := newAppTestClient(t, s)
	form := url.Values{"email": {email}, "password": {password}}
	resp := c.request(http.MethodPost, "/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	_ = responseBody(t, resp)
	return resp.StatusCode == http.StatusSeeOther
}

// INP-12 review: a stored email that already holds an invisible character
// (rows are never rewritten) still signs in when typed exactly, and a twin
// that differs only by it keeps its own account. A pasted invisible character
// still finds a cleanly stored user.
func TestR2ReqinSignInWithInvisibleCharactersInStoredEmails(t *testing.T) {
	s := newAppTestServer(t)
	bob := s.seedUser("bob@x.in", "Bob", "BobPassword123", "data_entry", "")
	plain := s.seedUser("plain@x.in", "Plain", "PlainPassword123", "data_entry", "")
	twin := s.seedUser("twin@x.in", "Twin", "TwinPassword1234", "data_entry", "")
	for id, email := range map[int64]string{bob.ID: "bob​@x.in", twin.ID: "plain​@x.in"} {
		if _, err := s.st.DB().Exec(`UPDATE users SET email=? WHERE id=?`, email, id); err != nil {
			t.Fatal(err)
		}
	}
	if !r2ReqinSignIn(t, s, "bob​@x.in", "BobPassword123") {
		t.Fatal("a stored email with a zero-width space, typed exactly, cannot sign in")
	}
	if !r2ReqinSignIn(t, s, "plain​@x.in", "TwinPassword1234") {
		t.Fatal("the twin cannot sign in with its own address")
	}
	if !r2ReqinSignIn(t, s, "plain@x.in", "PlainPassword123") {
		t.Fatal("the plain user cannot sign in with its own address")
	}
	if r2ReqinSignIn(t, s, "plain@x.in", "TwinPassword1234") {
		t.Fatal("the twin's password opened the plain account")
	}
	// Positive control: a pasted invisible character finds a cleanly stored user.
	if !r2ReqinSignIn(t, s, "​plain@x.in", "PlainPassword123") {
		t.Fatal("a pasted zero-width space no longer finds a clean email")
	}
	// The failed-attempt counter lands on the exact account.
	if err := s.st.RecordFailedLogin(s.ctx, "plain​@x.in"); err != nil {
		t.Fatal(err)
	}
	var twinAttempts, plainAttempts int
	s.st.DB().QueryRow(`SELECT attempt_count FROM users WHERE id=?`, twin.ID).Scan(&twinAttempts)
	s.st.DB().QueryRow(`SELECT attempt_count FROM users WHERE id=?`, plain.ID).Scan(&plainAttempts)
	if twinAttempts != 1 || plainAttempts != 0 {
		t.Fatalf("failed attempt counted twin=%d plain=%d, want 1 and 0", twinAttempts, plainAttempts)
	}
}

// INP-12 review: on the Users screen, a new email that equals a stored one
// once invisible characters are cleaned gets the usual duplicate sentence.
func TestR2ReqinUsersScreenRefusesACleanedTwin(t *testing.T) {
	s := newAppTestServer(t)
	bob := s.seedUser("bob@x.in", "Bob", "BobPassword123", "data_entry", "")
	if _, err := s.st.DB().Exec(`UPDATE users SET email=? WHERE id=?`, "bob​@x.in", bob.ID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	var role string
	if err := s.st.DB().QueryRow(`SELECT id FROM roles WHERE lower(name)='requester'`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"email": {"bob@x.in"}, "name": {"Bob again"}, "password": {"BobAgainPassword1"}, "active": {"on"}, "role_ids": {role}}
	resp := s.postForm("/users", form)
	body := html.UnescapeString(responseBody(t, resp))
	if resp.StatusCode == http.StatusSeeOther {
		t.Fatal("the Users screen made a second account for a cleaned twin")
	}
	mustContain(t, "duplicate", body, "A user with this email address already exists.")
	// Positive control: a genuinely new email is accepted.
	form.Set("email", "carol@x.in")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
}

// INP-03 review: part headers count towards the multipart text cap, so a huge
// filename or header cannot carry text past it.
func TestR2ReqinMultipartHeadersCountTowardsTheCap(t *testing.T) {
	p := newR2ReqinParty(t)
	post := func(header textproto.MIMEHeader, contents string) int {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		for k, v := range p.form() {
			mw.WriteField(k, v[0])
		}
		mw.WriteField("csrf", p.s.csrf())
		w, err := mw.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(contents))
		mw.Close()
		resp := p.s.request(http.MethodPost, "/requests", &body, mw.FormDataContentType())
		_ = responseBody(t, resp)
		return resp.StatusCode
	}
	longName := textproto.MIMEHeader{"Content-Disposition": {`form-data; name="attachment"; filename="` + strings.Repeat("f", 5<<20) + `.pdf"`},
		"Content-Type": {"application/pdf"}}
	if got := post(longName, "x"); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("a 5 MiB filename got %d, want 413", got)
	}
	padded := textproto.MIMEHeader{"Content-Disposition": {`form-data; name="note"`}, "X-Pad": {strings.Repeat("h", 9<<20)}}
	if got := post(padded, "x"); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("a 9 MiB part header got %d, want 413", got)
	}
	// Positive control: ordinary headers pass.
	plain := textproto.MIMEHeader{"Content-Disposition": {`form-data; name="note"`}}
	if got := post(plain, "x"); got != http.StatusSeeOther {
		t.Fatalf("an ordinary text part got %d, want 303", got)
	}
}

// INP-03 review: an urlencoded post's query string counts towards its cap.
func TestR2ReqinURLEncodedQueryCountsTowardsTheCap(t *testing.T) {
	p := newR2ReqinParty(t)
	form := p.form()
	form.Set("repayment_notes", strings.Repeat("n", 40<<10)) // dropped by the type, but still posted text
	form.Set("csrf", p.s.csrf())
	resp := p.s.request(http.MethodPost, "/requests?pad="+strings.Repeat("q", 30<<10), strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	_ = responseBody(t, resp)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("40 KiB body + 30 KiB query got %d, want 413", resp.StatusCode)
	}
	requireStatus(t, p.s.postForm("/requests", form), http.StatusSeeOther)
}
