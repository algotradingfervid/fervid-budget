package app

// Reversing a payment recorded against a request, and correcting a typo in
// its reference, mode or remarks (store.ReversePayment,
// store.CorrectLinkedPayment). Both need payment:reverse.

import (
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
func (a *App) mayReversePayment(r *http.Request, req store.Request, p store.Payment) (bool, error) {
	u := auth.CurrentUser(r)
	if p.RequestID == nil || p.VoidedAt != nil || !a.auth.Can(u, "payment", "reverse") || req.RaisedOrApprovedBy(u.ID) {
		return false, nil
	}
	handlers, err := a.st.PaymentHandlers(r.Context(), req)
	return !handlers[u.ID], err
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
	reqID, err := a.st.ReversePayment(r.Context(), u, p.ID, r.FormValue("reason"))
	if err != nil {
		if p.RequestID != nil && paymentFixRefusal(err) {
			a.renderPaymentFixRefusal(w, r, p, "reverse", store.PaymentCorrection{Reason: r.FormValue("reason")}, err)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	a.fireExcept(r, notify.EventPaymentReversed, reqID, u.ID)
	a.redirectToPayment(w, r, p.ID, "reversed")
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
