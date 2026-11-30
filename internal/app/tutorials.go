package app

// The Setup videos page (/help/tutorials) and its media. The videos live in a
// folder on disk (FERVID_TUTORIALS_DIR), never in the binary or in git:
// scripts/ops/sync-tutorials.sh copies them to the server. Each video is four
// files sharing one name, NN-slug: the .mp4, its .vtt captions, a .jpg poster
// and a .json with its title, summary, bullets, recap, duration and chapters.
// Any signed-in user may watch them; no permission is needed.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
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

// tutorialMediaDeadline is how long one media response may take to send. The
// server's WriteTimeout (2 minutes) would cut off a long video watched over a
// slow line, or one paused while the browser is still reading it.
const tutorialMediaDeadline = 30 * time.Minute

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

// Tutorial is one video as the page shows it.
type Tutorial struct {
	// ID is the two-digit number ("01"), also the page anchor (#01).
	ID                      string
	N                       int
	Title, Summary          string
	DurationText            string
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

// TutorialLink is the previous or next video.
type TutorialLink struct {
	ID, Title string
	N         int
}

// tutorialDetails is the part of a video's .json the page reads.
type tutorialDetails struct {
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Bullets  []string `json:"bullets"`
	Recap    []string `json:"recap"`
	Duration float64  `json:"duration"`
	Chapters []struct {
		Title string  `json:"title"`
		Start float64 `json:"start"`
	} `json:"chapters"`
}

// tutorialsPage lists the setup videos. A missing or empty folder shows an
// empty state; a folder that cannot be read for any other reason is refused.
func (a *App) tutorialsPage(w http.ResponseWriter, r *http.Request) {
	videos, err := a.loadTutorials(r)
	if err != nil {
		a.respondError(w, r, http.StatusInternalServerError, "The setup videos could not be read.", err)
		return
	}
	a.render(w, r, "tutorials", PageData{Title: "Setup videos", Tutorials: videos})
}

// loadTutorials reads the details of every video in the tutorials folder,
// sorted by file name. A details file that cannot be read or parsed, or whose
// .mp4 is missing, is skipped and logged.
func (a *App) loadTutorials(r *http.Request) ([]Tutorial, error) {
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
	for i := range videos {
		if i > 0 {
			videos[i].Prev = &TutorialLink{ID: videos[i-1].ID, N: videos[i-1].N, Title: videos[i-1].Title}
		}
		if i+1 < len(videos) {
			videos[i].Next = &TutorialLink{ID: videos[i+1].ID, N: videos[i+1].N, Title: videos[i+1].Title}
		}
	}
	return videos, nil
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
	if strings.TrimSpace(details.Title) == "" {
		return Tutorial{}, errors.New("it has no title")
	}
	if !isRegularFile(root, stem+".mp4") {
		return Tutorial{}, errors.New("its .mp4 is missing")
	}
	video := Tutorial{
		ID: id, N: n, Title: details.Title, Summary: details.Summary,
		Bullets: capList(details.Bullets), Recap: capList(details.Recap),
		Video: tutorialMediaURL(stem + ".mp4"),
	}
	if details.Duration > 0 && !math.IsInf(details.Duration, 0) {
		video.DurationText = tutorialDuration(details.Duration)
	}
	if isRegularFile(root, stem+".vtt") {
		video.Captions = tutorialMediaURL(stem + ".vtt")
	}
	if isRegularFile(root, stem+".jpg") {
		video.Poster = tutorialMediaURL(stem + ".jpg")
	}
	for _, c := range details.Chapters {
		if len(video.Chapters) == tutorialMaxListItems {
			break
		}
		if strings.TrimSpace(c.Title) == "" || c.Start < 0 || math.IsInf(c.Start, 0) {
			continue
		}
		video.Chapters = append(video.Chapters, TutorialChapter{
			Title: c.Title,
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

// capList keeps the first tutorialMaxListItems non-blank lines.
func capList(lines []string) []string {
	var out []string
	for _, line := range lines {
		if len(out) == tutorialMaxListItems {
			break
		}
		if strings.TrimSpace(line) != "" {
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
	h.Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, name, info.ModTime(), f)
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
