package store

import "context"

// HoldLifters are the people who may lift r's hold: holders of payment:hold
// for whom MayUnhold is true, the same test as the "Release hold" button and
// UnholdRequest. The requester's answer to a hold (request_hold_answered) is
// told to them alone, never to colleagues who could not act on it (r2b-L03).
func (s *Store) HoldLifters(ctx context.Context, r Request) ([]User, error) {
	users, err := s.UsersWithPermission(ctx, "payment", "hold")
	if err != nil {
		return nil, err
	}
	var out []User
	for _, u := range users {
		ps, err := s.EffectivePermissions(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		if MayUnhold(ps, u.ID, r) {
			out = append(out, u)
		}
	}
	return out, nil
}
