package password

import (
	"strings"
	"testing"
)

// R3-15 (INP-04): the length is counted in characters, not bytes, and a
// letter in any script counts as a letter.
func TestR3TextBValidateCountsCharacters(t *testing.T) {
	for _, short := range []string{
		"कखगघa1",     // 6 characters, 14 bytes
		"😀😀😀a1",      // 5 characters, 14 bytes
		"ab1ab1ab1a", // 10 characters
		"कखगघङचछजझ1", // 10 characters, 28 bytes
	} {
		if err := Validate(short); err == nil {
			t.Errorf("Validate(%q) accepted a password under 12 characters", short)
		}
	}
	for _, missing := range []string{"कखगघङचछजझञटठ", "123456789012", "!!!!!!!!!!!1"} {
		if err := Validate(missing); err == nil {
			t.Errorf("Validate(%q) accepted a password without a letter and a digit", missing)
		}
	}
	// Positive controls: 12 characters with a letter in any script and a digit.
	for _, ok := range []string{"कखगघङचछजझञ12345", "abcdefghijk1", "Ärztekammer1", "தமிழ்கடவுச்சொல்1"} {
		if err := Validate(ok); err != nil {
			t.Errorf("Validate(%q) = %v, want accepted", ok, err)
		}
	}
}

// R3 review: each refusal is a sentence: a capital first letter and a full
// stop, so the forms can show it as it is.
func TestR3TextBRefusalsAreSentences(t *testing.T) {
	for password, want := range map[string]string{
		"short1":                      "Password must be at least 12 characters.",
		"abcdefghijkl":                "Password must include a letter and a number.",
		strings.Repeat("a", 72) + "1": "Password must be at most 72 bytes; use fewer characters if it contains symbols or non-English letters.",
	} {
		if err := Validate(password); err == nil || err.Error() != want {
			t.Errorf("Validate(%.20q) = %v, want %q", password, err, want)
		}
	}
}
