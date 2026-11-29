package store

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Request text limits (R2-7), counted in characters. The forms set the same
// numbers as maxlength, which counts UTF-16 units and so is never looser.
const (
	MaxTitleRunes     = 200 // short title, and the names typed in place of one (payee, counterparty)
	MaxPurposeRunes   = 4000
	MaxCommentRunes   = 4000
	MaxReasonRunes    = 2000 // every reason or note
	MaxInvoiceNoRunes = 64
	MaxReferenceRunes = 120 // payment and challan references
)

// checkLength refuses text with more than max characters, naming the field
// as label. A browser posts each textarea line break as CRLF but counts it as
// one character against maxlength, so CRLF counts once here too.
func checkLength(label, text string, max int) error {
	if utf8.RuneCountInString(strings.ReplaceAll(text, "\r\n", "\n")) > max {
		return fmt.Errorf("%w: keep the %s within %d characters", ErrValidation, label, max)
	}
	return nil
}

// checkLengths applies checkLength to each {label, text, max} in turn and
// returns the first refusal.
func checkLengths(fields ...lengthRule) error {
	for _, f := range fields {
		if err := checkLength(f.label, f.text, f.max); err != nil {
			return err
		}
	}
	return nil
}

// lengthRule is one field for checkLengths.
type lengthRule struct {
	label, text string
	max         int
}

// CleanToken strips Unicode format characters (category Cf: zero-width
// spaces and joiners, the byte order mark, bidi marks) and folds every run of
// whitespace, NBSP included, to one space with none at the ends (R2-9).
// References, emails and invoice numbers go through it before their blank and
// duplicate checks, so invisible characters never count as content.
// ZWJ and ZWNJ are Cf too and are stripped: they shape Indian scripts in
// prose, but never belong in these codes, so CleanToken is not for free text.
func CleanToken(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// CheckPaymentText applies the text limits to a payment form: its reference,
// invoice number and remarks.
func CheckPaymentText(in PaymentInput) error {
	return checkLengths(
		lengthRule{"payment reference", in.ReferenceNo, MaxReferenceRunes},
		lengthRule{"invoice number", in.InvoiceNo, MaxInvoiceNoRunes},
		lengthRule{"remarks", in.Remarks, MaxReasonRunes},
	)
}
