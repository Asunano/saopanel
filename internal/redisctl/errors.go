// Package redisctl contains the testable logic for the Redis management tool:
// request validation, redis-cli invocation, bounded response parsing and safe
// backup listing. It never starts a process itself; the agent supplies an
// Executor, so the password path and argv can be inspected by tests.
package redisctl

import (
	"errors"

	"saopanel/pkg/protocol"
)

// Error is a coded failure shared by the agent and the HTTP module.
type Error struct {
	CodeName string
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Code() string  { return e.CodeName }

// Coded builds an error with a stable redis_* code.
func Coded(code, msg string) error { return &Error{CodeName: code, Msg: msg} }

// CodeOf returns the stable code of err, or "" when it has none.
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}

func requestInvalid(msg string) error {
	return Coded(protocol.CodeRedisRequestInvalid, msg)
}

func keyInvalid(msg string) error {
	return Coded(protocol.CodeRedisKeyInvalid, msg)
}
