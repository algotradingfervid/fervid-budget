package store

import "testing"

// splitShares reads one payment's split rows as head id -> amount.
func splitShares(t *testing.T, s *Store, paymentID int64) map[int64]int64 {
	t.Helper()
	rows, err := s.DB().Query(`SELECT head_id,amount FROM payment_splits WHERE payment_id=?`, paymentID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var head, amount int64
		if err := rows.Scan(&head, &amount); err != nil {
			t.Fatal(err)
		}
		out[head] += amount
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// R6: the rounding remainder of a split payment goes to the largest line,
// the first of them on a tie, not to whichever line happens to be last.
func TestSplitRemainderGoesToLargestLine(t *testing.T) {
	cases := []struct {
		name         string
		lineA, lineB int64 // headA is the first line, headB the second
		pay          int64
		wantA, wantB int64
	}{
		// 1 × 200/300 and 1 × 100/300 both floor to 0; the paisa left over
		// belongs to the larger first line.
		{"largest line first", 200, 100, 1, 1, 0},
		{"tie goes to the first line", 100, 100, 1, 1, 0},
		// Positive control: an exact split leaves no remainder at all.
		{"exact split", 200, 100, 150, 100, 50},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTestStore(t)
			f := newSplitFixture(t, s)
			id := seedStatutoryRequest(t, s, f, i+1, "epf", c.lineA+c.lineB, f.line(t, s, f.headA, c.lineA), f.line(t, s, f.headB, c.lineB))
			payID, err := payStatutory(t, s, f, id, c.pay, "installment")
			if err != nil {
				t.Fatal(err)
			}
			got := splitShares(t, s, payID)
			if got[f.headA] != c.wantA || got[f.headB] != c.wantB {
				t.Fatalf("shares A %d / B %d, want %d / %d", got[f.headA], got[f.headB], c.wantA, c.wantB)
			}
		})
	}
}

// R6: whatever the installments, no share is negative, no line is charged
// more than its amount, each payment's shares sum to the payment, and a
// request paid in full charges each line exactly its amount.
func TestSplitSharesStayWithinTheirLines(t *testing.T) {
	cases := []struct {
		name  string
		lines []int64
		pays  []int64
	}{
		// Three one-paisa lines paid 2 then 1. Allocating by the cumulative
		// floor with the remainder on the last line charged the last line 2
		// on the first payment and -1 on the second.
		{"tiny lines", []int64{1, 1, 1}, []int64{2, 1}},
		{"a paisa at a time", []int64{1, 1, 1}, []int64{1, 1, 1}},
		{"uneven lines", []int64{7, 3, 5, 1}, []int64{3, 3, 3, 3, 4}},
		// Positive control: a realistic split in two installments.
		{"realistic", []int64{8200000, 13030000}, []int64{10000000, 11230000}},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTestStore(t)
			f := newSplitFixture(t, s)
			heads := []int64{f.headA, f.headB, seedHead(t, s, "Site C", "Wages"), seedHead(t, s, "Site D", "Wages")}
			var lines []Split
			var total int64
			for j, amount := range c.lines {
				lines = append(lines, f.line(t, s, heads[j], amount))
				total += amount
			}
			id := seedStatutoryRequest(t, s, f, i+1, "esi", total, lines...)
			charged := map[int64]int64{}
			for n, pay := range c.pays {
				settlement := "installment"
				if n == len(c.pays)-1 {
					settlement = "settled"
				}
				payID, err := payStatutory(t, s, f, id, pay, settlement)
				if err != nil {
					t.Fatalf("payment %d: %v", n+1, err)
				}
				var sum int64
				for head, share := range splitShares(t, s, payID) {
					if share < 0 {
						t.Fatalf("payment %d charged head %d a negative share %d", n+1, head, share)
					}
					charged[head] += share
					sum += share
				}
				if sum != pay {
					t.Fatalf("payment %d: shares sum to %d, want %d", n+1, sum, pay)
				}
				for j, amount := range c.lines {
					if charged[heads[j]] > amount {
						t.Fatalf("after payment %d line %d is charged %d, more than its %d", n+1, j+1, charged[heads[j]], amount)
					}
				}
			}
			for j, amount := range c.lines {
				if charged[heads[j]] != amount {
					t.Fatalf("paid in full, line %d is charged %d, want exactly %d", j+1, charged[heads[j]], amount)
				}
			}
		})
	}
}
