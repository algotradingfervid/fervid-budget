package app

import (
	"bytes"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// LOGOGRID: the sign-in card draws the full DOSA logo on wider screens and the
// dark 2x2 mark on a phone or a short (landscape) screen, and the variance grid has no "Remaining %" column.

// The mark is a release asset: listed, served, shipped by deploy.sh, and the
// same bytes as the brand file it was copied from.
func TestLogogridMarkIsAReleaseAsset(t *testing.T) {
	if !slices.Contains(staticAssets, "dosa-mark-dark.svg") {
		t.Fatal("dosa-mark-dark.svg is not in staticAssets")
	}
	served, err := os.ReadFile("../../web/static/dosa-mark-dark.svg")
	if err != nil {
		t.Fatal(err)
	}
	brand, err := os.ReadFile("../../docs/brand/dosa/dosa-mark-dark.svg")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(served, brand) {
		t.Fatal("web/static/dosa-mark-dark.svg differs from docs/brand/dosa/dosa-mark-dark.svg")
	}
	// The dark mark is the dark logo's own 2x2 tiles (shapes and colours), so the
	// band keeps the same brand colours on both sides of the 600px breakpoint.
	darkLogo, err := os.ReadFile("../../docs/brand/dosa/dosa-logo-dark.svg")
	if err != nil {
		t.Fatal(err)
	}
	mark := string(served)
	tiles := mark[strings.Index(mark, "<rect"):strings.LastIndex(mark, "</svg>")]
	if !strings.Contains(string(darkLogo), `<g transform="scale(2.2)">`+tiles) {
		t.Fatal("dosa-mark-dark.svg's tiles are not the dark logo's tiles")
	}
	for _, banned := range []string{"<script", "<text", "<style", "<foreignObject", "<image", "href"} {
		if strings.Contains(mark, banned) {
			t.Fatalf("dosa-mark-dark.svg contains %s; it must be shapes only", banned)
		}
	}
	// deploy.sh copies its own list of assets into the release; a file missing
	// there is served locally but 404s in production.
	deploy, err := os.ReadFile("../../deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^for asset in ([^;]+); do$`).FindSubmatch(deploy)
	if m == nil {
		t.Fatal("deploy.sh has no static asset loop")
	}
	shipped := strings.Fields(string(m[1]))
	for _, name := range staticAssets {
		if !slices.Contains(shipped, name) {
			t.Errorf("deploy.sh does not ship %s", name)
		}
	}
	for _, name := range shipped {
		if !slices.Contains(staticAssets, name) {
			t.Errorf("deploy.sh ships %s, which staticAssets does not serve", name)
		}
	}

	t.Chdir("../..") // web/static is read relative to the repository root
	s := newAppTestServer(t)
	resp := s.request(http.MethodGet, "/static/dosa-mark-dark.svg", nil, "")
	requireStatus(t, resp, http.StatusOK)
	if body := responseBody(t, resp); !strings.Contains(body, `aria-label="DOSA: Documents, Orders, Spend, Approvals"`) {
		t.Fatal("/static/dosa-mark-dark.svg is not the DOSA mark")
	}
}

// All three signed-out pages share the card and keep the logo's accessible name.
func TestLogogridSignedOutPagesKeepTheLogoName(t *testing.T) {
	s := newAppTestServer(t)
	for _, path := range []string{"/login", "/login/help", "/login/reset"} {
		resp := s.request(http.MethodGet, path, nil, "")
		requireStatus(t, resp, http.StatusOK)
		if body := responseBody(t, resp); !strings.Contains(body, `<main class="login-card"><p class="sr-only">DOSA</p>`) {
			t.Fatalf("%s gives the logo no accessible name", path)
		}
	}
}

// The grid's header, every body row and the total row have the same number of
// cells, none of them "Remaining %", and the empty state spans them all.
func TestLogogridGridHasNoRemainingPercentColumn(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	s.seedHead("Logogrid")
	month := currentMonthForTest()
	body := s.get("/grid?month=" + month)
	if strings.Contains(body, "Remaining %") {
		t.Fatal("the grid still has a Remaining % column")
	}
	table := cut(body, `<table class="matrix grid">`, `</table>`)
	header := cut(table, "<thead>", "</thead>")
	headers := regexp.MustCompile(`<th[^>]*>([^<]*)</th>`).FindAllStringSubmatch(header, -1)
	var names []string
	for _, h := range headers {
		names = append(names, h[1])
	}
	want := []string{"Project", "Head", "Due", "Budget", "Actual", "Remaining ₹", "Used", "Status", "Action"}
	if !slices.Equal(names, want) {
		t.Fatalf("grid headers = %q, want %q", names, want)
	}
	// Columns per row: a colspan counts as that many.
	cellRE := regexp.MustCompile(`<td(?:\s[^>]*)?>`)
	spanRE := regexp.MustCompile(`colspan="(\d+)"`)
	rowRE := regexp.MustCompile(`(?s)<tr( class="[^"]*")?[^>]*>(.*?)</tr>`)
	rows := rowRE.FindAllStringSubmatch(cut(table, "<tbody>", "</tfoot>"), -1)
	kinds := map[string]int{}
	for _, row := range rows {
		kinds[strings.TrimSpace(row[1])]++
	}
	if kinds[`class="project-row"`] == 0 || kinds[`class="head "`] == 0 || kinds[`class="total"`] != 1 {
		t.Fatalf("expected project, head and total rows, got %v", kinds)
	}
	for _, row := range rows {
		cols := 0
		for _, td := range cellRE.FindAllString(row[2], -1) {
			if m := spanRE.FindStringSubmatch(td); m != nil {
				n, err := strconv.Atoi(m[1])
				if err != nil {
					t.Fatal(err)
				}
				cols += n
			} else {
				cols++
			}
		}
		if cols != len(want) {
			t.Errorf("row%s has %d columns, want %d", row[1], cols, len(want))
		}
	}
	// The empty state (a filter that matches nothing) spans every column.
	empty := s.get("/grid?month=" + month + "&q=logogrid-no-such-head")
	if !strings.Contains(empty, `<td colspan="9" class="empty">`) {
		t.Fatalf("the empty grid row does not span 9 columns: %s", cut(empty, `<tbody>`, `</tbody>`))
	}
}
