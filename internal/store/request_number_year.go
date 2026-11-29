package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"unicode/utf8"
)

// localRequestNumberYear is the year segment for a request number reserved at
// now, read on the app's local clock (time.Local), the zone approval and
// payment dates already use. A request raised at 00:30 IST on 1 January is a
// new year's request even though it is still 31 December in UTC; the same
// holds for 1 April under the financial-year mode.
func localRequestNumberYear(tx *sql.Tx, now time.Time) (string, error) {
	return requestNumberYear(tx, now.In(time.Local))
}

// numberClashSQL finds an issued request number that a format would make
// again: one that starts with the format's stem (a range on the number index),
// whose rest is a running number the format would print (exactly width digits,
// or more digits with no leading zero) and that is above the sequence's last
// number for that year segment. Positions and lengths count characters, as
// SQLite's substr and length do. Parameters: stem, the end of stem's range,
// the running number's first position (four times), the full length at width
// (twice), and the sequence's last number.
const numberClashSQL = `SELECT number FROM payment_requests
 WHERE number >= ? AND number < ?
   AND substr(number, ?) <> '' AND substr(number, ?) NOT GLOB '*[^0-9]*'
   AND (length(number) = ? OR (length(number) > ? AND substr(number, ?, 1) <> '0'))
   AND CAST(substr(number, ?) AS INTEGER) > ?
 ORDER BY number LIMIT 1`

// RequestNumberClash returns an issued request number that the numbering
// format given by prefix, yearMode and widthText (as the settings hold them)
// would make again in the current year segment, or "" when every number it
// will make is new. Configuration refuses such a format (R2-6).
//
// Only the current year segment is checked. A format can still meet issued
// numbers in a later one: for example prefix "PR-2027" with no year segment
// makes the numbers that "PR" with calendar years makes in 2027, and those
// are not issued yet when the format is saved. NextRequestNumber's skip loop
// covers that case: it never hands out a taken number, so a clash is never
// written.
func (s *Store) RequestNumberClash(ctx context.Context, prefix, yearMode, widthText string) (string, error) {
	f := numberFormat(prefix, widthText)
	year := yearSegment(yearMode, time.Now().In(time.Local))
	var last int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT last FROM request_number_seq WHERE year=?),0)`, year).Scan(&last); err != nil {
		return "", err
	}
	stem := f.stem(year)
	// The stem ends in "-", and "." is the next byte, so [stem, upper) is
	// every number that starts with the stem.
	upper := stem[:len(stem)-1] + "."
	from := utf8.RuneCountInString(stem) + 1
	full := utf8.RuneCountInString(stem) + f.width
	var number string
	err := s.db.QueryRowContext(ctx, numberClashSQL, stem, upper, from, from, full, full, from, from, last).Scan(&number)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return number, err
}
