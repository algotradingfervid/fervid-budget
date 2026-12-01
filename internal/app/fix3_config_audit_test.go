package app

import (
	"slices"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// FIX3: a Configuration save reads in the audit log with the screen's own
// labels and readable values, for rows already stored as well as new ones.
func TestFix3ConfigAuditUsesScreenLabels(t *testing.T) {
	entry := store.AuditEntry{EntityType: "app_setting", Action: "settings",
		Summary:    "Updated configuration: allow_approver_choice, number_prefix, number_year_mode, urgency_mode",
		BeforeJSON: `{"allow_approver_choice":"1","number_prefix":"PR","number_year_mode":"calendar","urgency_mode":"reason","require_attachments":"0"}`,
		AfterJSON:  `{"allow_approver_choice":"0","number_prefix":"EXP","number_year_mode":"financial","urgency_mode":"free","require_attachments":"1"}`}
	got := auditChanges(entry, auditNames{})
	for _, want := range []string{
		"Let the employee choose a different approver: Yes → No",
		"Prefix: PR → EXP",
		"Year segment: Calendar year → Financial year",
		"Marking a request urgent: Requires a reason → Free to mark, no reason",
		"Require a supporting document on every request: No → Yes",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("changes %q lack %q", got, want)
		}
	}
	for _, line := range got {
		for _, raw := range []string{"Allow Approver Choice", "Number Year Mode", "calendar", "financial"} {
			if strings.Contains(line, raw) {
				t.Errorf("change %q still shows %q", line, raw)
			}
		}
	}

	want := "Updated configuration: Let the employee choose a different approver, Prefix, Year segment, Marking a request urgent"
	if got := auditSummary(entry); got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}

	// A value the screen does not offer is shown as stored, not hidden.
	odd := store.AuditEntry{EntityType: "app_setting", BeforeJSON: `{"number_year_mode":"calendar"}`, AfterJSON: `{"number_year_mode":"lunar"}`}
	if got := auditChanges(odd, auditNames{}); !slices.Contains(got, "Year segment: Calendar year → lunar") {
		t.Errorf("unknown option changes = %q", got)
	}
	// A key the screen does not know keeps its own name in the summary.
	other := store.AuditEntry{EntityType: "app_setting", Summary: "Updated configuration: some_old_key"}
	if got := auditSummary(other); got != other.Summary {
		t.Errorf("unknown key summary = %q", got)
	}
}
