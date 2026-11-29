package app

import (
	"compress/gzip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"fervidbudget/internal/store"
)

// R2-26 (PERF-08): the requests CSV is streamed a batch at a time. Every row
// the filter matches is still in the file, in list order, past the first
// batch, and a recorded verbal approval in a later batch still gets its gap.
func TestR2ListsRequestsCSVStreamsEveryRowAcrossBatches(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Stream CSV")
	const n = 1203
	var last int64
	for i := 1; i <= n; i++ {
		last = s.seedPendingRequest(i, admin.ID, admin.ID, headID, int64(i*100))
	}
	// The last request is a verbal approval recorded two days after it was
	// paid on 2026-07-01.
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='completed', paid_on_verbal=1, verbal_how='phone', verbal_on='2026-07-01',
		approval_recorded_at='2026-07-03 10:00:00' WHERE id=?`, last); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement)
		SELECT head_id,'2026-07-01',amount,'Requester Payee',requester_id,id,'settled' FROM payment_requests WHERE id=?`, last); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	resp := s.request(http.MethodGet, "/requests/export.csv?bucket=all", nil, "")
	requireStatus(t, resp, http.StatusOK)
	records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(responseBody(t, resp), "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != n+1 {
		t.Fatalf("the CSV has %d rows, want the header and %d requests", len(records), n)
	}
	want, err := s.st.ListRequests(s.ctx, store.RequestListOptions{Scope: store.ScopeAll, ViewerID: admin.ID, Bucket: "all", Limit: store.RequestsUnlimited})
	if err != nil {
		t.Fatal(err)
	}
	gapCol := -1
	for i, h := range records[0] {
		if h == "Gap (days)" {
			gapCol = i
		}
	}
	for i, req := range want {
		if records[i+1][0] != req.Number {
			t.Fatalf("CSV row %d is %s, the list has %s", i+1, records[i+1][0], req.Number)
		}
		if req.ID == last && records[i+1][gapCol] != "2" {
			t.Errorf("the verbal approval in the last batch has gap %q, want 2", records[i+1][gapCol])
		}
	}
}

// The export is audited only once its query has run: an export whose query
// fails at the start shows the error page and logs no export.
func TestR2ListsRequestsCSVAuditsOnlyAnExportThatRan(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Audit CSV")
	s.seedPendingRequest(1, admin.ID, admin.ID, headID, 1000)
	s.loginAdmin()
	exports := func() int {
		var n int
		if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='export' AND entity_type='payment_request'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// The list query joins vendors; without the table it fails at the start.
	if _, err := s.st.DB().Exec(`ALTER TABLE vendors RENAME TO r2lists_vendors_away`); err != nil {
		t.Fatal(err)
	}
	resp := s.request(http.MethodGet, "/requests/export.csv?bucket=all", nil, "")
	requireStatus(t, resp, http.StatusInternalServerError)
	resp.Body.Close()
	if n := exports(); n != 0 {
		t.Errorf("a failed export logged %d export rows, want 0", n)
	}
	// Positive control: an export that runs is logged once.
	if _, err := s.st.DB().Exec(`ALTER TABLE r2lists_vendors_away RENAME TO vendors`); err != nil {
		t.Fatal(err)
	}
	resp = s.request(http.MethodGet, "/requests/export.csv?bucket=all", nil, "")
	requireStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	if n := exports(); n != 1 {
		t.Errorf("a finished export logged %d export rows, want 1", n)
	}
}

// A failure after the first row aborts the download, so the client never gets
// a short file that looks complete. A failure before any row still answers
// with the error page. Both hold with and without the gzip layer.
func TestR2ListsCSVStreamAbortsAfterItStarted(t *testing.T) {
	s := newAppTestServer(t)
	a := s.probeApp()
	a.tpl = parseTemplates()
	// The row to fail at comes in the URL, so no variable is shared with the
	// handler goroutine (it may still be finishing when the client has read
	// to the end).
	server := httptest.NewServer(a.httpObservability(a.gzipResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failAfter, err := strconv.Atoi(r.URL.Query().Get("fail"))
		if err != nil {
			failAfter = -1
		}
		a.streamCSV(w, r, "x.csv", []string{"A"}, func(write func([]string) error) error {
			for i := 0; i < 3000; i++ {
				if i == failAfter {
					return errors.New("database went away")
				}
				if err := write([]string{strings.Repeat("x", 100)}); err != nil {
					return err
				}
			}
			return nil
		})
	}))))
	defer server.Close()

	// The default client asks for gzip; a plain one sends no Accept-Encoding,
	// so the abort must hold without the gzip layer's help too.
	clients := map[string]*http.Client{
		"gzip":  http.DefaultClient,
		"plain": {Transport: &http.Transport{DisableCompression: true}},
	}
	for name, client := range clients {
		get := func(failAfter int) (*http.Response, error) {
			resp, err := client.Get(server.URL + "?fail=" + strconv.Itoa(failAfter))
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			_, err = io.ReadAll(resp.Body)
			return resp, err
		}

		// Positive control: a stream that finishes is a whole file.
		if _, err := get(-1); err != nil {
			t.Fatalf("%s: a finished stream failed: %v", name, err)
		}
		if _, err := get(2000); err == nil {
			t.Errorf("%s: a stream that failed after 2,000 rows ended as a clean, complete-looking file", name)
		}
		resp, err := get(0)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Errorf("%s: a failure before the first row answered %d, want the 500 error page", name, resp.StatusCode)
		}
	}
}

// R2-27 (PERF-10): a release asset asked for with its content stamp may be
// cached for a year; without the stamp, or with a stale one, it is revalidated
// on every use. Pages keep no-store.
func TestR2ListsStampedStaticFilesAreCachedLong(t *testing.T) {
	s := newAppTestServer(t)
	page := s.request(http.MethodGet, "/login", nil, "")
	requireStatus(t, page, http.StatusOK)
	page.Body.Close()
	if cc := page.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("the sign-in page is sent Cache-Control %q, want private, no-store", cc)
	}

	t.Chdir("../..") // web/static is read relative to the repository root
	stamp := staticVersion("fervid-ds.css")
	if len(stamp) != 12 {
		t.Fatalf("fervid-ds.css stamp = %q", stamp)
	}
	for query, want := range map[string]string{
		"?v=" + stamp:     "public, max-age=31536000, immutable",
		"":                "no-cache",
		"?v=000000000000": "no-cache",
	} {
		w := httptest.NewRecorder()
		publicStatic(false).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/fervid-ds.css"+query, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("fervid-ds.css%s answered %d", query, w.Code)
		}
		if got := w.Header().Get("Cache-Control"); got != want {
			t.Errorf("fervid-ds.css%s is sent Cache-Control %q, want %q", query, got, want)
		}
	}
}

// R2-27: text responses are gzipped for a client that asks. An HTML page is
// compressed only for a request the browser marks as the app's own
// (Sec-Fetch-Site same-origin or none), never for one another site started or
// one with no Sec-Fetch-Site (BREACH); a stylesheet still is. Every text
// response says Vary: Accept-Encoding, compressed or not.
func TestR2ListsTextResponsesAreGzipped(t *testing.T) {
	s := newAppTestServer(t)
	t.Chdir("../..") // web/static is read relative to the repository root
	fetch := func(path, site, encoding string) (*http.Response, string) {
		req, err := http.NewRequest(http.MethodGet, s.server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if encoding != "" {
			req.Header.Set("Accept-Encoding", encoding)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		resp, err := (&http.Transport{DisableCompression: true}).RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body io.Reader = resp.Body
		if resp.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			body = gz
		}
		text, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, string(text)
	}
	for _, tc := range []struct {
		path, site, encoding, want string
		gzipped                    bool
	}{
		{"/login", "same-origin", "gzip, deflate, br", `name="password"`, true},
		{"/login", "none", "gzip", `name="password"`, true},
		{"/login", "", "gzip", `name="password"`, false}, // no Sec-Fetch-Site
		{"/login", "cross-site", "gzip", `name="password"`, false},
		{"/login", "same-site", "gzip", `name="password"`, false},
		{"/login", "same-origin", "", `name="password"`, false},
		{"/login", "same-origin", "gzip;q=0", `name="password"`, false},
		{"/static/fervid-ds.css", "", "gzip", "{", true}, // a stylesheet needs no Sec-Fetch-Site
		{"/static/fervid-ds.css", "cross-site", "gzip", "{", false},
	} {
		resp, body := fetch(tc.path, tc.site, tc.encoding)
		label := fmt.Sprintf("%s, Sec-Fetch-Site %q, Accept-Encoding %q", tc.path, tc.site, tc.encoding)
		if got := resp.Header.Get("Content-Encoding") == "gzip"; got != tc.gzipped {
			t.Errorf("%s: gzipped %v, want %v", label, got, tc.gzipped)
		}
		if !strings.Contains(body, tc.want) {
			t.Errorf("%s: the body does not unpack to the response", label)
		}
		if !slices.Contains(resp.Header.Values("Vary"), "Accept-Encoding") {
			t.Errorf("%s: Vary %q lacks Accept-Encoding", label, resp.Header.Values("Vary"))
		}
	}
}

// USR-15 (R2-15): the /requests subtitle names the order the list is really
// in: urgent first, then oldest.
func TestR2ListsRequestsSubtitleNamesTheRealOrder(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Subtitle")
	s.seedPendingRequest(1, admin.ID, admin.ID, headID, 1000)
	s.loginAdmin()
	body := s.get("/requests?bucket=all")
	if strings.Contains(body, "holding them up") {
		t.Error("the subtitle still claims the list is sorted by who is holding them up")
	}
	if !strings.Contains(body, "1 shown · urgent first, then oldest") {
		t.Error("the subtitle does not say the list is urgent first, then oldest")
	}
}

// QUA-11 (INP-09): a comment's avatar on the request page shows the
// author's initials as whole characters, so a name in an Indian script is not
// cut mid-character into "\ufffd".
func TestR2ListsCommentInitialsAreWholeCharacters(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Initials")
	id := s.seedPendingRequest(1, admin.ID, admin.ID, headID, 1000)
	if _, err := s.st.DB().Exec(`UPDATE users SET name='अर्जुन मेहता' WHERE id=?`, admin.ID); err != nil {
		t.Fatal(err)
	}
	admin.Name = "अर्जुन मेहता"
	if _, err := s.st.AddRequestComment(s.ctx, admin, id, "देख लिया"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get(fmt.Sprintf("/requests/%d", id))
	if !utf8.ValidString(body) {
		t.Fatal("the request page is not valid UTF-8: an initial was cut mid-character")
	}
	if !strings.Contains(body, `aria-hidden="true">अम</span>`) {
		t.Errorf("the comment avatar does not show अम")
	}
}
