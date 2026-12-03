package notify

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"fervidbudget/internal/store"
)

// AudienceText is a rule's "Goes to" on the notification rules screen, built
// from its audience switches (R5-5), so it always says who the rule now
// tells: "Requester + approver + Accounts group". The Accounts switch is
// named for what it means on that event: the assigned accountant for the
// events routesToHolder names and request_assigned, the Accounts Managers for
// the Accounts review notices, those who may pay on a verbal approval
// (store.VerbalPayers) for request_verbal_approval, and the Accounts group
// otherwise. The urgent flag tells the approver while the request is pending
// and Accounts once it is approved (audienceFor). With no switch on, the
// rule's fixed To and Cc addresses are the only ones told, and only while its
// email is on. An approval's email, and an urgent request's once approved,
// also copy the management list (copiesManagement). Some events narrow this by the request's state at the time
// (audienceFor, accountsUsers); the text names the usual audience.
func AudienceText(cfg store.NotificationSetting) string {
	// A vendor's bank change is about no request, so it has no requester or
	// approver; its Accounts switch is the Accounts Managers and
	// administrators (NotifyVendorBankChanged).
	if cfg.Event == EventVendorBankChanged {
		cfg.IncludeRequester, cfg.IncludeManager = false, false
		if cfg.IncludeAccounts {
			return "Accounts Managers and administrators"
		}
	}
	urgent := cfg.Event == EventRequestUrgent
	var parts []string
	if cfg.IncludeRequester {
		parts = append(parts, "requester")
	}
	if cfg.IncludeManager {
		if urgent {
			parts = append(parts, "approver while pending")
		} else {
			parts = append(parts, "approver")
		}
	}
	if cfg.IncludeAccounts {
		switch {
		case cfg.Event == EventReservationMovedAway:
			parts = append(parts, "accountant who held it before")
		case cfg.Event == EventPaymentReversedAccounts:
			parts = append(parts, "accountant who recorded the payment + accountant who held it")
		case cfg.Event == EventRequestAssigned || cfg.Event == EventReminderStaleReservation || cfg.Event == EventRequestComment:
			parts = append(parts, "assigned accountant")
		case routesToHolder(cfg.Event):
			// The holder when someone holds it, else the whole group (V-adm-23).
			parts = append(parts, "the accountant holding it (all of Accounts if nobody holds it)")
		case cfg.Event == EventAccountsReviewNeeded || cfg.Event == EventReminderAccountsReview || cfg.Event == EventAccountsReviewBalance:
			parts = append(parts, "Accounts Managers")
		case cfg.Event == EventRequestVerbalApproval:
			parts = append(parts, "those who may pay on a verbal approval")
		case cfg.Event == EventVerbalWithdrawn || cfg.Event == EventVerbalLapsed:
			parts = append(parts, "those told it could be paid on a verbal approval")
		case cfg.Event == EventHoldAnswered:
			parts = append(parts, "those in Accounts who may lift the hold")
		case cfg.Event == EventVerbalDisputed:
			parts = append(parts, "Accounts group, Accounts Managers and administrators")
		case cfg.Event == EventAccountsReviewException:
			parts = append(parts, "Accounts Managers and administrators")
		case urgent:
			parts = append(parts, "Accounts group once approved")
		default:
			parts = append(parts, "Accounts group")
		}
	}
	if cfg.EmailEnabled && copiesManagement(cfg.Event) {
		if urgent {
			parts = append(parts, "management copied on the email once approved")
		} else {
			parts = append(parts, "management copied on the email")
		}
	}
	if len(parts) == 0 {
		if cfg.EmailEnabled && (strings.TrimSpace(cfg.ToRecipients) != "" || strings.TrimSpace(cfg.CcRecipients) != "") {
			return "Only the fixed addresses"
		}
		return "Nobody"
	}
	text := strings.Join(parts, " + ")
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}
