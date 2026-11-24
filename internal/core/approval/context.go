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
