package store

import (
	"testing"
	"time"
)

// QUA-04 (R1-6): the request-number year follows the app's local clock. Just
// after midnight IST on 1 January (and 1 April for the financial year) it is
// still the previous day in UTC.
func TestR1ListRequestNumberYearUsesLocalTime(t *testing.T) {
	saved := time.Local
	time.Local = time.FixedZone("IST", 5*60*60+30*60)
	t.Cleanup(func() { time.Local = saved })

	s := newTestStore(t)
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	cases := []struct {
		mode string
		utc  time.Time
		want string
	}{
		// 00:30 IST on 1 January 2026.
		{"calendar", time.Date(2025, 12, 31, 19, 0, 0, 0, time.UTC), "2026"},
		// Positive control: 23:59 IST on 31 December stays in 2025.
		{"calendar", time.Date(2025, 12, 31, 18, 29, 0, 0, time.UTC), "2025"},
		// 00:30 IST on 1 April 2026 opens financial year 2026-27.
		{"financial", time.Date(2026, 3, 31, 19, 0, 0, 0, time.UTC), "2026-27"},
		// Positive control: midday on 31 March is still 2025-26.
		{"financial", time.Date(2026, 3, 31, 6, 30, 0, 0, time.UTC), "2025-26"},
	}
	for _, c := range cases {
		if _, err := tx.Exec(`UPDATE app_settings SET value=? WHERE key='number_year_mode'`, c.mode); err != nil {
			t.Fatal(err)
		}
		got, err := localRequestNumberYear(tx, c.utc)
		if err != nil || got != c.want {
			t.Errorf("%s year at %s = %q, %v; want %q", c.mode, c.utc.Format(time.RFC3339), got, err, c.want)
		}
	}
}
