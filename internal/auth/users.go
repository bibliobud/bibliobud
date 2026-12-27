package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// Account rules. See "Auth" in docs/design.md.
const (
	MinUsernameLen = 3
	MaxUsernameLen = 32
	MaxEmailLen    = 254
	// MinPasswordLen counts characters; MaxPasswordBytes is bcrypt's limit.
	MinPasswordLen   = 8
	MaxPasswordBytes = 72
)

// validateUsername checks the username rules: 3 to 32 ASCII letters,
// digits, '_', '-' or '.'. ASCII only, because SQLite's lower() folds only
// ASCII; no '@', so a login string is a username or an email, never both.
func validateUsername(username string) error {
	if len(username) < MinUsernameLen || len(username) > MaxUsernameLen {
		return &ValidationError{Field: "username", Message: fmt.Sprintf("must be %d to %d characters", MinUsernameLen, MaxUsernameLen)}
	}
	for _, c := range []byte(username) {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '_' || c == '-' || c == '.'
		if !ok {
			return &ValidationError{Field: "username", Message: "may use only letters, digits, '_', '-' and '.'"}
		}
	}
	return nil
}

// validateEmail checks an optional email address. "" is valid (no email).
func validateEmail(email string) error {
	if email == "" {
		return nil
	}
	if len(email) > MaxEmailLen {
		return &ValidationError{Field: "email", Message: "is too long"}
	}
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || a.Name != "" {
		return &ValidationError{Field: "email", Message: "is not a valid email address"}
	}
	return nil
}

// validatePassword checks a new password: at least 8 characters and at most
// 72 bytes (bcrypt's limit; longer passwords are rejected, not truncated).
// Errors are reported for field.
func validatePassword(field, password string) error {
	if utf8.RuneCountInString(password) < MinPasswordLen {
		return &ValidationError{Field: field, Message: fmt.Sprintf("must be at least %d characters", MinPasswordLen)}
	}
	if len(password) > MaxPasswordBytes {
		return &ValidationError{Field: field, Message: fmt.Sprintf("must be at most %d bytes", MaxPasswordBytes)}
	}
	return nil
}

func (s *Service) hash(password string) ([]byte, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), s.cost)
	if err != nil {
		return nil, fmt.Errorf("auth: hash password: %w", err)
	}
	return h, nil
}

// SignupAllowed reports whether a new account can sign up now: signups
// are open, or no account exists yet.
func (s *Service) SignupAllowed(ctx context.Context) (bool, error) {
	if s.signupOpen {
		return true, nil
	}
	exists, err := anyUsers(ctx, s.db)
	return !exists, err
}

// HasUsers reports whether any account exists.
func (s *Service) HasUsers(ctx context.Context) (bool, error) {
	return anyUsers(ctx, s.db)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func anyUsers(ctx context.Context, q queryer) (bool, error) {
	var exists bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
		return false, fmt.Errorf("auth: count users: %w", err)
	}
	return exists, nil
}

// Signup creates an account for a visitor. The first account becomes the
// server's owner. It returns a *ValidationError for bad or taken values
// and ErrSignupClosed when signups are closed and an account already
// exists.
//
// The "first account" check and the insert run in one transaction. Our
// transactions begin IMMEDIATE (see internal/db), so concurrent signups
// queue on the write lock and only one can be first. A PostgreSQL port
// needs a table lock here instead.
func (s *Service) Signup(ctx context.Context, username, email, password string) (User, error) {
	n, err := s.prepareUser(username, email, password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("auth: begin signup: %w", err)
	}
	defer tx.Rollback()

	exists, err := anyUsers(ctx, tx)
	if err != nil {
		return User{}, err
	}
	if exists && !s.signupOpen {
		return User{}, ErrSignupClosed
	}
	u, err := s.insertUser(ctx, tx, n, !exists)
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("auth: commit signup: %w", err)
	}
	return u, nil
}

// CreateUser creates an account for someone else, whether signups are
// open or closed. Only the server's owner may do this: the caller checks
// User.IsOwner first. The new user is never an owner and isn't signed in.
// It returns a *ValidationError for bad or taken values.
func (s *Service) CreateUser(ctx context.Context, username, email, password string) (User, error) {
	n, err := s.prepareUser(username, email, password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("auth: begin create user: %w", err)
	}
	defer tx.Rollback()

	u, err := s.insertUser(ctx, tx, n, false)
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("auth: commit create user: %w", err)
	}
	return u, nil
}

// newUser holds checked values for insertUser. Make it with prepareUser.
type newUser struct {
	username, email string
	passwordHash    []byte
}

// prepareUser trims username and email, checks all three values and
// hashes the password. Call it before taking the write lock: hashing is
// the slow part.
func (s *Service) prepareUser(username, email, password string) (newUser, error) {
	n := newUser{username: strings.TrimSpace(username), email: strings.TrimSpace(email)}
	if err := validateUsername(n.username); err != nil {
		return newUser{}, err
	}
	if err := validateEmail(n.email); err != nil {
		return newUser{}, err
	}
	if err := validatePassword("password", password); err != nil {
		return newUser{}, err
	}
	var err error
	n.passwordHash, err = s.hash(password)
	return n, err
}

// insertUser stores n in tx, unless its username or email is taken. A
// blank email is stored as NULL.
func (s *Service) insertUser(ctx context.Context, tx *sql.Tx, n newUser, owner bool) (User, error) {
	var taken bool
	err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE lower(username) = lower($1))`, n.username).Scan(&taken)
	if err != nil {
		return User{}, fmt.Errorf("auth: check username: %w", err)
	}
	if taken {
		return User{}, &ValidationError{Field: "username", Message: "is already taken", Taken: true}
	}
	if n.email != "" {
		err = tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM users WHERE lower(email) = lower($1))`, n.email).Scan(&taken)
		if err != nil {
			return User{}, fmt.Errorf("auth: check email: %w", err)
		}
		if taken {
			return User{}, &ValidationError{Field: "email", Message: "is already used by another account", Taken: true}
		}
	}

	u := User{Username: n.username, Email: n.email, IsOwner: owner, CreatedAt: s.now().UTC()}
	err = tx.QueryRowContext(ctx,
		`INSERT INTO users (username, email, password_hash, is_owner, created_at)
		 VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		u.Username, nullString(u.Email), string(n.passwordHash), u.IsOwner, u.CreatedAt).Scan(&u.ID)
	if err != nil {
		return User{}, fmt.Errorf("auth: insert user: %w", err)
	}
	return u, nil
}

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

const userColumns = `id, username, email, is_owner, created_at`

type scanner interface {
	Scan(dest ...any) error
}

// scanUser scans userColumns, followed by extra destinations.
func scanUser(row scanner, extra ...any) (User, error) {
	var u User
	var email sql.NullString
	dest := append([]any{&u.ID, &u.Username, &email, &u.IsOwner, &u.CreatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return User{}, err
	}
	u.Email = email.String
	return u, nil
}

// Login checks a username or email (any case) and password. It returns
// ErrInvalidCredentials for an unknown login or a wrong password, taking
// about as long for either.
//
// client is the caller's ClientAddr, or "" for none. Attempts are
// limited per client and failures per login name; past either limit,
// Login returns a *RateLimitError without checking the password.
func (s *Service) Login(ctx context.Context, login, password, client string) (User, error) {
	now := s.now()
	if client != "" {
		if w := s.throttle.client.reserve(client, now); w > 0 {
			// Report the longer wait, so the client isn't told to retry
			// only to hit the login's limit.
			return User{}, refuse(w, s.throttle.login.wait(loginKey(login), now))
		}
	}
	// Reserve the login's token before checking, so concurrent guesses
	// can't all pass on the last one; give it back unless the password
	// was wrong.
	key := loginKey(login)
	if err := refuse(s.throttle.login.reserve(key, now)); err != nil {
		return User{}, err
	}
	u, err := s.checkLogin(ctx, login, password)
	if !errors.Is(err, ErrInvalidCredentials) {
		s.throttle.login.refund(key)
	}
	return u, err
}

// checkLogin is Login without the limits.
func (s *Service) checkLogin(ctx context.Context, login, password string) (User, error) {
	login = strings.TrimSpace(login)
	col := "username"
	if strings.Contains(login, "@") {
		col = "email"
	}
	var hash string
	u, err := scanUser(s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+`, password_hash FROM users WHERE lower(`+col+`) = lower($1)`, login), &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, fmt.Errorf("auth: look up user: %w", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return User{}, ErrInvalidCredentials
	}
	return u, nil
}

// ChangePassword sets a new password for the user signed in on ctx after
// checking the current one, and ends every other session of that user.
// The session on ctx stays signed in. A wrong current password is a
// *ValidationError for "current_password". After too many wrong current
// passwords it returns a *RateLimitError without checking.
func (s *Service) ChangePassword(ctx context.Context, current, next string) error {
	id, ok := identityFrom(ctx)
	if !ok {
		return errors.New("auth: change password: no user signed in")
	}
	now := s.now()
	key := strconv.FormatInt(id.user.ID, 10)
	if err := refuse(s.throttle.password.reserve(key, now)); err != nil {
		return err
	}
	// Only a wrong current password keeps the reserved token.
	wrong := false
	defer func() {
		if !wrong {
			s.throttle.password.refund(key)
		}
	}()
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = $1`, id.user.ID).Scan(&hash)
	if err != nil {
		return fmt.Errorf("auth: look up user: %w", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)) != nil {
		wrong = true
		return &ValidationError{Field: "current_password", Message: "is wrong"}
	}
	if err := validatePassword("new_password", next); err != nil {
		return err
	}
	newHash, err := s.hash(next)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("auth: begin password change: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = $1 WHERE id = $2`, string(newHash), id.user.ID); err != nil {
		return fmt.Errorf("auth: update password: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, id.user.ID, id.tokenHash); err != nil {
		return fmt.Errorf("auth: end other sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("auth: commit password change: %w", err)
	}
	return nil
}
