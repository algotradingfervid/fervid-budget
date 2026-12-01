// Command seed builds a throwaway Fervid Budget database with production-like
// volume for local load testing: ~150,000 payment requests over 24 months,
// ~120,000 payments (some in installments), 2,000 vendors, 200 users, budgets
// for every head and month, audit rows and in-app notifications.
//
// The database is opened through internal/store, so the schema, migrations,
// default roles and settings are exactly the app's. Bulk rows are then written
// with batched SQL in one transaction; the financial-limit triggers (which sum
// the whole table on every insert) are dropped for the bulk load and
// re-installed, with their limit check, by re-opening through store.Open.
//
// Every login user gets a random password. Passwords go only to the JSON
// credentials file written next to the database (mode 0600), never stdout.
//
//	go run ./tools/loadtest/seed -db .work/loadtest/loadtest.db
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// Role ids are the four system roles the migrations create, in this order.
const (
	roleRequester = 1
	roleManager   = 2
	roleAccounts  = 3
	roleAdmin     = 4
)

const tsLayout = "2006-01-02 15:04:05"

type options struct {
	db        string
	requests  int
	projects  int
	heads     int
	vendors   int
	users     int
	months    int
	randSeed  uint64
	credsPath string
}

// Credentials is the file the load generator reads.
type Credentials struct {
	GeneratedAt string         `json:"generated_at"`
	DB          string         `json:"db"`
	Users       []CredUser     `json:"users"`
	Heads       []CredHead     `json:"heads"`
	Vendors     []int64        `json:"vendors"`
	Projects    []int64        `json:"projects"`
	Stats       map[string]int `json:"stats"`
}

type CredUser struct {
	ID       int64  `json:"id"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Password string `json:"password"`
}

type CredHead struct {
	ProjectID int64 `json:"project_id"`
	HeadID    int64 `json:"head_id"`
}

type user struct {
	id       int64
	name     string
	email    string
	role     int
	password string
	approver int64
}

type head struct {
	id, project int64
	weight      float64
}

type vendor struct {
	id   int64
	name string
}

type request struct {
	id                           int64
	number                       string
	status                       string
	treatment, typ               string
	category                     string
	categoryID                   any
	project, head, vendor        any
	payee, title, purpose        string
	amount                       int64
	neededBy, invoiceNo          any
	invoiceDate, expenseDate     any
	advanceReason                string
	counterparty                 string
	expectedReturn               any
	repaymentNotes               string
	urgent                       int
	urgencyReason                string
	requester, manager           int64
	approvedAmount, approvedBy   any
	approvedAt                   any
	decisionReason, cancelReason string
	onHold                       int
	holdReason                   string
	processingBy, processingAt   any
	concernOpen                  int
	reminderLast                 any
	created, updated             time.Time
	displayPayee                 string
}

type payment struct {
	head, vendor  any
	paidOn        string
	amount        int64
	payee         string
	mode          string
	invoiceNo     any
	reference     string
	enteredBy     int64
	requestID     int64
	settlement    string
	partialReason string
	submissionKey string
	created       time.Time
	seq           int // links the payment's audit row to its final id
}

type audit struct {
	actor      int64
	actorName  string
	action     string
	entityType string
	entityID   int64
	summary    string
	after      string
	at         time.Time
	paySeq     int // >0: entityID becomes the id of the payment with this seq
}

type notification struct {
	user      int64
	event     string
	requestID int64
	title     string
	body      string
	href      string
	readAt    any
	at        time.Time
}

func main() {
	var o options
	flag.StringVar(&o.db, "db", "", "path of the NEW database file to create (must not exist; never under data/)")
	flag.IntVar(&o.requests, "requests", 150000, "number of payment requests")
	flag.IntVar(&o.projects, "projects", 40, "number of projects")
	flag.IntVar(&o.heads, "heads", 300, "number of budget heads (spread over the projects)")
	flag.IntVar(&o.vendors, "vendors", 2000, "number of vendors")
	flag.IntVar(&o.users, "users", 200, "number of users (requesters, managers, accounts, admins)")
	flag.IntVar(&o.months, "months", 24, "months of history")
	flag.Uint64Var(&o.randSeed, "seed", 20261127, "random seed (same seed, same data shape)")
	flag.StringVar(&o.credsPath, "creds", "", "credentials JSON path (default <db>.credentials.json)")
	flag.Parse()
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(o options) error {
	if o.db == "" {
		return fmt.Errorf("-db is required")
	}
	abs, err := filepath.Abs(o.db)
	if err != nil {
		return err
	}
	for _, part := range strings.Split(filepath.ToSlash(abs), "/") {
		if part == "data" {
			return fmt.Errorf("refusing %s: a load-test database must not live under a data/ directory", abs)
		}
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(abs + suffix); err == nil {
			return fmt.Errorf("refusing %s: it already exists; pick a new path", abs+suffix)
		}
	}
	if o.credsPath == "" {
		o.credsPath = abs + ".credentials.json"
	}
	if _, err := os.Lstat(o.credsPath); err == nil {
		return fmt.Errorf("refusing %s: credentials file already exists", o.credsPath)
	}
	if o.requests < 100 || o.projects < 1 || o.heads < o.projects || o.vendors < 10 || o.users < 20 || o.months < 3 {
		return fmt.Errorf("volumes too small")
	}

	start := time.Now()
	ctx := context.Background()
	rng := mrand.New(mrand.NewPCG(o.randSeed, o.randSeed^0x9e3779b97f4a7c15))

	st, err := store.Open(abs)
	if err != nil {
		return fmt.Errorf("open through store: %w", err)
	}
	fmt.Printf("schema + migrations ready (%s)\n", time.Since(start).Round(time.Millisecond))

	users, err := createUsers(ctx, st, o, rng)
	if err != nil {
		st.Close()
		return err
	}
	fmt.Printf("users: %d (%s)\n", len(users), time.Since(start).Round(time.Millisecond))

	g := &gen{o: o, rng: rng, now: time.Now().UTC(), users: users}
	if err := g.bulk(ctx, st.DB()); err != nil {
		st.Close()
		return err
	}
	if err := st.Close(); err != nil {
		return err
	}
	// Re-open through the store: re-installs the financial-limit triggers and
	// checks every amount column against the limits.
	st, err = store.Open(abs)
	if err != nil {
		return fmt.Errorf("re-open through store (limit check): %w", err)
	}
	if _, err := st.DB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		st.Close()
		return err
	}
	if err := st.Close(); err != nil {
		return err
	}

	creds := Credentials{GeneratedAt: time.Now().Format(time.RFC3339), DB: abs, Stats: g.stats}
	roleName := map[int]string{roleRequester: "Requester", roleManager: "Manager", roleAccounts: "Accounts", roleAdmin: "Admin"}
	for _, u := range users {
		creds.Users = append(creds.Users, CredUser{ID: u.id, Email: u.email, Name: u.name, Role: roleName[u.role], Password: u.password})
	}
	for _, h := range g.heads {
		creds.Heads = append(creds.Heads, CredHead{ProjectID: h.project, HeadID: h.id})
	}
	for _, v := range g.vendors {
		creds.Vendors = append(creds.Vendors, v.id)
	}
	creds.Projects = g.projectIDs
	b, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(o.credsPath, b, 0600); err != nil {
		return err
	}
	info, _ := os.Stat(abs)
	var size int64
	if info != nil {
		size = info.Size()
	}
	fmt.Printf("done in %s: %s (%.1f MB)\n", time.Since(start).Round(time.Millisecond), abs, float64(size)/1e6)
	keys := make([]string, 0, len(g.stats))
	for k := range g.stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  %-28s %d\n", k, g.stats[k])
	}
	fmt.Printf("credentials (passwords not shown): %s\n", o.credsPath)
	return nil
}

var firstNames = []string{"Aarav", "Vivaan", "Aditya", "Vihaan", "Arjun", "Sai", "Reyansh", "Krishna", "Ishaan", "Rohan",
	"Ananya", "Diya", "Priya", "Kavya", "Meera", "Sneha", "Pooja", "Lakshmi", "Divya", "Neha",
	"Rahul", "Suresh", "Ramesh", "Venkat", "Kiran", "Manoj", "Deepak", "Anil", "Sunil", "Ravi",
	"Swathi", "Harini", "Bhavana", "Keerthi", "Nandini", "Sravani", "Madhavi", "Padma", "Radha", "Sita"}
var lastNames = []string{"Reddy", "Rao", "Sharma", "Iyer", "Nair", "Naidu", "Patel", "Gupta", "Kumar", "Varma",
	"Menon", "Pillai", "Chowdary", "Joshi", "Desai", "Kulkarni", "Shetty", "Bhat", "Das", "Singh"}

func randomPassword() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	// hex guarantees letters+digits often but not always; add a fixed pair.
	return "Lt" + hex.EncodeToString(b) + "9"
}

// createUsers makes the users through the store API (so roles are assigned
// exactly as the app does), hashing every password in parallel.
func createUsers(ctx context.Context, st *store.Store, o options, rng *mrand.Rand) ([]*user, error) {
	nAdmin := max(2, o.users*2/100)
	nAccounts := max(4, o.users*8/100)
	nManager := max(6, o.users*15/100)
	nRequester := o.users - nAdmin - nAccounts - nManager
	var users []*user
	add := func(n, role int, tag string) {
		for i := 0; i < n; i++ {
			name := firstNames[rng.IntN(len(firstNames))] + " " + lastNames[rng.IntN(len(lastNames))]
			users = append(users, &user{
				name:     fmt.Sprintf("%s (%s %d)", name, tag, i+1),
				email:    fmt.Sprintf("%s%03d@loadtest.local", strings.ToLower(tag), i+1),
				role:     role,
				password: randomPassword(),
			})
		}
	}
	add(nAdmin, roleAdmin, "admin")
	add(nManager, roleManager, "manager")
	add(nAccounts, roleAccounts, "accounts")
	add(nRequester, roleRequester, "requester")

	hashes := make([]string, len(users))
	errs := make([]error, len(users))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, u := range users {
		wg.Add(1)
		go func(i int, pw string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			hashes[i], errs[i] = auth.HashPassword(pw)
		}(i, u.password)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	for i, u := range users {
		legacy := "data_entry"
		if u.role == roleAdmin {
			legacy = "admin"
		}
		id, err := st.CreateUserWithRoles(ctx, u.email, u.name, hashes[i], legacy, true, []int64{int64(u.role)})
		if err != nil {
			return nil, fmt.Errorf("create user %s: %w", u.email, err)
		}
		u.id = id
	}
	// Every requester has a default approver.
	var managers []*user
	for _, u := range users {
		if u.role == roleManager {
			managers = append(managers, u)
		}
	}
	for _, u := range users {
		if u.role == roleRequester || u.role == roleAccounts {
			u.approver = managers[rng.IntN(len(managers))].id
			if _, err := st.DB().ExecContext(ctx, `UPDATE users SET default_approver_id=? WHERE id=?`, u.approver, u.id); err != nil {
				return nil, err
			}
		}
	}
	return users, nil
}

type gen struct {
	o          options
	rng        *mrand.Rand
	now        time.Time
	users      []*user
	byRole     map[int][]*user
	heads      []head
	headTotal  float64
	projectIDs []int64
	vendors    []vendor
	stats      map[string]int
	adminID    int64
}

func (g *gen) pick(role int) *user { l := g.byRole[role]; return l[g.rng.IntN(len(l))] }

// amount returns a log-uniform rupee amount between 500 and 5,00,000, in paise.
func (g *gen) amount() int64 {
	lo, hi := math.Log(500), math.Log(500000)
	r := math.Exp(lo + g.rng.Float64()*(hi-lo))
	return int64(r) * 100
}

func ts(t time.Time) string { return t.UTC().Format(tsLayout) }

// localDay is the server-local calendar day of a UTC instant, which is how
// the app compares paid_on with approved_at.
func localDay(t time.Time) string { return t.In(time.Local).Format("2006-01-02") }

func (g *gen) bulk(ctx context.Context, db *sql.DB) error {
	g.stats = map[string]int{}
	g.byRole = map[int][]*user{}
	for _, u := range g.users {
		g.byRole[u.role] = append(g.byRole[u.role], u)
	}
	g.adminID = g.byRole[roleAdmin][0].id

	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, p := range []string{`PRAGMA synchronous=OFF`, `PRAGMA cache_size=-200000`} {
		if _, err := conn.ExecContext(ctx, p); err != nil {
			return err
		}
	}
	// The financial limit triggers check each row and move the table's running
	// total in financial_totals. The seed drops the INSERT and UPDATE ones for
	// speed (it deletes nothing, so the DELETE ones stay); store.Open recounts
	// the totals from the rows and re-creates the triggers.
	for _, t := range []string{"payments", "payment_requests", "budgets", "budget_lines", "recovery_events"} {
		for _, op := range []string{"INSERT", "UPDATE"} {
			if _, err := conn.ExecContext(ctx, fmt.Sprintf(`DROP TRIGGER IF EXISTS security_limit_%s_%s`, t, op)); err != nil {
				return err
			}
		}
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	t0 := time.Now()
	if err := g.masters(ctx, tx); err != nil {
		return err
	}
	fmt.Printf("masters: %d projects, %d heads, %d vendors, budgets (%s)\n", len(g.projectIDs), len(g.heads), len(g.vendors), time.Since(t0).Round(time.Millisecond))
	reqs, pays, audits, notes, comments := g.requests()
	fmt.Printf("generated %d requests, %d payments, %d audit rows, %d notifications (%s)\n", len(reqs), len(pays), len(audits), len(notes), time.Since(t0).Round(time.Millisecond))
	if err := insertRequests(ctx, tx, reqs); err != nil {
		return fmt.Errorf("requests: %w", err)
	}
	if err := insertPayments(ctx, tx, pays); err != nil {
		return fmt.Errorf("payments: %w", err)
	}
	if err := insertAudits(ctx, tx, audits); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	if err := insertNotifications(ctx, tx, notes); err != nil {
		return fmt.Errorf("notifications: %w", err)
	}
	if err := insertComments(ctx, tx, comments); err != nil {
		return fmt.Errorf("comments: %w", err)
	}
	// Request numbers continue from the seeded ones, per year.
	if _, err := tx.ExecContext(ctx, `INSERT INTO request_number_seq(year,last)
		SELECT substr(number,4,4), MAX(CAST(substr(number,9) AS INTEGER)) FROM payment_requests GROUP BY substr(number,4,4)
		ON CONFLICT(year) DO UPDATE SET last=MAX(last, excluded.last)`); err != nil {
		return err
	}
	g.stats["requests"] = len(reqs)
	g.stats["payments"] = len(pays)
	g.stats["audit_rows"] = len(audits)
	g.stats["notifications"] = len(notes)
	g.stats["comments"] = len(comments)
	g.stats["users"] = len(g.users)
	g.stats["vendors"] = len(g.vendors)
	g.stats["heads"] = len(g.heads)
	g.stats["projects"] = len(g.projectIDs)
	for _, r := range reqs {
		g.stats["status_"+r.status]++
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	fmt.Printf("bulk insert committed (%s)\n", time.Since(t0).Round(time.Millisecond))
	return nil
}

var projectWords = []string{"Aurora", "Banyan", "Cauvery", "Deccan", "Everest", "Falcon", "Godavari", "Horizon", "Indus", "Jasmine",
	"Krishna", "Lotus", "Malabar", "Narmada", "Orchid", "Peacock", "Quartz", "Riverside", "Sahyadri", "Tungabhadra"}
var headWords = []string{"Civil works", "Electrical", "Plumbing", "HVAC", "Interiors", "Landscaping", "Security services",
	"Housekeeping", "Consultancy", "Legal fees", "Permits & approvals", "Site office", "Travel", "Staff welfare",
	"IT & software", "Marketing", "Printing & stationery", "Equipment hire", "Transport", "Testing & QA",
	"Steel", "Cement", "Waterproofing", "Fire safety", "Lifts", "Painting", "Fabrication", "Survey", "Insurance", "Utilities"}
var cities = []string{"Hyderabad", "Bengaluru", "Chennai", "Pune", "Mumbai", "Vijayawada", "Visakhapatnam", "Kochi", "Coimbatore", "Mysuru"}
var vendorWords = []string{"Infra", "Traders", "Enterprises", "Constructions", "Engineering", "Solutions", "Services", "Agencies", "Industries", "Associates"}

func (g *gen) masters(ctx context.Context, tx *sql.Tx) error {
	created := ts(g.now.AddDate(0, -g.o.months, -10))
	for i := 0; i < g.o.projects; i++ {
		name := fmt.Sprintf("%s %s P%02d", projectWords[i%len(projectWords)], cities[i%len(cities)], i+1)
		res, err := tx.ExecContext(ctx, `INSERT INTO projects(name,active,sort_order,created_at) VALUES(?,1,?,?)`, name, i, created)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		g.projectIDs = append(g.projectIDs, id)
	}
	headStmt, err := tx.PrepareContext(ctx, `INSERT INTO heads(project_id,name,due_day,active,sort_order,created_at) VALUES(?,?,?,1,?,?)`)
	if err != nil {
		return err
	}
	defer headStmt.Close()
	perProject := make([]int, len(g.projectIDs))
	for i := 0; i < g.o.heads; i++ {
		pi := i % len(g.projectIDs)
		n := perProject[pi]
		perProject[pi]++
		name := headWords[n%len(headWords)]
		if n >= len(headWords) {
			name = fmt.Sprintf("%s %d", name, n/len(headWords)+1)
		}
		var due any
		if g.rng.IntN(3) == 0 {
			due = fmt.Sprintf("%d", 1+g.rng.IntN(28))
		}
		res, err := headStmt.ExecContext(ctx, g.projectIDs[pi], name, due, n, created)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		w := 0.3 + g.rng.Float64()*1.7
		g.heads = append(g.heads, head{id: id, project: g.projectIDs[pi], weight: w})
		g.headTotal += w
	}
	vStmt, err := tx.PrepareContext(ctx, `INSERT INTO vendors(name,name_key,display_name,vendor_type,status,categories,gstin,pan,contact_person,phone,email,city,state,bank_account_name,bank_account_number,bank_ifsc,bank_name,default_payment_mode,payment_terms_days,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer vStmt.Close()
	for i := 0; i < g.o.vendors; i++ {
		name := fmt.Sprintf("%s %s %s %04d", lastNames[g.rng.IntN(len(lastNames))], cities[g.rng.IntN(len(cities))], vendorWords[g.rng.IntN(len(vendorWords))], i+1)
		status := "active"
		if g.rng.IntN(25) == 0 {
			status = "inactive"
		}
		pan := fmt.Sprintf("ABCDE%04dF", i%10000)
		res, err := vStmt.ExecContext(ctx, name, store.VendorKey(name), name, []string{"company", "proprietor", "individual"}[g.rng.IntN(3)], status, "general",
			"36"+pan+"1Z5", pan, firstNames[g.rng.IntN(len(firstNames))], fmt.Sprintf("98%08d", g.rng.IntN(1e8)), fmt.Sprintf("accounts%04d@vendor.example", i+1),
			cities[g.rng.IntN(len(cities))], "Telangana", name, fmt.Sprintf("%012d", g.rng.Int64N(1e12)), "HDFC0001234", "HDFC Bank", "NEFT", 30, created, created)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if status == "active" {
			g.vendors = append(g.vendors, vendor{id: id, name: name})
		}
	}
	// Budgets for every head and month, sized to the expected spend.
	bStmt, err := tx.PrepareContext(ctx, `INSERT INTO budgets(head_id,month,amount,created_at,updated_at) VALUES(?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer bStmt.Close()
	// Average request ~₹80k; ~0.8 of requests are paid.
	monthlyPool := float64(g.o.requests) * 0.8 * 80000 * 100 / float64(g.o.months+1)
	cur := time.Date(g.now.Year(), g.now.Month(), 1, 0, 0, 0, 0, time.UTC)
	nBudgets := 0
	for m := g.o.months; m >= -1; m-- { // includes next month's plan
		month := cur.AddDate(0, -m, 0)
		key := month.Format("2006-01")
		at := ts(month.AddDate(0, 0, -5))
		status := "open"
		if m > 3 {
			status = "locked"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO budget_months(month,status,created_by,created_at,updated_at) VALUES(?,?,?,?,?)`, key, status, g.adminID, at, at); err != nil {
			return err
		}
		if status == "locked" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO month_locks(month,locked_by,locked_at,reason) VALUES(?,?,?,?)`, key, g.adminID, ts(month.AddDate(0, 2, 0)), "Books closed"); err != nil {
				return err
			}
		}
		for _, h := range g.heads {
			amt := int64(monthlyPool*h.weight/g.headTotal*(0.7+g.rng.Float64()*0.6)) / 100000 * 100000
			if _, err := bStmt.ExecContext(ctx, h.id, key, amt, at, at); err != nil {
				return err
			}
			nBudgets++
		}
	}
	g.stats = map[string]int{"budgets": nBudgets}
	return nil
}

var purposes = []string{"Monthly running bill", "Material supply as per PO", "Site mobilisation advance", "Quarterly maintenance",
	"Annual subscription renewal", "Travel for client meeting", "Consultant fee for design review", "Statutory approval fee",
	"Emergency repair", "Labour charges for the month", "Equipment hire for two weeks", "Office supplies"}
var modes = []string{"NEFT", "RTGS", "UPI", "Cheque", "NEFT", "NEFT", "RTGS"}

// requests generates every request with its payments, audit trail, comments
// and notifications, keeping status, approved amount, reservation and payments
// consistent the way the app's own transitions leave them.
func (g *gen) requests() ([]*request, []payment, []audit, []notification, [][4]any) {
	n := g.o.requests
	span := time.Duration(g.o.months) * 30 * 24 * time.Hour
	start := g.now.Add(-span)
	created := make([]time.Time, n)
	for i := range created {
		// Slight growth over time: later months have more requests.
		u := g.rng.Float64()
		f := (u + math.Sqrt(u)) / 2
		created[i] = start.Add(time.Duration(f * float64(span))).Truncate(time.Second)
	}
	sort.Slice(created, func(a, b int) bool { return created[a].Before(created[b]) })

	nameOf := map[int64]string{}
	for _, u := range g.users {
		nameOf[u.id] = u.name
	}
	cat := map[string]int64{"employee_advance": 1, "emd": 2, "pbg": 3, "icd": 4, "security_deposit": 5, "other": 6}
	seqByYear := map[string]int{}
	var reqs []*request
	var pays []payment
	var audits []audit
	var notes []notification
	var comments [][4]any
	recent := g.now.Add(-45 * 24 * time.Hour)
	noteFrom := g.now.Add(-120 * 24 * time.Hour)

	for i := 0; i < n; i++ {
		c := created[i]
		requester := g.pick(roleRequester)
		if g.rng.IntN(20) == 0 {
			requester = g.pick(roleAccounts) // accountants raise requests too
		}
		manager := requester.approver
		if g.rng.IntN(8) == 0 {
			manager = g.pick(roleManager).id
		}
		yr := c.Format("2006")
		seqByYear[yr]++
		r := &request{id: int64(i + 1), number: fmt.Sprintf("PR-%s-%06d", yr, seqByYear[yr]), requester: requester.id, manager: manager,
			created: c, purpose: purposes[g.rng.IntN(len(purposes))], amount: g.amount()}
		r.neededBy = localDay(c.Add(time.Duration(3+g.rng.IntN(25)) * 24 * time.Hour))
		h := g.heads[g.rng.IntN(len(g.heads))]
		roll := g.rng.IntN(100)
		switch {
		case roll < 55:
			v := g.vendors[g.rng.IntN(len(g.vendors))]
			r.treatment, r.typ, r.project, r.head, r.vendor = "budget", "vendor_invoice", h.project, h.id, v.id
			r.invoiceNo = fmt.Sprintf("INV/%s/%06d", yr, i+1)
			r.invoiceDate = localDay(c.Add(-time.Duration(g.rng.IntN(10)) * 24 * time.Hour))
			r.displayPayee = v.name
			r.title = "Invoice " + r.invoiceNo.(string)
		case roll < 65:
			v := g.vendors[g.rng.IntN(len(g.vendors))]
			r.treatment, r.typ, r.project, r.head, r.vendor = "budget", "vendor_advance", h.project, h.id, v.id
			r.advanceReason = "Advance against work order"
			r.displayPayee = v.name
			r.title = "Advance to " + v.name
		case roll < 85:
			r.treatment, r.typ, r.project, r.head = "budget", "reimbursement", h.project, h.id
			r.expenseDate = localDay(c.Add(-time.Duration(1+g.rng.IntN(20)) * 24 * time.Hour))
			r.payee = requester.name
			r.displayPayee = requester.name
			r.title = "Reimbursement - " + r.purpose
		case roll < 93:
			r.typ = "employee_advance"
			r.advanceReason = "Site expenses advance"
			r.payee, r.displayPayee = requester.name, requester.name
			if g.rng.IntN(2) == 0 {
				r.treatment, r.project, r.head = "budget", h.project, h.id
			} else {
				r.treatment, r.category, r.categoryID = "recoverable", "employee_advance", cat["employee_advance"]
				r.expectedReturn = localDay(c.Add(60 * 24 * time.Hour))
				r.repaymentNotes = "To be settled against expense statement"
			}
			r.title = "Employee advance"
		default:
			codes := []string{"emd", "pbg", "icd", "security_deposit", "other"}
			code := codes[g.rng.IntN(len(codes))]
			r.treatment, r.typ, r.category, r.categoryID = "recoverable", "recoverable", code, cat[code]
			if code == "emd" || code == "pbg" {
				r.project = h.project
			}
			r.counterparty = "Counterparty " + cities[g.rng.IntN(len(cities))] + " Ltd"
			r.payee = "Tender authority " + cities[g.rng.IntN(len(cities))]
			r.displayPayee = r.payee
			r.expectedReturn = localDay(c.Add(180 * 24 * time.Hour))
			r.repaymentNotes = "Refundable on completion"
			r.title = strings.ToUpper(code) + " deposit"
		}
		if g.rng.IntN(25) == 0 {
			r.urgent, r.urgencyReason = 1, "Vendor stops supply otherwise"
		}

		// Status by age: old requests are closed, recent ones are spread over
		// the open states.
		p := g.rng.IntN(100)
		var status string
		if c.Before(recent) {
			switch {
			case p < 80:
				status = "completed"
			case p < 83:
				status = "completed_partial"
			case p < 90:
				status = "rejected"
			case p < 95:
				status = "withdrawn"
			default:
				status = "cancelled"
			}
		} else {
			switch {
			case p < 30:
				status = "pending"
			case p < 35:
				status = "returned"
			case p < 55:
				status = "approved"
			case p < 60:
				status = "processing"
			case p < 63:
				status = "partial_review"
			case p < 65:
				status = "cancellation_requested"
			case p < 88:
				status = "completed"
			case p < 93:
				status = "rejected"
			default:
				status = "withdrawn"
			}
		}
		r.status = status
		r.updated = c
		add := func(actor int64, action, etype string, eid int64, summary, after string, at time.Time) {
			audits = append(audits, audit{actor: actor, actorName: nameOf[actor], action: action, entityType: etype, entityID: eid, summary: summary, after: after, at: at})
		}
		note := func(uid int64, event, title string, at time.Time) {
			if at.Before(noteFrom) {
				return
			}
			var read any
			if at.Before(g.now.Add(-5*24*time.Hour)) && g.rng.IntN(5) != 0 {
				read = ts(at.Add(time.Duration(1+g.rng.IntN(48)) * time.Hour))
			}
			notes = append(notes, notification{user: uid, event: event, requestID: r.id, title: title, body: r.title,
				href: fmt.Sprintf("/requests/%d", r.id), readAt: read, at: at})
		}
		rupees := fmt.Sprintf("₹%d", r.amount/100)
		add(r.requester, "submit", "payment_request", r.id, nameOf[r.requester]+" submitted request "+r.number+" for "+rupees, fmt.Sprintf(`{"number":%q,"type":%q,"amount":%d,"manager_id":%d}`, r.number, r.typ, r.amount, r.manager), c)
		note(r.manager, "request_submitted", "Request "+r.number+" needs your decision", c)

		decided := c.Add(time.Duration(2+g.rng.IntN(70)) * time.Hour)
		if decided.After(g.now) {
			decided = g.now.Add(-time.Minute)
		}
		approvedStates := map[string]bool{"approved": true, "processing": true, "partial_review": true, "cancellation_requested": true,
			"completed": true, "completed_partial": true, "cancelled": true}
		switch status {
		case "pending":
			if c.Before(g.now.Add(-3 * 24 * time.Hour)) {
				r.reminderLast = ts(g.now.Add(-time.Hour))
			}
		case "returned":
			r.decisionReason = "Please attach the signed work order"
			r.updated = decided
			add(r.manager, "return", "payment_request", r.id, nameOf[r.manager]+" returned request "+r.number+" for correction", `{"status":"returned"}`, decided)
			note(r.requester, "request_returned", "Request "+r.number+" was returned", decided)
		case "rejected":
			r.decisionReason = "Not in this quarter's plan"
			r.updated = decided
			add(r.manager, "reject", "payment_request", r.id, nameOf[r.manager]+" rejected request "+r.number, `{"status":"rejected"}`, decided)
			note(r.requester, "request_rejected", "Request "+r.number+" was rejected", decided)
		case "withdrawn":
			r.updated = decided
			add(r.requester, "withdraw", "payment_request", r.id, nameOf[r.requester]+" withdrew request "+r.number, `{"status":"withdrawn"}`, decided)
		}
		if approvedStates[status] {
			approved := r.amount
			if g.rng.IntN(10) == 0 {
				approved = r.amount * int64(70+g.rng.IntN(30)) / 100 / 100 * 100
			}
			r.approvedAmount, r.approvedBy, r.approvedAt = approved, r.manager, ts(decided)
			r.updated = decided
			add(r.manager, "approve", "payment_request", r.id, nameOf[r.manager]+" approved request "+r.number+fmt.Sprintf(" for ₹%d", approved/100), fmt.Sprintf(`{"status":"approved","approved_amount":%d}`, approved), decided)
			note(r.requester, "request_approved", "Request "+r.number+" was approved", decided)

			acct := g.pick(roleAccounts)
			if acct.id == r.requester {
				acct = g.byRole[roleAccounts][(indexOf(g.byRole[roleAccounts], acct)+1)%len(g.byRole[roleAccounts])]
			}
			reserved := decided.Add(time.Duration(1+g.rng.IntN(48)) * time.Hour)
			if reserved.After(g.now) {
				reserved = g.now.Add(-time.Minute)
			}
			// earliest paid_on is the approval's local day, latest is today.
			payAt := func(after time.Time, maxDays int) time.Time {
				t := after.Add(time.Duration(g.rng.IntN(maxDays*24+1)) * time.Hour)
				if t.After(g.now) {
					t = g.now.Add(-time.Minute)
				}
				return t
			}
			mkPay := func(amount int64, settlement, reason string, at time.Time) {
				seq := len(pays) + 1
				pays = append(pays, payment{seq: seq, head: r.head, vendor: r.vendor, paidOn: localDay(at), amount: amount, payee: r.displayPayee,
					mode: modes[g.rng.IntN(len(modes))], invoiceNo: r.invoiceNo, reference: fmt.Sprintf("UTR%012d", g.rng.Int64N(1e12)),
					enteredBy: acct.id, requestID: r.id, settlement: settlement, partialReason: reason, submissionKey: randHex(8), created: at})
				add(acct.id, "create", "payment", 0, fmt.Sprintf("Recorded payment ₹%d", amount/100), fmt.Sprintf(`{"amount":%d,"request_id":%d}`, amount, r.id), at)
				audits[len(audits)-1].paySeq = seq
			}
			switch status {
			case "approved":
				if g.rng.IntN(10) == 0 {
					r.onHold, r.holdReason = 1, "Awaiting GST correction"
				} else if g.rng.IntN(6) == 0 && approved >= 20000 {
					// An installment is under way: one part paid, back in the queue.
					at := payAt(reserved, 2)
					part := approved / 2 / 100 * 100
					add(acct.id, "process", "payment_request", r.id, acct.name+" reserved the request for processing", fmt.Sprintf(`{"processing_by":%d}`, acct.id), reserved)
					mkPay(part, "partial", "", at)
					add(acct.id, "installment", "payment_request", r.id, acct.name+" recorded an installment", `{"status":"approved"}`, at)
					r.updated = at
				}
			case "cancellation_requested":
				at := payAt(decided, 3)
				r.cancelReason = "Vendor delivered short; will re-raise"
				r.updated = at
				add(r.requester, "request_cancellation", "payment_request", r.id, nameOf[r.requester]+" asked to cancel request "+r.number, `{"status":"cancellation_requested"}`, at)
			case "cancelled":
				at := payAt(decided, 3)
				r.cancelReason = "Duplicate of another request"
				r.updated = at
				add(r.manager, "cancel", "payment_request", r.id, nameOf[r.manager]+" cancelled request "+r.number, `{"status":"cancelled"}`, at)
			default: // processing, partial_review, completed, completed_partial
				r.processingBy, r.processingAt = acct.id, ts(reserved)
				r.updated = reserved
				add(acct.id, "process", "payment_request", r.id, acct.name+" reserved the request for processing", fmt.Sprintf(`{"processing_by":%d}`, acct.id), reserved)
				switch status {
				case "processing":
					if c.Before(g.now.Add(-3 * 24 * time.Hour)) {
						r.reminderLast = ts(g.now.Add(-time.Hour))
					}
				case "partial_review", "completed_partial":
					at := payAt(reserved, 5)
					short := approved * int64(60+g.rng.IntN(35)) / 100 / 100 * 100
					if short <= 0 || short >= approved {
						short = approved - 100
					}
					mkPay(short, "partial", "Vendor deducted retention", at)
					add(acct.id, "mark_partial", "payment_request", r.id, acct.name+" recorded a partial settlement: Vendor deducted retention", `{"status":"partial_review"}`, at)
					r.updated = at
					if status == "completed_partial" {
						done := payAt(at, 4)
						add(r.manager, "accept_partial", "payment_request", r.id, nameOf[r.manager]+" accepted the partial payment", `{"status":"completed_partial"}`, done)
						r.updated = done
					} else if g.rng.IntN(3) == 0 {
						r.concernOpen = 1
					}
				case "completed":
					at := payAt(reserved, 6)
					if g.rng.IntN(12) == 0 && approved >= 30000 {
						// Paid in installments: each one released and re-reserved.
						k := 2 + g.rng.IntN(2)
						paid := int64(0)
						for j := 0; j < k; j++ {
							amt := approved / int64(k) / 100 * 100
							settle := "partial"
							if j == k-1 {
								amt = approved - paid
								settle = "settled"
							}
							mkPay(amt, settle, "", at)
							paid += amt
							if j < k-1 {
								add(acct.id, "installment", "payment_request", r.id, acct.name+" recorded an installment", `{"status":"approved"}`, at)
								at = payAt(at, 5)
								add(acct.id, "process", "payment_request", r.id, acct.name+" reserved the request for processing", fmt.Sprintf(`{"processing_by":%d}`, acct.id), at)
							}
						}
						r.processingAt = ts(at)
					} else {
						mkPay(approved, "settled", "", at)
					}
					add(acct.id, "settle", "payment_request", r.id, acct.name+" settled the request as completed", `{"status":"completed"}`, at)
					note(r.requester, "payment_settled", "Request "+r.number+" was paid", at)
					r.updated = at
				}
			}
		}
		if g.rng.IntN(20) == 0 {
			comments = append(comments, [4]any{r.id, r.manager, "Please confirm the PO reference before payment.", ts(c.Add(time.Hour))})
		}
		reqs = append(reqs, r)
	}
	// Payments get ids in the order they were made, like the live app.
	sort.SliceStable(pays, func(a, b int) bool { return pays[a].created.Before(pays[b].created) })
	idOf := make(map[int]int64, len(pays))
	for i, p := range pays {
		idOf[p.seq] = int64(i + 1) // a fresh payments table numbers rows from 1
	}
	for i := range audits {
		if audits[i].paySeq > 0 {
			audits[i].entityID = idOf[audits[i].paySeq]
		}
	}
	sort.SliceStable(audits, func(a, b int) bool { return audits[a].at.Before(audits[b].at) })
	sort.SliceStable(notes, func(a, b int) bool { return notes[a].at.Before(notes[b].at) })
	return reqs, pays, audits, notes, comments
}

func indexOf(l []*user, u *user) int {
	for i, x := range l {
		if x == u {
			return i
		}
	}
	return 0
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func insertRequests(ctx context.Context, tx *sql.Tx, reqs []*request) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO payment_requests
 (id,number,status,treatment,type,recoverable_category,recoverable_category_id,project_id,head_id,
  vendor_id,vendor_payee,short_title,amount,purpose,needed_by,invoice_no,invoice_key,invoice_date,expense_date,
  advance_reason,counterparty,expected_return_date,repayment_notes,urgent,urgency_reason,
  attachment_exception_reason,requester_id,manager_id,approved_amount,approved_by,approved_at,
  decision_reason,cancel_reason,on_hold,hold_reason,processing_by,processing_at,concern_open,
  reminder_last_sent,submitted_at,created_at,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range reqs {
		inv := ""
		if s, ok := r.invoiceNo.(string); ok {
			inv = s
		}
		if _, err := stmt.ExecContext(ctx, r.id, r.number, r.status, r.treatment, r.typ, r.category, r.categoryID, r.project, r.head,
			r.vendor, r.payee, r.title, r.amount, r.purpose, r.neededBy, inv, store.InvoiceKey(inv), r.invoiceDate, r.expenseDate,
			r.advanceReason, r.counterparty, r.expectedReturn, r.repaymentNotes, r.urgent, r.urgencyReason,
			"", r.requester, r.manager, r.approvedAmount, r.approvedBy, r.approvedAt,
			r.decisionReason, r.cancelReason, r.onHold, r.holdReason, r.processingBy, r.processingAt, r.concernOpen,
			r.reminderLast, ts(r.created), ts(r.created), ts(r.updated)); err != nil {
			return fmt.Errorf("%s: %w", r.number, err)
		}
	}
	return nil
}

func insertPayments(ctx context.Context, tx *sql.Tx, pays []payment) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,payment_mode,invoice_no,reference_no,remarks,entered_by,request_id,settlement,partial_reason,submission_key,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,'',?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range pays {
		inv := ""
		if s, ok := p.invoiceNo.(string); ok {
			inv = s
		}
		at := ts(p.created)
		if _, err := stmt.ExecContext(ctx, p.head, p.vendor, p.paidOn, p.amount, p.payee, p.mode, inv, p.reference, p.enteredBy, p.requestID,
			p.settlement, p.partialReason, nullStr(p.submissionKey), at, at); err != nil {
			return err
		}
	}
	return nil
}

func insertAudits(ctx context.Context, tx *sql.Tx, audits []audit) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary,after_json,ip,created_at) VALUES(?,?,?,?,?,?,?,'127.0.0.1',?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, a := range audits {
		var eid any
		if a.entityID != 0 {
			eid = a.entityID
		}
		if _, err := stmt.ExecContext(ctx, a.actor, a.actorName, a.action, a.entityType, eid, a.summary, nullStr(a.after), ts(a.at)); err != nil {
			return err
		}
	}
	return nil
}

func insertNotifications(ctx context.Context, tx *sql.Tx, notes []notification) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO notifications(user_id,event,kind,request_id,title,body,href,read_at,created_at) VALUES(?,?,'activity',?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, n := range notes {
		if _, err := stmt.ExecContext(ctx, n.user, n.event, n.requestID, n.title, n.body, n.href, n.readAt, ts(n.at)); err != nil {
			return err
		}
	}
	return nil
}

func insertComments(ctx context.Context, tx *sql.Tx, comments [][4]any) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO request_comments(request_id,author_id,body,created_at) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, c := range comments {
		if _, err := stmt.ExecContext(ctx, c[0], c[1], c[2], c[3]); err != nil {
			return err
		}
	}
	return nil
}
