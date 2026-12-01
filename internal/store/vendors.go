package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The vendor master: list, search, create and update vendors.
//
// The one rule this file exists to enforce: bank details are gated on the
// DATA, not on the markup. Every read takes the caller's PermissionSet and,
// when it does not hold vendor_bank:view, the bank columns are left out of the
// SELECT list entirely — they are never fetched, never scanned and never
// present on the returned value. A handler that forgets to check, or a
// template that prints a field it should not, therefore still cannot leak
// them: there is nothing in memory to leak.
//
// That is why Bank is a pointer. A zero-valued struct would be
// indistinguishable from "this vendor has no bank details on file"; nil says
// "this caller was not shown them", and the two are different facts.

// Vendor is one vendor as a particular caller may see it.
type Vendor struct {
	ID          int64
	Name        string
	DisplayName string
	VendorType  string // company | proprietor | individual
	Status      string // active | inactive
	Categories  string // comma separated, free text — used for vendor reporting

	GSTIN      string
	PAN        string
	MSMEUdyam  string
	TDSSection string
	TDSRate    string

	ContactPerson string
	Phone         string
	Email         string
	Address       string
	City          string
	State         string
	StateCode     string

	// Bank is nil unless the caller holds vendor_bank:view. See the file
	// comment: nil means "withheld", not "empty".
	Bank *VendorBank

	Notes     string
	CreatedAt time.Time
	UpdatedAt time.Time

	// PaidThisYear and OpenRequests are list-screen context; only ListVendors
	// fills them in and they are zero everywhere else.
	PaidThisYear        int64
	PaidTotalVisible    bool
	RequestTotalVisible bool
	OpenRequests        int

	// Revision is the revision the vendor's form carries (vendorRevision);
	// only Vendor fills it in.
	Revision string
}

// VendorBank is the restricted block. Default payment mode and payment terms
// belong to it because the approved screen puts them inside the same
// restricted fieldset: how a vendor is paid is part of how they are banked.
type VendorBank struct {
	AccountName        string
	AccountNumber      string
	IFSC               string
	BankName           string
	Branch             string
	UPIID              string
	DefaultPaymentMode string
	PaymentTermsDays   int
}

// VendorListOptions mirrors the four filters the approved list screen offers.
// An empty Status means "active", which is what the screen defaults to.
type VendorListOptions struct {
	Query        string
	VendorType   string
	Category     string
	Status       string // "active" (default) | "inactive" | "all"
	MissingGSTIN bool
	Limit        int
	Offset       int
	// ViewerID is the reader, for the payment rule behind "Paid this year".
	ViewerID int64
}

// VendorInput is one submitted vendor record. Bank is applied only when the
// caller holds vendor_bank:edit; see UpdateVendor.
type VendorInput struct {
	Name        string
	DisplayName string
	VendorType  string
	Status      string
	Categories  string

	GSTIN      string
	PAN        string
	MSMEUdyam  string
	TDSSection string
	TDSRate    string

	ContactPerson string
	Phone         string
	Email         string
	Address       string
	City          string
	State         string
	StateCode     string

	Notes string

	Bank *VendorBank

	// Revision is the vendor's form revision as the form was drawn
	// (Vendor.Revision); UpdateVendor refuses a form older than the vendor
	// (ruling R4-3). Blank is not checked.
	Revision string
}

// The allowed values of VendorInput.VendorType and VendorInput.Status.
var vendorTypes = []string{"company", "proprietor", "individual"}
var vendorStatuses = []string{"active", "inactive"}

// vendorColumns is everything a vendor is apart from its bank block.
const vendorColumns = `id,name,display_name,vendor_type,status,categories,
	gstin,pan,msme_udyam,tds_section,tds_rate,
	contact_person,phone,email,address,city,state,state_code,
	notes,created_at,updated_at`

// vendorBankColumns is appended only for a caller holding vendor_bank:view.
const vendorBankColumns = `,bank_account_name,bank_account_number,bank_ifsc,
	bank_name,bank_branch,upi_id,default_payment_mode,payment_terms_days`

// canSeeBank is the gate. A nil permission set is a caller whose permissions
// could not be resolved; that is a denial, never an absence of policy.
func canSeeBank(perms PermissionSet) bool {
	return perms != nil && perms.Can("vendor_bank", "view")
}

// canEditBank reports whether the caller may change bank details. It needs
// view as well as edit: someone who cannot see the bank block is shown no bank
// fields, so their save would otherwise overwrite it with blanks.
func canEditBank(perms PermissionSet) bool {
	return canSeeBank(perms) && perms.Can("vendor_bank", "edit")
}

// vendorSelect is the SELECT column list, with the bank columns only when
// withBank is set.
func vendorSelect(withBank bool) string {
	if withBank {
		return vendorColumns + vendorBankColumns
	}
	return vendorColumns
}

// Which payments are a vendor's. One rule, shared by the list's "Paid this
// year" (vendorPaidCTE) and the vendor's Payments tab (VendorPayments):
//
//   - a payment carrying vendor_id is that vendor's, whatever its payee text
//     says, so renaming a vendor keeps its history;
//   - a payment with no vendor_id (a direct ledger entry or a pre-v10 row) is
//     the vendor's whose name equals its payee exactly, trimmed and
//     case-insensitive — never LIKE or a prefix — so a payment can be missed
//     but is never credited to the wrong vendor.
//
// paymentPayeeKey and vendorNameKey are the two sides of that comparison.
const paymentPayeeKey = `lower(trim(COALESCE(py.vendor_payee,'')))`

func vendorNameKey(name string) string { return `lower(trim(` + name + `))` }

// vendorPaidCTE totals this year's non-voided payments per vendor that the
// payment rule of ruling R3-6 (paymentRuleSQL, passed in as rule) lets the
// reader see, so the total equals the vendor's Payments tab (R4-10). It
// matches payments to vendors by the rule above, in one pass over the
// ledger: linked payments grouped by vendor_id, plus unlinked ones grouped
// by payee and joined to the vendor of that name.
// Totalling once and joining keeps the list fast whatever the planner's
// statistics say; a per-vendor subquery with an OR scanned the whole ledger
// once per vendor. The year is a paid_on range, not substr(paid_on,…), so
// idx_payments_paid_on serves it: each pair of ? is the year and the next year.
// The unary + on the IS NULL tests keeps the planner off idx_payments_voided
// and idx_payments_vendor, whose NULLs cover most of the ledger. The
// arguments bind in order: the year, the next year, the rule's arguments, and
// those again for the second half.
func vendorPaidCTE(rule string) string {
	return `vendor_paid(vendor_id, amount) AS MATERIALIZED (
	SELECT vendor_id, SUM(amount) FROM (
		SELECT py.vendor_id AS vendor_id, py.amount AS amount FROM payments py
		 WHERE py.vendor_id IS NOT NULL AND +py.voided_at IS NULL AND py.paid_on >= ? AND py.paid_on < ? AND ` + rule + `
		UNION ALL
		SELECT nv.id, byname.amount FROM (
			SELECT ` + paymentPayeeKey + ` AS payee, SUM(py.amount) AS amount FROM payments py
			 WHERE +py.vendor_id IS NULL AND +py.voided_at IS NULL AND py.paid_on >= ? AND py.paid_on < ? AND ` + rule + `
			 GROUP BY 1) byname
		JOIN vendors nv ON ` + vendorNameKey("nv.name") + ` = byname.payee)
	GROUP BY vendor_id) `
}

// vendorOpenCTE is the list screen's "Open requests" column: each vendor's
// requests whose status is in requestBuckets["open"], the same set behind
// /requests?bucket=open, so the count always matches that list. They are
// counted once, grouped by vendor, and joined: a count per vendor row fetched
// every request the vendor ever had to test its status (PERF-06).
// vendorOpenStatuses holds the bind arguments in the same order.
var vendorOpenCTE, vendorOpenStatuses = buildVendorOpenCTE()

// buildVendorOpenCTE builds vendorOpenCTE and its arguments.
func buildVendorOpenCTE() (string, []any) {
	statuses := append([]string(nil), requestBuckets["open"]...)
	sort.Strings(statuses) // deterministic SQL text, whatever order the map holds
	args := make([]any, 0, len(statuses))
	for _, st := range statuses {
		args = append(args, st)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",")
	return `vendor_open(vendor_id, n) AS MATERIALIZED (SELECT vendor_id, COUNT(*) FROM payment_requests
		WHERE vendor_id IS NOT NULL AND status IN (` + placeholders + `) GROUP BY vendor_id)`, args
}

// scanVendor reads one row. withBank and withTotals must match the projection
// vendorSelect produced, so the scan targets and the column list can never
// drift apart.
// extra are scan targets for any columns after those.
func scanVendor(scanner rowScanner, withBank, withTotals bool, extra ...any) (Vendor, error) {
	var v Vendor
	dest := []any{
		&v.ID, &v.Name, &v.DisplayName, &v.VendorType, &v.Status, &v.Categories,
		&v.GSTIN, &v.PAN, &v.MSMEUdyam, &v.TDSSection, &v.TDSRate,
		&v.ContactPerson, &v.Phone, &v.Email, &v.Address, &v.City, &v.State, &v.StateCode,
		&v.Notes, &v.CreatedAt, &v.UpdatedAt,
	}
	var bank VendorBank
	if withBank {
		dest = append(dest,
			&bank.AccountName, &bank.AccountNumber, &bank.IFSC,
			&bank.BankName, &bank.Branch, &bank.UPIID,
			&bank.DefaultPaymentMode, &bank.PaymentTermsDays)
	}
	if withTotals {
		dest = append(dest, &v.PaidThisYear, &v.OpenRequests)
	}
	if err := scanner.Scan(append(dest, extra...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return v, ErrNotFound
		}
		return v, err
	}
	if withBank {
		v.Bank = &bank
	}
	return v, nil
}

// Vendor returns one vendor as the caller is entitled to see it, with the
// revision its form carries for this caller.
func (s *Store) Vendor(ctx context.Context, id int64, perms PermissionSet) (Vendor, error) {
	withBank := canSeeBank(perms)
	row := s.db.QueryRowContext(ctx, `SELECT `+vendorSelect(withBank)+` FROM vendors WHERE id=?`, id)
	v, err := scanVendor(row, withBank, false)
	v.Revision = vendorRevision(v)
	return v, err
}

// ListVendors is one page of the list screen: opt.Limit rows (300 when unset)
// from opt.Offset. It applies the same bank gate as Vendor: one screen cannot
// become a side door onto another's secret.
func (s *Store) ListVendors(ctx context.Context, opt VendorListOptions, perms PermissionSet) ([]Vendor, error) {
	vendors, _, err := s.VendorListPage(ctx, opt, perms)
	return vendors, err
}

// VendorListPage is ListVendors' page and VendorListTotals' footer from one
// statement, so the year's payments are totalled once per view (PERF-06).
// Each row carries the footer as window totals over the whole filter; a page
// past the end has no row to carry them, so they are counted separately, and
// the last page is read instead.
func (s *Store) VendorListPage(ctx context.Context, opt VendorListOptions, perms PermissionSet) ([]Vendor, VendorListTotals, error) {
	if opt.Limit <= 0 {
		opt.Limit = vendorListDefaultLimit
	}
	withBank := canSeeBank(perms)
	totals := VendorListTotals{}
	totals.PaidVisible, totals.RequestsVisible = canSeeVendorTotals(perms)
	inCategory, err := s.vendorsInCategory(ctx, opt.Category)
	if err != nil {
		return nil, totals, err
	}
	query, args := vendorListQuery(opt, perms, inCategory)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, totals, err
	}
	defer rows.Close()
	var out []Vendor
	for rows.Next() {
		v, err := scanVendor(rows, withBank, true, &totals.Count, &totals.PaidThisYear, &totals.OpenRequests)
		if err != nil {
			return nil, totals, err
		}
		v.PaidTotalVisible, v.RequestTotalVisible = totals.PaidVisible, totals.RequestsVisible
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, totals, err
	}
	if len(out) == 0 && opt.Offset > 0 {
		totals, err = s.vendorListTotals(ctx, opt, perms, inCategory)
		// Past the end: read the last page instead (R5-7).
		if last := PageOffset(opt.Offset, totals.Count, opt.Limit); err == nil && last < opt.Offset {
			opt.Offset = last
			return s.VendorListPage(ctx, opt, perms)
		}
	}
	totals.Offset = max(opt.Offset, 0)
	return out, totals, err
}

// canSeeVendorTotals reports whether the list may show "Paid this year" and
// "Open requests". "Paid this year" needs payment:view and totals only the
// payments the reader's payment rule reaches (R4-10); "Open requests" needs
// request:view over all records.
func canSeeVendorTotals(perms PermissionSet) (paid, requests bool) {
	paid = perms != nil && perms.Can("payment", "view")
	requests = perms != nil && perms.Can("request", "view") && perms.Scope("request") == ScopeAll
	return paid, requests
}

// VendorListTotals is the list footer: how many vendors the filter matches,
// and their paid-this-year and open-request totals, over every matching vendor
// rather than one page. A total the reader may not see is zero and marked not
// visible, as on each row.
type VendorListTotals struct {
	// Offset is where the page of rows starts: the offset asked for, or the
	// last page's when that was past the end (R5-7).
	Offset          int
	Count           int
	PaidThisYear    int64
	OpenRequests    int
	PaidVisible     bool
	RequestsVisible bool
}

// VendorListTotals totals ListVendors' filter, ignoring Limit and Offset. It
// sums the same query the rows come from, so a footer can never disagree with
// the rows beneath it.
func (s *Store) VendorListTotals(ctx context.Context, opt VendorListOptions, perms PermissionSet) (VendorListTotals, error) {
	inCategory, err := s.vendorsInCategory(ctx, opt.Category)
	if err != nil {
		return VendorListTotals{}, err
	}
	return s.vendorListTotals(ctx, opt, perms, inCategory)
}

// vendorListTotals is VendorListTotals with vendorsInCategory's answer
// already read, so VendorListPage doesn't read it twice.
func (s *Store) vendorListTotals(ctx context.Context, opt VendorListOptions, perms PermissionSet, inCategory []int64) (VendorListTotals, error) {
	var out VendorListTotals
	out.PaidVisible, out.RequestsVisible = canSeeVendorTotals(perms)
	query, args := vendorListFilter(opt, perms, inCategory)
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(paid_this_year),0), COALESCE(SUM(open_requests),0) FROM (`+query+`)`, args...).
		Scan(&out.Count, &out.PaidThisYear, &out.OpenRequests)
	return out, err
}

// vendorListDefaultLimit is the page size of a vendor list read with no Limit.
const vendorListDefaultLimit = 300

// vendorListQuery builds VendorListPage's SQL and its arguments: the filter,
// in name order, one page of it, each row followed by the count, paid and
// open-request totals of the whole filter. inCategory is vendorsInCategory's
// answer for opt.Category.
func vendorListQuery(opt VendorListOptions, perms PermissionSet, inCategory []int64) (string, []any) {
	if opt.Limit <= 0 {
		opt.Limit = vendorListDefaultLimit
	}
	query, args := vendorListFilter(opt, perms, inCategory)
	return `SELECT *, COUNT(*) OVER (), SUM(paid_this_year) OVER (), SUM(open_requests) OVER () FROM (` + query + `)
		ORDER BY name COLLATE NOCASE LIMIT ? OFFSET ?`, append(args, opt.Limit, max(opt.Offset, 0))
}

// vendorListFilter is every vendor opt matches, with the paid-this-year and
// open-request columns (zero when the reader may not see them), unordered and
// unlimited. inCategory is vendorsInCategory's answer for opt.Category, used
// only when opt filters by category.
func vendorListFilter(opt VendorListOptions, perms PermissionSet, inCategory []int64) (string, []any) {
	// Parameters bind in the order the SQL text names them: the year range
	// and payment rule (twice) and the open-status list, both in the WITH
	// clause, then the WHERE parameters.
	var args []any
	var ctes []string
	paidProjection, paidJoin, requestProjection, requestJoin := ",0 AS paid_this_year", "", ",0 AS open_requests", ""
	paidVisible, requestVisible := canSeeVendorTotals(perms)
	if paidVisible {
		rule, ruleArgs := paymentRuleSQL("py", perms.Scope("payment"), perms.Scope("request"), opt.ViewerID)
		ctes, paidProjection, paidJoin = append(ctes, vendorPaidCTE(rule)), ",COALESCE(vp.amount,0) AS paid_this_year", ` LEFT JOIN vendor_paid vp ON vp.vendor_id = v.id`
		year := time.Now().Year()
		from, to := strconv.Itoa(year), strconv.Itoa(year+1)
		args = append(append(append(args, from, to), ruleArgs...), from, to)
		args = append(args, ruleArgs...)
	}
	if requestVisible {
		ctes, requestProjection, requestJoin = append(ctes, vendorOpenCTE), ",COALESCE(vo.n,0) AS open_requests", ` LEFT JOIN vendor_open vo ON vo.vendor_id = v.id`
		args = append(args, vendorOpenStatuses...)
	}
	with := ""
	if len(ctes) > 0 {
		with = `WITH ` + strings.Join(ctes, `, `) + ` `
	}
	var where []string
	switch strings.ToLower(strings.TrimSpace(opt.Status)) {
	case "all":
	case "inactive":
		where = append(where, `status='inactive'`)
	default:
		where = append(where, `status='active'`)
	}
	if t := strings.ToLower(strings.TrimSpace(opt.VendorType)); t != "" && t != "all" {
		where = append(where, `lower(vendor_type)=?`)
		args = append(args, t)
	}
	if vendorCategoryFilter(opt.Category) != "" {
		ids := make([]string, len(inCategory))
		for i, id := range inCategory {
			ids[i] = strconv.FormatInt(id, 10)
		}
		where = append(where, `v.id IN (SELECT value FROM json_each(?))`)
		args = append(args, `[`+strings.Join(ids, `,`)+`]`)
	}
	if q := escapeLike(opt.Query); q != "" {
		where = append(where, `(lower(name) LIKE ? ESCAPE '\' OR lower(display_name) LIKE ? ESCAPE '\'
			OR lower(gstin) LIKE ? ESCAPE '\' OR lower(pan) LIKE ? ESCAPE '\' OR lower(city) LIKE ? ESCAPE '\')`)
		needle := "%" + q + "%"
		args = append(args, needle, needle, needle, needle, needle)
	}
	if opt.MissingGSTIN {
		where = append(where, `trim(gstin)=''`)
	}

	query := with + `SELECT ` + vendorSelect(canSeeBank(perms)) + paidProjection + requestProjection + ` FROM vendors v` + paidJoin + requestJoin
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, ` AND `)
	}
	return query, args
}

// VendorStats is the header line and the missing-GSTIN banner on the list
// screen. It is deliberately independent of the active filters: "3 missing a
// GSTIN" is a fact about the master, not about the current search.
type VendorStats struct {
	Total        int
	Active       int
	Inactive     int
	MissingGSTIN int
}

// VendorStats counts all, active, inactive, and active-without-GSTIN vendors.
func (s *Store) VendorStats(ctx context.Context) (VendorStats, error) {
	var out VendorStats
	err := s.db.QueryRowContext(ctx, `SELECT
		COUNT(*),
		COALESCE(SUM(status='active'),0),
		COALESCE(SUM(status='inactive'),0),
		COALESCE(SUM(status='active' AND trim(gstin)=''),0)
		FROM vendors`).Scan(&out.Total, &out.Active, &out.Inactive, &out.MissingGSTIN)
	return out, err
}

// VendorCategories is the list screen's category filter. Categories are a
// comma-separated free-text field on the vendor, so the option list is derived
// from what is actually in use rather than from a fixed enum nobody maintains.
func (s *Store) VendorCategories(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT categories FROM vendors WHERE trim(categories) <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]string{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		for _, token := range SplitCategories(raw) {
			seen[strings.ToLower(token)] = token
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(seen))
	for _, token := range seen {
		out = append(out, token)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out, nil
}

// vendorCategoryFilter is the category the list is filtered by, lower-cased,
// or "" for none.
func vendorCategoryFilter(category string) string {
	if c := strings.ToLower(strings.TrimSpace(category)); c != "all" {
		return c
	}
	return ""
}

// vendorsInCategory is the ids of the vendors holding category, a whole
// category ignoring case, read with SplitCategories exactly as
// VendorCategories reads the options, so "IT" never finds "Security" (ADM-02).
// It is nil when the list is not filtered by category.
func (s *Store) vendorsInCategory(ctx context.Context, category string) ([]int64, error) {
	want := vendorCategoryFilter(category)
	if want == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, categories FROM vendors WHERE trim(categories) <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(SplitCategories(raw), func(token string) bool { return strings.ToLower(token) == want }) {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// SplitCategories turns the stored comma-separated field into its tokens. It
// is exported because the list screen renders the same tokens as a "·" chain
// and both readings must agree on where the boundaries are.
func SplitCategories(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if token := strings.TrimSpace(part); token != "" {
			out = append(out, token)
		}
	}
	return out
}

// SearchVendors backs the request form's combobox. It takes no PermissionSet
// because it never has one to apply: a picker has no business carrying bank
// details, so it is hard-wired to the bank-free projection. Only active
// vendors are offered — an inactive vendor stays readable on the requests that
// already name it, but must not be pickable for new work.
//
// Ordering puts exact prefix matches first, because someone who has typed
// "sund" is looking for a vendor whose name starts that way, not one that
// merely contains it.
func (s *Store) SearchVendors(ctx context.Context, q string, limit int) ([]Vendor, error) {
	needle := escapeLike(q)
	if needle == "" {
		return nil, nil
	}
	switch {
	case limit <= 0:
		limit = 10
	case limit > 25:
		limit = 25
	}
	prefix := needle + "%"
	contains := "%" + needle + "%"

	rows, err := s.db.QueryContext(ctx, `SELECT `+vendorColumns+` FROM vendors
		WHERE status='active' AND (
			lower(name) LIKE ? ESCAPE '\' OR lower(display_name) LIKE ? ESCAPE '\'
			OR lower(gstin) LIKE ? ESCAPE '\' OR lower(city) LIKE ? ESCAPE '\')
		ORDER BY (CASE WHEN lower(name) LIKE ? ESCAPE '\' OR lower(display_name) LIKE ? ESCAPE '\'
			THEN 0 ELSE 1 END), name COLLATE NOCASE
		LIMIT ?`,
		contains, contains, contains, contains, prefix, prefix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Vendor
	for rows.Next() {
		v, err := scanVendor(rows, false, false)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SearchVendorNames lists active vendors whose name or short name contains q,
// prefix matches first, at most limit of them; a blank q lists them all in
// name order, up to limit. It is the picker for anyone who may raise a request
// (R2-4), so it returns the id, names and status only and matches on the names
// only: a requester learns nothing else about the vendor master. SQLite's LIKE
// already ignores ASCII case, so no column is lower-cased per row.
func (s *Store) SearchVendorNames(ctx context.Context, q string, limit int) ([]Vendor, error) {
	needle := escapeLike(q)
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,display_name,status FROM vendors
		WHERE status='active' AND (name LIKE ? ESCAPE '\' OR display_name LIKE ? ESCAPE '\')
		ORDER BY (CASE WHEN name LIKE ? ESCAPE '\' OR display_name LIKE ? ESCAPE '\' THEN 0 ELSE 1 END), name COLLATE NOCASE
		LIMIT ?`,
		"%"+needle+"%", "%"+needle+"%", needle+"%", needle+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Vendor
	for rows.Next() {
		var v Vendor
		if err := rows.Scan(&v.ID, &v.Name, &v.DisplayName, &v.Status); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// OpenRequestsForVendor lists the vendor's requests that can still end in a
// payment, which deactivating the vendor leaves payable but unpickable for new
// work (R2-19).
func (s *Store) OpenRequestsForVendor(ctx context.Context, vendorID int64) (OpenRequestList, error) {
	return s.openRequests(ctx, `vendor_id=? AND status IN (`+headOpenStatuses+`)`, vendorID)
}

// CheckVendorInput runs the checks CreateVendor and UpdateVendor run, without
// saving, so a form that refuses one field itself can still report every
// other bad field in the same answer.
func CheckVendorInput(in VendorInput) error {
	_, err := normalizeVendorInput(in)
	return err
}

// normalizeVendorInput trims every field and applies the two defaults the
// approved form itself defaults to, then validates. Returning a cleaned copy
// keeps the caller's value untouched. The name and display name are cleaned
// by CleanLine, so a name of invisible characters alone is blank (R3-15) and
// neither keeps control or bidi characters (R4-4).
func normalizeVendorInput(in VendorInput) (VendorInput, error) {
	in.Name = CleanLine(in.Name)
	in.DisplayName = CleanLine(in.DisplayName)
	in.VendorType = strings.ToLower(strings.TrimSpace(in.VendorType))
	in.Status = strings.ToLower(strings.TrimSpace(in.Status))
	in.Categories = strings.TrimSpace(in.Categories)
	in.GSTIN = strings.ToUpper(strings.TrimSpace(in.GSTIN))
	in.PAN = strings.ToUpper(strings.TrimSpace(in.PAN))
	in.MSMEUdyam = strings.TrimSpace(in.MSMEUdyam)
	in.TDSSection = strings.TrimSpace(in.TDSSection)
	in.TDSRate = strings.TrimSpace(in.TDSRate)
	in.ContactPerson = strings.TrimSpace(in.ContactPerson)
	in.Phone = strings.TrimSpace(in.Phone)
	in.Email = strings.TrimSpace(in.Email)
	in.Address = strings.TrimSpace(in.Address)
	in.City = strings.TrimSpace(in.City)
	in.State = strings.TrimSpace(in.State)
	in.StateCode = strings.TrimSpace(in.StateCode)
	in.Notes = strings.TrimSpace(in.Notes)

	if in.VendorType == "" {
		in.VendorType = "company"
	}
	if in.Status == "" {
		in.Status = "active"
	}
	if in.Name == "" {
		return in, wrapValidation("a vendor name is required")
	}
	if utf8.RuneCountInString(in.Name) > MaxNameLength {
		return in, NameTooLongError{Kind: "vendor"}
	}
	if err := checkVendorText(in); err != nil {
		return in, err
	}
	if !slices.Contains(vendorTypes, in.VendorType) {
		return in, wrapValidation("vendor type must be company, proprietor or individual")
	}
	if !slices.Contains(vendorStatuses, in.Status) {
		return in, wrapValidation("vendor status must be active or inactive")
	}
	if in.Bank != nil {
		bank := normalizedVendorBank(*in.Bank)
		in.Bank = &bank
	}
	if fields := vendorFieldErrors(in); fields != nil {
		return in, fmt.Errorf("%w: %w", ErrValidation, fields)
	}
	return in, nil
}

// The formats the vendor master accepts (R1-4). Every one may be left empty.
// GSTIN, PAN and IFSC are upper-cased before they are checked.
var (
	// A GSTIN is 2 state digits, a PAN, an entity code, a fixed 'Z' and a check
	// character. Only the shape is checked: the store records statutory
	// identifiers, it never computes tax from them.
	gstinPattern   = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)
	panPattern     = regexp.MustCompile(`^[A-Z]{5}[0-9]{4}[A-Z]$`)
	ifscPattern    = regexp.MustCompile(`^[A-Z]{4}0[A-Z0-9]{6}$`)
	accountPattern = regexp.MustCompile(`^[0-9]{9,18}$`)
	// A plain decimal. It keeps out NaN, Inf, exponents and signs, which
	// ParseFloat would take.
	tdsRatePattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

// TDSSection is one TDS section a vendor may carry, with the label the
// vendor form shows for it.
type TDSSection struct{ Code, Label string }

// vendorTDSSections are the sections the vendor form offers and the store
// accepts; blank is "Not applicable". A stored section outside them (saved
// before R5-11) is shown on the form and refused on the vendor's next save,
// never quietly cleared.
var vendorTDSSections = []TDSSection{
	{"194C", "194C — contractors"},
	{"194J", "194J — professional"},
	{"194Q", "194Q — purchase of goods"},
}

// VendorTDSSections returns a copy of the sections the vendor form offers.
func VendorTDSSections() []TDSSection { return slices.Clone(vendorTDSSections) }

// IsVendorTDSSection reports whether code is one of VendorTDSSections.
func IsVendorTDSSection(code string) bool {
	return slices.ContainsFunc(vendorTDSSections, func(s TDSSection) bool { return s.Code == code })
}

const maxPaymentTermsDays = 365

// PaymentTermsMessage is the refusal for payment terms outside 0–365 days. The
// form shows it too, for a value that is not a whole number at all.
const PaymentTermsMessage = "payment terms are whole days from 0 to 365"

// validTDSRate reports whether rate is a finite decimal from 0 to 100,
// optionally followed by the "%" the form's placeholder shows ("2%" or "2 %").
func validTDSRate(rate string) bool {
	rate = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rate), "%"))
	if !tdsRatePattern.MatchString(rate) {
		return false
	}
	f, err := strconv.ParseFloat(rate, 64)
	return err == nil && f <= 100
}

// validOneEmail reports whether email is one bare address, with no display
// name: a vendor's contact address, or a user's sign-in and mail address.
func validOneEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Name == "" && addr.Address == email
}

// vendorFieldErrors checks the formats of a normalised vendor and returns a
// message for every field that is wrong, or nil. The bank block is checked
// only when it is part of the save.
func vendorFieldErrors(in VendorInput) VendorFieldErrors {
	out := VendorFieldErrors{}
	check := func(field, value string, ok bool, msg string) {
		if value != "" && !ok {
			out[field] = msg
		}
	}
	check("gstin", in.GSTIN, gstinPattern.MatchString(in.GSTIN), "a GSTIN is 15 characters in the form 29AABCS1429B1ZQ; leave it blank if the vendor has none")
	check("pan", in.PAN, panPattern.MatchString(in.PAN), "a PAN is five letters, four digits and a letter, such as AABCS1429B")
	check("tds_section", in.TDSSection, IsVendorTDSSection(in.TDSSection), "choose a TDS section from the list, or Not applicable")
	check("tds_rate", in.TDSRate, validTDSRate(in.TDSRate), "the TDS rate is a percentage from 0 to 100, such as 2 or 1.5")
	check("email", in.Email, validOneEmail(in.Email), "enter one email address, such as accounts@example.com")
	if b := in.Bank; b != nil {
		check("bank_account_number", b.AccountNumber, accountPattern.MatchString(b.AccountNumber), "an account number is 9 to 18 digits")
		check("bank_ifsc", b.IFSC, ifscPattern.MatchString(b.IFSC), "an IFSC is four letters, a zero and six letters or digits, such as HDFC0000521")
		check("default_payment_mode", b.DefaultPaymentMode, IsPaymentMode(b.DefaultPaymentMode), "choose a default payment mode from the list")
		if b.PaymentTermsDays < 0 || b.PaymentTermsDays > maxPaymentTermsDays {
			out["payment_terms_days"] = PaymentTermsMessage
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// VendorFieldErrors is a vendor save refused for the format of one or more
// fields, keyed by the form field's name, so the form can mark each one.
type VendorFieldErrors map[string]string

// vendorFieldOrder is the order the checked fields appear on the form.
var vendorFieldOrder = []string{"gstin", "pan", "tds_section", "tds_rate", "email", "bank_account_number", "bank_ifsc", "default_payment_mode", "payment_terms_days"}

// Error lists the messages in form order.
func (e VendorFieldErrors) Error() string {
	var msgs []string
	for _, field := range vendorFieldOrder {
		if msg := e[field]; msg != "" {
			msgs = append(msgs, msg)
		}
	}
	return strings.Join(msgs, "; ")
}

// wrapValidation returns msg as an ErrValidation error.
func wrapValidation(msg string) error {
	return fmt.Errorf("%w: %s", ErrValidation, msg)
}

// vendorNameTaken refuses name when a vendor other than id has the same
// VendorKey (R3-15, V-req-14), naming that vendor. q is the caller's write transaction,
// or the database for CheckVendorName's early check.
func vendorNameTaken(ctx context.Context, q rowQuerier, name string, id int64) error {
	var other string
	err := q.QueryRowContext(ctx, `SELECT name FROM vendors WHERE name_key=? AND id<>? ORDER BY id LIMIT 1`, VendorKey(name), id).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return VendorNameTakenError{Other: other}
}

// VendorNameTakenError refuses a vendor name another vendor already has once
// case, spacing and invisible characters are ignored. It is an ErrDuplicate,
// as the unique index's refusal is, and names the other vendor so the form
// can say which one to rename.
type VendorNameTakenError struct{ Other string }

// Message is the sentence the vendor form shows.
func (e VendorNameTakenError) Message() string {
	return fmt.Sprintf("Another vendor, %s, already has this name. Rename one of them.", e.Other)
}

func (e VendorNameTakenError) Error() string { return ErrDuplicate.Error() + ": " + e.Message() }

// Is makes errors.Is(err, ErrDuplicate) true for a VendorNameTakenError.
func (e VendorNameTakenError) Is(target error) bool { return target == ErrDuplicate }

// CheckVendorName runs the save's name check without saving, so the vendor
// form can refuse a name another vendor has (a twin v36 listed, say) before
// it asks to confirm a deactivation that would only end in that refusal.
func (s *Store) CheckVendorName(ctx context.Context, id int64, name string) error {
	return vendorNameTaken(ctx, s.db, CleanLine(name), id)
}

// CreateVendor inserts a vendor, refusing a name another vendor already has
// once case, spacing and invisible characters are ignored (vendorNameTaken,
// run inside the write transaction, which holds SQLite's write lock from
// BEGIN, so no other save slips in between). A stored pair of twins (listed
// by v36 in the audit log) is refused on its next save until one is renamed.
// The unique index on lower(name) stays as a backstop and classify turns it
// into ErrDuplicate.
func (s *Store) CreateVendor(ctx context.Context, actor User, in VendorInput) (int64, error) {
	in, err := normalizeVendorInput(in)
	if err != nil {
		return 0, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := vendorNameTaken(ctx, tx, in.Name, 0); err != nil {
		return 0, err
	}

	res, err := tx.ExecContext(ctx, `INSERT INTO vendors(
		name,name_key,display_name,vendor_type,status,categories,
		gstin,pan,msme_udyam,tds_section,tds_rate,
		contact_person,phone,email,address,city,state,state_code,notes)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.Name, VendorKey(in.Name), in.DisplayName, in.VendorType, in.Status, in.Categories,
		in.GSTIN, in.PAN, in.MSMEUdyam, in.TDSSection, in.TDSRate,
		in.ContactPerson, in.Phone, in.Email, in.Address, in.City, in.State, in.StateCode, in.Notes)
	if err != nil {
		return 0, classify(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if in.Bank != nil {
		if err := writeVendorBankTx(ctx, tx, id, in.Bank); err != nil {
			return 0, classify(err)
		}
	}
	bankGiven := in.Bank != nil && normalizedVendorBank(*in.Bank) != (VendorBank{})
	after := vendorAuditPayload(in, bankGiven)
	if bankGiven {
		// Which payment details it was given, by name only (as an edit
		// names what it changed), never the values.
		after["bank_changed_parts"] = bankChangedParts(VendorBank{}, *in.Bank)
	}
	if err := recordAuditTx(ctx, tx, AuditInput{
		ActorID: &actor.ID, ActorName: actor.Name, Action: "create",
		EntityType: "vendor", EntityID: &id,
		Summary: "Created vendor " + in.Name,
		After:   after,
	}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// UpdateVendor rewrites a vendor. The bank block is applied only when the
// caller holds vendor_bank:edit, and is otherwise IGNORED rather than
// rejected: an Accounts clerk without the bank permission must be able to fix
// a phone number without wiping — or being blocked by — a block they cannot
// even see. Refusing the whole save would make the contact fields unusable to
// exactly the people who maintain them.
func (s *Store) UpdateVendor(ctx context.Context, actor User, id int64, in VendorInput, perms PermissionSet) error {
	_, err := s.UpdateVendorReport(ctx, actor, id, in, perms)
	return err
}

// UpdateVendorReport is UpdateVendor that also reports whether the vendor's
// payment destination (account name, account number, IFSC or UPI ID)
// changed, which bumps its bank revision and stamps who changed it and when
// (see vendor_bank_change.go). The caller tells the Accounts Managers.
func (s *Store) UpdateVendorReport(ctx context.Context, actor User, id int64, in VendorInput, perms PermissionSet) (destinationChanged bool, err error) {
	if !canEditBank(perms) {
		in.Bank = nil // ignored, so neither checked nor written
	}
	in, err = normalizeVendorInput(in)
	if err != nil {
		return false, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	err = updateVendorTx(ctx, tx, actor, id, in, perms, &destinationChanged)
	if err != nil {
		return false, err
	}
	return destinationChanged, tx.Commit()
}

// updateVendorTx is UpdateVendorReport's work inside its transaction; it
// does not commit. A save that changes nothing returns nil having written
// nothing.
func updateVendorTx(ctx context.Context, tx *sql.Tx, actor User, id int64, in VendorInput, perms PermissionSet, destinationChanged *bool) error {
	bankTouched := in.Bank != nil
	// Read the old values within the write transaction. Bank data is used only
	// to compare an authorized edit and is never included in audit JSON.
	beforeVendor, err := scanVendor(tx.QueryRowContext(ctx, `SELECT `+vendorSelect(bankTouched)+` FROM vendors WHERE id=?`, id), bankTouched, false)
	if err != nil {
		return err
	}
	before := vendorAuditPayload(vendorAuditInput(beforeVendor), false)
	// The form's revision is checked as its reader saw the vendor: with the
	// bank block only when they may see it.
	if in.Revision != "" {
		seen, err := scanVendor(tx.QueryRowContext(ctx, `SELECT `+vendorSelect(canSeeBank(perms))+` FROM vendors WHERE id=?`, id), canSeeBank(perms), false)
		if err != nil {
			return err
		}
		if err := requireFormRevision("vendor", in.Revision, vendorRevision(seen)); err != nil {
			return err
		}
	}
	bankChanged := bankTouched && normalizedVendorBank(*in.Bank) != normalizedVendorBank(*beforeVendor.Bank)
	destChanged := bankChanged && bankDestination(*in.Bank) != bankDestination(*beforeVendor.Bank)
	if err := vendorNameTaken(ctx, tx, in.Name, id); err != nil {
		return err
	}
	after := vendorAuditPayload(in, bankChanged)
	// Which bank fields changed, by name only, so the history tells a new
	// account from a new default mode (V-adm-13) without holding either.
	if bankChanged {
		after["bank_changed_parts"] = bankChangedParts(*beforeVendor.Bank, *in.Bank)
		after["bank_destination_changed"] = destChanged
	}
	// A save that changes nothing writes nothing (R5-11).
	if same, err := sameAudit(before, after); err != nil || same {
		return err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE vendors SET
		name=?,name_key=?,display_name=?,vendor_type=?,status=?,categories=?,
		gstin=?,pan=?,msme_udyam=?,tds_section=?,tds_rate=?,
		contact_person=?,phone=?,email=?,address=?,city=?,state=?,state_code=?,notes=?,
		updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		in.Name, VendorKey(in.Name), in.DisplayName, in.VendorType, in.Status, in.Categories,
		in.GSTIN, in.PAN, in.MSMEUdyam, in.TDSSection, in.TDSRate,
		in.ContactPerson, in.Phone, in.Email, in.Address, in.City, in.State, in.StateCode, in.Notes,
		id); err != nil {
		return classify(err)
	}

	if bankTouched {
		if err := writeVendorBankTx(ctx, tx, id, in.Bank); err != nil {
			return classify(err)
		}
	}
	summary := "Updated vendor " + in.Name
	if destChanged {
		if _, err := tx.ExecContext(ctx, `UPDATE vendors SET bank_revision=bank_revision+1, bank_changed_at=CURRENT_TIMESTAMP, bank_changed_by=? WHERE id=?`, actor.ID, id); err != nil {
			return classify(err)
		}
		summary += "; changed where the vendor is paid"
	}
	if err := recordAuditTx(ctx, tx, AuditInput{
		ActorID: &actor.ID, ActorName: actor.Name, Action: "update",
		EntityType: "vendor", EntityID: &id,
		Summary: summary,
		Before:  before,
		After:   after,
	}); err != nil {
		return err
	}
	*destinationChanged = destChanged
	return nil
}

// writeVendorBankTx saves a vendor's bank block, normalised as
// normalizedVendorBank does.
func writeVendorBankTx(ctx context.Context, tx *sql.Tx, id int64, bank *VendorBank) error {
	b := normalizedVendorBank(*bank)
	_, err := tx.ExecContext(ctx, `UPDATE vendors SET
		bank_account_name=?,bank_account_number=?,bank_ifsc=?,bank_name=?,bank_branch=?,
		upi_id=?,default_payment_mode=?,payment_terms_days=?,updated_at=CURRENT_TIMESTAMP
		WHERE id=?`,
		b.AccountName, b.AccountNumber, b.IFSC, b.BankName, b.Branch, b.UPIID,
		b.DefaultPaymentMode, b.PaymentTermsDays, id)
	return err
}

// vendorAuditPayload deliberately records that the bank block changed, never
// what it changed to. audit:view and vendor_bank:view are different
// permissions, and an account number in before/after JSON would be a second
// copy of the secret sitting behind the weaker of the two.
func vendorAuditPayload(in VendorInput, bankChanged bool) map[string]any {
	return map[string]any{
		"audit_version": 2, "name": in.Name, "display_name": in.DisplayName, "vendor_type": in.VendorType, "status": in.Status, "categories": in.Categories,
		"gstin": in.GSTIN, "pan": in.PAN, "msme_udyam": in.MSMEUdyam, "tds_section": in.TDSSection, "tds_rate": in.TDSRate,
		"contact_person": in.ContactPerson, "phone": in.Phone, "email": in.Email, "address": in.Address, "city": in.City, "state": in.State, "state_code": in.StateCode, "notes": in.Notes,
		"bank_changed": bankChanged,
	}
}

// vendorAuditInput copies a stored vendor's profile fields (never its bank
// block) into the shape vendorAuditPayload records.
func vendorAuditInput(v Vendor) VendorInput {
	return VendorInput{
		Name: v.Name, DisplayName: v.DisplayName, VendorType: v.VendorType, Status: v.Status, Categories: v.Categories,
		GSTIN: v.GSTIN, PAN: v.PAN, MSMEUdyam: v.MSMEUdyam, TDSSection: v.TDSSection, TDSRate: v.TDSRate,
		ContactPerson: v.ContactPerson, Phone: v.Phone, Email: v.Email, Address: v.Address,
		City: v.City, State: v.State, StateCode: v.StateCode, Notes: v.Notes,
	}
}

// normalizedVendorBank trims every bank field and upper-cases the IFSC. It is
// both what gets stored and what "did the bank block change?" compares.
func normalizedVendorBank(v VendorBank) VendorBank {
	v.AccountName = strings.TrimSpace(v.AccountName)
	v.AccountNumber = strings.TrimSpace(v.AccountNumber)
	v.IFSC = strings.ToUpper(strings.TrimSpace(v.IFSC))
	v.BankName = strings.TrimSpace(v.BankName)
	v.Branch = strings.TrimSpace(v.Branch)
	v.UPIID = strings.TrimSpace(v.UPIID)
	v.DefaultPaymentMode = strings.TrimSpace(v.DefaultPaymentMode)
	return v
}

// escapeLike neutralises the wildcards in a user-supplied search term so a
// query for "100%" is a search, not a match-everything. Mirrors ListPayments.
// It does not change case: LIKE already ignores ASCII case, and folding only
// the search text (Go lower-cases "É", SQLite does not) made a name typed as
// displayed find nothing (QUA-05).
func escapeLike(q string) string {
	q = strings.TrimSpace(q)
	if q == "" {
		return ""
	}
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
}

// VendorPayments is the vendor's Payments tab: the payments the shared rule
// (see paymentPayeeKey) gives vendor v, voided ones included, newest first,
// limited exactly as ListPayments limits the ledger, by the payment rule of
// ruling R3-6 (paymentRuleSQL): the payment data scope and, for a payment
// against a request, the request data scope.
func (s *Store) VendorPayments(ctx context.Context, v Vendor, scope, requestScope string, viewerID int64, limit, offset int) ([]Payment, error) {
	where, args := vendorPaymentsWhere(v, scope, requestScope, viewerID)
	args = append(args, limit, max(offset, 0))
	rows, err := s.db.QueryContext(ctx, paymentSelect+` WHERE `+where+` ORDER BY py.paid_on DESC, py.created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// VendorPaymentCount counts every payment VendorPayments lists for v, ignoring
// limit and offset. The tab reads it only for an offset past the end, to find
// the last page (R5-7).
func (s *Store) VendorPaymentCount(ctx context.Context, v Vendor, scope, requestScope string, viewerID int64) (int, error) {
	where, args := vendorPaymentsWhere(v, scope, requestScope, viewerID)
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) `+paymentFrom+` WHERE `+where, args...).Scan(&n)
	return n, err
}

// vendorPaymentsWhere is the predicate over payments py of what vendor v's
// Payments tab lists, and its arguments: v's payments by the shared payee
// rule, within the payment rule (paymentRuleSQL).
func vendorPaymentsWhere(v Vendor, scope, requestScope string, viewerID int64) (string, []any) {
	where := `(py.vendor_id = ? OR (py.vendor_id IS NULL AND ` + paymentPayeeKey + ` = ` + vendorNameKey("?") + `))`
	inScope, scopeArgs := paymentRuleSQL("py", scope, requestScope, viewerID)
	return where + ` AND ` + inScope, append([]any{v.ID, v.Name}, scopeArgs...)
}
