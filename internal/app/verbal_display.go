package app

// Display of a verbal approval (CR-01): an approver who was unavailable
// approved an urgent request by phone, in person or by message, Accounts paid
// on it, and the approver records the approval in the app later. These
// helpers give the words the payment detail, the ledger and the CSV export
// use; the "Paid · approval to be recorded" status pill is in statusPill.

import (
	"strconv"
	"time"

	"fervidbudget/internal/store"
)

// verbalHowTexts are the words for each way a verbal approval can be given:
// the "How" select's options and the payment detail and export's value.
var verbalHowTexts = map[string]string{"phone": "Phone call", "in_person": "In person", "message": "Message"}

// verbalHowText is how a verbal approval was given, in words; "" stays "" and
// an unknown value is shown as stored.
func verbalHowText(how string) string { return labelOr(verbalHowTexts, how) }

// verbalApprovalText is the verbal approval on one line, "Kavita Rao · Phone
// call · 18 November 2026", or "" when none was recorded. The verbal approver
// is always the request's approver.
func verbalApprovalText(req store.Request) string {
	if req.VerbalHow == "" {
		return ""
	}
	return req.ManagerName + " · " + verbalHowText(req.VerbalHow) + " · " + formatLongDate(req.VerbalOn)
}

// approvalGap is the number of local calendar days from the request's first
// payment (YYYY-MM-DD) to the day the approval was recorded, counted by
// store.ApprovalGapDays. ok is false when either is missing or the approval
// was recorded before the payment.
func approvalGap(recorded *time.Time, firstPaidOn string) (days int, ok bool) {
	if recorded == nil || firstPaidOn == "" || recorded.Local().Format(time.DateOnly) < firstPaidOn {
		return 0, false
	}
	days, err := store.ApprovalGapDays(*recorded, firstPaidOn)
	return days, err == nil
}

// approvalGapText says when the approval was recorded relative to the first
// payment: "3 days later", "1 day later", "the same day", or "before payment"
// (also when nothing has been paid yet).
func approvalGapText(recorded *time.Time, firstPaidOn string) string {
	days, ok := approvalGap(recorded, firstPaidOn)
	switch {
	case !ok:
		return "before payment"
	case days == 0:
		return "the same day"
	case days == 1:
		return "1 day later"
	default:
		return strconv.Itoa(days) + " days later"
	}
}

// approvalRecordedText is the payment detail's "Approval recorded" value:
// "21 November 2026 · 3 days later", or "To be recorded".
func approvalRecordedText(recorded *time.Time, firstPaidOn string) string {
	if recorded == nil {
		return "To be recorded"
	}
	return recorded.Local().Format("2 January 2006") + " · " + approvalGapText(recorded, firstPaidOn)
}

// verbalLedgerPill is the pill on a ledger row paid on a verbal approval:
// still to be recorded, or recorded and how long after payment.
func verbalLedgerPill(p store.Payment) Pill {
	if p.ApprovalRecordedAt == nil {
		return Pill{Class: "paidwait", Text: "Paid on verbal approval · to be recorded"}
	}
	return Pill{Class: "verbal", Text: "Paid on verbal approval · recorded " + approvalGapText(p.ApprovalRecordedAt, p.RequestFirstPaidOn)}
}

// verbalCSVHeader are the verbal-approval columns of the requests export.
var verbalCSVHeader = []string{"Paid on verbal approval", "Verbal approver", "How", "Verbal approval date",
	"Recorded by", "Checked by", "Approval recorded", "Gap (days)", "Verbal note"}

// verbalCSVCells are req's verbal-approval cells, matching verbalCSVHeader:
// all blank for a request with no verbal approval. firstPaidOn is the
// request's first payment day, for the gap.
func verbalCSVCells(req store.Request, firstPaidOn string) []string {
	cells := make([]string, len(verbalCSVHeader))
	if req.VerbalHow == "" && !req.PaidOnVerbal {
		return cells
	}
	if req.PaidOnVerbal {
		cells[0] = "Yes"
	}
	if req.VerbalHow != "" {
		cells[1] = csvText(req.ManagerName)
		cells[2] = verbalHowText(req.VerbalHow)
		cells[3] = req.VerbalOn
		cells[4] = csvText(req.VerbalRecordedByName)
	}
	cells[5] = csvText(req.VerbalCheckedByName)
	if req.ApprovalRecordedAt != nil {
		cells[6] = req.ApprovalRecordedAt.Local().Format(time.DateOnly)
		if days, ok := approvalGap(req.ApprovalRecordedAt, firstPaidOn); ok {
			cells[7] = strconv.Itoa(days)
		}
	} else if req.PaidOnVerbal {
		cells[6] = "To be recorded"
	}
	cells[8] = csvText(req.VerbalNote)
	return cells
}
