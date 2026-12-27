package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// DefaultSessionLifetime is how long a session lasts without use, unless
// Options.SessionLifetime says otherwise.
const DefaultSessionLifetime = 4 * time.Hour

// MinSessionLifetime is the shortest lifetime New accepts.
const MinSessionLifetime = time.Minute

// renewWithin is how close to expiry a session must be before a request
// extends it to a full lifetime. Half the lifetime keeps renewals to at
// most one write per session per half-lifetime.
func (s *Service) renewWithin() time.Duration { return s.lifetime / 2 }

// tokenBytes is the size of a session token before hex encoding.
const tokenBytes = 32

// newToken returns a fresh random token, hex-encoded (64 characters).
func newToken() string {
	b := make([]byte, tokenBytes)
	rand.Read(b) // never fails; see crypto/rand
	return hex.EncodeToString(b)
}

// hashToken returns the hex SHA-256 of token, which is what the sessions
// table stores.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// validTokenFormat reports whether token looks like one newToken makes, so
// garbage never reaches the database.
func validTokenFormat(token string) bool {
	if len(token) != 2*tokenBytes {
		return false
	}
	for _, c := range []byte(token) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// CreateSession starts a session for userID and returns its token and
// expiry. The token is shown to the client once; only its hash is stored.
// It also deletes every expired session, which keeps the table bounded:
// sessions are only ever created here.
func (s *Service) CreateSession(ctx context.Context, userID int64) (token string, expires time.Time, err error) {
	now := s.now().UTC()
	token = newToken()
	expires = now.Add(s.lifetime)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: begin session: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, now); err != nil {
		return "", time.Time{}, fmt.Errorf("auth: delete expired sessions: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		hashToken(token), userID, now, expires); err != nil {
		return "", time.Time{}, fmt.Errorf("auth: insert session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", time.Time{}, fmt.Errorf("auth: commit session: %w", err)
	}
	return token, expires, nil
}

// errNoSession means the token matches no live session.
var errNoSession = errors.New("auth: no such session")

// session is a live session found by authenticate.
type session struct {
	tokenHash string
	expires   time.Time
	renewed   bool // expires was just extended
}

// authenticate returns the user and session for token. A session close
// to expiry is renewed. It returns errNoSession for an unknown, malformed
// or expired token.
func (s *Service) authenticate(ctx context.Context, token string) (User, session, error) {
	if !validTokenFormat(token) {
		return User{}, session{}, errNoSession
	}
	sess := session{tokenHash: hashToken(token)}
	u, err := scanUser(s.db.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.email, u.is_owner, u.created_at, s.expires_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1`, sess.tokenHash), &sess.expires)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, session{}, errNoSession
	}
	if err != nil {
		return User{}, session{}, fmt.Errorf("auth: look up session: %w", err)
	}
	now := s.now().UTC()
	if !now.Before(sess.expires) {
		return User{}, session{}, errNoSession
	}
	if sess.expires.Sub(now) < s.renewWithin() {
		expires := now.Add(s.lifetime)
		if _, err := s.db.ExecContext(ctx,
			`UPDATE sessions SET expires_at = $1 WHERE token_hash = $2`, expires, sess.tokenHash); err != nil {
			return User{}, session{}, fmt.Errorf("auth: renew session: %w", err)
		}
		sess.expires = expires
		sess.renewed = true
	}
	return u, sess, nil
}

// Logout ends the session the request on ctx was authenticated with. It
// does nothing if there is none.
func (s *Service) Logout(ctx context.Context) error {
	id, ok := identityFrom(ctx)
	if !ok {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = $1`, id.tokenHash); err != nil {
		return fmt.Errorf("auth: delete session: %w", err)
	}
	return nil
}
