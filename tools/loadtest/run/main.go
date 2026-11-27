// Command run is a load generator for a local Fervid Budget server. It signs
// in N virtual users with the credentials file the seed tool wrote (a mix of
// Requester, Manager, Accounts and Admin), then for the given duration each
// one loops over a realistic, role-specific mix of page views, writes (raise a
// request, approve, reserve, record a payment) and bulk operations (CSV
// exports, 12-month reports), with think time between steps.
//
// It speaks the app's own protocol: the signed session cookie and the
// fervid_csrf cookie set at sign-in, with the token sent back in the "csrf"
// form field and an Origin header that matches the server.
//
// Results (summary.json, summary.md, errors.log) go to -out. Only the
// standard library is used.
//
//	go run ./tools/loadtest/run -base http://127.0.0.1:18900 -users 10 -duration 60s -creds X.credentials.json -out .work/loadtest/run1
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"math"
	mrand "math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Classes a sample is reported under.
const (
	classPage  = "pages"
	classWrite = "writes"
	classBulk  = "bulk"
	classLogin = "login"
)

// Targets the summary is judged against, in milliseconds.
var targets = map[string]struct{ p50, p95 float64 }{
	classPage:  {200, 500},
	classWrite: {0, 300},
	classBulk:  {0, 1000},
}

const maxErrorRate = 0.01

type credentials struct {
	Users []struct {
		ID       int64  `json:"id"`
		Email    string `json:"email"`
		Name     string `json:"name"`
		Role     string `json:"role"`
		Password string `json:"password"`
	} `json:"users"`
	Heads []struct {
		ProjectID int64 `json:"project_id"`
		HeadID    int64 `json:"head_id"`
	} `json:"heads"`
	Vendors  []int64 `json:"vendors"`
	Projects []int64 `json:"projects"`
}

type sample struct {
	class    string
	endpoint string
	ms       float64
	err      bool
	conflict bool
}

type recorder struct {
	mu      sync.Mutex
	samples []sample
	errLog  *os.File
	nErrLog int
}

func (r *recorder) add(s sample, detail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.samples = append(r.samples, s)
	if (s.err || s.conflict) && r.errLog != nil && r.nErrLog < 500 {
		r.nErrLog++
		kind := "ERROR"
		if s.conflict {
			kind = "CONFLICT"
		}
		fmt.Fprintf(r.errLog, "%s %s [%s] %.0fms %s\n", time.Now().Format(time.RFC3339), kind, s.endpoint, s.ms, detail)
	}
}

type config struct {
	base     *url.URL
	users    int
	duration time.Duration
	think    time.Duration
	writeGap time.Duration
	out      string
	creds    credentials
	// managerIDs are the signed-in managers; new requests are routed to them.
	managerIDs []int64
	// runEnd is when the load phase stops starting requests; requests still
	// in flight then may run until runEnd+grace and are counted.
	runEnd time.Time
	grace  time.Duration
}

func main() {
	base := flag.String("base", "http://127.0.0.1:18900", "server base URL (a local load-test server only)")
	users := flag.Int("users", 10, "virtual users (10, 25 or 40 are the standard runs)")
	duration := flag.Duration("duration", 60*time.Second, "how long to generate load after sign-in")
	credsPath := flag.String("creds", "", "credentials JSON written by tools/loadtest/seed")
	think := flag.Duration("think", 500*time.Millisecond, "mean think time between steps (each wait is 0.5x-1.5x this)")
	writeGap := flag.Duration("write-gap", 4*time.Second, "minimum time between two writes by one virtual user")
	flag.DurationVar(&graceFlag, "grace", 30*time.Second, "how long requests still in flight at the end may take to finish (they are counted; past this they count as errors)")
	out := flag.String("out", "", "directory for summary.json, summary.md and errors.log")
	compareMode := flag.Bool("compare", false, "print one table from the summary.json in each directory given as an argument, then exit")
	flag.Parse()

	if *compareMode {
		if err := compare(flag.Args()); err != nil {
			fmt.Fprintln(os.Stderr, "loadtest:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*base, *users, *duration, *credsPath, *think, *writeGap, *out); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}

var graceFlag = 30 * time.Second

func run(base string, users int, duration time.Duration, credsPath string, think, writeGap time.Duration, out string) error {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid -base %q", base)
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return fmt.Errorf("refusing %s: this tool only targets a local server", base)
	}
	if credsPath == "" || out == "" {
		return fmt.Errorf("-creds and -out are required")
	}
	b, err := os.ReadFile(credsPath)
	if err != nil {
		return err
	}
	var creds credentials
	if err := json.Unmarshal(b, &creds); err != nil {
		return fmt.Errorf("read credentials: %w", err)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	errLog, err := os.Create(filepath.Join(out, "errors.log"))
	if err != nil {
		return err
	}
	defer errLog.Close()
	cfg := &config{base: u, users: users, duration: duration, think: think, writeGap: writeGap, out: out, creds: creds,
		runEnd: time.Now().Add(24 * time.Hour), grace: graceFlag} // runEnd is reset when the load phase starts
	rec := &recorder{errLog: errLog}

	byRole := map[string][]int{}
	for i, cu := range creds.Users {
		byRole[cu.Role] = append(byRole[cu.Role], i)
	}
	// Role mix: about half requesters, a fifth managers, a fifth accounts,
	// and at least one admin.
	nAdmin := max(1, users/12)
	nAccounts := max(1, users/5)
	nManager := max(1, users*22/100)
	nRequester := users - nAdmin - nAccounts - nManager
	if nRequester < 1 {
		return fmt.Errorf("-users must be at least 4")
	}
	plan := []struct {
		role string
		n    int
	}{{"Requester", nRequester}, {"Manager", nManager}, {"Accounts", nAccounts}, {"Admin", nAdmin}}

	transport := &http.Transport{MaxIdleConns: 200, MaxIdleConnsPerHost: 200, IdleConnTimeout: 90 * time.Second}
	var vus []*vu
	for _, p := range plan {
		if len(byRole[p.role]) < p.n {
			return fmt.Errorf("credentials have %d %s users, need %d", len(byRole[p.role]), p.role, p.n)
		}
		for i := 0; i < p.n; i++ {
			cu := creds.Users[byRole[p.role][i]]
			jar, _ := cookiejar.New(nil)
			vus = append(vus, &vu{
				id: len(vus), role: p.role, userID: cu.ID, email: cu.Email, password: cu.Password, cfg: cfg, rec: rec,
				client: &http.Client{Jar: jar, Transport: transport, Timeout: 120 * time.Second,
					CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
				rng: mrand.New(mrand.NewPCG(uint64(len(vus))+1, uint64(time.Now().UnixNano()))),
			})
		}
	}
	// Requests raised during the run go to the managers who are signed in, so
	// the approve → reserve → pay chain keeps moving.
	for _, v := range vus {
		if v.role == "Manager" {
			cfg.managerIDs = append(cfg.managerIDs, v.userID)
		}
	}
	fmt.Printf("signing in %d users (%d requesters, %d managers, %d accounts, %d admins) at %s\n", users, nRequester, nManager, nAccounts, nAdmin, base)
	for _, v := range vus {
		if err := v.login(); err != nil {
			return fmt.Errorf("sign-in failed for %s: %w", v.email, err)
		}
	}

	started := time.Now()
	cfg.runEnd = started.Add(duration)
	ctx, cancel := context.WithDeadline(context.Background(), cfg.runEnd)
	defer cancel()
	var wg sync.WaitGroup
	for _, v := range vus {
		wg.Add(1)
		go func(v *vu) {
			defer wg.Done()
			// Stagger the start so all users do not hit the same page at once.
			sleepCtx(ctx, time.Duration(v.rng.Int64N(int64(cfg.think)+1)))
			for ctx.Err() == nil {
				v.step(ctx)
				sleepCtx(ctx, time.Duration(float64(cfg.think)*(0.5+v.rng.Float64())))
			}
		}(v)
	}
	wg.Wait()
	elapsed := time.Since(started)

	s := summarize(rec.samples, users, elapsed, base)
	jb, _ := json.MarshalIndent(s, "", "  ")
	if err := os.WriteFile(filepath.Join(out, "summary.json"), jb, 0o644); err != nil {
		return err
	}
	md := markdown(s)
	if err := os.WriteFile(filepath.Join(out, "summary.md"), []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Print(md)
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// vu is one signed-in virtual user.
type vu struct {
	id        int
	role      string
	userID    int64
	email     string
	password  string
	cfg       *config
	rec       *recorder
	client    *http.Client
	rng       *mrand.Rand
	lastWrite time.Time
	seen      []int64 // request ids from the last list this user read
	seq       int
}

type resp struct {
	status int
	body   string
	loc    string
}

// call makes one request, times it (including reading the whole body) and
// records it. want is the status that means success; 409 is a conflict (a
// lost race the app refused cleanly), anything else is an error.
func (v *vu) call(ctx context.Context, class, endpoint, method, path string, form url.Values, want int) (resp, bool) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	// No new request starts once the run is over, but one already in flight
	// is allowed to finish (up to -grace past the end) and is counted, so the
	// slowest requests are never silently dropped from the summary.
	if ctx.Err() != nil {
		return resp{}, false
	}
	reqCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), v.cfg.runEnd.Add(v.cfg.grace))
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, v.cfg.base.String()+path, body)
	if err != nil {
		return resp{}, false
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", v.cfg.base.Scheme+"://"+v.cfg.base.Host)
	}
	start := time.Now()
	res, err := v.client.Do(req)
	var r resp
	if err == nil {
		b, rerr := io.ReadAll(res.Body)
		res.Body.Close()
		r = resp{status: res.StatusCode, body: string(b), loc: res.Header.Get("Location")}
		err = rerr
	}
	ms := float64(time.Since(start).Microseconds()) / 1000
	s := sample{class: class, endpoint: endpoint, ms: ms}
	detail := ""
	switch {
	case err != nil:
		s.err, detail = true, err.Error()
	case r.status == want:
	case r.status == http.StatusConflict:
		s.conflict, detail = true, fmt.Sprintf("%s %s -> 409 %s", method, path, snippet(r.body))
	default:
		s.err, detail = true, fmt.Sprintf("%s %s -> %d (want %d) loc=%q %s", method, path, r.status, want, r.loc, snippet(r.body))
	}
	v.rec.add(s, detail)
	return r, !s.err && !s.conflict
}

var (
	reTitle    = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	reErrorMsg = regexp.MustCompile(`(?s)class="[^"]*(?:alert|error|form-error)[^"]*"[^>]*>(.*?)</`)
	reTags     = regexp.MustCompile(`<[^>]+>`)
	reSpace    = regexp.MustCompile(`\s+`)
)

// snippet pulls the page title and first error message out of an HTML body
// for the error log.
func snippet(body string) string {
	var parts []string
	if m := reTitle.FindStringSubmatch(body); m != nil {
		parts = append(parts, "title="+strings.TrimSpace(html.UnescapeString(m[1])))
	}
	if m := reErrorMsg.FindStringSubmatch(body); m != nil {
		t := reSpace.ReplaceAllString(reTags.ReplaceAllString(html.UnescapeString(m[1]), ""), " ")
		parts = append(parts, "msg="+strings.TrimSpace(t))
	}
	if len(parts) == 0 {
		b := reSpace.ReplaceAllString(body, " ")
		if len(b) > 160 {
			b = b[:160]
		}
		parts = append(parts, "body="+b)
	}
	return strings.Join(parts, " ")
}

func (v *vu) login() error {
	ctx := context.Background()
	form := url.Values{"email": {v.email}, "password": {v.password}}
	r, ok := v.call(ctx, classLogin, "POST /login", "POST", "/login", form, http.StatusSeeOther)
	if !ok {
		return fmt.Errorf("status %d %s", r.status, snippet(r.body))
	}
	if v.csrf() == "" {
		return fmt.Errorf("no CSRF cookie after sign-in")
	}
	return nil
}

// csrf is the form token the server set at sign-in.
func (v *vu) csrf() string {
	for _, c := range v.client.Jar.Cookies(v.cfg.base) {
		if c.Name == "fervid_csrf" {
			return c.Value
		}
	}
	return ""
}

func (v *vu) post(ctx context.Context, class, endpoint, path string, form url.Values, want int) (resp, bool) {
	form.Set("csrf", v.csrf())
	return v.call(ctx, class, endpoint, "POST", path, form, want)
}

func (v *vu) get(ctx context.Context, class, endpoint, path string) (resp, bool) {
	return v.call(ctx, class, endpoint, "GET", path, nil, http.StatusOK)
}

var (
	reRequestLink = regexp.MustCompile(`href="/requests/(\d+)"`)
	reReserve     = regexp.MustCompile(`action="/requests/(\d+)/record-payment"`)
	reInput       = regexp.MustCompile(`<input\b[^>]*>`)
	reAttr        = regexp.MustCompile(`\b(name|value|id)="([^"]*)"`)
)

// inputs maps each named <input> to its value (the first one wins), plus
// "#id" keys for inputs with an id.
func inputs(body string) map[string]string {
	out := map[string]string{}
	for _, tag := range reInput.FindAllString(body, -1) {
		var name, value, id string
		for _, m := range reAttr.FindAllStringSubmatch(tag, -1) {
			switch m[1] {
			case "name":
				name = m[2]
			case "value":
				value = html.UnescapeString(m[2])
			case "id":
				id = m[2]
			}
		}
		if name != "" {
			if _, ok := out[name]; !ok {
				out[name] = value
			}
		}
		if id != "" {
			out["#"+id] = value
		}
	}
	return out
}

func ids(re *regexp.Regexp, body string) []int64 {
	var out []int64
	seen := map[int64]bool{}
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		var id int64
		fmt.Sscan(m[1], &id)
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (v *vu) remember(body string) {
	if l := ids(reRequestLink, body); len(l) > 0 {
		v.seen = l
	}
}

func (v *vu) canWrite() bool { return time.Since(v.lastWrite) >= v.cfg.writeGap }

func monthsAgo(n int) string { return time.Now().AddDate(0, -n, 0).Format("2006-01") }

var searchWords = []string{"Invoice", "Advance", "Reimbursement", "deposit", "PR-2026-01", "INV/2025", "Aurora", "Steel", "Travel"}

// weighted picks one action by weight.
func (v *vu) weighted(actions []action) func(context.Context) {
	total := 0
	for _, a := range actions {
		total += a.w
	}
	n := v.rng.IntN(total)
	for _, a := range actions {
		if n < a.w {
			return a.fn
		}
		n -= a.w
	}
	return actions[0].fn
}

type action struct {
	w  int
	fn func(context.Context)
}

func (v *vu) step(ctx context.Context) {
	switch v.role {
	case "Requester":
		v.weighted(v.requesterActions())(ctx)
	case "Manager":
		v.weighted(v.managerActions())(ctx)
	case "Accounts":
		v.weighted(v.accountsActions())(ctx)
	default:
		v.weighted(v.adminActions())(ctx)
	}
}

// Shared page actions.

func (v *vu) dashboard(ctx context.Context) {
	r, _ := v.get(ctx, classPage, "GET / (dashboard)", "/")
	v.remember(r.body)
}

func (v *vu) requestList(ctx context.Context) {
	buckets := []string{"open", "needs-me", "closed", "all"}
	q := url.Values{"bucket": {buckets[v.rng.IntN(len(buckets))]}}
	name := "GET /requests (tab)"
	switch v.rng.IntN(4) {
	case 0:
		q.Set("q", searchWords[v.rng.IntN(len(searchWords))])
		name = "GET /requests (search)"
	case 1:
		q.Set("offset", fmt.Sprint(50*(1+v.rng.IntN(10))))
		name = "GET /requests (page 2-11)"
	case 2:
		if len(v.cfg.creds.Projects) > 0 {
			q.Set("project_id", fmt.Sprint(v.cfg.creds.Projects[v.rng.IntN(len(v.cfg.creds.Projects))]))
			q.Set("type", []string{"", "vendor_invoice", "reimbursement"}[v.rng.IntN(3)])
			name = "GET /requests (filters)"
		}
	}
	r, _ := v.get(ctx, classPage, name, "/requests?"+q.Encode())
	v.remember(r.body)
}

func (v *vu) requestDetail(ctx context.Context) {
	if len(v.seen) == 0 {
		v.requestList(ctx)
		return
	}
	id := v.seen[v.rng.IntN(len(v.seen))]
	v.get(ctx, classPage, "GET /requests/{id}", fmt.Sprintf("/requests/%d", id))
}

func (v *vu) notifications(ctx context.Context) {
	v.get(ctx, classPage, "GET /notifications", "/notifications")
}

func (v *vu) grid(ctx context.Context) {
	v.get(ctx, classPage, "GET /grid", "/grid?month="+monthsAgo(v.rng.IntN(13)))
}

func (v *vu) report12(ctx context.Context) {
	mode := []string{"monthly", "projects", "heads"}[v.rng.IntN(3)]
	v.get(ctx, classBulk, "GET /reports/"+mode+" (12 months)", "/reports/"+mode+"?from="+monthsAgo(11)+"&to="+monthsAgo(0))
}

func (v *vu) paymentsRegister(ctx context.Context) {
	q := url.Values{"month": {monthsAgo(v.rng.IntN(12))}}
	name := "GET /payments (month)"
	if v.rng.IntN(3) == 0 {
		q.Set("q", []string{"UTR", "NEFT", "Infra", "INV/"}[v.rng.IntN(4)])
		name = "GET /payments (search)"
	}
	v.get(ctx, classPage, name, "/payments?"+q.Encode())
}

// Requester.

func (v *vu) requesterActions() []action {
	return []action{
		{10, v.dashboard}, {20, v.requestList}, {20, v.requestDetail}, {8, v.notifications},
		{8, v.newRequestForm}, {14, v.createRequest}, {3, v.exportOwn},
	}
}

func (v *vu) newRequestForm(ctx context.Context) {
	v.get(ctx, classPage, "GET /requests/new (form)", "/requests/new?type=vendor_invoice")
}

func (v *vu) createRequest(ctx context.Context) {
	if !v.canWrite() || len(v.cfg.managerIDs) == 0 || len(v.cfg.creds.Heads) == 0 || len(v.cfg.creds.Vendors) == 0 {
		v.requestList(ctx)
		return
	}
	v.lastWrite = time.Now()
	v.seq++
	h := v.cfg.creds.Heads[v.rng.IntN(len(v.cfg.creds.Heads))]
	mgr := v.cfg.managerIDs[v.rng.IntN(len(v.cfg.managerIDs))]
	amount := fmt.Sprintf("%d.00", 1000+v.rng.IntN(200000))
	today := time.Now().Format("2006-01-02")
	form := url.Values{
		"treatment": {"budget"}, "project_id": {fmt.Sprint(h.ProjectID)}, "head_id": {fmt.Sprint(h.HeadID)},
		"manager_id": {fmt.Sprint(mgr)}, "amount": {amount}, "purpose": {"Load test purchase"},
		"needed_by": {time.Now().AddDate(0, 0, 10).Format("2006-01-02")},
	}
	if v.rng.IntN(3) == 0 {
		form.Set("type", "reimbursement")
		form.Set("short_title", "LT reimbursement")
		form.Set("expense_date", today)
	} else {
		form.Set("type", "vendor_invoice")
		form.Set("vendor_id", fmt.Sprint(v.cfg.creds.Vendors[v.rng.IntN(len(v.cfg.creds.Vendors))]))
		inv := fmt.Sprintf("LT-%d-%d-%d", time.Now().UnixNano(), v.id, v.seq)
		form.Set("invoice_no", inv)
		form.Set("invoice_date", today)
		form.Set("short_title", "LT invoice "+inv)
	}
	r, ok := v.post(ctx, classWrite, "POST /requests (create)", "/requests", form, http.StatusSeeOther)
	if ok && strings.HasPrefix(r.loc, "/requests/") {
		v.get(ctx, classPage, "GET /requests/{id}/submitted", r.loc)
	}
}

func (v *vu) exportOwn(ctx context.Context) {
	v.get(ctx, classBulk, "GET /requests/export.csv (own, all)", "/requests/export.csv?bucket=all")
}

// Manager.

func (v *vu) managerActions() []action {
	return []action{
		{8, v.dashboard}, {12, v.approvalsPage}, {22, v.approve}, {12, v.requestList}, {10, v.requestDetail},
		{8, v.grid}, {8, v.report12}, {4, v.notifications},
	}
}

func (v *vu) approvalsPage(ctx context.Context) {
	r, _ := v.get(ctx, classPage, "GET /approvals", "/approvals")
	v.remember(r.body)
}

func (v *vu) approve(ctx context.Context) {
	if !v.canWrite() {
		v.approvalsPage(ctx)
		return
	}
	r, ok := v.get(ctx, classPage, "GET /approvals", "/approvals")
	if !ok {
		return
	}
	l := ids(reRequestLink, r.body)
	if len(l) == 0 {
		return
	}
	id := l[v.rng.IntN(min(len(l), 20))]
	d, ok := v.get(ctx, classPage, "GET /requests/{id}", fmt.Sprintf("/requests/%d", id))
	if !ok {
		return
	}
	in := inputs(d.body)
	amount, hasAmount := in["approved_amount"]
	if !hasAmount || amount == "" {
		return // not decidable by this manager (already decided or not routed here)
	}
	v.lastWrite = time.Now()
	v.post(ctx, classWrite, "POST /requests/{id}/approve", fmt.Sprintf("/requests/%d/approve", id),
		url.Values{"approved_amount": {amount}, "revision": {in["revision"]}, "note": {"OK (load test)"}}, http.StatusSeeOther)
}

// Accounts.

func (v *vu) accountsActions() []action {
	return []action{
		{8, v.dashboard}, {14, v.accountsQueue}, {22, v.reserveAndPay}, {14, v.paymentsRegister}, {8, v.grid},
		{6, v.requestDetail}, {4, v.exportYTD}, {4, v.exportProjectRequests}, {4, v.report12},
	}
}

func (v *vu) accountsQueue(ctx context.Context) {
	tab := []string{"approved", "processing", "hold", "partial_review", "paid"}[v.rng.IntN(5)]
	r, _ := v.get(ctx, classPage, "GET /accounts-queue", "/accounts-queue?tab="+tab)
	v.remember(r.body)
}

func (v *vu) reserveAndPay(ctx context.Context) {
	if !v.canWrite() {
		v.accountsQueue(ctx)
		return
	}
	r, ok := v.get(ctx, classPage, "GET /accounts-queue", "/accounts-queue?tab=approved")
	if !ok {
		return
	}
	l := ids(reReserve, r.body)
	if len(l) == 0 {
		return
	}
	v.lastWrite = time.Now()
	id := l[v.rng.IntN(len(l))]
	res, ok := v.post(ctx, classWrite, "POST /requests/{id}/record-payment (reserve)", fmt.Sprintf("/requests/%d/record-payment", id), url.Values{}, http.StatusSeeOther)
	if !ok {
		return
	}
	loc := res.loc
	if loc == "" {
		loc = fmt.Sprintf("/payments/new?request=%d", id)
	}
	f, ok := v.get(ctx, classPage, "GET /payments/new (form)", loc)
	if !ok {
		return
	}
	in := inputs(f.body)
	amount := in["#amount"]
	paidOn := in["paid_on"]
	if paidOn == "" {
		paidOn = time.Now().Format("2006-01-02")
	}
	form := url.Values{
		"request_id": {fmt.Sprint(id)}, "submission_key": {in["submission_key"]}, "expected_paid": {in["expected_paid"]},
		"amount": {amount}, "paid_on": {paidOn}, "payment_mode": {"NEFT"},
		"reference_no": {fmt.Sprintf("LTUTR%d%d", time.Now().UnixNano(), v.id)}, "settlement": {"settled"},
	}
	v.post(ctx, classWrite, "POST /payments (record)", "/payments", form, http.StatusSeeOther)
}

func (v *vu) exportGrid(ctx context.Context) {
	v.get(ctx, classBulk, "GET /export.csv (variance grid)", "/export.csv?month="+monthsAgo(v.rng.IntN(12)))
}

func (v *vu) exportYTD(ctx context.Context) {
	v.get(ctx, classBulk, "GET /reports/ytd.csv (12 months)", "/reports/ytd.csv?from="+monthsAgo(11)+"&to="+monthsAgo(0)+"&level=heads")
}

func (v *vu) exportProjectRequests(ctx context.Context) {
	if len(v.cfg.creds.Projects) == 0 {
		return
	}
	p := v.cfg.creds.Projects[v.rng.IntN(len(v.cfg.creds.Projects))]
	v.get(ctx, classBulk, "GET /requests/export.csv (project, closed)", fmt.Sprintf("/requests/export.csv?bucket=closed&project_id=%d", p))
}

// Admin.

func (v *vu) adminActions() []action {
	return []action{
		{8, v.dashboard}, {16, v.requestList}, {10, v.requestDetail}, {8, func(ctx context.Context) {
			v.get(ctx, classPage, "GET /audit", "/audit")
		}}, {6, func(ctx context.Context) {
			v.get(ctx, classPage, "GET /vendors (search)", "/vendors?q="+[]string{"Infra", "Reddy", "Hyderabad", "Traders"}[v.rng.IntN(4)])
		}}, {4, func(ctx context.Context) {
			v.get(ctx, classPage, "GET /months", "/months")
		}}, {6, v.grid}, {6, v.paymentsRegister}, {6, v.report12}, {3, v.exportGrid}, // grid:export is Admin-only by default
		{3, func(ctx context.Context) {
			v.get(ctx, classBulk, "GET /requests/export.csv (open, all scope)", "/requests/export.csv?bucket=open")
		}},
		{1, func(ctx context.Context) {
			v.get(ctx, classBulk, "GET /requests/export.csv (everything)", "/requests/export.csv?bucket=all")
		}},
	}
}

// Summary.

type stats struct {
	Count     int     `json:"count"`
	Errors    int     `json:"errors"`
	Conflicts int     `json:"conflicts"`
	ErrorRate float64 `json:"error_rate"`
	P50       float64 `json:"p50_ms"`
	P95       float64 `json:"p95_ms"`
	P99       float64 `json:"p99_ms"`
	Max       float64 `json:"max_ms"`
	RPS       float64 `json:"rps"`
}

type endpointStats struct {
	Endpoint string `json:"endpoint"`
	Class    string `json:"class"`
	stats
}

type check struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Target float64 `json:"target"`
	Pass   bool    `json:"pass"`
}

type summary struct {
	Base      string           `json:"base"`
	Users     int              `json:"users"`
	Seconds   float64          `json:"seconds"`
	Total     stats            `json:"total"`
	Classes   map[string]stats `json:"classes"`
	Slowest   []endpointStats  `json:"slowest_endpoints"`
	Endpoints []endpointStats  `json:"endpoints"`
	Checks    []check          `json:"checks"`
	Pass      bool             `json:"pass"`
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	// Nearest-rank: the smallest value with at least p of the samples at or
	// below it.
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(sorted) {
		i = len(sorted) - 1
	}
	return sorted[i]
}

func compute(ss []sample, secs float64) stats {
	var st stats
	ms := make([]float64, 0, len(ss))
	for _, s := range ss {
		st.Count++
		if s.err {
			st.Errors++
		}
		if s.conflict {
			st.Conflicts++
		}
		ms = append(ms, s.ms)
	}
	sort.Float64s(ms)
	if st.Count > 0 {
		st.ErrorRate = float64(st.Errors) / float64(st.Count)
		st.P50, st.P95, st.P99, st.Max = percentile(ms, .50), percentile(ms, .95), percentile(ms, .99), ms[len(ms)-1]
	}
	if secs > 0 {
		st.RPS = float64(st.Count) / secs
	}
	return st
}

func summarize(all []sample, users int, elapsed time.Duration, base string) summary {
	secs := elapsed.Seconds()
	s := summary{Base: base, Users: users, Seconds: secs, Classes: map[string]stats{}}
	byClass := map[string][]sample{}
	byEndpoint := map[string][]sample{}
	classOf := map[string]string{}
	var load []sample
	for _, x := range all {
		byClass[x.class] = append(byClass[x.class], x)
		if x.class == classLogin {
			continue
		}
		load = append(load, x)
		byEndpoint[x.endpoint] = append(byEndpoint[x.endpoint], x)
		classOf[x.endpoint] = x.class
	}
	s.Total = compute(load, secs)
	for c, l := range byClass {
		s.Classes[c] = compute(l, secs)
	}
	for e, l := range byEndpoint {
		s.Endpoints = append(s.Endpoints, endpointStats{Endpoint: e, Class: classOf[e], stats: compute(l, secs)})
	}
	sort.Slice(s.Endpoints, func(i, j int) bool { return s.Endpoints[i].P95 > s.Endpoints[j].P95 })
	s.Slowest = s.Endpoints[:min(10, len(s.Endpoints))]

	s.Pass = true
	addCheck := func(name string, value, target float64) {
		c := check{Name: name, Value: value, Target: target, Pass: value < target}
		s.Checks = append(s.Checks, c)
		s.Pass = s.Pass && c.Pass
	}
	for _, c := range []string{classPage, classWrite, classBulk} {
		st, ok := s.Classes[c]
		if !ok {
			continue
		}
		t := targets[c]
		if t.p50 > 0 {
			addCheck(c+" p50 ms", st.P50, t.p50)
		}
		addCheck(c+" p95 ms", st.P95, t.p95)
		addCheck(c+" error rate %", st.ErrorRate*100, maxErrorRate*100)
	}
	addCheck("all error rate %", s.Total.ErrorRate*100, maxErrorRate*100)
	return s
}

func markdown(s summary) string {
	var b strings.Builder
	verdict := "PASS"
	if !s.Pass {
		verdict = "FAIL"
	}
	fmt.Fprintf(&b, "# Load test: %d users, %.0fs — %s\n\n", s.Users, s.Seconds, verdict)
	fmt.Fprintf(&b, "Target %s. %d requests (%.1f/s), %d errors, %d conflicts.\n\n", s.Base, s.Total.Count, s.Total.RPS, s.Total.Errors, s.Total.Conflicts)
	b.WriteString("| class | count | rps | p50 ms | p95 ms | p99 ms | max ms | errors | conflicts | error rate |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, c := range []string{classPage, classWrite, classBulk, classLogin} {
		st, ok := s.Classes[c]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "| %s | %d | %.1f | %.0f | %.0f | %.0f | %.0f | %d | %d | %.2f%% |\n", c, st.Count, st.RPS, st.P50, st.P95, st.P99, st.Max, st.Errors, st.Conflicts, st.ErrorRate*100)
	}
	b.WriteString("\n## Targets\n\n| check | value | target | result |\n|---|---:|---:|---|\n")
	for _, c := range s.Checks {
		r := "pass"
		if !c.Pass {
			r = "**FAIL**"
		}
		fmt.Fprintf(&b, "| %s | %.2f | < %.0f | %s |\n", c.Name, c.Value, c.Target, r)
	}
	b.WriteString("\n## Slowest 10 endpoints (by p95)\n\n| endpoint | class | count | p50 ms | p95 ms | p99 ms | max ms | errors |\n|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, e := range s.Slowest {
		fmt.Fprintf(&b, "| %s | %s | %d | %.0f | %.0f | %.0f | %.0f | %d |\n", e.Endpoint, e.Class, e.Count, e.P50, e.P95, e.P99, e.Max, e.Errors)
	}
	b.WriteString("\n## All endpoints\n\n| endpoint | class | count | p50 ms | p95 ms | max ms | errors | conflicts |\n|---|---|---:|---:|---:|---:|---:|---:|\n")
	eps := append([]endpointStats(nil), s.Endpoints...)
	sort.Slice(eps, func(i, j int) bool { return eps[i].Endpoint < eps[j].Endpoint })
	for _, e := range eps {
		fmt.Fprintf(&b, "| %s | %s | %d | %.0f | %.0f | %.0f | %d | %d |\n", e.Endpoint, e.Class, e.Count, e.P50, e.P95, e.Max, e.Errors, e.Conflicts)
	}
	return b.String()
}

// compare prints one table across several runs (one summary.json per
// directory) with each class's numbers and the pass/fail of its targets.
func compare(dirs []string) error {
	if len(dirs) == 0 {
		return fmt.Errorf("-compare needs run directories as arguments")
	}
	var b strings.Builder
	b.WriteString("| users | class | count | p50 ms | p95 ms | p99 ms | max ms | error rate | target | result |\n|---:|---|---:|---:|---:|---:|---:|---:|---|---|\n")
	allPass := true
	for _, d := range dirs {
		raw, err := os.ReadFile(filepath.Join(d, "summary.json"))
		if err != nil {
			return err
		}
		var s summary
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
		allPass = allPass && s.Pass
		for _, c := range []string{classPage, classWrite, classBulk} {
			st, ok := s.Classes[c]
			if !ok {
				continue
			}
			t := targets[c]
			target := fmt.Sprintf("p95<%.0f", t.p95)
			pass := st.P95 < t.p95 && st.ErrorRate < maxErrorRate
			if t.p50 > 0 {
				target = fmt.Sprintf("p50<%.0f p95<%.0f", t.p50, t.p95)
				pass = pass && st.P50 < t.p50
			}
			target += " err<1%"
			result := "PASS"
			if !pass {
				result = "FAIL"
			}
			fmt.Fprintf(&b, "| %d | %s | %d | %.0f | %.0f | %.0f | %.0f | %.2f%% | %s | %s |\n", s.Users, c, st.Count, st.P50, st.P95, st.P99, st.Max, st.ErrorRate*100, target, result)
		}
	}
	fmt.Print(b.String())
	if allPass {
		fmt.Println("\nALL TARGETS MET")
	} else {
		fmt.Println("\nSOME TARGETS MISSED (see each run's summary.md for the slowest endpoints)")
	}
	return nil
}
