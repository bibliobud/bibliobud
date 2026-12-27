// Package auth holds local accounts, password hashing, sessions and the
// middleware that identifies the user making a request.
//
// The rules are in "Auth" in docs/design.md. In short: usernames and
// optional emails are unique ignoring case, passwords are bcrypt-hashed,
// and a session is a random 32-byte token of which only the SHA-256 is
// stored. The browser carries it in a cookie and API clients send it as a
// bearer token; one middleware accepts either.
package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Signup modes, as set by BIBLIOBUD_SIGNUP.
const (
	SignupOpen   = "open"
	SignupClosed = "closed"
)

// DefaultBcryptCost is the bcrypt cost for new password hashes: about a
// quarter of a second on a modest server.
const DefaultBcryptCost = 12

// Options configures a Service.
type Options struct {
	// Signup is SignupOpen or SignupClosed. The first account can always
	// sign up.
	Signup string
	// BcryptCost is the cost for new hashes. Zero means DefaultBcryptCost.
	// Tests use bcrypt.MinCost to stay fast.
	BcryptCost int
	// SessionLifetime is how long a session lasts without use; each use
	// in its second half extends it to a full lifetime again. Zero means
	// DefaultSessionLifetime; it must be at least MinSessionLifetime.
	SessionLifetime time.Duration
}

// Service implements accounts and sessions on top of the database.
type Service struct {
	db         *sql.DB
	signupOpen bool
	cost       int
	lifetime   time.Duration
	// dummyHash is compared against when a login names no user, so an
	// unknown login takes as long as a wrong password.
	dummyHash []byte
	now       func() time.Time
	// throttle limits password guessing in Login and ChangePassword.
	throttle *throttle
}

// New returns a Service storing data in db, which must already be
// migrated.
func New(db *sql.DB, opts Options) (*Service, error) {
	switch opts.Signup {
	case SignupOpen, SignupClosed:
	default:
		return nil, fmt.Errorf("auth: signup mode must be %q or %q, got %q", SignupOpen, SignupClosed, opts.Signup)
	}
	cost := opts.BcryptCost
	if cost == 0 {
		cost = DefaultBcryptCost
	}
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		return nil, fmt.Errorf("auth: bcrypt cost %d out of range", cost)
	}
	lifetime := opts.SessionLifetime
	if lifetime == 0 {
		lifetime = DefaultSessionLifetime
	}
	if lifetime < MinSessionLifetime {
		return nil, fmt.Errorf("auth: session lifetime %v is shorter than %v", lifetime, MinSessionLifetime)
	}
	dummy, err := bcrypt.GenerateFromPassword([]byte("not a real password"), cost)
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	return &Service{
		db:         db,
		signupOpen: opts.Signup == SignupOpen,
		cost:       cost,
		lifetime:   lifetime,
		dummyHash:  dummy,
		now:        time.Now,
		throttle:   newThrottle(),
	}, nil
}

// User is an account. Email is "" when the user has none.
type User struct {
	ID       int64
	Username string
	Email    string
	// IsOwner marks the server's one owner, who may do things ordinary
	// users can't, such as adding users. It is read from the database on
	// every request, so it is never out of date in a session.
	IsOwner   bool
	CreatedAt time.Time
}

var (
	// ErrSignupClosed means signups are closed and an account exists.
	ErrSignupClosed = errors.New("signups are closed")
	// ErrInvalidCredentials means the login or the password is wrong. The
	// two cases are deliberately not told apart.
	ErrInvalidCredentials = errors.New("wrong username, email or password")
)

// ValidationError reports a bad value for one input field. Its message is
// written for the person who typed the value.
type ValidationError struct {
	Field   string // "username", "email", "password", "current_password" or "new_password"
	Message string
	Taken   bool // the value is valid, but another account has it
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }
