package app

// The Help videos page (/help/tutorials) and its media. The videos live in a
// folder on disk (FERVID_TUTORIALS_DIR), never in the binary or in git:
// scripts/ops/sync-tutorials.sh copies them to the server. Each video is four
// files sharing one name, NN-slug: the .mp4, its .vtt captions, a .jpg poster
// and a .json with its title, summary, bullets, recap, duration and chapters.
// Any signed-in user may watch them; no permission is needed.
//
// The page shows two series (tutorialSeriesOf): "Using DOSA day to day"
// (videos 21-39) and "Setting up DOSA for a new company" (01-19). A .json
// may name its series ("series": "using" or "setup"); without one, the
// number decides, and 20 or 40 and above count as setup.
//
// Everything is chosen by the address, so the page works without
// JavaScript: ?series= picks the tab (the first series by default), ?for=
// narrows the day-to-day list to one kind of user (tutorialAudience), ?q=
// keeps the titles that contain the text, and ?v=NN shows that video's
// player beside its series' list. Every link keeps the tab, ?for= and ?q=,
// so "All videos" returns to the same list.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// tutorialMediaName is the only shape of file name the media route serves:
// two digits, a lower-case slug, and one of the three media extensions. It
// has no slash or dot-dot, so a name cannot leave the folder.
var tutorialMediaName = regexp.MustCompile(`^\d{2}-[a-z0-9-]+\.(mp4|vtt|jpg)$`)

// tutorialDetailsName is the shape of a video's details file.
var tutorialDetailsName = regexp.MustCompile(`^\d{2}-[a-z0-9-]+\.json$`)

// tutorialMediaTypes is the Content-Type of each served extension.
var tutorialMediaTypes = map[string]string{
	".mp4": "video/mp4",
	".vtt": "text/vtt; charset=utf-8",
	".jpg": "image/jpeg",
}

// Bounds on what the page reads, so a folder with something unexpected in it
// cannot make the page slow or huge.
const (
	tutorialsMaxEntries   = 500       // folder entries looked at
	tutorialsMaxVideos    = 50        // videos listed
	tutorialDetailsMaxLen = 256 << 10 // bytes of one .json
	tutorialMaxListItems  = 50        // chapters, bullets or recap lines per video
)

// tutorialMaxSeconds bounds a video's duration and its chapter starts (24 h);
// anything outside 0 to this is not believed and is left out.
const tutorialMaxSeconds = 24 * 60 * 60

// tutorialMediaDeadline is how long one media response may take to send. The
// server's WriteTimeout (2 minutes) would cut off a long video watched over a
// slow line, or one paused while the browser is still reading it.
const tutorialMediaDeadline = 30 * time.Minute

// tutorialSeriesList is the page's series, in the order shown. First is the
// number of the series' first video: the recordings count from it on screen
// ("Video 4 of 8" is 24 in the using series). Short names the series on
// a video card.
var tutorialSeriesList = []struct {
	Key, Title, Short string
	First             int
}{
	{"using", "Using DOSA day to day", "Day to day", 21},
	{"setup", "Setting up DOSA for a new company", "Setup", 1},
}

// tutorialSeriesOf is the series a video belongs to: the one its .json
// names, else "using" for 21-39 and "setup" for every other number. Only
// "using" and "setup" name a series. Any other value counts as none: the
// videos made before the two series carry a free-text title there
// ("Setting up Fervid Budget for a new company").
func tutorialSeriesOf(n int, declared string) string {
	switch {
	case declared == "using" || declared == "setup":
		return declared
	case n >= 21 && n <= 39:
		return "using"
	}
	return "setup"
}

// tutorialChecklist is the setup checklist under the videos: what the viewer
// does in their own Fervid Budget after each video, by video number. It
// follows tests/tutorials/make-hub.py.
var tutorialChecklist = map[int][]string{
	1: {"Sign in with the web address and first password you were given",
		"Change the first password to one of your own"},
	2: {"Set how request numbers look",
		"Decide whether every request needs a supporting document",
		"Choose the payment modes your company uses"},
	3: {"Add each person with the right role",
		"Give every requester someone to approve their requests"},
	4: {"Create your projects",
		"Add the expense heads under each project"},
	5: {"Enter a monthly budget for each expense head"},
	6: {"Add your vendors",
		"Enter each vendor's bank details"},
	7: {"Add any recoverable categories your company needs",
		"Fill in the email settings and decide who is told, and when"},
	8: {"Raise a first request",
		"Approve it",
		"Pay it, and see it counted against the budget"},
}

// tutorialRoles are the "Who is it for" filters on the day-to-day series,
// in the order shown. Key is the ?for= value.
var tutorialRoles = []struct{ Key, Label string }{
	{"requesters", "Requesters"},
	{"approvers", "Approvers"},
	{"accounts", "Accounts"},
	{"finance", "Finance & admins"},
}

// tutorialEveryone is a video for every kind of user.
var tutorialEveryone = []string{"requesters", "approvers", "accounts", "finance"}

// tutorialAudience is who each day-to-day video is for, by video number,
// from each video's summary. A number not here is listed under "All" only.
var tutorialAudience = map[int][]string{
	21: {"requesters"},
	22: {"approvers"},
	23: {"accounts"},
	24: {"accounts"},
	25: {"approvers", "finance"},
	26: {"finance"},
	27: {"requesters", "accounts"}, // a requester raises the advance; accounts records its return
	28: tutorialEveryone,
	29: {"requesters"},
	30: {"approvers", "accounts"},
	31: {"accounts"},
	32: {"accounts"},
	33: {"accounts", "finance"}, // "for administrators and the Accounts Manager"
	34: {"finance"},
	35: tutorialEveryone,
	36: {"finance"},
}

// tutorialMaxQuery bounds the ?q= search text, in characters.
const tutorialMaxQuery = 80

// TutorialsPage is what /help/tutorials shows. Series is the selected tab,
// its Videos narrowed by For and Query; Total counts the whole series.
// Video, when set, is the one being watched. Roles are the "Who is it for"
// chips (day-to-day series only), the first being "All". Checklist holds
// the setup videos with checklist steps, Steps their number of steps.
type TutorialsPage struct {
	Tabs              []TutorialTab
	Series            TutorialSeries
	Total             int
	For, Query        string
	Roles             []TutorialTab
	Video             *Tutorial
	ListURL, ClearURL string
	Checklist         []Tutorial
	Steps             int
}

// TutorialTab is a series tab or a "Who is it for" chip: a link to that
// list, with how many videos it holds.
type TutorialTab struct {
	Key, Label, URL string
	Count           int
	Current         bool
}

// TutorialSeries is one series of videos, in file-name order. HasChecklist
// is true when one of its videos has setup checklist steps.
type TutorialSeries struct {
	Key, Title   string
	Short        string
	Videos       []Tutorial
	HasChecklist bool
}

// Tutorial is one video as the page shows it.
type Tutorial struct {
	// ID is the two-digit number ("01"), also the page anchor (#01).
	ID string
	N  int
	// Series is "using" or "setup". Pos is the video's number counted from
	// the series' first number (01 and 21 are 1, 24 is 4), as the recording
	// shows it, so a folder missing some videos still matches the video. Of
	// is the highest Pos in the series or its number of videos, if larger.
	Series                  string
	Pos, Of                 int
	Title, Summary          string
	DurationText            string   // "5 min 36 s"
	Length                  string   // "5:36", in the list
	Roles                   []string // tutorialAudience keys
	URL                     string   // this video's player, keeping the list's filters
	Bullets, Recap          []string
	Chapters                []TutorialChapter
	Video, Captions, Poster string // media URLs; Captions and Poster may be ""
	Checklist               []TutorialCheck
	Prev, Next              *TutorialLink
}

// TutorialChapter is one chapter: where it starts, in seconds and as m:ss.
type TutorialChapter struct {
	Title string
	Start string // seconds, for data-start
	Time  string // m:ss, shown
}

// TutorialCheck is one setup checklist step; Key names it in the browser's
// remembered ticks.
type TutorialCheck struct{ Key, Text string }

// TutorialLink is the previous or next video in the same series; Pos is
// its place in that series.
type TutorialLink struct {
	ID, Title, URL string
	Pos            int
}

// tutorialDetails is the part of a video's .json the page reads.
type tutorialDetails struct {
	Title    string                   `json:"title"`
	Series   string                   `json:"series"`
	Summary  string                   `json:"summary"`
	Bullets  []string                 `json:"bullets"`
	Recap    []string                 `json:"recap"`
	Duration float64                  `json:"duration"`
	Chapters []tutorialDetailsChapter `json:"chapters"`
}

// tutorialDetailsChapter is one chapter in a video's .json.
type tutorialDetailsChapter struct {
	Title string  `json:"title"`
	Start float64 `json:"start"`
}

// tutorialsPage lists the help videos by series. A missing or empty folder shows an
// empty state; a folder that cannot be read for any other reason is refused.
func (a *App) tutorialsPage(w http.ResponseWriter, r *http.Request) {
	series, err := a.loadTutorials(r)
	if err != nil {
		a.respondError(w, r, http.StatusInternalServerError, "The help videos could not be read.", err)
		return
	}
	a.render(w, r, "tutorials", PageData{Title: "Help videos", Tutorials: tutorialsView(series, r.URL.Query())})
}

// tutorialsView picks what the page shows from its address (see the top of
// this file); nil when there are no videos. An unknown ?series=, ?for= or
// ?v= is ignored. ?for= applies to the day-to-day series only.
func tutorialsView(all []TutorialSeries, query url.Values) *TutorialsPage {
	if len(all) == 0 {
		return nil
	}
	p := &TutorialsPage{Query: store.CleanLine(query.Get("q"))}
	if utf8.RuneCountInString(p.Query) > tutorialMaxQuery {
		p.Query = string([]rune(p.Query)[:tutorialMaxQuery])
	}
	current := all[0]
	for _, s := range all {
		if s.Key == query.Get("series") {
			current = s
		}
	}
	for _, s := range all {
		for _, video := range s.Videos {
			if video.ID == query.Get("v") {
				current, p.Video = s, &video
			}
		}
	}
	if current.Key == "using" {
		for _, role := range tutorialRoles {
			if role.Key == query.Get("for") {
				p.For = role.Key
			}
		}
	}
	link := func(series, role, v string) string {
		values := url.Values{"series": {series}}
		if role != "" {
			values.Set("for", role)
		}
		if p.Query != "" {
			values.Set("q", p.Query)
		}
		if v != "" {
			values.Set("v", v)
		}
		return "/help/tutorials?" + values.Encode()
	}
	needle := strings.ToLower(p.Query)
	found := func(videos []Tutorial, role string) []Tutorial {
		var out []Tutorial
		for _, video := range videos {
			if strings.Contains(strings.ToLower(video.Title), needle) && (role == "" || slices.Contains(video.Roles, role)) {
				out = append(out, video)
			}
		}
		return out
	}
	for _, s := range all {
		p.Tabs = append(p.Tabs, TutorialTab{Key: s.Key, Label: s.Short, URL: link(s.Key, "", ""),
			Count: len(found(s.Videos, "")), Current: s.Key == current.Key})
	}
	if current.Key == "using" {
		p.Roles = append(p.Roles, TutorialTab{Label: "All", URL: link("using", "", ""),
			Count: len(found(current.Videos, "")), Current: p.For == ""})
		for _, role := range tutorialRoles {
			p.Roles = append(p.Roles, TutorialTab{Key: role.Key, Label: role.Label, URL: link("using", role.Key, ""),
				Count: len(found(current.Videos, role.Key)), Current: p.For == role.Key})
		}
	}
	p.Total = len(current.Videos)
	p.Series = current
	p.Series.Videos = found(current.Videos, p.For)
	for i := range p.Series.Videos {
		p.Series.Videos[i].URL = link(current.Key, p.For, p.Series.Videos[i].ID)
	}
	if p.Video != nil {
		for _, l := range []*TutorialLink{p.Video.Prev, p.Video.Next} {
			if l != nil {
				l.URL = link(current.Key, p.For, l.ID)
			}
		}
	}
	p.ListURL = link(current.Key, p.For, "")
	p.ClearURL = "/help/tutorials?" + url.Values{"series": {current.Key}}.Encode()
	if current.Key == "setup" {
		for _, video := range current.Videos {
			if len(video.Checklist) > 0 {
				video.URL = "/help/tutorials?" + url.Values{"series": {"setup"}, "v": {video.ID}}.Encode()
				p.Checklist = append(p.Checklist, video)
				p.Steps += len(video.Checklist)
			}
		}
	}
	return p
}

// warnIfTutorialsDirUnusable logs, at start-up, a tutorials folder that
// FERVID_TUTORIALS_DIR names but that is missing or unreadable: the page then
// shows only "No help videos yet", with nothing to say the setting is wrong.
// The default folder (variable unset) is not warned about: a server with no
// videos is normal.
func (a *App) warnIfTutorialsDirUnusable() {
	dir := a.cfg.TutorialsDir
	if dir == "" || !a.cfg.TutorialsDirSet {
		return
	}
	root, err := os.OpenRoot(dir)
	if err == nil {
		var f *os.File
		if f, err = root.Open("."); err == nil {
			_, err = f.ReadDir(1)
			if errors.Is(err, io.EOF) {
				err = nil
			}
			f.Close()
		}
		root.Close()
	}
	if err != nil {
		a.log.Warn("setup videos folder cannot be read, so the Help videos page will show none",
			"FERVID_TUTORIALS_DIR", dir, "error", err)
	}
}

// loadTutorials reads the details of every video in the tutorials folder,
// sorted by file name, and groups them into the series that have videos, in
// tutorialSeriesList order. Previous and next stay within a series. A
// details file that cannot be read or parsed, or whose .mp4 is missing, is
// skipped and logged.
func (a *App) loadTutorials(r *http.Request) ([]TutorialSeries, error) {
	if a.cfg.TutorialsDir == "" {
		return nil, nil
	}
	root, err := os.OpenRoot(a.cfg.TutorialsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	entries, err := dir.ReadDir(tutorialsMaxEntries)
	dir.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) == tutorialsMaxEntries {
		a.log.WarnContext(r.Context(), "tutorials folder has too many entries; only some were read",
			"request_id", requestID(r), "limit", tutorialsMaxEntries)
	}
	var names []string
	for _, entry := range entries {
		if tutorialDetailsName.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)

	var videos []Tutorial
	seen := map[string]bool{}
	for _, name := range names {
		if len(videos) == tutorialsMaxVideos {
			a.log.WarnContext(r.Context(), "too many setup videos; the rest are not listed",
				"request_id", requestID(r), "limit", tutorialsMaxVideos)
			break
		}
		video, err := readTutorial(root, name)
		if err == nil && seen[video.ID] {
			err = fmt.Errorf("another video already has number %s", video.ID)
		}
		if err != nil {
			a.log.WarnContext(r.Context(), "setup video skipped",
				"request_id", requestID(r), "file", name, "error", err)
			continue
		}
		seen[video.ID] = true
		videos = append(videos, video)
	}
	var series []TutorialSeries
	for _, s := range tutorialSeriesList {
		group := TutorialSeries{Key: s.Key, Title: s.Title, Short: s.Short}
		for _, video := range videos {
			if video.Series == s.Key {
				group.Videos = append(group.Videos, video)
			}
		}
		list := group.Videos
		of := len(list)
		for i := range list {
			list[i].Pos = tutorialPos(list[i].N, s.First)
			of = max(of, list[i].Pos)
			group.HasChecklist = group.HasChecklist || len(list[i].Checklist) > 0
		}
		for i := range list {
			list[i].Of = of
		}
		for i := range list {
			if i > 0 {
				list[i].Prev = &TutorialLink{ID: list[i-1].ID, Pos: list[i-1].Pos, Title: list[i-1].Title}
			}
			if i+1 < len(list) {
				list[i].Next = &TutorialLink{ID: list[i+1].ID, Pos: list[i+1].Pos, Title: list[i+1].Title}
			}
		}
		if len(list) > 0 {
			series = append(series, group)
		}
	}
	return series, nil
}

// tutorialPos is video n's place in a series whose first video is first: 1
// for the first. A number below first (a .json that names a series its
// number is not in) keeps its own number.
func tutorialPos(n, first int) int {
	if n < first {
		return n
	}
	return n - first + 1
}

// readTutorial reads and checks one details file (name matches
// tutorialDetailsName). Its video must be in the folder beside it.
func readTutorial(root *os.Root, name string) (Tutorial, error) {
	stem := strings.TrimSuffix(name, ".json")
	id := stem[:2]
	n, err := strconv.Atoi(id)
	if err != nil {
		return Tutorial{}, err
	}
	body, err := readSmallRegularFile(root, name, tutorialDetailsMaxLen)
	if err != nil {
		return Tutorial{}, err
	}
	var details tutorialDetails
	if err := json.Unmarshal(body, &details); err != nil {
		return Tutorial{}, err
	}
	title := store.CleanLine(details.Title)
	if title == "" {
		return Tutorial{}, errors.New("it has no title")
	}
	series := tutorialSeriesOf(n, details.Series)
	if !isRegularFile(root, stem+".mp4") {
		return Tutorial{}, errors.New("its .mp4 is missing")
	}
	video := Tutorial{
		ID: id, N: n, Series: series, Title: title, Summary: store.CleanLine(details.Summary),
		Bullets: capList(details.Bullets), Recap: capList(details.Recap),
		Video: tutorialMediaURL(stem + ".mp4"),
	}
	if details.Duration > 0 && details.Duration <= tutorialMaxSeconds {
		video.DurationText = tutorialDuration(details.Duration)
		video.Length = tutorialClock(math.Round(details.Duration))
	}
	if series == "using" {
		video.Roles = tutorialAudience[n]
	}
	if isRegularFile(root, stem+".vtt") {
		video.Captions = tutorialMediaURL(stem + ".vtt")
	}
	if isRegularFile(root, stem+".jpg") {
		video.Poster = tutorialMediaURL(stem + ".jpg")
	}
	// Chapters are listed by start time; one with no title or a start
	// outside 0-24 h is skipped.
	chapters := details.Chapters
	slices.SortStableFunc(chapters, func(x, y tutorialDetailsChapter) int { return cmp.Compare(x.Start, y.Start) })
	for _, c := range chapters {
		if len(video.Chapters) == tutorialMaxListItems {
			break
		}
		chapterTitle := store.CleanLine(c.Title)
		if chapterTitle == "" || !(c.Start >= 0 && c.Start <= tutorialMaxSeconds) {
			continue
		}
		video.Chapters = append(video.Chapters, TutorialChapter{
			Title: chapterTitle,
			Start: strconv.FormatFloat(c.Start, 'f', -1, 64),
			Time:  tutorialClock(c.Start),
		})
	}
	for i, step := range tutorialChecklist[n] {
		video.Checklist = append(video.Checklist, TutorialCheck{Key: fmt.Sprintf("%s-%d", id, i+1), Text: step})
	}
	return video, nil
}

// readSmallRegularFile reads a regular file of at most limit bytes from root.
func readSmallRegularFile(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("larger than %d bytes", limit)
	}
	return io.ReadAll(io.LimitReader(f, limit+1))
}

// isRegularFile reports whether root holds a regular file called name. A
// link that leads out of the folder does not count.
func isRegularFile(root *os.Root, name string) bool {
	info, err := root.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// capList keeps the first tutorialMaxListItems lines that are not blank once
// cleaned with store.CleanLine.
func capList(lines []string) []string {
	var out []string
	for _, line := range lines {
		if len(out) == tutorialMaxListItems {
			break
		}
		if line = store.CleanLine(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// tutorialMediaURL is the address of one media file.
func tutorialMediaURL(name string) string { return "/help/tutorials/media/" + name }

// tutorialClock formats seconds as m:ss.
func tutorialClock(seconds float64) string {
	total := int(seconds)
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// tutorialDuration formats a video's length as "5 min 36 s".
func tutorialDuration(seconds float64) string {
	total := int(math.Round(seconds))
	if total < 60 {
		return fmt.Sprintf("%d s", total)
	}
	return fmt.Sprintf("%d min %02d s", total/60, total%60)
}

// tutorialMedia serves one video, captions file or poster from the tutorials
// folder. Only names matching tutorialMediaName are looked at, and the file
// is opened through os.Root, so neither a crafted name nor a link inside the
// folder can reach a file outside it. Anything refused answers 404.
// http.ServeContent answers Range requests (206), which seeking needs.
func (a *App) tutorialMedia(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !tutorialMediaName.MatchString(name) || a.cfg.TutorialsDir == "" {
		a.notFound(w, r)
		return
	}
	root, err := os.OpenRoot(a.cfg.TutorialsDir)
	if err != nil {
		a.tutorialMediaRefused(w, r, name, err)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		a.tutorialMediaRefused(w, r, name, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err != nil {
		a.tutorialMediaRefused(w, r, name, err)
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(tutorialMediaDeadline)); err != nil {
		a.log.WarnContext(r.Context(), "setup video write deadline not extended",
			"request_id", requestID(r), "error", err)
	}
	h := w.Header()
	h.Set("Content-Type", tutorialMediaTypes[path.Ext(name)])
	h.Set("X-Content-Type-Options", "nosniff")
	// Never stored, like every signed-in response (securityBoundary).
	// Seeking does not need a cache: each seek is a Range request.
	h.Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// tutorialMediaSignIn sends a signed-out request for a media file through
// RequireLogin as if it were for the videos page, so the user comes back to
// /help/tutorials after signing in, not to the raw file.
func tutorialMediaSignIn(requireLogin func(http.Handler) http.Handler, media http.Handler) http.Handler {
	gate := requireLogin(media)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.CurrentUser(r).ID == 0 {
			page := r.Clone(r.Context())
			page.URL.Path, page.URL.RawPath, page.URL.RawQuery = "/help/tutorials", "", ""
			r = page
		}
		gate.ServeHTTP(w, r)
	})
}

// tutorialMediaRefused answers 404 for a media file that could not be opened.
// A missing file is expected; anything else is logged.
func (a *App) tutorialMediaRefused(w http.ResponseWriter, r *http.Request, name string, err error) {
	if !errors.Is(err, fs.ErrNotExist) {
		a.log.WarnContext(r.Context(), "setup video file refused",
			"request_id", requestID(r), "file", name, "error", err)
	}
	a.notFound(w, r)
}
