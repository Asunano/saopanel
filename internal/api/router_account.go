package api

// Account-level routes: the principal's own second factor, password and device
// inventory. Kept out of mountAPI so the "what does /api expose" table stays
// readable and inside the architecture file budget.

import "github.com/go-chi/chi/v5"

func mountAccountRoutes(r chi.Router, o Options) {
	// Per-account TOTP. Every signed-in human may manage its own factor,
	// including viewer/operator accounts; an API key may not.
	r.With(o.requireInteractiveSession).Get("/auth/2fa/status", o.handleTOTPStatus)
	r.With(o.requireInteractiveSession).Post("/auth/2fa/setup", o.handleTOTPSetup)
	r.With(o.requireInteractiveSession).Post("/auth/2fa/enable", o.handleTOTPEnable)
	r.With(o.requireInteractiveSession).Post("/auth/2fa/disable", o.handleTOTPDisable)
	r.With(o.requireInteractiveSession).Post("/auth/2fa/recovery-codes", o.handleRegenerateRecoveryCodes)

	// Self-service credential change. Every signed-in human account may rotate
	// its own password; an API key may not.
	r.With(o.requireInteractiveSession).Post("/auth/password", o.handleChangeOwnPassword)

	// Device inventory for the signed-in administrator. The public id is opaque
	// and unrelated to the cookie (0031).
	r.With(o.requireAdminSession).Get("/auth/sessions", o.handleListSessions)
	r.With(o.requireAdminSession).Delete("/auth/sessions/{id}", o.handleRevokeSession)
}
