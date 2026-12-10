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

// ValidateUsername checks the username rules: 3 to 32 ASCII letters,
// digits, '_', '-' or '.'. ASCII only, because SQLite's lower() folds only
// ASCII; no '@', so a login string is a username or an email, never both.
func ValidateUsername(username string) error {
	if len(username) < MinUsernameLen || len(username) > MaxUsernameLen {
		return &ValidationError{"username", fmt.Sprintf("must be %d to %d characters", MinUsernameLen, MaxUsernameLen)}
	}
	for _, c := range []byte(username) {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '_' || c == '-' || c == '.'
		if !ok {
			return &ValidationError{"username", "may use only letters, digits, '_', '-' and '.'"}
		}
	}
	return nil
}

// ValidateEmail checks an optional email address. "" is valid (no email).
func ValidateEmail(email string) error {
	if email == "" {
		return nil
	}
	if len(email) > MaxEmailLen {
		return &ValidationError{"email", "is too long"}
	}
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || a.Name != "" {
		return &ValidationError{"email", "is not a valid email address"}
	}
	return nil
}

// validatePassword checks a new password, reporting errors for field.
func validatePassword(field, password string) error {
	if utf8.RuneCountInString(password) < MinPasswordLen {
		return &ValidationError{field, fmt.Sprintf("must be at least %d characters", MinPasswordLen)}
	}
	if len(password) > MaxPasswordBytes {
		return &ValidationError{field, fmt.Sprintf("must be at most %d bytes", MaxPasswordBytes)}
	}
	return nil
}

// ValidatePassword checks the rules for a new password: at least 8
// characters and at most 72 bytes (bcrypt's limit; longer passwords are
// rejected, not truncated).
func ValidatePassword(password string) error {
	return validatePassword("password", password)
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

// Signup creates an account. username and email are trimmed of
// surrounding space; a blank email is stored as NULL. It returns a
// *ValidationError for bad or taken values and ErrSignupClosed when
// signups are closed and an account already exists.
//
// The "first account" check and the insert run in one transaction. Our
// transactions begin IMMEDIATE (see internal/db), so concurrent signups
// queue on the write lock and only one can be first. A PostgreSQL port
// needs a table lock here instead.
func (s *Service) Signup(ctx context.Context, username, email, password string) (User, error) {
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(email)
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	if err := ValidateEmail(email); err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	// Hash before taking the write lock: it is the slow part.
	hash, err := s.hash(password)
	if err != nil {
		return User{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("auth: begin signup: %w", err)
	}
	defer tx.Rollback()

	if !s.signupOpen {
		exists, err := anyUsers(ctx, tx)
		if err != nil {
			return User{}, err
		}
		if exists {
			return User{}, ErrSignupClosed
		}
	}
	var taken bool
	err = tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE lower(username) = lower($1))`, username).Scan(&taken)
	if err != nil {
		return User{}, fmt.Errorf("auth: check username: %w", err)
	}
	if taken {
		return User{}, &ValidationError{"username", "is already taken"}
	}
	if email != "" {
		err = tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM users WHERE lower(email) = lower($1))`, email).Scan(&taken)
		if err != nil {
			return User{}, fmt.Errorf("auth: check email: %w", err)
		}
		if taken {
			return User{}, &ValidationError{"email", "is already used by another account"}
		}
	}

	u := User{Username: username, Email: email, CreatedAt: s.now().UTC()}
	err = tx.QueryRowContext(ctx,
		`INSERT INTO users (username, email, password_hash, created_at)
		 VALUES ($1, $2, $3, $4) RETURNING id`,
		username, nullString(email), string(hash), u.CreatedAt).Scan(&u.ID)
	if err != nil {
		return User{}, fmt.Errorf("auth: insert user: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("auth: commit signup: %w", err)
	}
	return u, nil
}

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

const userColumns = `id, username, email, created_at`

type scanner interface {
	Scan(dest ...any) error
}

// scanUser scans userColumns, followed by extra destinations.
func scanUser(row scanner, extra ...any) (User, error) {
	var u User
	var email sql.NullString
	dest := append([]any{&u.ID, &u.Username, &email, &u.CreatedAt}, extra...)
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
		return &ValidationError{"current_password", "is wrong"}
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
