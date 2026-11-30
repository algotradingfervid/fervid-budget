package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// grantsDropRoleGrant takes one grant away from a seeded role, the way an
// administrator unticks it on the Roles screen.
func grantsDropRoleGrant(t *testing.T, s *appTestServer, roleName string, drop store.Grant) {
	t.Helper()
	roleID := s.roleID(t, roleName)
	grants, scopes, err := s.st.RolePermissions(s.ctx, roleID)
	if err != nil {
		t.Fatal(err)
	}
	var kept []store.Grant
	for _, g := range grants {
		if g != drop {
			kept = append(kept, g)
		}
	}
	if err := s.st.UpdateRolePermissions(s.ctx, s.admin(), roleID, kept, scopes); err != nil {
		t.Fatal(err)
	}
}

// The Accounts role sees the vendor's payment destination on the pay screen by
// default; without vendor_bank:view the screen says why it is missing.
func TestGrantsAccountsSeesDestinationOnPayScreen(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("Grants")
	reqID, vendorID := s.seedVendorRequest(781, s.accountsR3Raiser(), s.accountsR3Approver(), head, 10000, "Grants Supplier")
	if _, err := s.st.DB().Exec(`UPDATE vendors SET upi_id='grants-supplier@upi',bank_account_number='998877665544',bank_ifsc='HDFC0000521' WHERE id=?`, vendorID); err != nil {
		t.Fatal(err)
	}
	acc := s.seedRoleUser("grants.acc@example.test", "Grants Accountant", "GrantsPass123", "Accounts")
	if err := s.st.ReserveRequest(s.ctx, acc, reqID); err != nil {
		t.Fatal(err)
	}
	s.login(acc.Email, "GrantsPass123")
	path := fmt.Sprintf("/payments/new?request=%d", reqID)

	body := s.get(path)
	mustContain(t, "pay screen with the grant", body, "Vendor payment destination", "grants-supplier@upi", "998877665544", "HDFC0000521")
	mustNotContain(t, "pay screen with the grant", body, "data-bank-hidden")

	grantsDropRoleGrant(t, s, "Accounts", store.Grant{Resource: "vendor_bank", Action: "view"})
	body = s.get(path)
	mustNotContain(t, "pay screen without the grant", body, "grants-supplier@upi", "998877665544", "HDFC0000521")
	mustContain(t, "pay screen without the grant", html.UnescapeString(body), "data-bank-hidden", bankHiddenNotice)
}

// The Accounts-review checks say "Bank details on file" to an Accounts Manager
// by default, and explain the gap when the grant is taken away.
func TestGrantsAccountsReviewBankCheck(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE vendors SET bank_account_number='998877665544' WHERE id=?`, f.vendorID); err != nil {
		t.Fatal(err)
	}
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	mustContain(t, "review with the grant", page, "Bank details on file")
	mustNotContain(t, "review with the grant", html.UnescapeString(page), bankHiddenNotice)

	grantsDropRoleGrant(t, s, "Accounts Manager", store.Grant{Resource: "vendor_bank", Action: "view"})
	page = html.UnescapeString(s.get(f.path("accounts-review")))
	mustContain(t, "review without the grant", page, bankHiddenNotice)
	mustNotContain(t, "review without the grant", page, "Bank details on file")
}

// The Accounts Manager opens Monthly plans and Budgets read only: no create,
// edit or lock control, and the editor and every save refuse.
func TestGrantsAccountsManagerReadsPlansAndBudgets(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	month := currentMonthForTest()
	s.login(f.am.Email, amPassword)

	months := s.get("/months")
	mustContain(t, "monthly plans", months, "<h1>Monthly Plans</h1>", `href="/months"`, `href="/budgets"`)
	mustNotContain(t, "monthly plans", months, `action="/months"`, "Create budget", "Create Month")

	budgets := s.get("/budgets?month=" + month)
	mustContain(t, "budgets", budgets, "<h1>Budgets</h1>", "disabled")
	mustNotContain(t, "budgets", budgets, "Create budget", "Edit budget lines", "Save Budgets", `href="/budgets/plan`)

	for _, path := range []string{"/budgets/plan?month=" + month, "/budgets/new?month=" + month} {
		resp := s.request(http.MethodGet, path, nil, "")
		requireStatus(t, resp, http.StatusForbidden)
		resp.Body.Close()
	}
	for _, path := range []string{"/budgets/plan", "/budgets", "/months", "/months/" + month + "/lock", "/months/" + month + "/unlock"} {
		resp := s.postForm(path, url.Values{"month": {month}})
		requireStatus(t, resp, http.StatusForbidden)
		resp.Body.Close()
	}
}

// Monthly plans, Budgets and Reports link to one another ("Month history",
// "Budget", "Monthly plans"). With month:view and budget:view granted
// together, no link on those pages leads the Accounts Manager to a refusal.
func TestGrantsAccountsManagerPlanLinksAllOpen(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	href := regexp.MustCompile(`href="(/[^"#]*)`)
	seen := map[string]bool{}
	for _, page := range []string{"/months", "/budgets", "/reports/monthly"} {
		body := s.get(page)
		if page == "/reports/monthly" {
			mustContain(t, "reports", body, `href="/months"`)
		}
		for _, m := range href.FindAllStringSubmatch(body, -1) {
			link := html.UnescapeString(m[1])
			if seen[link] || strings.HasPrefix(link, "/static/") || link == "/logout" {
				continue
			}
			seen[link] = true
			resp := s.request(http.MethodGet, link, nil, "")
			resp.Body.Close()
			if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
				t.Errorf("%s links to %s, which answers %d to the Accounts Manager", page, link, resp.StatusCode)
			}
		}
	}
	for _, must := range []string{"/months", "/budgets"} {
		if !seen[must] {
			t.Errorf("no page linked to %s", must)
		}
	}
}
