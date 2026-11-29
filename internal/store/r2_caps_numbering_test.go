package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// R2-6 (ADM-01): request numbers never clash.

// r2CapsRaise raises one valid request and returns its number.
func r2CapsRaise(t *testing.T, w routingWorld) (string, error) {
	t.Helper()
	id, err := w.s.CreateRequest(t.Context(), w.requester, w.reimbursement(w.def.ID))
	if err != nil {
		return "", err
	}
	r, err := w.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r.Number, nil
}

// The hunter's repro (adm01_numbering.py): requests issued as PR-<year>-NNNNNN,
// then the format changed to prefix "PR-<year>" with no year segment, which
// makes the same numbers again. Creating must skip the taken numbers instead
// of failing on every submit.
func TestR2CapsNumberingSkipsNumbersAlreadyTaken(t *testing.T) {
	w := newRoutingWorld(t)
	year := time.Now().Format("2006")
	var issued []string
	for range 3 {
		n, err := r2CapsRaise(t, w)
		if err != nil {
			t.Fatal(err)
		}
		issued = append(issued, n)
	}
	if issued[0] != "PR-"+year+"-000001" {
		t.Fatalf("first number %q", issued[0])
	}
	setSetting(t, w.s, "number_prefix", "PR-"+year)
	setSetting(t, w.s, "number_year_mode", "none")
	for i, want := range []string{"PR-" + year + "-000004", "PR-" + year + "-000005"} {
		n, err := r2CapsRaise(t, w)
		if err != nil {
			t.Fatalf("create %d under a repeating format: %v", i+1, err)
		}
		if n != want {
			t.Fatalf("create %d got %q, want %q", i+1, n, want)
		}
	}
}

// A number clash that still reaches the UNIQUE index is reported as a
// request-number clash, not as "a record with this name already exists".
func TestR2CapsNumberClashIsNamed(t *testing.T) {
	w := newRoutingWorld(t)
	if _, err := r2CapsRaise(t, w); err != nil {
		t.Fatal(err)
	}
	_, err := w.s.DB().Exec(`INSERT INTO payment_requests(number,status,treatment,type,short_title,amount,purpose,requester_id,manager_id)
		SELECT number,status,treatment,type,short_title,amount,purpose,requester_id,manager_id FROM payment_requests LIMIT 1`)
	err = classify(err)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "request-number clash") {
		t.Fatalf("clash reported as %v", err)
	}
}

// RequestNumberClash names an issued number that a proposed format would make
// again, and finds none for a format whose numbers are all new.
func TestR2CapsRequestNumberClash(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	year := time.Now().Format("2006")
	for range 3 {
		if _, err := r2CapsRaise(t, w); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, prefix, mode, width, want string
	}{
		{"current format", "PR", "calendar", "6", ""},
		{"prefix holds the year, no year segment", "PR-" + year, "none", "6", "PR-" + year + "-000001"},
		{"same, wider number", "PR-" + year, "none", "7", ""},
		{"new prefix", "INV", "calendar", "6", ""},
		{"narrower number, same stem", "PR", "calendar", "3", ""},
		{"blank prefix means PR", "", "calendar", "6", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := w.s.RequestNumberClash(ctx, tc.prefix, tc.mode, tc.width)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("RequestNumberClash(%q,%q,%q) = %q, want %q", tc.prefix, tc.mode, tc.width, got, tc.want)
			}
		})
	}
	// Numbers above the sequence's last one would be repeated later, so a
	// number planted ahead of the sequence is a clash for the current format.
	execSQL(t, w.s, `UPDATE payment_requests SET number=? WHERE number=?`, "PR-"+year+"-000050", "PR-"+year+"-000003")
	execSQL(t, w.s, `UPDATE request_number_seq SET last=2 WHERE year=?`, year)
	got, err := w.s.RequestNumberClash(ctx, "PR", "calendar", "6")
	if err != nil || got != "PR-"+year+"-000050" {
		t.Fatalf("number ahead of the sequence: %q %v", got, err)
	}
}
