package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// V-req-05: the server warns at start-up when the local zone is not India
// Standard Time, and recognises Asia/Kolkata (from the built-in zone
// database) as it.
func TestTZWarnsWhenLocalZoneIsNotIST(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 25, 0, 0, time.UTC)
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		loc  *time.Location
		want bool
	}{
		{"Asia/Kolkata", kolkata, true},
		{"fixed +05:30", time.FixedZone("IST", istOffset), true},
		{"UTC", time.UTC, false},
		{"London (summer time)", mustZone(t, "Europe/London"), false},
	} {
		if got := isIndiaTime(now, tc.loc); got != tc.want {
			t.Errorf("isIndiaTime(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
	for _, tc := range []struct {
		loc  *time.Location
		warn bool
	}{{time.UTC, true}, {kolkata, false}} {
		time.Local = tc.loc
		var out bytes.Buffer
		warnTimeZone(slog.New(slog.NewTextHandler(&out, nil)), time.Now())
		if got := strings.Contains(out.String(), "level=WARN") && strings.Contains(out.String(), "TZ=Asia/Kolkata"); got != tc.warn {
			t.Errorf("zone %s: warning logged = %v, want %v (%s)", tc.loc, got, tc.warn, out.String())
		}
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}
