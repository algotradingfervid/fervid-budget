package store

import (
	"database/sql"
	"time"
)

// localRequestNumberYear is the year segment for a request number reserved at
// now, read on the app's local clock (time.Local), the zone approval and
// payment dates already use. A request raised at 00:30 IST on 1 January is a
// new year's request even though it is still 31 December in UTC; the same
// holds for 1 April under the financial-year mode.
func localRequestNumberYear(tx *sql.Tx, now time.Time) (string, error) {
	return requestNumberYear(tx, now.In(time.Local))
}
