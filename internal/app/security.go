package app

// The web-facing security layer: browser security headers, the cross-origin
// check on form posts, the sign-in rate limiter, request body size caps, the
// client address used for rate limits and the public static-file allowlist.

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// maxRequestBodyBytes is the body cap for file uploads. It is well above the
// largest attachment (maxAttachmentMB) so that a scan a little too large
// still reaches the form: while the form is read a file is cut off at
// maxAttachmentPartBytes and the rest of it is skipped, so the form's own
// size check refuses it and the form is drawn again with what was typed
// (V-adm-11). Only a body past this cap gets the 413 page.
const maxRequestBodyBytes int64 = 64 << 20

// maxAttachmentPartBytes is how much of one uploaded file is kept while the
// form is read: one byte more than the largest attachment, so a longer file
// is still refused as too large.
const maxAttachmentPartBytes = maxAttachmentMB<<20 + 1

// maxFormTextBytes caps a form's text: the whole body of an ordinary form, and
// every part but the file of a multipart one (R2-7), so sending a form as
// multipart is no way around the cap.
const maxFormTextBytes int64 = 64 << 10

// errFormTextTooLarge refuses a multipart form whose text passes
// maxFormTextBytes.
var errFormTextTooLarge = errors.New("form text too large")

// parseCappedMultipart parses a multipart form as ParseMultipartForm does, but
// holds its text to maxFormTextBytes while the body streams in: the query
// string, then each text part's name and value. A text part is copied only up
// to the cap, so an oversized one is refused (errFormTextTooLarge) before it
// is held in memory. The parts are passed on through a pipe to ReadForm, which
// stores the files exactly as ParseMultipartForm would.
func parseCappedMultipart(r *http.Request) error {
	if err := r.ParseForm(); err != nil { // the query only: a multipart body is left alone
		return err
	}
	parts, err := r.MultipartReader()
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	out := multipart.NewWriter(pw)
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		pw.CloseWithError(copyCappedParts(parts, out, maxFormTextBytes-int64(len(r.URL.RawQuery))))
	}()
	form, err := multipart.NewReader(pr, out.Boundary()).ReadForm(1 << 20)
	pr.Close() // stops the copy if ReadForm gave up first
	<-copied
	if err != nil {
		return err
	}
	r.MultipartForm = form
	for k, v := range form.Value {
		r.Form[k] = append(r.Form[k], v...)
		r.PostForm[k] = append(r.PostForm[k], v...)
	}
	return nil
}

// copyCappedParts copies every part from in to out, refusing with
// errFormTextTooLarge once the parts' headers (a file's included, since a
// filename is text too) and the text parts' values pass remaining bytes. A
// file's contents are copied up to maxAttachmentPartBytes and the rest is
// read and dropped; the body cap (requestBodyLimit) bounds them.
func copyCappedParts(in *multipart.Reader, out *multipart.Writer, remaining int64) error {
	for {
		part, err := in.NextRawPart()
		if errors.Is(err, io.EOF) {
			return out.Close()
		}
		if err != nil {
			return err
		}
		for key, values := range part.Header {
			for _, v := range values {
				remaining -= int64(len(key) + len(v))
			}
		}
		if remaining < 0 {
			return errFormTextTooLarge
		}
		w, err := out.CreatePart(part.Header)
		if err != nil {
			return err
		}
		if part.FileName() != "" {
			if _, err := io.Copy(w, io.LimitReader(part, maxAttachmentPartBytes)); err != nil {
				return err
			}
			if _, err := io.Copy(io.Discard, part); err != nil {
				return err
			}
			continue
		}
		n, err := io.Copy(w, io.LimitReader(part, remaining+1))
		if err != nil {
			return err
		}
		if remaining -= n; remaining < 0 {
			return errFormTextTooLarge
		}
	}
}

// dummyPasswordHash is checked against when no user matches the email typed
// at sign-in, so a wrong email takes as long as a wrong password and the
// response time does not reveal which accounts exist.
const dummyPasswordHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

// authWindow counts the attempts one key has made in its current window,
// which lasts span.
type authWindow struct {
	started  time.Time
	attempts int
	span     time.Duration
}

// authLimiter is a fixed-window rate limiter: each key may make a set number
// of attempts per window (a minute, unless allowFor sets another). It is safe for concurrent use.
type authLimiter struct {
	mu      sync.Mutex
	windows map[string]authWindow
}

// authLimiterMaxKeys is how many client keys an authLimiter tracks at once,
// so a flood of distinct clients cannot grow memory without bound. A client
// key is any key with a colon in it ("ip:…", "fail-ip:…", "fail-acct:…",
// "fail-dev:…"). The shared keys (loginFailuresKey, crowdedKey, resetKey,
// refusedAuditKey) have none, are a fixed few and are always tracked, so a
// full limiter still counts them.
const authLimiterMaxKeys = 10000

// isClientKey reports whether an authLimiter key counts towards
// authLimiterMaxKeys.
func isClientKey(key string) bool { return strings.Contains(key, ":") }

// allow records one attempt for key and reports whether it is within limit
// for the current minute (see take).
func (l *authLimiter) allow(key string, limit int, now time.Time) bool {
	ok, _ := l.take(key, limit, now)
	return ok
}

// allowFor is allow with a window of span instead of a minute.
func (l *authLimiter) allowFor(key string, limit int, span time.Duration, now time.Time) bool {
	ok, _ := l.takeFor(key, limit, span, now)
	return ok
}

// take records one attempt for key and reports whether it is within limit
// for the current minute. Windows that have ended are dropped on every call.
// A new client key is refused, and not recorded, once authLimiterMaxKeys
// client keys are tracked; crowded reports that refusal.
func (l *authLimiter) take(key string, limit int, now time.Time) (ok, crowded bool) {
	return l.takeFor(key, limit, time.Minute, now)
}

// takeFor is take with a window of span.
func (l *authLimiter) takeFor(key string, limit int, span time.Duration, now time.Time) (ok, crowded bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, exists, crowded := l.window(key, span, now)
	if crowded {
		return false, true
	}
	if !exists {
		v.started, v.span = now, span
	}
	if v.attempts >= limit {
		return false, false
	}
	v.attempts++
	l.windows[key] = v
	return true, false
}

// window drops the windows that have ended and returns key's current one.
// crowded reports a new client key that cannot be tracked because
// authLimiterMaxKeys client keys already are. The caller holds l.mu.
func (l *authLimiter) window(key string, span time.Duration, now time.Time) (v authWindow, exists, crowded bool) {
	if l.windows == nil {
		l.windows = make(map[string]authWindow)
	}
	clients := 0
	for k, w := range l.windows {
		if now.Sub(w.started) >= w.span {
			delete(l.windows, k)
		} else if isClientKey(k) {
			clients++
		}
	}
	v, exists = l.windows[key]
	if !exists && isClientKey(key) && clients >= authLimiterMaxKeys {
		return v, false, true
	}
	return v, exists, false
}

// bump records one attempt for a shared key (never refused) and returns how
// many key has had in its current window of span.
func (l *authLimiter) bump(key string, span time.Duration, now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, exists, _ := l.window(key, span, now)
	if !exists {
		v.started, v.span = now, span
	}
	v.attempts++
	l.windows[key] = v
	return v.attempts
}

// retryIn is how long until key's current window ends (at least a second),
// or zero when key has no window.
func (l *authLimiter) retryIn(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, exists := l.windows[key]
	if !exists {
		return 0
	}
	left := v.started.Add(v.span).Sub(now)
	if left < time.Second {
		left = time.Second
	}
	return left
}

// release gives back one attempt recorded for key at reservedAt, unless the
// window it was recorded in has since ended.
func (l *authLimiter) release(key string, reservedAt time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if v, exists := l.windows[key]; exists && !v.started.After(reservedAt) && v.attempts > 0 {
		v.attempts--
		l.windows[key] = v
	}
}

// requestBodyLimit is how many bytes a request body may have: 8 KiB for the
// sign-in pages, 3 MiB for the budget planner, maxRequestBodyBytes for file
// uploads to requests and payments (whose text parts withCSRF still holds to
// maxFormTextBytes), and maxFormTextBytes for every other form.
func requestBodyLimit(r *http.Request) int64 {
	if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/login/") {
		return 8 << 10
	}
	if r.URL.Path == "/budgets/plan" {
		return 3 << 20
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") &&
		(strings.HasPrefix(r.URL.Path, "/requests") || strings.HasPrefix(r.URL.Path, "/payments")) {
		return maxRequestBodyBytes
	}
	return maxFormTextBytes
}

// The sign-in limits' defaults (decision 22; see config.Config):
// wrong passwords per client address and per account in signInWindow, and
// wrong passwords per minute company-wide before the alarm. Posts to /login
// and its sub-pages per address per minute are capped at loginFloodFactor
// times the per-address limit, for raw load only.
const (
	defaultLoginLimitPerIP      = 30
	defaultLoginLimitPerAccount = 10
	defaultLoginLimitGlobal     = 300
	loginFloodFactor            = 10
	signInWindow                = 15 * time.Minute
)

// loginLimits returns the per-client and global caps from the
// configuration. A zero or negative value (a Config built by hand, as tests
// do) means the production default, never "no limit".
func (a *App) loginLimits() (perIP, global int) {
	perIP, global = a.cfg.LoginLimitPerIP, a.cfg.LoginLimitGlobal
	if perIP <= 0 {
		perIP = defaultLoginLimitPerIP
	}
	if global <= 0 {
		global = defaultLoginLimitGlobal
	}
	return perIP, global
}

// loginAccountLimit is the per-account (and per known device) cap on wrong
// passwords in signInWindow, with the same default rule as loginLimits.
func (a *App) loginAccountLimit() int {
	if a.cfg.LoginLimitPerAccount <= 0 {
		return defaultLoginLimitPerAccount
	}
	return a.cfg.LoginLimitPerAccount
}

// limitBucket is the rate-limit key for a client address: the address itself
// for IPv4 (an IPv4-mapped IPv6 address counts as its IPv4 address), and the
// /64 it belongs to for IPv6, since one IPv6 host may hold a whole /64 (R4-2).
// Anything that is not an address is returned unchanged.
func limitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

// clientIP is the address rate limits are keyed on. It is the connection's
// address, unless that address is a trusted proxy (FERVID_TRUSTED_PROXIES):
// then it is the right-most X-Forwarded-For entry that is not itself a
// trusted proxy. A malformed entry in that walk falls back to the connection
// address, so a forged header cannot pick an arbitrary key.
func (a *App) clientIP(r *http.Request) string {
	host := remoteIP(r.RemoteAddr)
	trusted := func(value string) bool {
		ip, err := netip.ParseAddr(value)
		if err != nil {
			return false
		}
		for _, raw := range a.cfg.TrustedProxies {
			raw = strings.TrimSpace(raw)
			if prefix, e := netip.ParsePrefix(raw); e == nil && prefix.Contains(ip) {
				return true
			}
			if allowed, e := netip.ParseAddr(raw); e == nil && allowed == ip {
				return true
			}
		}
		return false
	}
	if !trusted(host) {
		return host
	}
	chain := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(chain) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(chain[i])
		if net.ParseIP(candidate) == nil {
			return host
		}
		if !trusted(candidate) {
			return candidate
		}
	}
	return host
}

// warnUntrustedProxy logs one warning per process the first time a request
// arrives from a loopback or private address carrying X-Forwarded-For while
// FERVID_TRUSTED_PROXIES is empty (V-adm-06). Such a request almost
// certainly came through a reverse proxy, so every visitor is being counted
// as the proxy: they share one sign-in allowance and the audit log records
// the proxy's address.
func (a *App) warnUntrustedProxy(r *http.Request) {
	if len(a.cfg.TrustedProxies) > 0 || r.Header.Get("X-Forwarded-For") == "" || a.proxyWarned.Load() {
		return
	}
	peer, err := netip.ParseAddr(remoteIP(r.RemoteAddr))
	if err != nil || !(peer.IsLoopback() || peer.IsPrivate()) {
		return
	}
	if a.proxyWarned.Swap(true) || a.log == nil {
		return
	}
	a.log.Warn("requests are arriving through a reverse proxy, but FERVID_TRUSTED_PROXIES is not set: every visitor is counted as the proxy's address for sign-in limits and the audit log. Set FERVID_TRUSTED_PROXIES to the proxy's address (127.0.0.1 behind Caddy on the same host).", "proxy", peer.String())
}

// securityBoundary sets the browser security headers on every response. For
// anything but GET, HEAD and OPTIONS it also refuses cross-site submissions
// (by Sec-Fetch-Site and Origin; a forwarded Host is never trusted) with 403,
// and rate-limits posts to /login and its sub-pages with 429 per client
// (limitBucket). Posts to the password-reset pages also share a global
// allowance of their own (resetKey; passwordResetRequest applies it to reset
// requests); failed sign-ins are held to theirs by loginPost.
func (a *App) securityBoundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.warnUntrustedProxy(r)
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cache-Control", "private, no-store")
		if a.cfg.SecureCookies {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			// Same-site sibling origins are not trusted. Do not trust forwarded Host.
			site := r.Header.Get("Sec-Fetch-Site")
			origin := r.Header.Get("Origin")
			scheme := "http"
			if a.cfg.SecureCookies || r.TLS != nil {
				scheme = "https"
			}
			invalid := site == "cross-site" || site == "same-site"
			if origin != "" {
				u, err := url.Parse(origin)
				invalid = invalid || err != nil || u.Scheme != scheme || !strings.EqualFold(u.Host, r.Host) || u.User != nil
			}
			if invalid {
				http.Error(w, "Cross-origin form submission refused.", http.StatusForbidden)
				return
			}
			if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/login/") {
				now := time.Now()
				perIP, global := a.loginLimits()
				// Raw load first: every post counts, per client (limitBucket),
				// against loginFloodFactor times the wrong-password limit. Wrong
				// passwords themselves are counted by loginPost (decision 22).
				floodKey := "ip:" + limitBucket(a.clientIP(r))
				ok, crowded := a.authLimits.take(floodKey, perIP*loginFloodFactor, now)
				// A sign-in or reset request turned away only because the limiter
				// is full goes on to its handler, which lets it through only for a
				// known device (R4-2).
				if crowded && (r.URL.Path == "/login" || r.URL.Path == "/login/help") {
					ok = true
					r = r.WithContext(context.WithValue(r.Context(), crowdedLimiterKey{}, true))
				}
				if !ok {
					a.refuseSignIn(w, r, refusalFlood, a.authLimits.retryIn(floodKey, now), "", nil)
					return
				}
				if r.URL.Path != "/login" && r.URL.Path != "/login/help" && !a.authLimits.allow(resetKey, global, now) {
					a.refuseSignIn(w, r, refusalResetBusy, time.Minute, "", nil)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// resetKey is the shared authLimits key for the password-reset pages' global
// allowance (R4-2).
const resetKey = "reset"

// crowdedLimiterKey marks, on the request context, a sign-in or reset request
// the per-client limiter could not track because it was full.
type crowdedLimiterKey struct{}

// limiterCrowded reports whether securityBoundary marked r with
// crowdedLimiterKey.
func limiterCrowded(r *http.Request) bool {
	crowded, _ := r.Context().Value(crowdedLimiterKey{}).(bool)
	return crowded
}

// signInRefusal is one reason a sign-in page post is refused by a limit:
// the sentence shown (with %s for the wait, when it has one) and the words
// the audit line uses.
type signInRefusal struct {
	message, audit string
}

// The sign-in refusals (decision 22, V-adm-02).
var (
	refusalFlood     = signInRefusal{"Too many sign-in attempts from your network. Wait %s and try again.", "too many attempts from this address"}
	refusalCrowded   = signInRefusal{"Sign-in is very busy right now. Wait a minute and try again, or use a device you have signed in on before.", "sign-in very busy, and not a known device"}
	refusalNetwork   = signInRefusal{"Too many wrong passwords from your network. Wait %s and try again, or use a device you have signed in on before.", "too many wrong passwords from this address"}
	refusalAccount   = signInRefusal{"Too many wrong passwords for this account. Use a device you have signed in on before, or wait %s and try again.", "too many wrong passwords for this account, and not a known device"}
	refusalDevice    = signInRefusal{"Too many wrong passwords on this device. Wait %s and try again.", "too many wrong passwords on this known device"}
	refusalResetBusy = signInRefusal{"Too many password reset requests right now. Wait a minute and try again.", "too many password reset requests"}
)

// waitText words a wait for a refusal sentence: "a minute", "15 minutes".
func waitText(d time.Duration) string {
	minutes := int((d + time.Minute - time.Second) / time.Minute)
	if minutes <= 1 {
		return "a minute"
	}
	return strconv.Itoa(minutes) + " minutes"
}

// refusedAuditKey is the shared authLimits key that bounds refusal audit
// lines when the limiter is too full to track them per client.
const refusedAuditKey = "refused-audit"

// refuseSignIn answers a sign-in page post refused by a limit with 429 and
// Retry-After, drawing the page that was posted to (sign-in, sign-in help or
// set a new password) with the reason as its error. It audits the refusal as
// one "login_refused" line per client address and reason per minute (email
// is the address typed, when known; userID the account it names, if any).
func (a *App) refuseSignIn(w http.ResponseWriter, r *http.Request, why signInRefusal, retry time.Duration, email string, userID *int64) {
	if retry <= 0 {
		retry = time.Minute
	}
	message := why.message
	if strings.Contains(message, "%s") {
		message = strings.Replace(message, "%s", waitText(retry), 1)
	}
	a.auditSignInRefusal(r, why, email, userID)
	w.Header().Set("Retry-After", strconv.Itoa(int((retry+time.Second-1)/time.Second)))
	if a.tpl == nil || a.auth == nil { // a bare App in a unit test
		http.Error(w, message, http.StatusTooManyRequests)
		return
	}
	switch r.URL.Path {
	case "/login/help":
		data := a.resetPageData(r)
		data.Error = message
		a.renderStatus(w, r, http.StatusTooManyRequests, "login_help", data)
	case "/login":
		a.renderStatus(w, r, http.StatusTooManyRequests, "login", PageData{Title: "Login", LoginNext: auth.SafeReturnPath(r.FormValue("next")), Error: message})
	default:
		a.renderStatus(w, r, http.StatusTooManyRequests, "password_reset", PageData{Title: "Set a new password", Error: message})
	}
}

// auditSignInRefusal writes the audit line for a refused sign-in page post,
// at most once per client address and reason per minute (and, when the
// limiter is too full to track that, at most ten a minute in all), so a flood
// cannot flood the log. The actor is the unknown person at that address.
func (a *App) auditSignInRefusal(r *http.Request, why signInRefusal, email string, userID *int64) {
	if a.st == nil {
		return
	}
	now := time.Now()
	client := a.clientIP(r)
	ok, crowded := a.authLimits.take("refused:"+limitBucket(client)+":"+why.audit, 1, now)
	if crowded {
		ok = a.authLimits.allow(refusedAuditKey, 10, now)
	}
	if !ok {
		return
	}
	in := store.AuditInput{ActorName: unknownSignInActor(email), Action: "login_refused", EntityType: "user", EntityID: userID,
		Summary: "Sign-in refused: " + why.audit + ". Further refusals from this address for the same reason within a minute are not listed.", IP: client}
	if r.URL.Path != "/login" {
		in.Summary = "Sign-in help refused: " + why.audit + ". Further refusals from this address for the same reason within a minute are not listed."
	}
	a.recordAudit(r, in)
}

// unknownSignInActor is the actor named on a failed or refused sign-in: the
// person at the keyboard is not known, only the email they typed (V-adm-05).
func unknownSignInActor(email string) string {
	if email == "" {
		return "Unknown (sign-in)"
	}
	return "Unknown (sign-in as " + email + ")"
}

// staticAssets are the release assets publicStatic serves from web/static.
var staticAssets = []string{"fervid-ds.css", "fervid-app.js", "fervid-logo.svg", "dosa-favicon.svg", "dosa-mark-dark.svg", "budget-planner.css", "budget-ux.css", "budget-planner.js", "htmx.min.js", "tutorials.js"}

// staticVersion is a release asset's content stamp: the first 12 hex digits
// of the SHA-256 of web/static/name, or "" when the file cannot be read.
func staticVersion(name string) string {
	body, err := os.ReadFile(filepath.Join("web", "static", name))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:6])
}

// startupStaticVersions are the release assets' stamps, read once, for the
// addresses the pages link to.
var startupStaticVersions = sync.OnceValue(func() map[string]string {
	versions := map[string]string{}
	for _, name := range staticAssets {
		if v := staticVersion(name); v != "" {
			versions[name] = v
		}
	}
	return versions
})

// staticURL is the address pages use for a release asset:
// /static/name?v=<content stamp>. A new release changes the stamp, so a
// browser may keep each address for a year (R2-27). Without a stamp (the file
// could not be read) the plain address is used, which is never cached long.
func staticURL(name string) string {
	if v := startupStaticVersions()[name]; v != "" {
		return "/static/" + name + "?v=" + v
	}
	return "/static/" + name
}

// publicStatic serves only the named release assets from web/static, so a
// file copied there by accident cannot be downloaded and no directory listing
// is shown. The design-system reference page (_kitchensink.html) is a
// development aid served only when devPages is set (FERVID_DEV_PAGES), which
// the component test suite does and production never does.
// The directory is relative, so the server must run from the repository root.
//
// An address carrying the stamp of the file as it is now (see staticURL) may
// be cached for a year. Any other address, a stale stamp included, is
// revalidated on every use, so a browser never keeps an old file under a new
// stamp. Pages keep securityBoundary's no-store.
func publicStatic(devPages bool) http.Handler {
	allowed := map[string]bool{}
	for _, name := range staticAssets {
		allowed[name] = true
	}
	if devPages {
		allowed["_kitchensink.html"] = true
	}
	files := http.FileServer(http.Dir("web/static"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if !allowed[name] {
			http.NotFound(w, r)
			return
		}
		if v := r.URL.Query().Get("v"); v != "" && v == staticVersion(name) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// gzipResponses compresses text responses (pages, CSV, CSS, JavaScript, SVG)
// for a client that accepts gzip (R2-27). It leaves alone a response that is
// already encoded, a partial or empty one, and a HEAD or Range request. Every
// text response says Vary: Accept-Encoding, compressed or not.
//
// A request another site started (Sec-Fetch-Site cross-site or same-site) is
// never compressed, and an HTML page only for a request the browser marks as
// the app's own (same-origin, or none for a typed address or bookmark): a
// page's size must not tell an attacker who can make the browser send guesses
// whether a guess matched a secret on the page (BREACH). A client that sends
// no Sec-Fetch-Site gets its pages uncompressed.
func (a *App) gzipResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site := r.Header.Get("Sec-Fetch-Site")
		gw := &gzipResponse{ResponseWriter: w,
			allowed: r.Method != http.MethodHead && r.Header.Get("Range") == "" && site != "cross-site" && site != "same-site" && acceptsGzip(r),
			htmlOK:  site == "same-origin" || site == "none"}
		next.ServeHTTP(gw, r)
		// Not deferred: after a panic (an aborted download) the gzip trailer
		// must not be written, or the cut-off body would look complete.
		if err := gw.close(); err != nil {
			a.log.WarnContext(r.Context(), "gzip response not finished", "request_id", requestID(r), "error", err)
		}
	})
}

// acceptsGzip reports whether r's Accept-Encoding lists gzip with a quality
// above zero.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		if value, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			q, err := strconv.ParseFloat(value, 64)
			return err == nil && q > 0
		}
		return true
	}
	return false
}

// gzipWriters reuses gzip writers between responses.
var gzipWriters = sync.Pool{New: func() any {
	gz, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return gz
}}

// gzipResponse compresses the body once the response's headers show it is
// text; anything else passes through untouched.
type gzipResponse struct {
	http.ResponseWriter
	gz *gzip.Writer
	// allowed: the request may get a compressed answer at all; htmlOK: it
	// may get a compressed HTML page (see gzipResponses).
	allowed, htmlOK bool
	decided         bool
}

// WriteHeader decides, from the headers as they now are, whether to compress.
func (g *gzipResponse) WriteHeader(status int) {
	if !g.decided && status >= http.StatusOK {
		g.decided = true
		h := g.Header()
		contentType := h.Get("Content-Type")
		if !compressibleType(contentType) || h.Get("Content-Encoding") != "" {
			g.ResponseWriter.WriteHeader(status)
			return
		}
		h.Add("Vary", "Accept-Encoding")
		mediaType, _, _ := strings.Cut(contentType, ";")
		isHTML := strings.EqualFold(strings.TrimSpace(mediaType), "text/html")
		if g.allowed && (g.htmlOK || !isHTML) &&
			status != http.StatusNoContent && status != http.StatusNotModified && status != http.StatusPartialContent {
			h.Set("Content-Encoding", "gzip")
			h.Del("Content-Length")
			g.gz = gzipWriters.Get().(*gzip.Writer)
			g.gz.Reset(g.ResponseWriter)
		}
	}
	g.ResponseWriter.WriteHeader(status)
}

// Write sends body bytes, compressed when WriteHeader chose to. A first Write
// without a Content-Type has it sniffed here, as net/http would, so the
// choice can be made.
func (g *gzipResponse) Write(p []byte) (int, error) {
	if !g.decided {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(p))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

// Unwrap lets http.NewResponseController reach the connection beneath, for
// a handler that sets its own write deadline (tutorialMedia). Flush is
// gzipResponse's own, so a controller Flush never goes round it.
func (g *gzipResponse) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// FlushError sends what has been written so far. Before the first byte it
// first decides whether to compress, so the headers it sends say how the
// body that follows is encoded; then it flushes the gzip buffer, and the
// connection beneath.
func (g *gzipResponse) FlushError() error {
	if !g.decided {
		g.WriteHeader(http.StatusOK)
	}
	if g.gz != nil {
		if err := g.gz.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(g.ResponseWriter).Flush()
}

// Flush is FlushError for callers that use http.Flusher.
func (g *gzipResponse) Flush() { _ = g.FlushError() }

// close finishes the compressed body, if there is one, and returns the writer
// to the pool.
func (g *gzipResponse) close() error {
	if g.gz == nil {
		return nil
	}
	err := g.gz.Close()
	gzipWriters.Put(g.gz)
	g.gz = nil
	return err
}

// compressibleType reports whether a response of this Content-Type is text
// worth compressing.
func compressibleType(contentType string) bool {
	mediaType, _, _ := strings.Cut(contentType, ";")
	mediaType = strings.TrimSpace(strings.ToLower(mediaType))
	return strings.HasPrefix(mediaType, "text/") || mediaType == "application/javascript" ||
		mediaType == "application/json" || mediaType == "image/svg+xml"
}
