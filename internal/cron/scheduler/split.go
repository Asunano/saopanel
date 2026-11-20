package scheduler

// Splitting a task's command into an argv.
//
// A cron task stores a command as the user typed it, but it is never handed to a
// shell: the scheduler splits it and the job runs execve. That difference is the
// whole security story - a task cannot use a pipe, a substitution or a glob to do
// something the person who scheduled it cannot see - so the splitter has to be
// predictable. Double and single quotes group, a backslash escapes the next
// character outside single quotes, and everything else is whitespace-separated.

import (
	"errors"
	"strings"
)

// ErrBadCommand is a command that cannot be split: an unterminated quote.
var ErrBadCommand = errors.New("command has an unterminated quote")

// SplitCommand turns a command line into an argv.
//
// Empty input yields an empty argv, which the caller refuses; the splitter itself
// stays total so a half-typed command in the UI does not turn into a panic.
func SplitCommand(cmd string) ([]string, error) {
	var (
		out     []string
		cur     strings.Builder
		started bool
		quote   rune // 0, '\'' or '"'
		escaped bool
	)
	flush := func() {
		if started {
			out = append(out, cur.String())
			cur.Reset()
			started = false
		}
	}
	for _, r := range cmd {
		switch {
		case escaped:
			cur.WriteRune(r)
			started = true
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
			started = true
		case quote != 0:
			if r == quote {
				quote = 0
				started = true
				continue
			}
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			started = true
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if escaped || quote != 0 {
		return nil, ErrBadCommand
	}
	flush()
	return out, nil
}
