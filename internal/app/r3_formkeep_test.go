package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// Round-3 FORMKEEP (ruling R3-12): a field the edit form does not show keeps
// its stored value on save. DAT-02 (statutory edit), DAT-03 (urgency policy
// "free" or "disabled") and DAT-06 (counterparty no longer required).

var (
	formkeepInputRe    = regexp.MustCompile(`(?s)<input\b[^>]*>`)
	formkeepTextareaRe = regexp.MustCompile(`(?s)<textarea\b([^>]*)>(.*?)</textarea>`)
	formkeepSelectRe   = regexp.MustCompile(`(?s)<select\b([^>]*)>(.*?)</select>`)
	formkeepOptionRe   = regexp.MustCompile(`(?s)<option\b([^>]*)>`)
	formkeepAttrRe     = regexp.MustCompile(`([a-zA-Z_-]+)(?:="([^"]*)")?`)
)

func formkeepAttrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range formkeepAttrRe.FindAllStringSubmatch(tag, -1) {
		out[m[1]] = html.UnescapeString(m[2])
	}
	return out
}

// formkeepBrowserForm returns the fields a browser would submit from the
// first form on page whose action is action: checked boxes only, the selected
// option (or the first), every other named input and textarea; buttons and
// files are left out. It is the round-3 hunter's scraper (DAT).
func formkeepBrowserForm(t *testing.T, page, action string) url.Values {
	t.Helper()
	i := strings.Index(page, `action="`+action+`"`)
	if i < 0 {
		t.Fatalf("no form posting to %s on the page", action)
	}
	start := strings.LastIndex(page[:i], "<form")
	end := strings.Index(page[i:], "</form>")
	f := page[start : i+end]
	v := url.Values{}
	for _, tag := range formkeepInputRe.FindAllString(f, -1) {
		a := formkeepAttrs(tag[len("<input"):])
		name := a["name"]
		if name == "" {
			continue
		}
		switch a["type"] {
		case "checkbox", "radio":
			if _, ok := a["checked"]; ok {
				val := a["value"]
				if val == "" {
					val = "on"
				}
				v.Add(name, val)
			}
		case "file", "submit", "button":
		default:
			v.Add(name, a["value"])
		}
	}
	for _, m := range formkeepTextareaRe.FindAllStringSubmatch(f, -1) {
		if a := formkeepAttrs(m[1]); a["name"] != "" {
			v.Add(a["name"], html.UnescapeString(m[2]))
		}
	}
	for _, m := range formkeepSelectRe.FindAllStringSubmatch(f, -1) {
		a := formkeepAttrs(m[1])
		if a["name"] == "" {
			continue
		}
		first, chosen := "", ""
		for k, o := range formkeepOptionRe.FindAllStringSubmatch(m[2], -1) {
			oa := formkeepAttrs(o[1])
			if k == 0 {
				first = oa["value"]
			}
			if _, ok := oa["selected"]; ok {
				chosen = oa["value"]
			}
		}
		if chosen == "" {
			chosen = first
		}
		v.Add(a["name"], chosen)
	}
	v.Del("csrf")
	return v
}

func formkeepToday() string { return time.Now().Format("2006-01-02") }

func formkeepRequest(t *testing.T, s *appTestServer, id int64) store.Request {
	t.Helper()
	r, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// formkeepMarkUrgent marks a request urgent with a recorded verbal approval,
// as "Mark as urgent" on the request page does.
func formkeepMarkUrgent(t *testing.T, s *appTestServer, actor store.User, id int64, reason string) {
	t.Helper()
	if _, err := s.st.MarkUrgent(s.ctx, actor, id, reason, &store.VerbalApproval{How: "phone", On: formkeepToday(), Note: "MD agreed"}, true); err != nil {
		t.Fatal(err)
	}
}

// formkeepSaveEdit opens the form that posts to /requests/{id}/edit on page,
// applies change to what a browser would send, and posts it.
func formkeepSaveEdit(t *testing.T, s *appTestServer, page string, id int64, action string, change func(url.Values)) *http.Response {
	t.Helper()
	path := fmt.Sprintf("/requests/%d/edit", id)
	form := formkeepBrowserForm(t, s.get(page), path)
	form.Set("submit_action", action)
	if change != nil {
		change(form)
	}
	return s.postForm(path, form)
}

func formkeepRequireUrgentWithVerbal(t *testing.T, what string, r store.Request, reason string) {
	t.Helper()
	if !r.Urgent || r.UrgencyReason != reason || r.VerbalHow != "phone" || r.VerbalOn != formkeepToday() || r.VerbalNote != "MD agreed" || r.VerbalRecordedBy == nil {
		t.Fatalf("%s: urgent=%v reason=%q verbal how=%q on=%q note=%q by=%v; want the stored urgency %q and its verbal approval kept",
			what, r.Urgent, r.UrgencyReason, r.VerbalHow, r.VerbalOn, r.VerbalNote, r.VerbalRecordedBy, reason)
	}
}

func formkeepRequireVerbalCleared(t *testing.T, what string, r store.Request) {
	t.Helper()
	if r.VerbalHow != "" || r.VerbalOn != "" || r.VerbalNote != "" || r.VerbalRecordedBy != nil {
		t.Fatalf("%s: verbal how=%q on=%q note=%q by=%v; want the verbal approval cleared", what, r.VerbalHow, r.VerbalOn, r.VerbalNote, r.VerbalRecordedBy)
	}
}

// DAT-02: the statutory edit form and the statutory returned form show no
// urgency, so saving either keeps the urgency, and the edit keeps its verbal
// approval.
func TestR3FormkeepStatutoryEditKeepsUrgencyAndVerbal(t *testing.T) {
	for _, cat := range []string{"tds", "epf"} {
		t.Run(cat, func(t *testing.T) {
			f := newStatutoryFixture(t)
			form := f.tdsForm()
			if cat == "epf" {
				form = f.epfForm("1,00,000", "1,46,000")
			}
			id := createdID(t, f.s.postForm("/requests", form))
			const reason = "Due tomorrow, bank cut-off"
			formkeepMarkUrgent(t, f.s, f.am, id, reason)

			resp := formkeepSaveEdit(t, f.s, fmt.Sprintf("/requests/%d/edit", id), id, "save", nil)
			requireStatus(t, resp, http.StatusSeeOther)
			resp.Body.Close()
			formkeepRequireUrgentWithVerbal(t, "statutory edit", formkeepRequest(t, f.s, id), reason)

			// The returned statutory form.
			approver, err := f.s.st.UserByID(f.s.ctx, f.approver)
			if err != nil {
				t.Fatal(err)
			}
			revision, err := f.s.st.RequestEditRevision(f.s.ctx, formkeepRequest(t, f.s, id))
			if err != nil {
				t.Fatal(err)
			}
			if err := f.s.st.ReturnRequestAtRevision(f.s.ctx, approver, id, "Check the period", revision); err != nil {
				t.Fatal(err)
			}
			resp = formkeepSaveEdit(t, f.s, fmt.Sprintf("/requests/%d", id), id, "resubmit", nil)
			requireStatus(t, resp, http.StatusSeeOther)
			resp.Body.Close()
			after := formkeepRequest(t, f.s, id)
			if after.Status != "pending" {
				t.Fatalf("status %q after resubmit, want pending", after.Status)
			}
			// The return itself forgets the verbal approval (CR-01); the
			// urgency is what the returned form must keep.
			if !after.Urgent || after.UrgencyReason != reason {
				t.Fatalf("statutory returned resubmit: urgent %v reason %q; want the stored urgency kept", after.Urgent, after.UrgencyReason)
			}
			formkeepMarkUrgent(t, f.s, f.am, id, reason)

			// Positive control: a changed amount still clears the verbal
			// approval, and the urgency stays.
			resp = formkeepSaveEdit(t, f.s, fmt.Sprintf("/requests/%d/edit", id), id, "save", func(v url.Values) {
				v.Set("amount", "2,50,000")
				if cat == "epf" {
					v["split_amount"] = []string{"1,00,000", "1,50,000"}
				}
			})
			requireStatus(t, resp, http.StatusSeeOther)
			resp.Body.Close()
			after = formkeepRequest(t, f.s, id)
			if after.Amount != 25000000 || !after.Urgent || after.UrgencyReason != reason {
				t.Fatalf("after the amount change: amount %d urgent %v reason %q", after.Amount, after.Urgent, after.UrgencyReason)
			}
			formkeepRequireVerbalCleared(t, "statutory amount change", after)
		})
	}
}

// formkeepUrgentReimbursement raises an urgent reimbursement with a verbal
// approval, signs its requester in, and returns its id.
func formkeepUrgentReimbursement(t *testing.T, s *appTestServer, reason string) (store.User, int64) {
	t.Helper()
	_, headID := s.seedHead("Site")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	approver := seedSecondApprover(t, s)
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "reimbursement",
		ProjectID: projectOf(t, s, headID), HeadID: headID, ShortTitle: "Generator diesel", Amount: 250000,
		Purpose: "Diesel for the site generator", ExpenseDate: formkeepToday(), ManagerID: approver,
		Urgent: true, UrgencyReason: reason})
	if err != nil {
		t.Fatal(err)
	}
	formkeepMarkUrgent(t, s, requester, id, reason)
	s.login("rhea@example.test", "RheaPass12345")
	return requester, id
}

// DAT-03: under "free" the full edit form shows no urgency reason, and under
// "disabled" no urgent box. An edit of the purpose keeps what is stored.
func TestR3FormkeepEditKeepsUrgencyUnderFreeAndDisabled(t *testing.T) {
	for _, mode := range []string{"free", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			s := newAppTestServer(t)
			const reason = "Generator down at site"
			_, id := formkeepUrgentReimbursement(t, s, reason)
			if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", mode); err != nil {
				t.Fatal(err)
			}
			edit := fmt.Sprintf("/requests/%d/edit", id)
			resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("purpose", "Diesel for the site generator, corrected") })
			requireStatus(t, resp, http.StatusSeeOther)
			resp.Body.Close()
			after := formkeepRequest(t, s, id)
			if after.Purpose != "Diesel for the site generator, corrected" {
				t.Fatalf("purpose %q, want the edit saved", after.Purpose)
			}
			formkeepRequireUrgentWithVerbal(t, "purpose edit under "+mode, after, reason)

			// Positive control: a changed amount still clears the verbal
			// approval and keeps the urgency.
			resp = formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("amount", "3,000") })
			requireStatus(t, resp, http.StatusSeeOther)
			resp.Body.Close()
			after = formkeepRequest(t, s, id)
			if after.Amount != 300000 || !after.Urgent || after.UrgencyReason != reason {
				t.Fatalf("after the amount change: amount %d urgent %v reason %q", after.Amount, after.Urgent, after.UrgencyReason)
			}
			formkeepRequireVerbalCleared(t, "amount change under "+mode, after)
		})
	}
}

// Positive controls for the urgency fields the form does show: under "free"
// unticking the box un-marks the request and clears its verbal approval;
// under "reason" a blanked reason is refused on the form.
func TestR3FormkeepShownUrgencyFieldsStillFollowTheRules(t *testing.T) {
	s := newAppTestServer(t)
	const reason = "Generator down at site"
	_, id := formkeepUrgentReimbursement(t, s, reason)
	edit := fmt.Sprintf("/requests/%d/edit", id)

	resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("urgency_reason", "") })
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "say why this is urgent") {
		t.Fatalf("blank reason under \"reason\": status %d, want 400 with the refusal\n%s", resp.StatusCode, firstLines(body))
	}
	formkeepRequireUrgentWithVerbal(t, "refused blank reason", formkeepRequest(t, s, id), reason)

	if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", "free"); err != nil {
		t.Fatal(err)
	}
	resp = formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Del("urgent") })
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	after := formkeepRequest(t, s, id)
	if after.Urgent {
		t.Fatal("unticking Marked urgent under \"free\" left the request urgent")
	}
	formkeepRequireVerbalCleared(t, "unticked urgent", after)
}

// Under "disabled" the edit form cannot mark a request urgent: a crafted post
// that ticks the box on a request that is not urgent is refused.
func TestR3FormkeepDisabledUrgencyRefusesNewUrgency(t *testing.T) {
	s := newAppTestServer(t)
	requester, id := formkeepUrgentReimbursement(t, s, "Generator down at site")
	// A second request that is not urgent.
	stored := formkeepRequest(t, s, id)
	plain, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "reimbursement",
		ProjectID: *stored.ProjectID, HeadID: *stored.HeadID, ShortTitle: "Stationery", Amount: 50000,
		Purpose: "Stationery for the site office", ExpenseDate: formkeepToday(), ManagerID: stored.ManagerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", "disabled"); err != nil {
		t.Fatal(err)
	}
	resp := formkeepSaveEdit(t, s, fmt.Sprintf("/requests/%d/edit", plain), plain, "save", func(v url.Values) {
		v.Set("urgent", "on")
		v.Set("urgent_shown", "1")
	})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "urgent requests are switched off") {
		t.Fatalf("crafted urgent under \"disabled\": status %d, want 400 with the refusal\n%s", resp.StatusCode, firstLines(body))
	}
	if formkeepRequest(t, s, plain).Urgent {
		t.Fatal("a crafted post marked a request urgent while urgency is disabled")
	}
}

// formkeepDeposit raises a security deposit with a counterparty, signs its
// requester in, and returns its id.
func formkeepDeposit(t *testing.T, s *appTestServer, code string) int64 {
	t.Helper()
	_, headID := s.seedHead("Lease")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	approver := seedSecondApprover(t, s)
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "recoverable", Type: "recoverable",
		RecoverableCategory: code, ProjectID: projectOf(t, s, headID), ShortTitle: "Office lease deposit", Amount: 50000000, Purpose: "Deposit for new office",
		ManagerID: approver, ExpectedReturnDate: time.Now().AddDate(0, 3, 0).Format("2006-01-02"),
		RepaymentNotes: "Refundable at lease end", VendorPayee: "Prestige Estates", Counterparty: "Prestige Estates Projects Ltd"})
	if err != nil {
		t.Fatal(err)
	}
	s.login("rhea@example.test", "RheaPass12345")
	return id
}

// DAT-06: once a category no longer requires a counterparty, the edit form
// stops showing the field; an edit keeps the stored counterparty. An EMD,
// which never requires one, keeps a stored one too.
func TestR3FormkeepEditKeepsCounterpartyTheFormDoesNotShow(t *testing.T) {
	t.Run("admin_stopped_requiring_it", func(t *testing.T) {
		s := newAppTestServer(t)
		id := formkeepDeposit(t, s, "security_deposit")
		cat := categoryIDByCode(t, s, "security_deposit")
		if _, err := s.st.UpsertRecoverableCategory(s.ctx, s.admin(), cat, "Security deposit", false, false, true, 1); err != nil {
			t.Fatal(err)
		}
		resp := formkeepSaveEdit(t, s, fmt.Sprintf("/requests/%d/edit", id), id, "save", func(v url.Values) {
			v.Set("purpose", "Deposit for the new Whitefield office")
		})
		requireStatus(t, resp, http.StatusSeeOther)
		resp.Body.Close()
		after := formkeepRequest(t, s, id)
		if after.Purpose != "Deposit for the new Whitefield office" || after.Counterparty != "Prestige Estates Projects Ltd" {
			t.Fatalf("purpose %q counterparty %q; want the purpose saved and the counterparty kept", after.Purpose, after.Counterparty)
		}
	})
	t.Run("emd", func(t *testing.T) {
		s := newAppTestServer(t)
		id := formkeepDeposit(t, s, "emd")
		resp := formkeepSaveEdit(t, s, fmt.Sprintf("/requests/%d/edit", id), id, "save", nil)
		requireStatus(t, resp, http.StatusSeeOther)
		resp.Body.Close()
		if got := formkeepRequest(t, s, id).Counterparty; got != "Prestige Estates Projects Ltd" {
			t.Fatalf("counterparty %q after an unchanged save, want it kept", got)
		}
	})
}

// Positive controls: where the form shows the counterparty, a changed value is
// saved and a blanked one is refused on the form.
func TestR3FormkeepShownCounterpartyStillFollowsTheRules(t *testing.T) {
	s := newAppTestServer(t)
	id := formkeepDeposit(t, s, "security_deposit")
	edit := fmt.Sprintf("/requests/%d/edit", id)
	resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("counterparty", "") })
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "needs a counterparty company") {
		t.Fatalf("blank counterparty: status %d, want 400 with the refusal\n%s", resp.StatusCode, firstLines(body))
	}
	resp = formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("counterparty", "Prestige Group") })
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := formkeepRequest(t, s, id).Counterparty; got != "Prestige Group" {
		t.Fatalf("counterparty %q, want the changed value saved", got)
	}
}

// Found while listing the edit path's fields: the reason for having no
// document is drawn only while documents are required. Once an admin stops
// requiring them, an edit keeps the stored reason; while they are required, a
// blanked reason is still refused (positive control).
func TestR3FormkeepEditKeepsAttachmentReasonTheFormDoesNotShow(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Docs")
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	approver := seedSecondApprover(t, s)
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "require_attachments", "1"); err != nil {
		t.Fatal(err)
	}
	const reason = "The vendor sends the bill next week"
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "reimbursement",
		ProjectID: projectOf(t, s, headID), HeadID: headID, ShortTitle: "Courier", Amount: 50000,
		Purpose: "Courier to site", ExpenseDate: formkeepToday(), ManagerID: approver, AttachmentExceptionReason: reason})
	if err != nil {
		t.Fatal(err)
	}
	s.login("rhea@example.test", "RheaPass12345")
	edit := fmt.Sprintf("/requests/%d/edit", id)

	resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("attachment_exception_reason", "") })
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "say why you cannot") {
		t.Fatalf("blank reason while documents are required: status %d, want 400 with the refusal\n%s", resp.StatusCode, firstLines(body))
	}

	if err := s.st.SetAppSetting(s.ctx, s.admin(), "require_attachments", "0"); err != nil {
		t.Fatal(err)
	}
	resp = formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("purpose", "Courier to the Hosur site") })
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := formkeepRequest(t, s, id); got.Purpose != "Courier to the Hosur site" || got.AttachmentExceptionReason != reason {
		t.Fatalf("purpose %q reason %q; want the purpose saved and the stored reason kept", got.Purpose, got.AttachmentExceptionReason)
	}
}

// Lead ruling on R3-12: the urgency reason belongs to the urgency. An edit
// that un-ticks Marked urgent clears the reason with the verbal approval,
// under "reason" (where the hidden reason input still posts) and under
// "free" (where it is not drawn). Control: an edit that keeps the urgency
// keeps the reason.
func TestR3FormkeepUntickingUrgentClearsTheReason(t *testing.T) {
	for _, mode := range []string{"reason", "free"} {
		t.Run(mode, func(t *testing.T) {
			s := newAppTestServer(t)
			const reason = "Generator down at site"
			_, id := formkeepUrgentReimbursement(t, s, reason)
			if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", mode); err != nil {
				t.Fatal(err)
			}
			edit := fmt.Sprintf("/requests/%d/edit", id)

			resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("purpose", "Diesel, corrected") })
			requireStatus(t, resp, http.StatusSeeOther)
			resp.Body.Close()
			formkeepRequireUrgentWithVerbal(t, "edit keeping the urgency under "+mode, formkeepRequest(t, s, id), reason)

			resp = formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) {
				v.Del("urgent")
				if mode == "reason" && v.Get("urgency_reason") != reason {
					t.Fatalf("the hidden reason input posted %q, want the stored reason", v.Get("urgency_reason"))
				}
			})
			requireStatus(t, resp, http.StatusSeeOther)
			resp.Body.Close()
			after := formkeepRequest(t, s, id)
			if after.Urgent || after.UrgencyReason != "" {
				t.Fatalf("after un-ticking under %s: urgent %v reason %q; want not urgent and no reason", mode, after.Urgent, after.UrgencyReason)
			}
			formkeepRequireVerbalCleared(t, "un-ticked under "+mode, after)
		})
	}
}

// Review item 1: a kept counterparty belongs to the category it was given
// for. A requester who switches a security deposit to an EMD, whose form
// draws no counterparty, saves it without one.
func TestR3FormkeepSwitchingCategoryDropsTheCounterparty(t *testing.T) {
	s := newAppTestServer(t)
	id := formkeepDeposit(t, s, "security_deposit")
	resp := formkeepSaveEdit(t, s, fmt.Sprintf("/requests/%d/edit", id), id, "save", func(v url.Values) {
		// What the htmx swap leaves in the form: the EMD fields, no counterparty.
		v.Set("recoverable_category", "emd")
		v.Del("counterparty")
	})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	after := formkeepRequest(t, s, id)
	if after.RecoverableCategory != "emd" || after.Counterparty != "" {
		t.Fatalf("category %q counterparty %q; want emd with no counterparty", after.RecoverableCategory, after.Counterparty)
	}
}

// Review item 1: a kept urgency reason belongs to the urgency. A request that
// is not urgent but holds an old reason, ticked urgent under "free" (no reason
// drawn), does not take up that old reason.
func TestR3FormkeepNewUrgencyDoesNotTakeUpAnOldReason(t *testing.T) {
	s := newAppTestServer(t)
	_, id := formkeepUrgentReimbursement(t, s, "Generator down at site")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=0, verbal_how='', verbal_on=NULL, verbal_note='', verbal_recorded_by=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", "free"); err != nil {
		t.Fatal(err)
	}
	resp := formkeepSaveEdit(t, s, fmt.Sprintf("/requests/%d/edit", id), id, "save", func(v url.Values) { v.Set("urgent", "on") })
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if after := formkeepRequest(t, s, id); !after.Urgent || after.UrgencyReason != "" {
		t.Fatalf("urgent %v reason %q; want urgent with no reason", after.Urgent, after.UrgencyReason)
	}
}

// Review item 2: shown, then refused. A kept counterparty the store would
// refuse (too long, legacy data) is drawn on the edit form and on the refused
// form with its stored value, so the requester can correct it; the corrected
// form saves.
func TestR3FormkeepRefusedKeptCounterpartyIsDrawnToCorrect(t *testing.T) {
	s := newAppTestServer(t)
	id := formkeepDeposit(t, s, "security_deposit")
	long := strings.Repeat("Prestige Estates Projects ", 10) // 260 characters
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET counterparty=? WHERE id=?`, long, id); err != nil {
		t.Fatal(err)
	}
	cat := categoryIDByCode(t, s, "security_deposit")
	if _, err := s.st.UpsertRecoverableCategory(s.ctx, s.admin(), cat, "Security deposit", false, false, true, 1); err != nil {
		t.Fatal(err)
	}
	edit := fmt.Sprintf("/requests/%d/edit", id)
	if got := formkeepBrowserForm(t, s.get(edit), edit).Get("counterparty"); got != long {
		t.Fatalf("the edit form drew counterparty %q, want the stored value the store would refuse", got)
	}
	resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("purpose", "Deposit for the Whitefield office") })
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "keep the counterparty name within 200 characters") {
		t.Fatalf("too-long kept counterparty: status %d, want 400 with the refusal\n%s", resp.StatusCode, firstLines(body))
	}
	form := formkeepBrowserForm(t, body, edit)
	if form.Get("counterparty") != long {
		t.Fatalf("the refused form drew counterparty %q, want the stored value to correct", form.Get("counterparty"))
	}
	form.Set("counterparty", "Prestige Estates Projects Ltd")
	form.Set("submit_action", "save")
	resp = s.postForm(edit, form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := formkeepRequest(t, s, id); got.Counterparty != "Prestige Estates Projects Ltd" || got.Purpose != "Deposit for the Whitefield office" {
		t.Fatalf("counterparty %q purpose %q; want the correction and the purpose saved", got.Counterparty, got.Purpose)
	}
}

// Review item 3: under "disabled" a crafted post that ticks the box on an
// urgent request and blanks the reason keeps the urgency and its reason.
func TestR3FormkeepDisabledCraftedBlankReasonKeepsTheReason(t *testing.T) {
	s := newAppTestServer(t)
	const reason = "Generator down at site"
	_, id := formkeepUrgentReimbursement(t, s, reason)
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", "disabled"); err != nil {
		t.Fatal(err)
	}
	resp := formkeepSaveEdit(t, s, fmt.Sprintf("/requests/%d/edit", id), id, "save", func(v url.Values) {
		v.Set("urgent", "on")
		v.Set("urgent_shown", "1")
		v.Set("urgency_reason", "")
	})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	formkeepRequireUrgentWithVerbal(t, "crafted blank reason under disabled", formkeepRequest(t, s, id), reason)
}

// Review item 2: the kept fields are drawn by their value, not by a refusal.
// A refusal caused by the amount draws none of them while their stored
// values are fine.
func TestR3FormkeepAmountRefusalDrawsNoKeptFields(t *testing.T) {
	s := newAppTestServer(t)
	id := formkeepDeposit(t, s, "security_deposit")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=1, urgency_reason='Lease signing today', attachment_exception_reason='Landlord sends the receipt later' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	cat := categoryIDByCode(t, s, "security_deposit")
	if _, err := s.st.UpsertRecoverableCategory(s.ctx, s.admin(), cat, "Security deposit", false, false, true, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", "free"); err != nil {
		t.Fatal(err)
	}
	edit := fmt.Sprintf("/requests/%d/edit", id)
	resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("amount", "not a number") })
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad amount: status %d, want 400\n%s", resp.StatusCode, firstLines(body))
	}
	form := formkeepBrowserForm(t, body, edit)
	for _, name := range []string{"counterparty", "urgency_reason", "attachment_exception_reason"} {
		if form.Has(name) {
			t.Errorf("the amount refusal drew %s, a kept field whose stored value is fine", name)
		}
	}
}

// formkeepUrgentStatutory raises a statutory request from form as the
// fixture's Accounts Manager, marks it urgent, and stores a legacy urgency
// reason of 2,530 characters, longer than the store accepts.
func formkeepUrgentStatutory(t *testing.T, f statutoryFixture, form url.Values) (int64, string) {
	t.Helper()
	id := createdID(t, f.s.postForm("/requests", form))
	formkeepMarkUrgent(t, f.s, f.am, id, "Due tomorrow")
	long := strings.Repeat("Bank cut-off is 3 pm. ", 115) // 2,530 characters
	if _, err := f.s.st.DB().Exec(`UPDATE payment_requests SET urgency_reason=? WHERE id=?`, long, id); err != nil {
		t.Fatal(err)
	}
	return id, long
}

// Review item 2, legacy data: the statutory form draws no urgency, so an
// urgent statutory request keeping an over-long reason gets the reason field
// with its stored value. An unchanged save is refused and shows it again; a
// corrected reason saves and keeps the urgency and its verbal approval.
func TestR3FormkeepStatutoryOverLongUrgencyReasonIsDrawnToCorrect(t *testing.T) {
	f := newStatutoryFixture(t)
	id, long := formkeepUrgentStatutory(t, f, f.tdsForm())
	edit := fmt.Sprintf("/requests/%d/edit", id)
	if got := formkeepBrowserForm(t, f.s.get(edit), edit).Get("urgency_reason"); got != long {
		t.Fatalf("the statutory edit form drew urgency_reason of %d characters, want the stored %d", len(got), len(long))
	}
	resp := formkeepSaveEdit(t, f.s, edit, id, "save", nil)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strings.ToLower(body), "keep the reason it is urgent within 2000 characters") {
		t.Fatalf("unchanged save: status %d, want 400 with the refusal\n%s", resp.StatusCode, firstLines(body))
	}
	form := formkeepBrowserForm(t, body, edit)
	if form.Get("urgency_reason") != long {
		t.Fatal("the refused statutory form did not draw the stored reason")
	}
	form.Set("urgency_reason", "Due tomorrow, bank cut-off")
	form.Set("submit_action", "save")
	resp = f.s.postForm(edit, form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	formkeepRequireUrgentWithVerbal(t, "corrected statutory reason", formkeepRequest(t, f.s, id), "Due tomorrow, bank cut-off")
}

// Review item 2: the no-JavaScript split-line redraw (split_op) keeps the
// drawn reason field and what was typed in it.
func TestR3FormkeepStatutorySplitRedrawKeepsTheReasonField(t *testing.T) {
	f := newStatutoryFixture(t)
	id, _ := formkeepUrgentStatutory(t, f, f.epfForm("1,00,000", "1,46,000"))
	edit := fmt.Sprintf("/requests/%d/edit", id)
	form := formkeepBrowserForm(t, f.s.get(edit), edit)
	form.Set("urgency_reason", "Typed while adding a line")
	form.Set("split_op", "add")
	body := responseBody(t, f.s.postForm(edit, form))
	if got := formkeepBrowserForm(t, body, edit).Get("urgency_reason"); got != "Typed while adding a line" {
		t.Fatalf("after the split redraw the reason field holds %q, want what was typed", got)
	}
}

// formkeepOverLongReason stores a legacy urgency reason of 2,530 characters,
// longer than the store accepts, on request id.
func formkeepOverLongReason(t *testing.T, s *appTestServer, id int64) string {
	t.Helper()
	long := strings.Repeat("Generator down at site. ", 105) // 2,520 characters
	long += "Call Ravi."                                    // 2,530
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgency_reason=? WHERE id=?`, long, id); err != nil {
		t.Fatal(err)
	}
	return long
}

// Review round 3, item 1: un-ticking urgency on a request whose stored reason
// the store would refuse saves, and clears the urgency, the reason and the
// verbal approval. The reason is cleared before it is checked.
func TestR3FormkeepUntickingUrgentWithAnOverLongReasonSaves(t *testing.T) {
	for _, mode := range []string{"reason", "free"} {
		t.Run(mode, func(t *testing.T) {
			s := newAppTestServer(t)
			_, id := formkeepUrgentReimbursement(t, s, "Generator down at site")
			long := formkeepOverLongReason(t, s, id)
			if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", mode); err != nil {
				t.Fatal(err)
			}
			resp := formkeepSaveEdit(t, s, fmt.Sprintf("/requests/%d/edit", id), id, "save", func(v url.Values) {
				if v.Get("urgency_reason") != long {
					t.Fatalf("the edit form drew urgency_reason of %d characters, want the stored %d", len(v.Get("urgency_reason")), len(long))
				}
				v.Del("urgent")
			})
			body := responseBody(t, resp)
			if resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("un-ticking urgent under %s: status %d, want 303\n%s", mode, resp.StatusCode, firstLines(body))
			}
			after := formkeepRequest(t, s, id)
			if after.Urgent || after.UrgencyReason != "" {
				t.Fatalf("after un-ticking under %s: urgent %v reason of %d characters; want neither", mode, after.Urgent, len(after.UrgencyReason))
			}
			formkeepRequireVerbalCleared(t, "un-ticked under "+mode, after)
		})
	}
}

// Review round 3, item 2: a reason field drawn only because its stored value
// would be refused (labelled optional) that the requester empties is a
// deliberate clear, under "free" and under "disabled". The urgency and its
// verbal approval stay. Control: TestR3FormkeepDisabledCraftedBlankReasonKeepsTheReason,
// where a blank reason arrives from no drawn field and the stored one is kept.
func TestR3FormkeepDrawnReasonEmptiedIsCleared(t *testing.T) {
	for _, mode := range []string{"free", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			s := newAppTestServer(t)
			_, id := formkeepUrgentReimbursement(t, s, "Generator down at site")
			formkeepOverLongReason(t, s, id)
			if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", mode); err != nil {
				t.Fatal(err)
			}
			edit := fmt.Sprintf("/requests/%d/edit", id)
			page := s.get(edit)
			mustContain(t, "the drawn reason", page, `name="urgency_reason_shown"`, `Why is it urgent <span class="opt" aria-hidden="true">optional</span>`)
			resp := formkeepSaveEdit(t, s, edit, id, "save", func(v url.Values) { v.Set("urgency_reason", "") })
			body := responseBody(t, resp)
			if resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("emptying the drawn reason under %s: status %d, want 303\n%s", mode, resp.StatusCode, firstLines(body))
			}
			after := formkeepRequest(t, s, id)
			if !after.Urgent || after.UrgencyReason != "" || after.VerbalHow != "phone" {
				t.Fatalf("under %s: urgent %v reason of %d characters verbal %q; want urgent, no reason, verbal kept",
					mode, after.Urgent, len(after.UrgencyReason), after.VerbalHow)
			}
		})
	}
}

// Review round 3, item 3: the statutory form's legacy reason field is labelled
// by the urgency policy: required under "reason", optional under "free".
func TestR3FormkeepStatutoryReasonFieldIsLabelledByPolicy(t *testing.T) {
	f := newStatutoryFixture(t)
	id, _ := formkeepUrgentStatutory(t, f, f.tdsForm())
	edit := fmt.Sprintf("/requests/%d/edit", id)
	mustContain(t, `statutory reason under "reason"`, f.s.get(edit),
		`Why is it urgent <span class="req" aria-hidden="true">*</span>`, `name="urgency_reason" aria-required="true"`)
	if err := f.s.st.SetAppSetting(f.s.ctx, f.s.admin(), "urgency_mode", "free"); err != nil {
		t.Fatal(err)
	}
	page := f.s.get(edit)
	mustContain(t, `statutory reason under "free"`, page, `Why is it urgent <span class="opt" aria-hidden="true">optional</span>`)
	if strings.Contains(page, `name="urgency_reason" aria-required="true"`) {
		t.Fatal(`the statutory reason is marked required under "free"`)
	}
}

// Review round 3, item 4: the category swap fragment keeps drawing a carried
// counterparty the store would refuse, so the requester can still correct it.
// Control: a counterparty the store accepts is not drawn for a category that
// does not ask for one.
func TestR3FormkeepCategorySwapKeepsARefusedCounterpartyDrawn(t *testing.T) {
	s := newAppTestServer(t)
	formkeepDeposit(t, s, "security_deposit")
	long := strings.Repeat("Prestige Estates Projects ", 10) // 260 characters
	fragment := func(counterparty string) string {
		q := url.Values{"type": {"recoverable"}, "treatment": {"recoverable"}, "recoverable_category": {"emd"}, "counterparty": {counterparty}}
		resp := s.htmxGet("/requests/new/fields?" + q.Encode())
		requireStatus(t, resp, http.StatusOK)
		return responseBody(t, resp)
	}
	body := fragment(long)
	if !strings.Contains(body, `name="counterparty"`) || !strings.Contains(body, html.EscapeString(long)) {
		t.Fatalf("the swap dropped the refused counterparty field:\n%s", firstLines(body))
	}
	if strings.Contains(fragment("Prestige Estates Projects Ltd"), `name="counterparty"`) {
		t.Fatal("the swap drew a counterparty the EMD category does not ask for")
	}
}
