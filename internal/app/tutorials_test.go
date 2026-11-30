package app

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

func TestTutorialsPageListsVideosAndChapters(t *testing.T) {
	s := tutorialsServer(t, tutorialsFixture(t))
	resp := s.request(http.MethodGet, "/help/tutorials", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "setup videos page", body,
		"<h1>Setup videos</h1>",
		"Welcome and first sign-in", "Company rules",
		"How the first administrator signs in.",
		"Introduction", "The home screen", "Request numbering",
		`data-start="72.392"`, `>1:12<`,
		`id="01"`, `href="#02"`,
		`/help/tutorials/media/01-welcome.mp4`,
		`/help/tutorials/media/01-welcome.vtt`,
		`/help/tutorials/media/01-welcome.jpg`,
		"Sign in for the first time", "Changed the first password",
		"5 min 36 s",
		`data-key="01-1"`,
	)
	// The page's script is a versioned release asset, never inline.
	mustContain(t, "setup videos page", body, `src="/static/tutorials.js`)
	if strings.Contains(body, "No setup videos yet") {
		t.Fatal("a folder with videos showed the empty state")
	}
	// The sidebar links to the page and marks it as the current one.
	mustContain(t, "setup videos page", body, `href="/help/tutorials"`, "Setup videos")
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
			mustContain(t, "empty setup videos page", body, "<h1>Setup videos</h1>", "No setup videos yet")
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
	mustNotContain(t, "setup videos page", body, "Broken", "No video here", `id="03"`, `id="04"`)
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
		if got := resp.Header.Get("Cache-Control"); !strings.HasPrefix(got, "private") || strings.Contains(got, "no-store") {
			t.Errorf("%s Cache-Control = %q, want a private cache", name, got)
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
				if item.Href == "/help/tutorials" && item.Label == "Setup videos" {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("Setup videos missing from the sidebar for %v", perms)
		}
	}
	// The Administration area on the admin's Home links to the videos too.
	s := newAppTestServer(t)
	s.loginAdmin()
	mustContain(t, "admin home", s.get("/"), `href="/help/tutorials"><span class="al-main"><b>Setup videos</b>`)
	if got := activeNavKey("/help/tutorials"); got != "tutorials" {
		t.Fatalf("active nav key = %q, want tutorials", got)
	}
}
