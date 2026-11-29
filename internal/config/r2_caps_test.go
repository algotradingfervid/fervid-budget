package config

import "testing"

// R2-1: the request-creation throttle defaults to 30 per person per ten
// minutes; test suites raise it, and a bad value falls back to the default.
func TestR2CapsRequestLimitDefaultOverrideAndRejectInvalid(t *testing.T) {
	t.Setenv("FERVID_REQUEST_LIMIT_PER_USER", "")
	if got := Load().RequestCreateLimit; got != 30 {
		t.Fatalf("default request limit %d, want 30", got)
	}
	t.Setenv("FERVID_REQUEST_LIMIT_PER_USER", "100000")
	if got := Load().RequestCreateLimit; got != 100000 {
		t.Fatalf("request limit override %d, want 100000", got)
	}
	for _, bad := range []string{"0", "-1", "lots"} {
		t.Setenv("FERVID_REQUEST_LIMIT_PER_USER", bad)
		if got := Load().RequestCreateLimit; got != 30 {
			t.Fatalf("invalid value %q gave %d, want 30", bad, got)
		}
	}
}
