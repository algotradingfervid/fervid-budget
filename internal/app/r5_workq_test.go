package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// workqWorld is one request in each shape that waits on somebody, raised by
// Ravi, routed to Meera, with Anil and Bina in Accounts. ids maps a shape's
// name to its request id.
type workqWorld struct {
	s                       *appTestServer
	ravi, meera, anil, bina store.User
	ids                     map[string]int64
}

func workqNewWorld(t *testing.T) workqWorld {
	t.Helper()
	s := newAppTestServer(t)
	admin, head := s.seedHead("WORKQ")
	w := workqWorld{s: s, ids: map[string]int64{},
		ravi:  s.seedRequester("workq-ravi@example.test", "Ravi Requester", "WorkqPass12345"),
		meera: s.seedManager("workq-meera@example.test", "Meera Manager", "WorkqPass12345"),
		anil:  s.seedRoleUser("workq-anil@example.test", "Anil Accounts", "WorkqPass12345", "Accounts"),
		bina:  s.seedRoleUser("workq-bina@example.test", "Bina Accounts", "WorkqPass12345", "Accounts"),
	}
	seq := 5100
	plant := func(name, status string, set string, args ...any) {
		t.Helper()
		seq++
		var id int64
		if status == "pending" {
			id = s.seedPendingRequest(seq, w.ravi.ID, w.meera.ID, head, 100000)
		} else {
			id = s.seedApprovedRequest(seq, w.ravi.ID, w.meera.ID, head, 100000)
		}
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status=?`+set+` WHERE id=?`, append(append([]any{status}, args...), id)...); err != nil {
			t.Fatal(err)
		}
		w.ids[name] = id
	}
	plant("pending", "pending", "")
	plant("returned", "returned", "")
	plant("approved", "approved", "")
	plant("accounts-review", "accounts_review", "")
	plant("cancellation", "cancellation_requested", "")
	plant("taken-by-anil", "processing", ", processing_by=?, processing_at=CURRENT_TIMESTAMP", w.anil.ID)
	plant("assigned-to-bina", "processing", ", processing_by=?, processing_at=CURRENT_TIMESTAMP, assigned_by=?", w.bina.ID, admin.ID)
	plant("partial", "partial_review", ", processing_by=?", w.anil.ID)
	plant("partial-concern", "partial_review", ", processing_by=?, concern_open=1", w.anil.ID)
	plant("verbal-to-record", "completed", ", paid_on_verbal=1, approval_recorded_at=NULL, urgent=1")
	plant("completed", "completed", "")
	// Holding a processing request needs Accounts review on; the row is
	// written as such a hold leaves it.
	plant("held-processing", "processing", ", processing_by=?, processing_at=CURRENT_TIMESTAMP, on_hold=1, hold_reason='Which branch?'", w.anil.ID)
	plant("held-answered", "approved", "")
	if err := s.st.HoldRequest(s.ctx, w.anil, w.ids["held-answered"], "Which branch is this for?"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AddRequestComment(s.ctx, w.ravi, w.ids["held-answered"], "The Kochi branch."); err != nil {
		t.Fatal(err)
	}
	return w
}

// workqNames turns request ids back into the world's shape names, sorted.
func (w workqWorld) workqNames(ids []int64) []string {
	var names []string
	for _, id := range ids {
		for name, wid := range w.ids {
			if wid == id {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return names
}

// USR-02, ruling R5-8: the Needs me tab lists exactly the requests whose
// waiting line tells the reader "Waiting on you", for every role, so its
// count and its rows agree with the lines in the Open tab.
func TestWORKQNeedsMeIsEveryRequestWaitingOnYou(t *testing.T) {
	w := workqNewWorld(t)
	s := w.s
	for _, c := range []struct {
		who  store.User
		want []string
	}{
		{w.ravi, []string{"held-processing", "returned"}},
		{w.meera, []string{"cancellation", "partial", "partial-concern", "pending", "verbal-to-record"}},
		{w.anil, []string{"partial-concern", "taken-by-anil"}},
		{w.bina, []string{"assigned-to-bina"}},
	} {
		t.Run(c.who.Name, func(t *testing.T) {
			perms, err := s.st.EffectivePermissions(s.ctx, c.who.ID)
			if err != nil {
				t.Fatal(err)
			}
			scope := perms.Scope("request")
			all, err := s.st.ListRequests(s.ctx, store.RequestListOptions{Scope: scope, ViewerID: c.who.ID, Bucket: "all", Limit: store.RequestsUnlimited})
			if err != nil {
				t.Fatal(err)
			}
			var waiting []int64
			for _, r := range all {
				if waitingOn(r, c.who.ID, perms).Class == "you" {
					waiting = append(waiting, r.ID)
				}
			}
			needsMe, err := s.st.ListRequests(s.ctx, store.RequestListOptions{Scope: scope, ViewerID: c.who.ID, Bucket: "needs-me", Limit: store.RequestsUnlimited})
			if err != nil {
				t.Fatal(err)
			}
			var listed []int64
			for _, r := range needsMe {
				listed = append(listed, r.ID)
			}
			n, err := s.st.CountRequests(s.ctx, store.RequestListOptions{Scope: scope, ViewerID: c.who.ID, Bucket: "needs-me"})
			if err != nil {
				t.Fatal(err)
			}
			got, lines := w.workqNames(listed), w.workqNames(waiting)
			if !slices.Equal(lines, c.want) {
				t.Fatalf("rows waiting on %s = %v, want %v (the fixture's waiting lines changed)", c.who.Name, lines, c.want)
			}
			if !slices.Equal(got, lines) || n != len(lines) {
				t.Fatalf("Needs me for %s lists %v (count %d); the waiting lines say %v", c.who.Name, got, n, lines)
			}
		})
	}
}

// USR-02 on the screen: the assignee's Needs me tab names the request
// assigned to them, and its tab count says 1.
func TestWORKQNeedsMeTabShowsTheAssigneesWork(t *testing.T) {
	w := workqNewWorld(t)
	c := newAppTestClient(t, w.s)
	c.login("workq-bina@example.test", "WorkqPass12345")
	page := c.get("/requests?bucket=needs-me")
	mustContain(t, "Bina's Needs me tab", page, requestNumber(5107), `Needs me <span class="n">1</span>`)
	// Positive control: a request someone else holds is not in her tab.
	mustNotContain(t, "Bina's Needs me tab", page, requestNumber(5106))
}

// USR-01, ruling R5-8: the request page offers the person holding the
// reservation (taken or assigned) the way to pay it and to release it.
func TestWORKQRequestPageOffersPayAndReleaseToTheHolder(t *testing.T) {
	w := workqNewWorld(t)
	for _, c := range []struct {
		email, shape string
	}{
		{"workq-bina@example.test", "assigned-to-bina"},
		{"workq-anil@example.test", "taken-by-anil"},
	} {
		t.Run(c.shape, func(t *testing.T) {
			cl := newAppTestClient(t, w.s)
			cl.login(c.email, "WorkqPass12345")
			id := w.ids[c.shape]
			page := cl.get(fmt.Sprintf("/requests/%d", id))
			mustContain(t, "the holder's request page", page, "Waiting on you",
				fmt.Sprintf(`href="/payments/new?request=%d">Record payment</a>`, id),
				fmt.Sprintf(`href="/requests/%d/reservation">Release reservation</a>`, id))
		})
	}
}

// USR-01: a stale reservation's Record payment goes to the stale-reservation
// screen, as the queue's Resume does.
func TestWORKQRequestPageSendsAStaleReservationToItsScreen(t *testing.T) {
	w := workqNewWorld(t)
	id := w.ids["taken-by-anil"]
	old := time.Now().UTC().Add(-30 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	if _, err := w.s.st.DB().Exec(`UPDATE payment_requests SET processing_at=? WHERE id=?`, old, id); err != nil {
		t.Fatal(err)
	}
	cl := newAppTestClient(t, w.s)
	cl.login("workq-anil@example.test", "WorkqPass12345")
	page := cl.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "a stale reservation's page", page, fmt.Sprintf(`href="/requests/%d/reservation/stale">Record payment</a>`, id))
	mustNotContain(t, "a stale reservation's page", page, fmt.Sprintf(`href="/payments/new?request=%d"`, id))
}

// USR-01 (review): the stale-reservation screen needs payment:process, so a
// holder with payment:create alone is not sent there to be refused; a recent
// reservation still goes straight to the payment form.
func TestWORKQStaleRecordPaymentNeedsTheStaleScreensPermission(t *testing.T) {
	w := workqNewWorld(t)
	payer := w.s.seedProbeUser("workq-payer@example.test", "Pia Payer", "WorkqPass12345", "WORKQ pay only",
		[]store.Grant{{Resource: "request", Action: "view"}, {Resource: "payment", Action: "create"}, {Resource: "reservation", Action: "release"}},
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}})
	id := w.ids["taken-by-anil"]
	if _, err := w.s.st.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, payer.ID, id); err != nil {
		t.Fatal(err)
	}
	cl := newAppTestClient(t, w.s)
	cl.login("workq-payer@example.test", "WorkqPass12345")
	// Paying needs payment:process too (V-adm-16), so even a recent
	// reservation offers this holder no payment form, only the release.
	recent := cl.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "a recent reservation's page", recent, fmt.Sprintf(`href="/requests/%d/reservation">Release reservation</a>`, id))
	mustNotContain(t, "a recent reservation's page", recent, fmt.Sprintf(`href="/payments/new?request=%d">Record payment</a>`, id))

	old := time.Now().UTC().Add(-30 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	if _, err := w.s.st.DB().Exec(`UPDATE payment_requests SET processing_at=? WHERE id=?`, old, id); err != nil {
		t.Fatal(err)
	}
	page := cl.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "a stale reservation's page", page, fmt.Sprintf(`href="/requests/%d/reservation">Release reservation</a>`, id))
	mustNotContain(t, "a stale reservation's page", page, fmt.Sprintf(`/requests/%d/reservation/stale"`, id), ">Record payment</a>")
}

// USR-01 refusals: nobody else is offered the holder's actions, and a held
// reservation offers none until the hold is lifted.
func TestWORKQRequestPageHidesPayAndReleaseFromOthers(t *testing.T) {
	w := workqNewWorld(t)
	for _, c := range []struct {
		email, shape, why string
	}{
		{"workq-anil@example.test", "assigned-to-bina", "another accountant"},
		{"workq-meera@example.test", "assigned-to-bina", "the approver"},
		{"workq-anil@example.test", "held-processing", "the holder while it is on hold"},
	} {
		t.Run(c.why, func(t *testing.T) {
			cl := newAppTestClient(t, w.s)
			cl.login(c.email, "WorkqPass12345")
			id := w.ids[c.shape]
			page := cl.get(fmt.Sprintf("/requests/%d", id))
			mustContain(t, "the request page", page, w.s.workqRequestNumber(id))
			mustNotContain(t, c.why+"'s request page", page,
				fmt.Sprintf(`/payments/new?request=%d"`, id), fmt.Sprintf(`/requests/%d/reservation"`, id),
				fmt.Sprintf(`/requests/%d/reservation/stale"`, id))
		})
	}
}

// USR-03, ruling R5-8: the Accounts home page lists held requests the
// requester has answered under "Replies to read", linking to the hold tab.
func TestWORKQAccountsHomeListsRepliesToRead(t *testing.T) {
	w := workqNewWorld(t)
	cl := newAppTestClient(t, w.s)
	cl.login("workq-anil@example.test", "WorkqPass12345")
	home := cl.get("/")
	area := cut(home, "<h2>Replies to read</h2>", "</section>")
	if area == "" {
		t.Fatalf("Home has no Replies to read area:\n%s", home)
	}
	mustContain(t, "the Replies to read area", area, requestNumber(5113), `href="/accounts-queue?tab=hold"`)
	// The held request still waiting on Ravi is not a reply to read.
	mustNotContain(t, "the Replies to read area", area, requestNumber(5112))
	mustContain(t, "the Replies to read count", home, `<h2>Replies to read</h2><span class="n">1</span>`)
}

// USR-03 positive control: with no answered hold the area is left out, as
// every empty area is.
func TestWORKQAccountsHomeLeavesOutRepliesWhenNoneWait(t *testing.T) {
	w := workqNewWorld(t)
	if err := w.s.st.UnholdRequest(w.s.ctx, w.anil, w.ids["held-answered"]); err != nil {
		t.Fatal(err)
	}
	cl := newAppTestClient(t, w.s)
	cl.login("workq-anil@example.test", "WorkqPass12345")
	home := cl.get("/")
	mustNotContain(t, "Home", home, "Replies to read")
	mustContain(t, "Home", home, "Approved and unclaimed")
}

// workqRequestNumber is request id's number.
func (s *appTestServer) workqRequestNumber(id int64) string {
	s.t.Helper()
	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return strings.TrimSpace(req.Number)
}
