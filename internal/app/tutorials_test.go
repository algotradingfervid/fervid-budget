package app

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/config"
	"fervidbudget/internal/store"
)

// tutorialsVideoBytes is the stand-in body of every test video: 1000 bytes,
// so a Range request has something to cut.
var tutorialsVideoBytes = []byte(strings.Repeat("0123456789", 100))

// tutorialsWriteVideo writes one video's four files into dir: the .json
// details from meta, and small .mp4, .vtt and .jpg files.
func tutorialsWriteVideo(t *testing.T, dir, stem string, meta map[string]any) {
	t.Helper()
	body, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		stem + ".json": body,
		stem + ".mp4":  tutorialsVideoBytes,
		stem + ".vtt":  []byte("WEBVTT\n\n1\n00:00:01.000 --> 00:00:02.000\nHello\n"),
		stem + ".jpg":  {0xff, 0xd8, 0xff, 0xe0, 0, 0x10, 'J', 'F', 'I', 'F'},
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// tutorialsServer starts the app with its tutorials folder at dir and signs
// in as the administrator.
func tutorialsServer(t *testing.T, dir string) *appTestServer {
	t.Helper()
	s := newAppTestServer(t, func(cfg *config.Config) { cfg.TutorialsDir = dir })
	s.loginAdmin()
	return s
}

// tutorialsFixture is a folder with two good videos.
func tutorialsFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tutorialsWriteVideo(t, dir, "01-welcome", map[string]any{
		"title":    "Welcome and first sign-in",
		"summary":  "How the first administrator signs in.",
		"bullets":  []string{"Sign in for the first time"},
		"recap":    []string{"Changed the first password"},
		"duration": 336.4,
		"chapters": []map[string]any{{"title": "Introduction", "start": 0}, {"title": "The home screen", "start": 72.392}},
	})
	tutorialsWriteVideo(t, dir, "02-company-rules", map[string]any{
		"title":    "Company rules",
		"summary":  "The Configuration screen in plain language.",
		"duration": 342,
		"chapters": []map[string]any{{"title": "Request numbering", "start": 30.5}},
	})
	return dir
}

func TestTutorialsSignedOutIsSentToLogin(t *testing.T) {
	dir := tutorialsFixture(t)
	s := newAppTestServer(t, func(cfg *config.Config) { cfg.TutorialsDir = dir })
	for _, path := range []string{"/help/tutorials", "/help/tutorials/media/01-welcome.mp4"} {
		resp := s.request(http.MethodGet, path, nil, "")
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
			t.Fatalf("%s signed out: status %d, Location %q; want 303 to /login", path, resp.StatusCode, resp.Header.Get("Location"))
		}
		if strings.Contains(body, string(tutorialsVideoBytes[:20])) || strings.Contains(body, "Welcome and first sign-in") {
			t.Fatalf("%s signed out leaked the content: %q", path, body)
		}
	}
}

// A signed-out request for a media file comes back to the videos page after
// sign-in, never to the raw file (MINOR 7). Other routes keep their own next.
func TestTutorialsSignedOutMediaReturnsToThePage(t *testing.T) {
	dir := tutorialsFixture(t)
	s := newAppTestServer(t, func(cfg *config.Config) { cfg.TutorialsDir = dir })
	for path, want := range map[string]string{
		"/help/tutorials":                      "/login?next=%2Fhelp%2Ftutorials",
		"/help/tutorials/media/01-welcome.mp4": "/login?next=%2Fhelp%2Ftutorials",
		"/help/tutorials/media/01-welcome.vtt": "/login?next=%2Fhelp%2Ftutorials",
		"/help/tutorials/media/99-nothing.jpg": "/login?next=%2Fhelp%2Ftutorials",
		"/notifications":                       "/login?next=%2Fnotifications",
	} {
		resp := s.request(http.MethodGet, path, nil, "")
		responseBody(t, resp)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != want {
			t.Errorf("%s signed out: status %d, Location %q; want 303 to %q", path, resp.StatusCode, resp.Header.Get("Location"), want)
		}
	}
	// Signing in from there opens the videos page; a ?next= naming a media
	// file itself is never followed.
	for next, want := range map[string]string{
		"/help/tutorials":                      "/help/tutorials",
		"/help/tutorials/media/01-welcome.mp4": "/?login_fallback=1",
	} {
		form := url.Values{"email": {s.cfg.AdminEmail}, "password": {testAdminPassword}, "next": {next}}
		resp := s.request(http.MethodPost, "/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
		responseBody(t, resp)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != want {
			t.Errorf("sign-in with next=%s: status %d, Location %q; want 303 to %q", next, resp.StatusCode, resp.Header.Get("Location"), want)
		}
	}
}

func TestTutorialsPageListsVideosAndChapters(t *testing.T) {
	s := tutorialsServer(t, tutorialsFixture(t))
	resp := s.request(http.MethodGet, "/help/tutorials", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	// The list: one compact row a video, no player, chapters or bullets.
	mustContain(t, "setup videos page", body,
		"<h1>Help videos</h1>",
		"Welcome and first sign-in", "Company rules",
		"How the first administrator signs in.",
		`href="/help/tutorials?series=setup&amp;v=02" data-id="02"`,
		`/help/tutorials/media/01-welcome.jpg`,
		`<span class="tut-row-len">5:36</span>`,
		`data-key="01-1"`,
	)
	mustNotContain(t, "setup videos page", body, "<video", "Introduction", "Sign in for the first time")
	// The player, opened by ?v=.
	resp = s.request(http.MethodGet, "/help/tutorials?v=01", nil, "")
	requireStatus(t, resp, http.StatusOK)
	player := responseBody(t, resp)
	mustContain(t, "video 01 player", player,
		"Introduction", "The home screen",
		`data-start="72.392"`, `>1:12<`,
		`/help/tutorials/media/01-welcome.mp4`,
		`/help/tutorials/media/01-welcome.vtt`,
		`/help/tutorials/media/01-welcome.jpg`,
		"Sign in for the first time", "Changed the first password",
		"5 min 36 s",
		`href="/help/tutorials?series=setup&amp;v=02"><small>Next →</small>`,
	)
	if n := strings.Count(player, "<video"); n != 1 {
		t.Fatalf("player page has %d videos, want 1", n)
	}
	mustContain(t, "video 02 player", s.get("/help/tutorials?v=02"), "Request numbering")
	// The page's script is a versioned release asset, never inline.
	mustContain(t, "setup videos page", body, `src="/static/tutorials.js`)
	if strings.Contains(body, "No help videos yet") {
		t.Fatal("a folder with videos showed the empty state")
	}
	// The sidebar links to the page and marks it as the current one.
	mustContain(t, "setup videos page", body, `href="/help/tutorials"`, "Help videos")
}

func TestTutorialsPageEmptyStateForMissingOrEmptyFolder(t *testing.T) {
	for name, dir := range map[string]string{
		"missing":   filepath.Join(t.TempDir(), "no-such-folder"),
		"empty":     t.TempDir(),
		"unset":     "",
		"only junk": tutorialsJunkFolder(t),
	} {
		t.Run(name, func(t *testing.T) {
			s := tutorialsServer(t, dir)
			resp := s.request(http.MethodGet, "/help/tutorials", nil, "")
			requireStatus(t, resp, http.StatusOK)
			body := responseBody(t, resp)
			mustContain(t, "empty setup videos page", body, "<h1>Help videos</h1>", "No help videos yet")
			mustNotContain(t, "empty setup videos page", body, "<video")
		})
	}
}

// tutorialsJunkFolder holds files the page must ignore: a JSON whose name is
// outside the pattern, and a stems folder.
func tutorialsJunkFolder(t *testing.T) string {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.json"), []byte(`{"title":"Notes"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "stems"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTutorialsPageSkipsBadJSON(t *testing.T) {
	dir := tutorialsFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "03-broken.json"), []byte(`{"title": "Broken`), 0o644); err != nil {
		t.Fatal(err)
	}
	// A details file whose video is missing is skipped too.
	if err := os.WriteFile(filepath.Join(dir, "04-no-video.json"), []byte(`{"title":"No video here"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := tutorialsServer(t, dir)
	resp := s.request(http.MethodGet, "/help/tutorials", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "setup videos page", body, "Welcome and first sign-in", "Company rules")
	mustNotContain(t, "setup videos page", body, "Broken", "No video here", `data-id="03"`, `data-id="04"`)
}

func TestTutorialsMediaRefusesNamesOutsideTheAllowlist(t *testing.T) {
	dir := tutorialsFixture(t)
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("TOP-SECRET-OUTSIDE"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A file beside the videos that has the right shape of name but is not
	// media, a stems file, a link that leads out of the folder, and a folder
	// named like a video.
	if err := os.WriteFile(filepath.Join(dir, "01-welcome.txt"), []byte("TOP-SECRET-TXT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "stems"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stems", "01-welcome.mp4"), []byte("TOP-SECRET-STEM"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "05-escape.mp4")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "06-folder.mp4"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := tutorialsServer(t, dir)
	for _, name := range []string{
		"01-welcome.json",
		"01-welcome.txt",
		"01-welcome.MP4",
		"01-Welcome.mp4",
		"1-welcome.mp4",
		"01_welcome.mp4",
		"01-welcome.mp4.txt",
		"..%2F01-welcome.txt",
		"%2e%2e%2f%2e%2e%2fsecret.txt",
		"..%2f..%2f..%2fetc%2fpasswd",
		"stems%2F01-welcome.mp4",
		"stems/01-welcome.mp4",
		"05-escape.mp4",
		"06-folder.mp4",
		"",
	} {
		resp := s.request(http.MethodGet, "/help/tutorials/media/"+name, nil, "")
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("media %q: status %d, want 404", name, resp.StatusCode)
		}
		if strings.Contains(body, "TOP-SECRET") || strings.Contains(body, `"title"`) {
			t.Errorf("media %q leaked a file: %q", name, body)
		}
	}
	// A path that walks up is cleaned by the router and never reaches a file.
	resp := s.request(http.MethodGet, "/help/tutorials/media/../media/01-welcome.txt", nil, "")
	if body := responseBody(t, resp); strings.Contains(body, "TOP-SECRET") {
		t.Fatalf("a dot-dot path leaked a file: %q", body)
	}
}

func TestTutorialsMediaServesContentTypesAndHeaders(t *testing.T) {
	s := tutorialsServer(t, tutorialsFixture(t))
	for name, want := range map[string]string{
		"01-welcome.mp4": "video/mp4",
		"01-welcome.vtt": "text/vtt; charset=utf-8",
		"01-welcome.jpg": "image/jpeg",
	} {
		resp := s.request(http.MethodGet, "/help/tutorials/media/"+name, nil, "")
		requireStatus(t, resp, http.StatusOK)
		responseBody(t, resp)
		if got := resp.Header.Get("Content-Type"); got != want {
			t.Errorf("%s Content-Type = %q, want %q", name, got, want)
		}
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s X-Content-Type-Options = %q, want nosniff", name, got)
		}
		// Like every other signed-in response, media is never stored
		// (MINOR 8); seeking still works through Range requests.
		if got := resp.Header.Get("Cache-Control"); got != "private, no-store" {
			t.Errorf("%s Cache-Control = %q, want private, no-store", name, got)
		}
		if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
			t.Errorf("%s Accept-Ranges = %q, want bytes", name, got)
		}
	}
}

func TestTutorialsMediaAnswersRangeRequests(t *testing.T) {
	s := tutorialsServer(t, tutorialsFixture(t))
	req, err := http.NewRequest(http.MethodGet, s.server.URL+"/help/tutorials/media/01-welcome.mp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=100-199")
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range status = %d, want 206", resp.StatusCode)
	}
	if got, want := resp.Header.Get("Content-Range"), "bytes 100-199/"+strconv.Itoa(len(tutorialsVideoBytes)); got != want {
		t.Fatalf("Content-Range = %q, want %q", got, want)
	}
	if body != string(tutorialsVideoBytes[100:200]) {
		t.Fatalf("Range body = %q, want bytes 100-199", body)
	}
}

func TestTutorialsMediaIsNeverGzipped(t *testing.T) {
	s := tutorialsServer(t, tutorialsFixture(t))
	req, err := http.NewRequest(http.MethodGet, s.server.URL+"/help/tutorials/media/01-welcome.mp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" {
		t.Fatalf("mp4 Content-Encoding = %q, want none", enc)
	}
	if string(raw) != string(tutorialsVideoBytes) {
		t.Fatal("mp4 body was changed on the way out")
	}
}

// The media handler extends its write deadline through the middleware chain;
// that only works if every wrapping writer exposes Unwrap.
func TestTutorialsWriteDeadlineReachesTheConnection(t *testing.T) {
	a := &App{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var got error = errNotCalled
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
	})
	server := httptest.NewServer(a.httpObservability(a.gzipResponses(inner)))
	defer server.Close()
	resp, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != nil {
		t.Fatalf("SetWriteDeadline through the middleware = %v, want nil", got)
	}
}

// errNotCalled marks a handler the test server never reached.
var errNotCalled = &os.PathError{Op: "test", Path: "handler", Err: os.ErrInvalid}

func TestTutorialsNavLinkForEverySignedInUser(t *testing.T) {
	for _, perms := range []store.PermissionSet{store.NewPermissionSet(nil, nil), adminPerms()} {
		found := false
		for _, group := range buildShell(perms) {
			for _, item := range group.Items {
				if item.Href == "/help/tutorials" && item.Label == "Help videos" {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("Help videos missing from the sidebar for %v", perms)
		}
	}
	// The Administration area on the admin's Home links to the videos too.
	s := newAppTestServer(t)
	s.loginAdmin()
	mustContain(t, "admin home", s.get("/"), `href="/help/tutorials"><span class="al-main"><b>Help videos</b>`)
	if got := activeNavKey("/help/tutorials"); got != "tutorials" {
		t.Fatalf("active nav key = %q, want tutorials", got)
	}
}

// Chapters are listed by start time whatever order the .json has them in;
// starts and durations outside 0-24 h are skipped; text from the .json is
// cleaned with store.CleanLine (MINOR 6).
func TestTutorialsChaptersSortedClampedAndCleaned(t *testing.T) {
	dir := t.TempDir()
	tutorialsWriteVideo(t, dir, "01-welcome", map[string]any{
		"title":    "Welcome‮ and \u0000first\tsign-in",
		"summary":  "How the  first​ administrator\nsigns in.",
		"bullets":  []string{"Sign in‭ now", "​"},
		"recap":    []string{"⁦Done⁩"},
		"duration": 90000,
		"chapters": []map[string]any{
			{"title": "Third", "start": 200},
			{"title": "First", "start": 0},
			{"title": "Too late", "start": 86401},
			{"title": "Negative", "start": -1},
			{"title": "​⁠", "start": 50},
			{"title": "Second‮ part", "start": 72.5},
			{"title": "Last second of the day", "start": 86400},
		},
	})
	// A title that is invisible once cleaned counts as no title.
	tutorialsWriteVideo(t, dir, "02-blank", map[string]any{"title": "​‮"})
	s := tutorialsServer(t, dir)
	resp := s.request(http.MethodGet, "/help/tutorials?v=01", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "setup videos page", body,
		"Welcome and first sign-in", "How the first administrator signs in.",
		"Sign in now", ">Done<", "Second part")
	mustNotContain(t, "setup videos page", body,
		"‮", "‭", "⁦", "​", "\x00",
		"Too late", "Negative", `data-start="-1"`, `data-start="86401"`,
		"1500 min", `data-id="02"`)
	first := strings.Index(body, ">First<")
	second := strings.Index(body, ">Second part<")
	third := strings.Index(body, ">Third<")
	last := strings.Index(body, ">Last second of the day<")
	if first < 0 || second < 0 || third < 0 || last < 0 || !(first < second && second < third && third < last) {
		t.Fatalf("chapters not in start order: First %d, Second %d, Third %d, Last %d", first, second, third, last)
	}
	if got := strings.Count(body, `<button type="button" data-start=`); got != 4 {
		t.Fatalf("chapter buttons = %d, want 4", got)
	}
}

// When FERVID_TUTORIALS_DIR names a folder that is missing or cannot be read,
// the page shows only "No help videos yet", so start-up says why in the log
// (MINOR 1). A usable folder is not warned about, and neither is the default
// (data/tutorials, used when the variable is unset) even when it is missing.
func TestTutorialsStartupWarnsAboutAnUnusableFolder(t *testing.T) {
	notAFolder := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notAFolder, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	type tutorialsDirCase struct {
		name, dir string
		set, warn bool
	}
	defaultDir := filepath.Join("data", "tutorials")
	if _, err := os.Stat(defaultDir); err == nil {
		t.Fatalf("%s exists beside the test; the unset case needs it missing", defaultDir)
	}
	cases := []tutorialsDirCase{
		{"missing", filepath.Join(t.TempDir(), "no-such-folder"), true, true},
		{"not a folder", notAFolder, true, true},
		{"empty", t.TempDir(), true, false},
		{"with videos", tutorialsFixture(t), true, false},
		// Unset: config.Load falls back to data/tutorials, which is missing here.
		{"unset, default missing", defaultDir, false, false},
	}
	if os.Geteuid() != 0 {
		cases = append(cases, tutorialsDirCase{"unreadable", locked, true, true})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logged strings.Builder
			was := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
			defer slog.SetDefault(was)
			newAppTestServer(t, func(cfg *config.Config) { cfg.TutorialsDir, cfg.TutorialsDirSet = tc.dir, tc.set })
			out := logged.String()
			warned := strings.Contains(out, "setup videos folder cannot be read")
			if warned != tc.warn {
				t.Fatalf("warned = %v, want %v; log: %s", warned, tc.warn, out)
			}
			if tc.warn && (!strings.Contains(out, "FERVID_TUTORIALS_DIR="+tc.dir) || !strings.Contains(out, "level=WARN")) {
				t.Fatalf("warning does not name the folder: %s", out)
			}
		})
	}
}

// A Flush through http.NewResponseController on a gzip-wrapped response
// must neither corrupt the body nor be lost (MINOR 9): flushed before the
// first byte, the headers must still say how the body is encoded; flushed
// mid-body, the client must get what was written so far.
func TestTutorialsGzipFlushThroughResponseController(t *testing.T) {
	a := &App{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	clientRead := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rc := http.NewResponseController(w)
		if r.URL.Path == "/early" {
			if err := rc.Flush(); err != nil {
				t.Errorf("early Flush = %v", err)
			}
			_, _ = io.WriteString(w, "hello world")
			return
		}
		_, _ = io.WriteString(w, "hello ")
		if err := rc.Flush(); err != nil {
			t.Errorf("Flush = %v", err)
		}
		select {
		case <-clientRead:
		case <-time.After(5 * time.Second):
			t.Error("the client never received the flushed bytes")
		}
		_, _ = io.WriteString(w, "world")
	})
	server := httptest.NewServer(a.httpObservability(a.gzipResponses(handler)))
	defer server.Close()
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	get := func(path string) *http.Response {
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	decoded := func(resp *http.Response) io.Reader {
		if resp.Header.Get("Content-Encoding") != "gzip" {
			return resp.Body
		}
		zr, err := gzip.NewReader(resp.Body)
		if err != nil {
			t.Fatalf("gzip body: %v", err)
		}
		return zr
	}

	resp := get("/early")
	raw, err := io.ReadAll(decoded(resp))
	resp.Body.Close()
	if err != nil || string(raw) != "hello world" {
		t.Fatalf("early-flushed body = %q (%v), Content-Encoding %q; want hello world",
			raw, err, resp.Header.Get("Content-Encoding"))
	}

	resp = get("/mid")
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		close(clientRead)
		t.Fatalf("Content-Encoding = %q, want gzip", resp.Header.Get("Content-Encoding"))
	}
	body := decoded(resp)
	first := make([]byte, len("hello "))
	got := make(chan error, 1)
	go func() { _, err := io.ReadFull(body, first); got <- err }()
	select {
	case err := <-got:
		close(clientRead)
		if err != nil || string(first) != "hello " {
			t.Fatalf("flushed part = %q (%v), want %q", first, err, "hello ")
		}
	case <-time.After(3 * time.Second):
		close(clientRead)
		t.Fatal("Flush did not send the bytes written so far")
	}
	rest, err := io.ReadAll(body)
	if err != nil || string(rest) != "world" {
		t.Fatalf("rest of body = %q (%v), want world", rest, err)
	}
}

// The media route extends its write deadline through every wrapper the real
// server puts around it (MINOR 10). Served through the app's own handler, a
// wrapper without Unwrap makes the deadline fail, and this test with it.
func TestTutorialsMediaDeadlineThroughTheRealChain(t *testing.T) {
	s := tutorialsServer(t, tutorialsFixture(t))
	logged := &tutorialsLockedLog{}
	s.app.log = slog.New(slog.NewTextHandler(logged, nil))
	for _, gzipped := range []bool{false, true} {
		req, err := http.NewRequest(http.MethodGet, s.server.URL+"/help/tutorials/media/01-welcome.vtt", nil)
		if err != nil {
			t.Fatal(err)
		}
		if gzipped {
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		resp, err := s.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		responseBody(t, resp)
		requireStatus(t, resp, http.StatusOK)
	}
	if out := logged.String(); strings.Contains(out, "write deadline not extended") {
		t.Fatalf("the media route could not extend its write deadline: %s", out)
	}
}

// tutorialsLockedLog collects log output written from request goroutines.
type tutorialsLockedLog struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *tutorialsLockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *tutorialsLockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// tutorialsSeriesPlayer is the HTML of video id's player, opened with ?v=.
func tutorialsSeriesPlayer(t *testing.T, s *appTestServer, id string) string {
	t.Helper()
	body := s.get("/help/tutorials?v=" + id)
	start := strings.Index(body, `<section class="card tut-player" id="player"`)
	if start < 0 {
		t.Fatalf("no player for video %s", id)
	}
	end := strings.Index(body[start:], "</section>")
	return body[start : start+end]
}

// tutorialsSeriesCards is the row ids of the list at path, in order.
func tutorialsSeriesCards(t *testing.T, s *appTestServer, path string) []string {
	t.Helper()
	body := s.get(path)
	start := strings.Index(body, `<ol class="tut-list">`)
	if start < 0 {
		return nil
	}
	list := body[start:]
	list = list[:strings.Index(list, "</ol>")]
	var ids []string
	for _, part := range strings.Split(list, `data-id="`)[1:] {
		ids = append(ids, part[:2])
	}
	return ids
}

// Videos are grouped into "Using DOSA day to day" (21-39) and "Setting up
// DOSA for a new company" (the rest), unless the .json names the series. The
// using series is the first tab; previous and next stay within a series; the
// setup checklist belongs to the setup series only.
func TestTutorialsSeriesGrouping(t *testing.T) {
	dir := tutorialsFixture(t) // 01 and 02: setup by number
	for stem, meta := range map[string]map[string]any{
		"03-raise-a-request": {"title": "Raise a request", "series": "using"}, // named: using, though 03
		"20-between":         {"title": "Between the ranges", "series": "using"},
		"21-approve":         {"title": "Approve a request"},                      // using by number
		"22-pay":             {"title": "Pay a request"},                          // using by number
		"23-setup-extra":     {"title": "An extra setup step", "series": "setup"}, // named: setup, though 23
		"40-beyond":          {"title": "Beyond the ranges"},                      // setup by default
		// Any other value counts as none, like the free-text title the
		// first videos carry: 24 is using by number, 04 setup by number.
		"24-unknown-series": {"title": "Unknown series", "series": "daily"},
		"04-older-video":    {"title": "An older video", "series": "Setting up Fervid Budget for a new company"},
	} {
		tutorialsWriteVideo(t, dir, stem, meta)
	}
	s := tutorialsServer(t, dir)
	body := s.get("/help/tutorials")
	using := strings.Index(body, `href="/help/tutorials?series=using" class="is-active" aria-current="page">Day to day <span class="n">5</span>`)
	setup := strings.Index(body, `href="/help/tutorials?series=setup">Setup <span class="n">5</span>`)
	if using < 0 || setup < 0 || using > setup {
		t.Fatalf("series tabs: using at %d, setup at %d; want both, using first and selected", using, setup)
	}
	mustContain(t, "default tab", body, `<h2 id="tut-series-h" class="tut-series-h">Using DOSA day to day</h2>`)
	if got, want := strings.Join(tutorialsSeriesCards(t, s, "/help/tutorials"), ","), "03,20,21,22,24"; got != want {
		t.Errorf("using series rows = %s, want %s", got, want)
	}
	if got, want := strings.Join(tutorialsSeriesCards(t, s, "/help/tutorials?series=setup"), ","), "01,02,04,23,40"; got != want {
		t.Errorf("setup series rows = %s, want %s", got, want)
	}

	// Previous and next never cross from one series to the other.
	for id, want := range map[string][2]string{ // [prev, next]; "" is none
		"03": {"", "20"}, "22": {"21", "24"}, "24": {"22", ""},
		"01": {"", "02"}, "02": {"01", "04"}, "04": {"02", "23"}, "40": {"23", ""},
	} {
		player := tutorialsSeriesPlayer(t, s, id)
		for i, label := range []string{"← Previous", "Next →"} {
			link := ""
			if at := strings.Index(player, "<small>"+label+"</small>"); at >= 0 {
				before := player[:at]
				link = before[strings.LastIndex(before, `v=`)+len(`v=`):][:2]
			}
			if link != want[i] {
				t.Errorf("video %s %s = %q, want %q", id, label, link, want[i])
			}
		}
	}
	// A number outside its series' range keeps its own number (03, 20, 23,
	// 40), and Of counts up to the highest.
	mustContain(t, "video 03 player", tutorialsSeriesPlayer(t, s, "03"), `Using DOSA day to day · <span class="nowrap">Video 3 of 20</span>`, `href="/help/tutorials?series=using">← All Day to day videos`)
	mustContain(t, "video 22 player", tutorialsSeriesPlayer(t, s, "22"), `Using DOSA day to day · <span class="nowrap">Video 2 of 20</span>`)
	mustContain(t, "video 40 player", tutorialsSeriesPlayer(t, s, "40"), `Setting up DOSA for a new company · <span class="nowrap">Video 40 of 40</span>`, `href="/help/tutorials?series=setup">← All Setup videos`)

	// Video 03 has checklist steps by number, but it is in the using series.
	checklist := s.get("/help/tutorials?series=setup")
	mustContain(t, "setup checklist", checklist, `data-key="01-1"`, `data-key="02-1"`, `data-key="04-1"`)
	mustNotContain(t, "setup checklist", checklist, `data-key="03-1"`)
	mustNotContain(t, "using tab", body, `id="checklist"`)
}

// A series with no videos has no tab, and with no setup videos there is no
// setup checklist.
func TestTutorialsSeriesOnlyUsing(t *testing.T) {
	dir := t.TempDir()
	tutorialsWriteVideo(t, dir, "21-approve", map[string]any{"title": "Approve a request"})
	s := tutorialsServer(t, dir)
	resp := s.request(http.MethodGet, "/help/tutorials", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "help videos page", body, "Using DOSA day to day", "Approve a request", `Day to day <span class="n">1</span>`)
	mustNotContain(t, "help videos page", body, "Setting up DOSA for a new company", "series=setup", `id="checklist"`, "No help videos yet")
	// One page layout wrapper only, not a second grid nested in it.
	if n := strings.Count(body, `class="tutorials"`); n != 1 {
		t.Errorf(`class="tutorials" appears %d times, want 1`, n)
	}
	// Asking for the missing series shows the one there is.
	mustContain(t, "help videos page", s.get("/help/tutorials?series=setup"), "Approve a request")
}

// A video's place is counted from its series' first number (01 and 21 are
// video 1), as the recording shows it, even when some videos are missing
// from the folder. Players name the series.
func TestTutorialsPositionFollowsTheNumber(t *testing.T) {
	dir := t.TempDir()
	for stem, title := range map[string]string{
		"21-raise": "Raise a request", "24-pay": "Pay a request",
		"01-welcome": "Welcome", "02-rules": "Company rules", "05-budgets": "Budgets",
	} {
		tutorialsWriteVideo(t, dir, stem, map[string]any{"title": title})
	}
	s := tutorialsServer(t, dir)
	for id, want := range map[string]string{
		"21": `Using DOSA day to day · <span class="nowrap">Video 1 of 4</span>`,
		"24": `Using DOSA day to day · <span class="nowrap">Video 4 of 4</span>`,
		"01": `Setting up DOSA for a new company · <span class="nowrap">Video 1 of 5</span>`,
		"05": `Setting up DOSA for a new company · <span class="nowrap">Video 5 of 5</span>`,
	} {
		mustContain(t, "video "+id+" player", tutorialsSeriesPlayer(t, s, id), want)
	}
	mustContain(t, "video 21 player", tutorialsSeriesPlayer(t, s, "21"), "<span>4. Pay a request</span>")
	mustContain(t, "using rows", s.get("/help/tutorials"), `<span class="tut-row-n">4</span>`)
	mustNotContain(t, "using rows", s.get("/help/tutorials"), `<span class="tut-row-n">2</span>`)
	mustContain(t, "setup rows", s.get("/help/tutorials?series=setup"), `<span class="tut-row-n">5</span>`)
}

// Setup videos without checklist steps (here 10 and 40) give no checklist
// and no link to one, rather than "0 of 0 steps done".
func TestTutorialsNoChecklistWithoutSteps(t *testing.T) {
	dir := t.TempDir()
	tutorialsWriteVideo(t, dir, "10-extra", map[string]any{"title": "An extra step"})
	tutorialsWriteVideo(t, dir, "40-beyond", map[string]any{"title": "Beyond the ranges"})
	s := tutorialsServer(t, dir)
	body := s.get("/help/tutorials?series=setup")
	mustContain(t, "help videos page", body, "Setting up DOSA for a new company", "An extra step")
	mustNotContain(t, "help videos page", body, `id="checklist"`, `href="#checklist"`, `id="tut-progress"`)
}

// tutorialsRolesFolder holds day-to-day videos 21 (requesters), 22
// (approvers), 25 (approvers and finance), 28 (everyone) and 39 (no
// audience: All only), and setup video 01.
func tutorialsRolesFolder(t *testing.T) *appTestServer {
	t.Helper()
	dir := t.TempDir()
	for stem, title := range map[string]string{
		"21-raise": "Raising a request", "22-approve": "Approving requests",
		"25-grid": "The variance grid", "28-search": "Finding anything",
		"39-extra": "An extra video", "01-welcome": "Welcome",
	} {
		tutorialsWriteVideo(t, dir, stem, map[string]any{"title": title, "summary": "About " + title})
	}
	return tutorialsServer(t, dir)
}

// "Who is it for" narrows the day-to-day list on the server (?for=), each
// chip counting its videos; a number with no audience is under All only.
func TestTutorialsWhoIsItForFilter(t *testing.T) {
	s := tutorialsRolesFolder(t)
	for path, want := range map[string]string{
		"/help/tutorials": "21,22,25,28,39",
		"/help/tutorials?series=using&for=requesters":    "21,28",
		"/help/tutorials?series=using&for=approvers":     "22,25,28",
		"/help/tutorials?series=using&for=accounts":      "28",
		"/help/tutorials?series=using&for=finance":       "25,28",
		"/help/tutorials?series=using&for=nobody":        "21,22,25,28,39", // unknown: All
		"/help/tutorials?series=setup&for=approvers":     "01",             // setup is never narrowed
		"/help/tutorials?series=using&q=APPROV":          "22",
		"/help/tutorials?series=using&for=finance&q=the": "25",
		"/help/tutorials?series=using&q=nothing+like+it": "",
	} {
		if got := strings.Join(tutorialsSeriesCards(t, s, path), ","); got != want {
			t.Errorf("%s rows = %q, want %q", path, got, want)
		}
	}
	body := s.get("/help/tutorials?series=using&for=approvers")
	mustContain(t, "approvers chip", body,
		`<nav class="tut-for" aria-label="Who is it for">`,
		`<a class="tut-chip is-active" href="/help/tutorials?for=approvers&amp;series=using" aria-current="page">Approvers <span class="n">3</span></a>`,
		`<a class="tut-chip" href="/help/tutorials?series=using">All <span class="n">5</span></a>`,
		`Finance &amp; admins <span class="n">2</span>`,
		`3 of 5 videos shown`,
		// Rows open the player keeping the filter.
		`href="/help/tutorials?for=approvers&amp;series=using&amp;v=22"`,
		// The search keeps the filter.
		`<input type="hidden" name="for" value="approvers">`)
	mustNotContain(t, "setup tab", s.get("/help/tutorials?series=setup"), `class="tut-for"`)
	// A search with no match says so and offers the whole series.
	mustContain(t, "no match", s.get("/help/tutorials?series=using&q=zzz"), "No videos match.", `href="/help/tutorials?series=using">Show all Day to day videos`)
	// Tabs keep the search and count its matches.
	mustContain(t, "search tabs", s.get("/help/tutorials?q=welcome"), `href="/help/tutorials?q=welcome&amp;series=setup">Setup <span class="n">1</span>`, `Day to day <span class="n">0</span>`)
}

// The player is its own view (?v=): one video, its series' list beside it
// with the video marked, and a back link to the same tab, filter and search.
func TestTutorialsPlayerViewKeepsTheList(t *testing.T) {
	s := tutorialsRolesFolder(t)
	body := s.get("/help/tutorials?series=using&for=approvers&q=r&v=25")
	mustContain(t, "player", body,
		`<h2 id="tut-title">The variance grid</h2>`,
		`<a class="tut-back" href="/help/tutorials?for=approvers&amp;q=r&amp;series=using">← All Day to day videos</a>`,
		`href="/help/tutorials?for=approvers&amp;q=r&amp;series=using&amp;v=25" data-id="25" aria-current="true"`,
		`href="/help/tutorials?for=approvers&amp;q=r&amp;series=using&amp;v=22"><small>← Previous</small>`,
		`aria-current="page">Day to day`)
	if n := strings.Count(body, "<video"); n != 1 {
		t.Fatalf("player page has %d videos, want 1", n)
	}
	if got := strings.Join(tutorialsSeriesCards(t, s, "/help/tutorials?series=using&for=approvers&q=r&v=25"), ","); got != "22,25" {
		t.Errorf("list beside the player = %q, want 22,25", got)
	}
	// ?v= picks the tab; an unknown video shows the list.
	mustContain(t, "setup player", s.get("/help/tutorials?v=01"), `aria-current="page">Setup`, `<h2 id="tut-title">Welcome</h2>`)
	mustNotContain(t, "unknown video", s.get("/help/tutorials?v=99"), "<video", `id="tut-title"`)
}

// The setup checklist is folded away (<details>), its summary giving the
// number of steps; its headings open each video's player.
func TestTutorialsChecklistIsFolded(t *testing.T) {
	s := tutorialsServer(t, tutorialsFixture(t))
	body := s.get("/help/tutorials?series=setup")
	mustContain(t, "setup checklist", body,
		`<details class="card tut-checklist" id="checklist">`,
		`<summary><span class="tut-check-title">Your setup checklist</span> <span class="tut-progress" id="tut-progress" aria-live="polite">5 steps</span></summary>`,
		`<a href="/help/tutorials?series=setup&amp;v=02">Video 2 · Company rules</a>`)
	mustNotContain(t, "setup checklist", body, `<details class="card tut-checklist" id="checklist" open`)
}

// Search text is cleaned, capped and escaped wherever it is shown.
func TestTutorialsSearchIsEscaped(t *testing.T) {
	s := tutorialsRolesFolder(t)
	body := s.get("/help/tutorials?series=using&q=" + url.QueryEscape(`"><script>x</script>`+strings.Repeat("y", 200)))
	mustNotContain(t, "search", body, "<script>x", strings.Repeat("y", 81))
	mustContain(t, "search", body, `value="&#34;&gt;&lt;script&gt;x&lt;/script&gt;`, "No videos match.")
}
