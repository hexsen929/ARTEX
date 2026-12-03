package db

import (
	"context"
	"errors"
)

// RetireLegacyReverseSessions is startup ledger hygiene for installations that
// cannot restore a reverse-session driver. It does not start a listener, probe
// an endpoint, delete history, decrypt secrets or create a resource grant.
func (s *SessionStore) RetireLegacyReverseSessions(ctx context.Context) (int64, error) {
	if s == nil || s.d == nil {
		return 0, errors.New("session ledger is unavailable")
	}
	result, err := s.d.ExecContext(ctx, `UPDATE sessions SET status=$1 WHERE kind='reverse' AND status=$2`, SessionDead, SessionAlive)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
