package store

import "slices"

// requestStatusTexts are the words a person reads for each request status.
var requestStatusTexts = map[string]string{
	"pending":                "Awaiting approval",
	"returned":               "Returned for correction",
	"approved":               "Approved — awaiting payment",
	"accounts_review":        "Accounts review",
	"rejected":               "Rejected — final",
	"withdrawn":              "Withdrawn",
	"cancellation_requested": "Cancellation requested",
	"cancelled":              "Cancelled",
	"processing":             "With Accounts",
	"partial_review":         "Partial — manager review",
	"completed":              "Completed",
	"completed_partial":      "Completed — partly paid",
}

// RequestStatusText is a request status as a person reads it; an unknown
// status is shown as stored.
func RequestStatusText(status string) string {
	if text, ok := requestStatusTexts[status]; ok {
		return text
	}
	return status
}

// HoldInEffect reports whether a request with status and its on-hold flag is
// on hold in effect: the flag is set and the status is one of HoldStatuses.
// (Leaving them clears the flag, but older rows may still carry it.)
func HoldInEffect(status string, onHold bool) bool {
	return onHold && slices.Contains(HoldStatuses, status)
}

// HeldStatusText is RequestStatusText, reading "On hold" while a hold is in
// effect, as a list row's pill does (ruling R4-12). The lists, the exports and
// the notification {{status}} token (R5-5) use it.
func HeldStatusText(status string, onHold bool) string {
	if HoldInEffect(status, onHold) {
		return "On hold"
	}
	return RequestStatusText(status)
}
