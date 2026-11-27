package app

// Display of a verbal approval (CR-01): an approver who was unavailable
// approved an urgent request by phone, in person or by message, Accounts paid
// on it, and the approver records the approval in the app later. These
// helpers give the words the payment detail, the ledger and the CSV export
// use; the "Paid · approval to be recorded" status pill is in statusPill.

import (
	"context"
	"math"
	"strconv"
	"time"

	"fervidbudget/internal/store"
)

// verbalHowTexts are the words for each way a verbal approval can be given.
var verbalHowTexts = map[string]string{"phone": "Phone call", "in_person": "In person", "message": "Message"}

// verbalHowText is how a verbal approval was given, in words; "" stays "" and
// an unknown value is shown as stored.
func verbalHowText(how string) string { return labelOr(verbalHowTexts, how) }

// verbalApprovalText is the verbal approval on one line, "Kavita Rao · Phone
// call · 18 Nov 2026", or "" when none was recorded. The verbal approver is
// always the request's approver.
func verbalApprovalText(req store.Request) string {
	if req.VerbalHow == "" {
		return ""
	}
	day := req.VerbalOn
	if t, err := time.Parse(time.DateOnly, day); err == nil {
		day = t.Format("2 Jan 2006")
	}
	return req.ManagerName + " · " + verbalHowText(req.VerbalHow) + " · " + day
}

// approvalGapDays is the number of local calendar days from the request's
// first payment (YYYY-MM-DD) to the day the approval was recorded. ok is false
// when either is missing.
func approvalGapDays(recorded *time.Time, firstPaidOn string) (days int, ok bool) {
	if recorded == nil {
		return 0, false
	}
	paid, err := time.ParseInLocation(time.DateOnly, firstPaidOn, time.Local)
	if err != nil {
		return 0, false
	}
	local := recorded.Local()
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	// Round, not truncate: a day across a daylight-saving change is 23 or 25 hours.
	return int(math.Round(day.Sub(paid).Hours() / 24)), true
}

// approvalGapText says when the approval was recorded relative to the first
// payment: "3 days later", "1 day later", "the same day", or "before payment"
// (also when nothing has been paid yet).
func approvalGapText(recorded *time.Time, firstPaidOn string) string {
	days, ok := approvalGapDays(recorded, firstPaidOn)
	switch {
	case !ok || days < 0:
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
		if days, ok := approvalGapDays(req.ApprovalRecordedAt, firstPaidOn); ok {
			cells[7] = strconv.Itoa(days)
		}
	} else if req.PaidOnVerbal {
		cells[6] = "To be recorded"
	}
	cells[8] = csvText(req.VerbalNote)
	return cells
}

// firstPaidOn is the request's earliest payment day that is not voided, or ""
// when nothing has been paid. The export asks only for verbal rows.
func (a *App) firstPaidOn(ctx context.Context, requestID int64) (string, error) {
	payments, err := a.st.RequestPayments(ctx, requestID)
	if err != nil || len(payments) == 0 {
		return "", err
	}
	return payments[0].RequestFirstPaidOn, nil
}
