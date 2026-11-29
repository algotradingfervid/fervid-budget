package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Round-3 FORMKEEP (ruling R3-12, DAT-03): the urgency policy governs marking
// a request urgent. An edit that keeps the urgency a request already has is
// saved after the policy was switched to "disabled"; an edit that marks a
// request urgent is still refused.
func TestR3FormkeepDisabledPolicyKeepsAStoredUrgency(t *testing.T) {
	for _, edit := range []string{"EditRequest", "UpdateRequest"} {
		t.Run(edit, func(t *testing.T) {
			ctx := context.Background()
			s := newTestStore(t)
			_, requester, mgrID, headID := seedRequestParty(t, s)
			vendorID := seedVendorNamed(t, s, "Shakti Power Systems")
			extra := requesterVerbal(requester.ID)
			for k, v := range (requestRow{"vendor_id": vendorID, "vendor_payee": "", "invoice_no": "INV-77", "invoice_date": "2026-07-01", "short_title": "Switchgear"}) {
				extra[k] = v
			}
			urgent := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, extra)
			plain := seedUrgentPending(t, s, 2, requester.ID, mgrID, headID, requestRow{"vendor_id": vendorID, "vendor_payee": "",
				"invoice_no": "INV-78", "invoice_date": "2026-07-01", "short_title": "Cables", "urgent": 0, "urgency_reason": ""})
			setSetting(t, s, "urgency_mode", "disabled")
			save := func(id int64, change func(*RequestInput)) error {
				r, err := s.Request(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				in := requestInputOf(r)
				change(&in)
				if edit == "EditRequest" {
					return s.EditRequest(ctx, requester, id, RequestEdit{Input: in})
				}
				return s.UpdateRequest(ctx, requester, id, in)
			}

			if err := save(urgent, func(in *RequestInput) { in.Purpose = "Generator alternator repair, second visit" }); err != nil {
				t.Fatalf("an edit keeping the stored urgency under \"disabled\": %v", err)
			}
			got := readVerbalRow(t, s, urgent)
			r, _ := s.Request(ctx, urgent)
			if !r.Urgent || r.UrgencyReason != "Generator down" || got.VerbalHow != "phone" || !got.VerbalRecordedBy.Valid {
				t.Fatalf("after the edit: urgent %v reason %q verbal %q by %v; want them kept", r.Urgent, r.UrgencyReason, got.VerbalHow, got.VerbalRecordedBy)
			}

			err := save(plain, func(in *RequestInput) { in.Urgent = true })
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "urgent requests are switched off") {
				t.Fatalf("marking urgent under \"disabled\": err = %v, want the policy refusal", err)
			}
			if r, _ := s.Request(ctx, plain); r.Urgent {
				t.Fatal("an edit marked a request urgent while urgency is disabled")
			}
		})
	}
}

// Lead ruling on R3-12: an edit that turns urgency off clears the urgency
// reason, even when the input still carries it. Control: an edit that keeps
// the urgency keeps the reason.
func TestR3FormkeepTurningUrgencyOffClearsTheReason(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	_, requester, mgrID, headID := seedRequestParty(t, s)
	vendorID := seedVendorNamed(t, s, "Shakti Power Systems")
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requestRow{"vendor_id": vendorID, "vendor_payee": "",
		"invoice_no": "INV-77", "invoice_date": "2026-07-01", "short_title": "Switchgear"})
	edit := func(change func(*RequestInput)) Request {
		r, err := s.Request(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		in := requestInputOf(r)
		change(&in)
		if err := s.UpdateRequest(ctx, requester, id, in); err != nil {
			t.Fatal(err)
		}
		r, err = s.Request(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := edit(func(in *RequestInput) { in.Purpose = "Second visit" }); !r.Urgent || r.UrgencyReason != "Generator down" {
		t.Fatalf("an edit keeping the urgency: urgent %v reason %q; want both kept", r.Urgent, r.UrgencyReason)
	}
	if r := edit(func(in *RequestInput) { in.Urgent = false }); r.Urgent || r.UrgencyReason != "" {
		t.Fatalf("an edit turning urgency off: urgent %v reason %q; want no reason", r.Urgent, r.UrgencyReason)
	}
}

// Review (round 2) item 1: "Mark as urgent" applies the request text limit to
// its reason, so an over-long reason can no longer get in and lock a
// statutory request, whose form draws no urgency, out of editing. 2,001
// characters are refused and nothing is saved; 2,000 are accepted.
func TestR3FormkeepMarkUrgentRefusesAnOverLongReason(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	_, requester, mgrID, headID := seedRequestParty(t, s)
	id := seedUrgentPending(t, s, 1, requester.ID, mgrID, headID, requestRow{"urgent": 0, "urgency_reason": ""})

	_, err := s.MarkUrgent(ctx, requester, id, strings.Repeat("a", MaxReasonRunes+1), nil, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "keep the reason it is urgent within 2000 characters") {
		t.Fatalf("2,001 characters: err = %v, want the length refusal", err)
	}
	if r, _ := s.Request(ctx, id); r.Urgent || r.UrgencyReason != "" {
		t.Fatalf("after the refusal: urgent %v reason of %d characters; want nothing saved", r.Urgent, len(r.UrgencyReason))
	}

	if _, err := s.MarkUrgent(ctx, requester, id, strings.Repeat("a", MaxReasonRunes), nil, true); err != nil {
		t.Fatalf("2,000 characters: %v", err)
	}
	if r, _ := s.Request(ctx, id); !r.Urgent || len(r.UrgencyReason) != MaxReasonRunes {
		t.Fatalf("after 2,000 characters: urgent %v reason of %d characters", r.Urgent, len(r.UrgencyReason))
	}
}
