package appinstall

import "errors"

// Error is a coded install failure.
type Error struct {
	Code string
	Msg  string
	Err  error
}

// CodeOf splits an installer error into the code a client branches on and a
// message a human can read. Anything that is not an *Error is "internal".
func CodeOf(err error) (code, msg string) {
	var e *Error
	if errors.As(err, &e) {
		if e.Err != nil {
			return e.Code, e.Msg + ": " + e.Err.Error()
		}
		return e.Code, e.Msg
	}
	return "internal", err.Error()
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Msg + ": " + e.Err.Error()
	}
	return e.Code + ": " + e.Msg
}

func (e *Error) Unwrap() error { return e.Err }

// Coded builds a coded error for callers outside this package.
func Coded(code, msg string, err error) *Error { return coded(code, msg, err) }

func coded(code, msg string, err error) *Error { return &Error{Code: code, Msg: msg, Err: err} }
