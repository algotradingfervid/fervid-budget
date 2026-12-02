package app

// Reversing a payment recorded against a request, and correcting a typo in
// its reference, mode or remarks (store.ReversePayment,
// store.CorrectLinkedPayment). Both need payment:reverse.

import (
	"context"
	"errors"
	"net/http"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// mayReversePayment reports whether the payment page offers the signed-in
// user the correct and reverse forms for p: they hold payment:reverse, p is
// live and recorded against req, they neither raised nor approved req, and
// they never handled its money (store.PaymentHandlers). The store refuses
// the rest, such as a locked month, with a sentence.
//
// refusal is the sentence for a reader who holds payment:reverse but may not
// use it on this request for who they are (store.ReverseRefusal, the store's
// own refusal), so the page tells them someone else must; "" otherwise.
func (a *App) mayReversePayment(r *http.Request, req store.Request, p store.Payment) (may bool, refusal string, err error) {
	u := auth.CurrentUser(r)
	if p.RequestID == nil || p.VoidedAt != nil || !a.auth.Can(u, "payment", "reverse") {
		return false, "", nil
	}
	switch err := a.st.ReverseRefusal(r.Context(), req, u.ID); {
	case err == nil:
		return true, "", nil
	case errors.Is(err, store.ErrReverseOwnRaised), errors.Is(err, store.ErrReverseOwnApproved), errors.Is(err, store.ErrReverseOwnPayment):
		return false, sentence(friendly(err)), nil
	default:
		return false, "", err
	}
}

// paymentFixRefusal is whether err is a refusal the payment page shows in
// place, as a sentence above the refused form, rather than an error page.
func paymentFixRefusal(err error) bool {
	return errors.Is(err, store.ErrValidation) || errors.Is(err, store.ErrLockedMonth) ||
		errors.Is(err, store.ErrReverseOwnRaised) || errors.Is(err, store.ErrReverseOwnApproved) ||
		errors.Is(err, store.ErrReverseOwnPayment)
}

// renderPaymentFixRefusal draws the linked payment's page again with the
// refusal and the refused form open with what was typed.
func (a *App) renderPaymentFixRefusal(w http.ResponseWriter, r *http.Request, p store.Payment, form string, fix store.PaymentCorrection, err error) {
	atts, aerr := a.st.Attachments(r.Context(), p.ID)
	if aerr != nil {
		a.respondStoreError(w, r, aerr)
		return
	}
	status, _ := userError(err)
	a.renderLinkedPayment(w, r, status, p, atts, PageData{Error: sentence(friendly(err)), PaymentFixForm: form, PaymentFix: fix})
}

// paymentReverse reverses a payment recorded against a request, tells the
// requester and the approver, and shows the reversed payment.
func (a *App) paymentReverse(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadReadablePayment(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	out, err := a.st.ReversePaymentOutcome(r.Context(), u, p.ID, r.FormValue("reason"))
	if err != nil {
		if p.RequestID != nil && paymentFixRefusal(err) {
			a.renderPaymentFixRefusal(w, r, p, "reverse", store.PaymentCorrection{Reason: r.FormValue("reason")}, err)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	a.fireReversal(r, out, u.ID)
	a.redirectToPayment(w, r, p.ID, "reversed")
}

// fireReversal sends a reversal's notices (decisions 2 and 3), each naming
// where the reversal sent the request (store.AfterReversal), one per person:
// the requester and the approver; the person who recorded the payment and
// whoever held the request until the reversal ended their reservation, each
// personally; and the Accounts Managers when the balance went back to
// Accounts review. When the request had its balance written off and went
// back to partial review, the approver is told payment_reversed_review, which
// asks them to decide again, instead of payment_reversed (b-L04). The
// reverser is told nothing about their own action.
func (a *App) fireReversal(r *http.Request, out store.ReverseOutcome, reverser int64) {
	switch out.Status {
	case "partial_review":
		a.fireAction(r, out.RequestID, reverser, notify.EventPaymentReversedReview, notify.EventPaymentReversed)
	default:
		a.fireExcept(r, notify.EventPaymentReversed, out.RequestID, reverser)
	}
	a.firePersonally(r, notify.EventPaymentReversedAccounts, out.RequestID, reverser, out.Payer, out.PreviousHolder)
	if out.Status == "accounts_review" {
		a.fireExcept(r, notify.EventAccountsReviewBalance, out.RequestID, reverser)
	}
}

// firePersonally sends event on request reqID to each of people (0s and
// repeats skipped, except never), naming each in turn as the request's holder
// so an event routesToHolder names reaches exactly that person.
func (a *App) firePersonally(r *http.Request, event string, reqID, except int64, people ...int64) {
	if a.notify == nil || reqID == 0 {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	req, err := a.st.Request(ctx, reqID)
	if err != nil {
		a.log.WarnContext(ctx, "notification skipped: request unreadable",
			"request_id", requestID(r), "event", event, "payment_request_id", reqID, "error", err)
		return
	}
	seen := map[int64]bool{0: true, except: true}
	for _, uid := range people {
		if seen[uid] {
			continue
		}
		seen[uid] = true
		addressed := req
		addressed.ProcessingBy = &uid
		if err := a.notify.NotifyExcept(ctx, event, addressed, except); err != nil {
			a.log.WarnContext(ctx, "notification not delivered",
				"request_id", requestID(r), "event", event, "payment_request", req.Number, "error", err)
		}
	}
}

// paymentCorrect saves a corrected reference, mode or remarks on a payment
// recorded against a request.
func (a *App) paymentCorrect(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadReadablePayment(w, r)
	if !ok {
		return
	}
	fix := store.PaymentCorrection{ReferenceNo: r.FormValue("reference_no"), PaymentMode: r.FormValue("payment_mode"),
		Remarks: r.FormValue("remarks"), Reason: r.FormValue("reason")}
	if err := a.st.CorrectLinkedPayment(r.Context(), auth.CurrentUser(r), p.ID, fix); err != nil {
		if p.RequestID != nil && paymentFixRefusal(err) {
			a.renderPaymentFixRefusal(w, r, p, "correct", fix, err)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	a.redirectToPayment(w, r, p.ID, "corrected")
}
