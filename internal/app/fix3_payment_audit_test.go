package app

import (
	"encoding/json"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// FIX3: payment and request audit rows name the fields added this round in
// plain words (the payment destination, verbal approver and dispute, who
// reversed a payment) and leave out pure internals such as revisions.
func TestFix3PaymentAuditFieldsReadPlainly(t *testing.T) {
	for _, tc := range []struct {
		name          string
		entry         store.AuditEntry
		want, notWant []string
	}{
		{
			name: "settled with a destination",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "settle",
				AfterJSON: `{"status":"completed","payment_id":5,"destination_recorded":true,"bank_revision":3,"bank_change_confirmed":false}`},
			want:    []string{"Payment destination recorded: Yes", "Changed bank details confirmed with the vendor: No", "Payment: PAY-5"},
			notWant: []string{"Bank Revision", "Bank Change Confirmed", "Destination Recorded", "Revision"},
		},
		{
			name: "verbal approval disputed",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "dispute_verbal",
				BeforeJSON: `{"ID":9,"VerbalDisputedAt":null,"VerbalDisputeNote":"","VerbalApproverID":7,"VerbalApproverName":"Asha Rao"}`,
				AfterJSON:  `{"ID":9,"VerbalDisputedAt":"2026-11-30T04:00:00Z","VerbalDisputeNote":"I never said yes","VerbalApproverID":8,"VerbalApproverName":"Ravi Iyer"}`},
			want:    []string{"Verbal approval disputed at:", "Dispute note: Not set → I never said yes", "Verbal approval given by: Asha Rao → Ravi Iyer"},
			notWant: []string{"Verbal Disputed At", "Verbal Dispute Note", "Verbal Approver Name", "Verbal Approver ID"},
		},
		{
			name: "payment reversed",
			entry: store.AuditEntry{EntityType: "payment", Action: "reverse",
				BeforeJSON: `{"ID":5,"VoidedBy":null,"VoidedByName":"","SplitHeads":0,"VoidReason":""}`,
				AfterJSON:  `{"ID":5,"VoidedBy":7,"VoidedByName":"Asha Rao","SplitHeads":2,"VoidReason":"Wrong vendor"}`},
			want:    []string{"Voided by: Not set → Asha Rao", "Void reason: Not set → Wrong vendor"},
			notWant: []string{"Voided By Name", "Split Heads"},
		},
		{
			name: "request after a reversal",
			entry: store.AuditEntry{EntityType: "payment_request", Action: "reverse",
				BeforeJSON: `{"status":"completed","payment_id":5,"paid":150000}`,
				AfterJSON:  `{"status":"approved","paid":0,"deduction_lines_restored":2}`},
			want:    []string{"Paid so far: ₹1,500.00 → ₹0.00", "Deduction lines restored: 2"},
			notWant: []string{"Paid:", "Deduction Lines Restored"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(auditChanges(tc.entry, auditTextNames), "\n")
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("changes lack %q:\n%s", w, got)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(got, w) {
					t.Errorf("changes show %q:\n%s", w, got)
				}
			}
		})
	}
}

// Every field of the payment and request snapshots has a home in the
// readable-audit table, so a field added later cannot show its Go name.
func TestFix3PaymentAndRequestSnapshotFieldsAreKnown(t *testing.T) {
	for entity, v := range map[string]any{"payment": store.Payment{}, "payment_request": store.Request{}} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		table := auditTable(entity)
		named := map[string]bool{}
		for _, f := range table.byKey {
			if f.Name != "" {
				named[auditKey(f.Name)] = true
			}
		}
		for k := range m {
			if _, ok := table.byKey[auditKey(k)]; !ok && !named[auditKey(k)] {
				t.Errorf("%s snapshot field %s has no label in auditEntityFields", entity, k)
			}
		}
	}
}
