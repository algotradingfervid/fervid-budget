package password

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

// Validate reports why a new password is not acceptable, or nil when it is:
// it must be 12 characters to 72 bytes long and contain a letter and a digit.
// Characters are counted, not bytes, and a letter or digit of any script
// counts (R3-15), so a password in an Indian script is judged like one in
// English.
func Validate(password string) error {
	if len(password) > 72 {
		return errors.New("Password must be at most 72 bytes; use fewer characters if it contains symbols or non-English letters.")
	}
	if utf8.RuneCountInString(password) < 12 {
		return errors.New("Password must be at least 12 characters.")
	}
	var hasLetter, hasDigit bool
	for _, r := range password {
		hasLetter = hasLetter || unicode.IsLetter(r)
		hasDigit = hasDigit || unicode.IsDigit(r)
	}
	if !hasLetter || !hasDigit {
		return errors.New("Password must include a letter and a number.")
	}
	return nil
}
