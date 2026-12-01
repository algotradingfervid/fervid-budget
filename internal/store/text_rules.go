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
// spaces and joiners, the byte order mark, bidi marks), control characters
// (category Cc: NUL, the other C0 controls, DEL and the C1 controls) and
// filler characters (isFiller: the Hangul fillers, the Braille blank and
// similar) (R5-12), and folds every run of whitespace, NBSP, tabs and line
// breaks included, to one space with none at the ends (R2-9). References,
// emails and invoice numbers go through it before their blank and duplicate
// checks, so invisible characters never count as content.
// ZWJ and ZWNJ are Cf too and are stripped: they shape Indian scripts in
// prose, but never belong in these codes, so CleanToken is not for free text.
//
// InvoiceKey and NameKey are built from it and stored, so any change here
// needs a migration that back-fills invoice_key and vendors.name_key, as v49
// did.
func CleanToken(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && !unicode.IsSpace(r)) || isFiller(r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// CleanLine cleans a single-line free-text field (a title, a payee, a lock
// or void reason) for storing (R3-15): it drops control characters such as
// NUL and the invisible format characters CleanToken drops, bidi overrides
// included, and folds every whitespace run, line breaks and tabs too, to one
// space with none at the ends. Unlike CleanToken it keeps ZWNJ (U+200C) and
// ZWJ (U+200D), which spell words in Indian scripts, Urdu and emoji. Text
// with nothing visible cleans to "".
func CleanLine(s string) string {
	if IsBlank(s) {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r == '\u200c' || r == '\u200d' {
			return r
		}
		if unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && !unicode.IsSpace(r)) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// CleanMultiline cleans a multi-line free-text field (a comment) for
// storing: like CleanLine it drops control characters and the invisible
// format characters, bidi overrides included, and keeps ZWNJ (U+200C) and
// ZWJ (U+200D); unlike CleanLine it keeps line breaks and tabs as typed.
func CleanMultiline(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\u200c' || r == '\u200d' || r == '\n' || r == '\t':
			return r
		case r == '\r':
			return -1
		case unicode.Is(unicode.Cf, r) || unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// visibleText is s with whitespace folded and every control, format and
// filler character removed, joiners too: what a reader sees of it.
func visibleText(s string) string { return CleanToken(s) }

// isFiller reports whether r is a letter or symbol that draws nothing
// (R5-12): the Hangul fillers (U+115F, U+1160, U+3164, U+FFA0) and the other
// default-ignorable code points that are not format characters, such as the
// combining grapheme joiner and the variation selectors, and the Braille
// pattern blank (U+2800).
func isFiller(r rune) bool {
	return r == '\u2800' || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r)
}

// IsBlank reports whether s has no visible content: nothing is left once
// whitespace, control, format and filler characters, joiners included, are
// removed. Every "required" text check uses it, so a reason of zero-width
// spaces, joiners or Hangul fillers is refused like an empty one (R3-15,
// R5-12). Multi-line text keeps its characters; only the check ignores them.
func IsBlank(s string) bool { return visibleText(s) == "" }

// visibleRunes counts the characters of s that IsBlank would not ignore, with
// each whitespace run counted once, for the checks that need a minimum
// length.
func visibleRunes(s string) int { return utf8.RuneCountInString(visibleText(s)) }

// CheckPaymentText applies the text limits to a payment form: its reference,
// invoice number and remarks.
func CheckPaymentText(in PaymentInput) error {
	return checkLengths(
		lengthRule{"payment reference", in.ReferenceNo, MaxReferenceRunes},
		lengthRule{"invoice number", in.InvoiceNo, MaxInvoiceNoRunes},
		lengthRule{"remarks", in.Remarks, MaxReasonRunes},
	)
}

// checkVendorText applies the name and reason limits (R3-15) to the vendor
// master's free text: the address, notes and category list take a reason's
// 2,000 characters, every other field a name's 120.
func checkVendorText(in VendorInput) error {
	rules := []lengthRule{
		{"vendor name", in.Name, MaxNameLength},
		{"display name", in.DisplayName, MaxNameLength},
		{"categories", in.Categories, MaxReasonRunes},
		{"MSME Udyam number", in.MSMEUdyam, MaxNameLength},
		{"TDS section", in.TDSSection, MaxNameLength},
		{"contact person", in.ContactPerson, MaxNameLength},
		{"phone", in.Phone, MaxNameLength},
		{"address", in.Address, MaxReasonRunes},
		{"city", in.City, MaxNameLength},
		{"state", in.State, MaxNameLength},
		{"state code", in.StateCode, MaxNameLength},
		{"notes", in.Notes, MaxReasonRunes},
	}
	if b := in.Bank; b != nil {
		rules = append(rules,
			lengthRule{"account name", b.AccountName, MaxNameLength},
			lengthRule{"bank name", b.BankName, MaxNameLength},
			lengthRule{"branch", b.Branch, MaxNameLength},
			lengthRule{"UPI ID", b.UPIID, MaxNameLength},
		)
	}
	return checkLengths(rules...)
}
