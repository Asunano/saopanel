package auth

// The two-stage login state machine. A password that is correct while TOTP is
// enabled yields a challenge, never a session. The second stage consumes that
// challenge together with a TOTP or recovery code; only then is a session row
// written.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/core/audit"
)

// LoginInput is the first stage: username and password, plus the API layer's
// public-bind policy. It never contains a second factor.
type LoginInput struct {
	Username                   string
	Password                   string
	IP                         string
	UserAgent                  string
	RestrictedIfNoSecondFactor bool
}

// LoginResult carries either a completed session or a challenge. When
// TwoFactorRequired is true, Token and Expires are zero: no session exists yet.
type LoginResult struct {
	User              User
	Token             string
	Expires           time.Time
	TwoFactorRequired bool
	Challenge         string
	ChallengeExpires  time.Time
}

// Login verifies the password. If 2FA is enabled it issues a challenge and
// stops there; the caller cannot obtain a session without LoginSecondFactor.
func (s *Service) Login(ctx context.Context, in LoginInput) (LoginResult, error) {
	var (
		u        User
		hash     string
		scopes   string
		disabled int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, role, password_hash, scopes_json, disabled,
		        must_change_password <> 0
		 FROM users WHERE username = ?`,
		strings.TrimSpace(in.Username)).Scan(&u.ID, &u.Username, &u.Role, &hash, &scopes,
		&disabled, &u.MustChangePassword)
	if errors.Is(err, sql.ErrNoRows) {
		// Spend the same time as a real verification so the response time
		// does not reveal whether the username exists.
		_, _ = verifyPassword(in.Password, dummyHash)
		s.auditLoginFailed(ctx, in.Username, in.IP, "bad_password")
		return LoginResult{}, ErrInvalidCredentials
	}
	if err != nil {
		return LoginResult{}, err
	}
	u.Scopes = parseScopes(scopes)
	if disabled != 0 {
		// Keep the response indistinguishable from a wrong password.
		_, _ = verifyPassword(in.Password, dummyHash)
		s.auditLoginFailed(ctx, u.Username, in.IP, "disabled")
		return LoginResult{}, ErrInvalidCredentials
	}
	ok, err := verifyPassword(in.Password, hash)
	if err != nil || !ok {
		s.auditLoginFailed(ctx, u.Username, in.IP, "bad_password")
		return LoginResult{}, ErrInvalidCredentials
	}

	enabled, err := s.totpEnabledFor(ctx, u.ID)
	if err != nil {
		return LoginResult{}, err
	}
	if enabled {
		if len(s.totpKey) == 0 {
			return LoginResult{}, ErrTOTPUnavailable
		}
		challenge, expires, err := s.challenges.issue(u.ID, u.Username, in.IP, s.now())
		if err != nil {
			return LoginResult{}, err
		}
		return LoginResult{
			TwoFactorRequired: true,
			Challenge:         challenge,
			ChallengeExpires:  expires,
		}, nil
	}
	return s.finishLogin(ctx, u, in)
}

func (s *Service) finishLogin(ctx context.Context, u User, in LoginInput) (LoginResult, error) {
	token, expires, err := s.createSession(ctx, u, in.IP, in.UserAgent,
		in.RestrictedIfNoSecondFactor)
	if err != nil {
		return LoginResult{}, err
	}
	u.Restricted = in.RestrictedIfNoSecondFactor
	s.auditLoginSucceeded(ctx, u.Username, in.IP, "password")
	return LoginResult{User: u, Token: token, Expires: expires}, nil
}

// LoginSecondFactor completes a challenged login. The TOTP/recovery claim is
// atomic, so two requests carrying the same code cannot both create a session.
func (s *Service) LoginSecondFactor(ctx context.Context, challenge, code, ip, ua string) (LoginResult, error) {
	pending, ok := s.challenges.get(challenge, ip, s.now())
	if !ok {
		s.auditLoginFailed(ctx, "", ip, "bad_challenge")
		return LoginResult{}, ErrInvalidCredentials
	}
	var (
		u        User
		scopes   string
		disabled int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, role, scopes_json, disabled, must_change_password <> 0
		 FROM users WHERE id = ?`, pending.userID).
		Scan(&u.ID, &u.Username, &u.Role, &scopes, &disabled, &u.MustChangePassword)
	if errors.Is(err, sql.ErrNoRows) {
		s.challenges.drop(challenge)
		s.auditLoginFailed(ctx, pending.username, ip, "bad_challenge")
		return LoginResult{}, ErrInvalidCredentials
	}
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: read challenged user: %w", err)
	}
	if disabled != 0 {
		s.challenges.drop(challenge)
		s.auditLoginFailed(ctx, u.Username, ip, "disabled")
		return LoginResult{}, ErrInvalidCredentials
	}
	u.Scopes = parseScopes(scopes)
	enabled, err := s.totpEnabledFor(ctx, u.ID)
	if err != nil {
		return LoginResult{}, err
	}
	if !enabled {
		s.challenges.drop(challenge)
		s.auditLoginFailed(ctx, u.Username, ip, "second_factor_disabled")
		return LoginResult{}, ErrInvalidCredentials
	}
	factor, remaining, err := s.consumeSecondFactorFor(ctx, u.ID, code)
	if err != nil {
		s.challenges.fail(challenge)
		if errors.Is(err, ErrInvalidSecondFactor) || errors.Is(err, ErrTOTPNotEnabled) {
			s.auditLoginFailed(ctx, u.Username, ip, "bad_second_factor")
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, err
	}
	token, expires, err := s.createSession(ctx, u, ip, ua, false)
	if err != nil {
		return LoginResult{}, err
	}
	s.challenges.drop(challenge)
	s.auditLoginSucceeded(ctx, u.Username, ip, factor)
	if factor == "recovery" {
		audit.Emit(ctx, audit.Event{Event: "auth.recovery_code_used", Actor: u.Username,
			Extra: map[string]any{"remaining": remaining, "context": "login",
				"user_id": u.ID, "username": u.Username}})
	}
	return LoginResult{User: u, Token: token, Expires: expires}, nil
}

func (s *Service) createSession(ctx context.Context, u User, ip, ua string, restricted bool) (string, time.Time, error) {
	token, err := newToken()
	if err != nil {
		return "", time.Time{}, err
	}
	publicID, err := newSessionPublicID()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	expires := now.Add(SessionTTL)
	restrictedInt := 0
	if restricted {
		restrictedInt = 1
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions
		    (token_hash, public_id, user_id, created_at, last_seen, expires_at, ip, user_agent, restricted)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hashToken(token), publicID, u.ID, now.Unix(), now.Unix(), expires.Unix(),
		ip, truncate(ua, 200), restrictedInt); err != nil {
		return "", time.Time{}, fmt.Errorf("create session: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET last_login_at = ? WHERE id = ?`, now.Unix(), u.ID); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

func (s *Service) auditLoginSucceeded(ctx context.Context, username, ip, factor string) {
	audit.Emit(ctx, audit.Event{Event: "auth.login_succeeded", Actor: truncate(username, 200),
		Extra: map[string]any{"ip": truncate(ip, 200), "factor": factor}})
}

func (s *Service) auditLoginFailed(ctx context.Context, username, ip, reason string) {
	audit.Emit(ctx, audit.Event{Event: "auth.login_failed", Actor: truncate(username, 200),
		Extra: map[string]any{"ip": truncate(ip, 200), "reason": reason}})
}
