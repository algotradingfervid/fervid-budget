package money

import "testing"

// QUA-12: an amount that rounds up to 100 lakh is shown as a crore, never as
// "₹100.00 L".
func TestR2ListsFormatShortRoundsIntoTheNextUnit(t *testing.T) {
	for _, tc := range []struct {
		paise int64
		want  string
	}{
		{999999999, "₹1.00 Cr"}, // ₹99,99,999.99
		{-999999999, "-₹1.00 Cr"},
		{999950000, "₹1.00 Cr"}, // ₹99,99,500.00 is 99.995 L
		{999940000, "₹99.99 L"}, // positive control: still lakhs
		{999000000, "₹99.90 L"},
		{1000000000, "₹1.00 Cr"}, // exactly a crore
	} {
		if got := FormatShort(tc.paise); got != tc.want {
			t.Errorf("FormatShort(%d) = %q, want %q", tc.paise, got, tc.want)
		}
	}
}
