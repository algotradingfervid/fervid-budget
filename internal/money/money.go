// Package money parses and formats rupee amounts. Every amount in the
// application is held as a whole number of paise (1 rupee = 100 paise) in an
// int64, so sums are exact; this package converts between that and the text
// people type and read (Indian digit grouping, lakh and crore).
package money

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// MaxAmount bounds an individual financial entry to 100 crore rupees.
const MaxAmount int64 = 100_000_000_000

// ParsePaise's refusals. Their texts are what a form shows after its own
// question ("Enter the amount you are requesting: invalid amount"); a screen
// that words them differently (the Budgets box) tells them apart with
// errors.Is.
var (
	ErrAmountRequired  = errors.New("amount is required")
	ErrAmountNegative  = errors.New("amount must be positive")
	ErrAmountZero      = errors.New("amount must be positive")
	ErrAmountGrouping  = errors.New("invalid digit grouping")
	ErrAmountInvalid   = errors.New("invalid amount")
	ErrAmountPrecision = errors.New("amount must have at most two decimal places")
	ErrAmountTooLarge  = errors.New("amount is too large (maximum 100 crore rupees)")
)

// groupedWhole matches the rupees of an amount written with digit-group
// commas, in either the Indian style (12,34,567) or the international one
// (1,234,567). The paise after the decimal point are checked separately, so
// "25,00,000.555" is refused for its three decimals, not for its grouping.
var groupedWhole = regexp.MustCompile(`^(?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]{1,2}(?:,[0-9]{2})*,[0-9]{3})$`)

// ParsePaise converts a user-supplied rupee amount into exact integer paise.
// It is the one reading of a typed amount: every money field (requests,
// approvals, payments, deductions, the Budgets box) uses it, and
// fervid-app.js and budget-planner.js follow the same rule. Plain digits with
// up to two decimal places are accepted, with optional digit-group commas in
// the Indian or international style, a leading rupee symbol and surrounding
// whitespace. Scientific notation ("2e5") and a leading "+" are refused: "2e5"
// is one slip from "205" (V-req-06). Invalid precision is rejected, never
// rounded or truncated.
func ParsePaise(input string) (int64, error) {
	s := strings.TrimSpace(input)
	s = strings.TrimSpace(strings.TrimPrefix(s, "₹"))
	if s == "" {
		return 0, ErrAmountRequired
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "−") {
		return 0, ErrAmountNegative
	}
	whole, fraction, _ := strings.Cut(s, ".")
	if strings.Contains(whole, ",") {
		if !groupedWhole.MatchString(whole) {
			return 0, ErrAmountGrouping
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	digits := whole + fraction
	if digits == "" {
		return 0, ErrAmountInvalid
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return 0, ErrAmountInvalid
		}
	}
	if len(fraction) > 2 {
		return 0, ErrAmountPrecision
	}
	digits = strings.TrimLeft(whole+fraction+strings.Repeat("0", 2-len(fraction)), "0")
	if digits == "" {
		return 0, ErrAmountZero
	}
	// At most nineteen digits fit in positive int64 paise.
	if len(digits) > 19 {
		return 0, ErrAmountTooLarge
	}
	paise, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || paise > MaxAmount {
		return 0, ErrAmountTooLarge
	}
	return paise, nil
}

// FormatPaise formats paise as rupees with Indian digit grouping and two
// decimal places: 123456789 becomes "₹12,34,567.89" and -5000 becomes
// "-₹50.00".
func FormatPaise(paise int64) string {
	sign := ""
	if paise < 0 {
		sign = "-"
		paise = -paise
	}
	rupees := paise / 100
	cents := paise % 100
	return fmt.Sprintf("%s₹%s.%02d", sign, indianGroup(rupees), cents)
}

// FormatShort abbreviates large amounts for tiles and charts: one crore
// rupees or more as "₹1.25 Cr", one lakh or more as "₹3.40 L" (two decimal
// places, rounded), and anything smaller exactly as FormatPaise does. The
// unit is picked after rounding, so ₹99,99,999.99 is "₹1.00 Cr", not
// "₹100.00 L".
func FormatShort(paise int64) string {
	abs := math.Abs(float64(paise) / 100)
	sign := ""
	if paise < 0 {
		sign = "-"
	}
	lakhs := math.Round(abs/1000) / 100 // as shown: two decimal places
	switch {
	case abs >= 10000000 || lakhs >= 100:
		return fmt.Sprintf("%s₹%.2f Cr", sign, abs/10000000)
	case abs >= 100000:
		return fmt.Sprintf("%s₹%.2f L", sign, lakhs)
	default:
		return FormatPaise(paise)
	}
}

// indianGroup writes a non-negative whole number with Indian digit grouping:
// the last three digits, then groups of two (1234567 becomes "12,34,567").
func indianGroup(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	last := s[len(s)-3:]
	prefix := s[:len(s)-3]
	var parts []string
	for len(prefix) > 2 {
		parts = append([]string{prefix[len(prefix)-2:]}, parts...)
		prefix = prefix[:len(prefix)-2]
	}
	if prefix != "" {
		parts = append([]string{prefix}, parts...)
	}
	return strings.Join(append(parts, last), ",")
}

var onesWords = [...]string{
	"", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
	"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen",
}

var tensWords = [...]string{
	"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety",
}

// InWords renders an amount as Indian English words using the lakh/crore
// system, the same words as amountInWords in fervid-app.js, so a page reads
// the same before and after the script runs: "Two thousand one hundred
// rupees and twenty five paise only", "One rupee only", "Zero rupees and
// fifty paise only".
//
// Negative amounts are prefixed with "Minus". Only the first letter is
// capitalised.
func InWords(paise int64) string {
	rupees, rest := paise/100, paise%100
	var words []string
	if paise < 0 {
		rupees, rest = -rupees, -rest
		words = append(words, "minus")
	}
	words = append(words, countWords(rupees)...)
	if rupees == 1 {
		words = append(words, "rupee")
	} else {
		words = append(words, "rupees")
	}
	if rest > 0 {
		words = append(append(words, "and"), countWords(rest)...)
		if rest == 1 {
			words = append(words, "paisa")
		} else {
			words = append(words, "paise")
		}
	}
	s := strings.Join(append(words, "only"), " ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// countWords spells n (never negative), "zero" for 0.
func countWords(n int64) []string {
	if n == 0 {
		return []string{"zero"}
	}
	return groupWords(n)
}

// groupWords splits n (always positive) into crore / lakh / thousand / unit
// groups. Counts of a crore or more recurse, which yields the Indian
// "lakh crore" idiom instead of overflowing the word tables.
func groupWords(n int64) []string {
	crore := n / 10000000
	n %= 10000000
	lakh := n / 100000
	n %= 100000
	thousand := n / 1000
	n %= 1000

	var out []string
	if crore > 0 {
		out = append(out, groupWords(crore)...)
		out = append(out, "crore")
	}
	if lakh > 0 {
		out = append(out, threeWords(lakh), "lakh")
	}
	if thousand > 0 {
		out = append(out, threeWords(thousand), "thousand")
	}
	if n > 0 {
		out = append(out, threeWords(n))
	}
	return out
}

// threeWords spells a group of 1-999.
func threeWords(n int64) string {
	if n >= 100 {
		s := onesWords[n/100] + " hundred"
		if n%100 != 0 {
			s += " " + twoWords(n%100)
		}
		return s
	}
	return twoWords(n)
}

// twoWords spells a group of 1-99.
func twoWords(n int64) string {
	if n < 20 {
		return onesWords[n]
	}
	s := tensWords[n/10]
	if n%10 != 0 {
		s += " " + onesWords[n%10]
	}
	return s
}

// Percent returns variance as a percentage of budget with one decimal place
// ("12.5%"), or "N/A" when the budget is zero.
func Percent(variance, budget int64) string {
	if budget == 0 {
		return "N/A"
	}
	return fmt.Sprintf("%.1f%%", (float64(variance)/float64(budget))*100)
}
