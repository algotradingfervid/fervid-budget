package app

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// The vendor's payment destination on the pay form and its confirmation
// (V-pay-01, V-adm-13). The rule for when a payer must confirm a changed
// destination lives in store.BankChange.NeedsConfirm; the store applies it
// again, with the staleness check, when the payment is saved.

// PayBankView is what the pay form and the confirmation say about the
// vendor's destination changing.
type PayBankView struct {
	// Revision is the vendor's bank revision now: the form carries it as
	// bank_rev, the confirmation as bank_rev_shown.
	Revision int64
	// NeedsConfirm asks for the tick; AfterApproval words why.
	NeedsConfirm  bool
	AfterApproval bool
	// SinceFormOpened is true on the confirmation when the destination
	// changed after the pay form was drawn.
	SinceFormOpened bool
	When, By        string
	// Confirmed keeps the tick on a confirmation drawn again for another
	// reason, when the details it was given for have not changed.
	Confirmed bool
}

// payBankView reads the vendor's change for req, or nil when the request has
// no vendor record.
func (a *App) payBankView(r *http.Request, req store.Request) (*PayBankView, error) {
	if req.VendorID == nil {
		return nil, nil
	}
	c, err := a.st.VendorBankChange(r.Context(), *req.VendorID)
	if err != nil {
		return nil, err
	}
	return &PayBankView{
		Revision:      c.Revision,
		NeedsConfirm:  c.NeedsConfirm(req.ApprovedAt, time.Now()),
		AfterApproval: c.AfterApproval(req.ApprovedAt),
		When:          c.When(), By: c.By(),
	}, nil
}

// settlementBankView is payBankView for the confirmation: it also says
// whether the destination changed since the pay form was drawn (bank_rev),
// and keeps the tick when the confirmation it was given on (bank_rev_shown)
// still shows the current details.
func (a *App) settlementBankView(r *http.Request, req store.Request) (*PayBankView, store.Vendor, error) {
	v, err := a.payBankView(r, req)
	if err != nil || v == nil {
		return v, store.Vendor{}, err
	}
	vendor, err := a.st.Vendor(r.Context(), *req.VendorID, a.auth.Permissions(auth.CurrentUser(r)))
	if err != nil {
		return nil, store.Vendor{}, err
	}
	rev := strconv.FormatInt(v.Revision, 10)
	if opened := r.FormValue("bank_rev"); opened != "" && opened != rev {
		v.SinceFormOpened = true
	}
	v.Confirmed = r.FormValue("bank_confirmed") == "1" && r.FormValue("bank_rev_shown") == rev
	return v, vendor, nil
}

// bankRevisionInput reads the revision the confirmation showed (bank_rev_shown),
// else the one the form was drawn with (bank_rev), for store.PaymentInput.
// Neither posted is not checked; one that does not parse is refused.
func bankRevisionInput(r *http.Request) (*int64, error) {
	raw := r.FormValue("bank_rev_shown")
	if raw == "" {
		raw = r.FormValue("bank_rev")
	}
	if raw == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return nil, errBankRevision
	}
	return &n, nil
}

// maskedAccount shows an account number as its last four digits, for the
// confirmation sheet; the pay form above it shows it in full.
func maskedAccount(number string) string {
	n := utf8.RuneCountInString(number)
	if n <= 4 {
		return number
	}
	runes := []rune(number)
	return "••••" + string(runes[n-4:])
}

// errBankRevision refuses a bank revision that is not a number: the form was
// altered, so nothing it says about the destination can be trusted.
var errBankRevision = fmt.Errorf("%w: the payment form is out of date; open it again", store.ErrValidation)
