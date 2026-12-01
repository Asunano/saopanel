package approval

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// HashArgs binds an approval to one exact call. The tool name is part of the
// hash so an approval for file.write cannot be spent on file.delete even if
// the JSON happens to match. Whitespace and key order are normalised by
// compacting the JSON first.
func HashArgs(tool string, raw json.RawMessage) string {
	compact := raw
	if len(raw) > 0 {
		var buf bytes.Buffer
		if err := json.Compact(&buf, raw); err == nil {
			compact = buf.Bytes()
		}
	}
	h := sha256.New()
	h.Write([]byte(tool))
	h.Write([]byte{0})
	h.Write(compact)
	return hex.EncodeToString(h.Sum(nil))
}

type ctxKey struct{}

// WithID carries the consumed approval id to the tool, which forwards it to the
// pipeline for the audit row.
func WithID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// IDFrom returns the approval id carried by ctx, or "".
func IDFrom(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(string)
	return v
}

type actorKey struct{}

// WithActor carries the authenticated name into a tool call so the audit row
// says who did it. It is not a security boundary — the session already is one.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFrom returns the actor carried by ctx, or "".
func ActorFrom(ctx context.Context) string {
	v, _ := ctx.Value(actorKey{}).(string)
	return v
}

type roleKey struct{}

// WithRole carries the authenticated role into a module/tool call. The HTTP
// session remains the authority; this value is for module-level admin gates.
func WithRole(ctx context.Context, role string) context.Context {
	return context.WithValue(ctx, roleKey{}, role)
}

// RoleFrom returns the role carried by ctx, or "".
func RoleFrom(ctx context.Context) string {
	v, _ := ctx.Value(roleKey{}).(string)
	return v
}

// Principal is the authenticated caller carried into a tool call. Actor is
// the audit name ("alice" or "key:nightly"); Role and Scopes are the
// authorization decision made by the HTTP layer, never values read from a
// request body.
type Principal struct {
	Actor  string
	Role   string
	APIKey bool
	Scopes []string
}

type principalKey struct{}

// WithPrincipal carries the full authenticated principal. It also updates the
// legacy actor/role keys so existing module gates keep working unchanged.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	p.Scopes = append([]string(nil), p.Scopes...)
	ctx = WithActor(ctx, p.Actor)
	ctx = WithRole(ctx, p.Role)
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal carried by ctx. A caller that only set
// the legacy actor/role keys still yields a principal without key scopes.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	if p, ok := ctx.Value(principalKey{}).(Principal); ok {
		return p, true
	}
	actor, role := ActorFrom(ctx), RoleFrom(ctx)
	if actor == "" && role == "" {
		return Principal{}, false
	}
	return Principal{Actor: actor, Role: role}, true
}

// APIKeyFrom reports whether the carried principal is a script key.
func APIKeyFrom(ctx context.Context) bool {
	p, ok := PrincipalFrom(ctx)
	return ok && p.APIKey
}

// ScopesFrom returns a copy of the principal's scopes.
func ScopesFrom(ctx context.Context) []string {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return nil
	}
	return append([]string(nil), p.Scopes...)
}
