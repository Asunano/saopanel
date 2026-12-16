package auth

// Root recovery for the panel account. The CLI command is the last-resort path
// when every human credential is lost: the process owner can always read the
// database, so pretending otherwise would only force them to edit SQL by hand.
// The operation still leaves evidence and forces the recovered account to pick
// a new password once it logs in with the printed temporary value.
//
// The caller MUST be root (uid 0); that policy lives in the CLI, next to the
// process boundary it describes. This package cannot see an interactive TTY.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode"

	"saopanel/internal/core/audit"
)

// temporaryPasswordAlphabet omits look-alikes (0/O, 1/l/I) because the value is
// read from a terminal and typed into a browser.
const temporaryPasswordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// GenerateTemporaryPassword returns a 22-character password that satisfies
// ValidatePassword and does not contain the username. The last character is a
// symbol, which guarantees one class; the other 21 are cryptographically
// random and are regenerated if the result happens to miss a class or contain
// the username. No fixed letter prefix is used: a username such as "tmp" must
// not make recovery impossible.
func GenerateTemporaryPassword(username string) (string, error) {
	lower := strings.ToLower(strings.TrimSpace(username))
	for attempt := 0; attempt < 16; attempt++ {
		random, err := randomLetters(21)
		if err != nil {
			return "", err
		}
		pwd := random + "!"
		if !hasPasswordClasses(pwd) {
			continue
		}
		if lower == "" || !strings.Contains(strings.ToLower(pwd), lower) {
			return pwd, nil
		}
	}
	return "", errors.New("auth: cannot generate a temporary password that avoids the username")
}

func hasPasswordClasses(password string) bool {
	var lower, upper, digit, symbol bool
	for _, r := range password {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			symbol = true
		}
	}
	return lower && upper && digit && symbol
}

func randomLetters(n int) (string, error) {
	var b strings.Builder
	b.Grow(n)
	max := big.NewInt(int64(len(temporaryPasswordAlphabet)))
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("auth: generate temporary password: %w", err)
		}
		b.WriteByte(temporaryPasswordAlphabet[v.Int64()])
	}
	return b.String(), nil
}

// ResetPasswordAsRoot replaces username's password with a fresh temporary one,
// revokes every session and forces rotation on next login. It returns the
// plaintext exactly once; the caller prints it and then drops it.
func (s *Service) ResetPasswordAsRoot(ctx context.Context, username string) (string, error) {
	username = strings.TrimSpace(username)
	var (
		userID int64
		name   string
	)
	err := s.db.QueryRowContext(ctx, `SELECT id, username FROM users WHERE username = ?`, username).
		Scan(&userID, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUserNotFound
	}
	if err != nil {
		return "", fmt.Errorf("auth: read recovery target: %w", err)
	}
	password, err := GenerateTemporaryPassword(name)
	if err != nil {
		return "", err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	now := s.now().Unix()
	revoked, err := s.setPasswordAndRevoke(ctx, userID, hash, true, true, "", now)
	if err != nil {
		return "", fmt.Errorf("auth: root password reset: %w", err)
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.root_password_reset", Actor: "root-cli",
		Extra: map[string]any{"user_id": userID, "username": name,
			"sessions_revoked": revoked, "force_change": true,
			"second_factor_cleared": true},
	})
	return password, nil
}
