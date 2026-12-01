package money

import (
	"math"
	"testing"
)

func TestParsePaise(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    int64
		wantErr bool
	}{
		{name: "plain rupees", input: "1234.56", want: 123456},
		{name: "rupee symbol and commas", input: " ₹12,34,567.89 ", want: 123456789},
		{name: "rejects excess precision instead of rounding", input: "10.235", wantErr: true},
		{name: "indian grouped digits from the browser", input: "1,00,000", want: 10000000},
		{name: "rupee symbol grouping and paise", input: "₹1,00,000.50", want: 10000050},
		{name: "surrounding whitespace", input: " 1,00,000 ", want: 10000000},
		{name: "space after rupee symbol", input: "₹ 1,00,000", want: 10000000},
		{name: "empty", input: "  ", wantErr: true},
		{name: "non numeric", input: "not-money", wantErr: true},
		{name: "letters", input: "abc", wantErr: true},
		{name: "zero", input: "0", wantErr: true},
		{name: "negative", input: "-1", wantErr: true},
		{name: "infinity", input: "Inf", wantErr: true},
		{name: "not a number", input: "NaN", wantErr: true},
		// An amount whose paise overflow int64 is refused, never silently
		// saturated to MaxInt64 (₹92,23,37,20,36,85,47,758.07).
		{name: "overflow scientific 1e300", input: "1e300", wantErr: true},
		{name: "overflow 9e18 rupees", input: "9e18", wantErr: true},
		{name: "overflow 1e19 rupees", input: "1e19", wantErr: true},
		{name: "overflow plain digits", input: "100000000000000000", wantErr: true},
		{name: "refuses the exact int64 paise boundary", input: "92233720368547758.07", wantErr: true},
		{name: "refuses one paisa above the int64 boundary", input: "92233720368547758.08", wantErr: true},
		{name: "refuses amount above the maximum (float-unsafe)", input: "90071992547409.91", wantErr: true},
		{name: "refuses amount above the maximum (next paisa, float-unsafe)", input: "90071992547409.93", wantErr: true},
		{name: "leading decimal point", input: ".5", want: 50},
		{name: "trailing decimal point", input: "1.", want: 100},
		// V-req-06: scientific notation and a leading "+" are refused; "2e5"
		// is one slip from "205".
		{name: "reject scientific notation 2e5", input: "2e5", wantErr: true},
		{name: "reject exponent 1e1", input: "1e1", wantErr: true},
		{name: "reject exponent one paisa", input: "1e-2", wantErr: true},
		{name: "reject exponent decimal shift", input: "1.001e3", wantErr: true},
		{name: "reject capital exponent", input: "1E6", wantErr: true},
		{name: "reject subpaise exponent", input: "1e-3", wantErr: true},
		{name: "reject leading plus", input: "+500", wantErr: true},
		{name: "reject plus with grouping", input: "+25,00,000", wantErr: true},
		{name: "international grouping", input: "2,500,000", want: 250000000},
		{name: "indian grouping with paise", input: "25,00,000.5", want: 250000050},
		{name: "bad grouping", input: "2,0,0,0", wantErr: true},
		{name: "grouped amount with three decimals", input: "25,00,000.555", wantErr: true},
		{name: "reject three decimal places (1.001)", input: "1.001", wantErr: true},
		{name: "reject three decimal places (2.999)", input: "2.999", wantErr: true},
		{name: "reject unicode minus", input: "−88.90", wantErr: true},
		{name: "reject multiple dots", input: "1.2.3", wantErr: true},
		{name: "reject stripped letters", input: "1abc2", wantErr: true},
		{name: "reject hex float", input: "0x1p2", wantErr: true},
		{name: "reject huge negative exponent", input: "1e-9223372036854775808", wantErr: true},
		{name: "reject huge positive exponent", input: "1e9223372036854775807", wantErr: true},
		{name: "refuses amount above the maximum (fits int64)", input: "10000000000000000", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePaise(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParsePaise(%q) error = nil, want error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParsePaise(%q) error = %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("ParsePaise(%q) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatPaise(t *testing.T) {
	tests := []struct {
		name  string
		input int64
		want  string
	}{
		{name: "zero", input: 0, want: "₹0.00"},
		{name: "paise padded", input: 105, want: "₹1.05"},
		{name: "indian grouping", input: 123456789, want: "₹12,34,567.89"},
		{name: "negative", input: -123456, want: "-₹1,234.56"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatPaise(tt.input); got != tt.want {
				t.Fatalf("FormatPaise(%d) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatShort(t *testing.T) {
	tests := []struct {
		name  string
		input int64
		want  string
	}{
		{name: "below lakh uses full format", input: 9999999, want: "₹99,999.99"},
		{name: "lakh", input: 12500000, want: "₹1.25 L"},
		{name: "crore", input: 25000000000, want: "₹25.00 Cr"},
		{name: "negative lakh", input: -12500000, want: "-₹1.25 L"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatShort(tt.input); got != tt.want {
				t.Fatalf("FormatShort(%d) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestInWords(t *testing.T) {
	tests := []struct {
		name  string
		paise int64
		want  string
	}{
		// USR-07: the words amountInWords in fervid-app.js writes, paise and
		// "only" included.
		{name: "zero", paise: 0, want: "Zero rupees only"},
		{name: "one rupee", paise: 100, want: "One rupee only"},
		{name: "paise are kept", paise: 199, want: "One rupee and ninety nine paise only"},
		{name: "less than a rupee", paise: 99, want: "Zero rupees and ninety nine paise only"},
		{name: "one paisa", paise: 1, want: "Zero rupees and one paisa only"},
		{name: "browser example", paise: 210025, want: "Two thousand one hundred rupees and twenty five paise only"},
		{name: "teens", paise: 1500, want: "Fifteen rupees only"},
		{name: "tens", paise: 9000, want: "Ninety rupees only"},
		{name: "tens with unit", paise: 4200, want: "Forty two rupees only"},
		{name: "hundreds", paise: 11500, want: "One hundred fifteen rupees only"},
		{name: "round hundred", paise: 30000, want: "Three hundred rupees only"},
		{name: "thousand", paise: 100000, want: "One thousand rupees only"},
		{name: "lakh", paise: 10000000, want: "One lakh rupees only"},
		{name: "crore", paise: 1234567800, want: "One crore twenty three lakh forty five thousand six hundred seventy eight rupees only"},
		{name: "hundred crore", paise: 100000000000, want: "One hundred crore rupees only"},
		{name: "skips empty groups", paise: 1000000100, want: "One crore one rupees only"},
		{name: "negative", paise: -100, want: "Minus one rupee only"},
		{name: "negative with paise", paise: -150, want: "Minus one rupee and fifty paise only"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := InWords(tt.paise); got != tt.want {
				t.Fatalf("InWords(%d) = %q, want %q", tt.paise, got, tt.want)
			}
		})
	}
}

func FuzzInWordsNeverPanics(f *testing.F) {
	for _, seed := range []int64{0, 100, 199, -100, 10000000, 1234567800, 100000000000} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, paise int64) {
		if got := InWords(paise); got == "" {
			t.Fatalf("InWords(%d) = empty string", paise)
		}
	})
}

func TestPercentZeroBudget(t *testing.T) {
	if got := Percent(5000, 0); got != "N/A" {
		t.Fatalf("Percent with zero budget = %q, want N/A", got)
	}
	if got := Percent(2500, 10000); got != "25.0%" {
		t.Fatalf("Percent = %q, want 25.0%%", got)
	}
}

func FuzzParsePaiseNeverPanics(f *testing.F) {
	for _, seed := range []string{"1", "₹12,34,567.89", "0", "-1", "NaN", "1e309", "%_"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		_, _ = ParsePaise(input)
	})
}

func FuzzFormatParsePositiveRoundTrip(f *testing.F) {
	for _, seed := range []int64{1, 105, 9999999, 123456789, 9007199254740993, math.MaxInt64} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, paise int64) {
		if paise <= 0 || paise > MaxAmount {
			t.Skip()
		}
		got, err := ParsePaise(FormatPaise(paise))
		if err != nil {
			t.Fatalf("round-trip parse failed: %v", err)
		}
		if got != paise {
			t.Fatalf("round trip = %d, want %d", got, paise)
		}
	})
}

// V-bud-16: a grouped amount with too many decimals is refused for its
// decimals, the real problem, not for its grouping.
func TestParsePaiseNamesTheRealProblem(t *testing.T) {
	for input, want := range map[string]string{
		"25,00,000.555": "amount must have at most two decimal places",
		"2,0,0,0":       "invalid digit grouping",
		"2e5":           "invalid amount",
		"+500":          "invalid amount",
	} {
		if _, err := ParsePaise(input); err == nil || err.Error() != want {
			t.Errorf("ParsePaise(%q) error = %v, want %q", input, err, want)
		}
	}
}
