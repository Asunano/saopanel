package jobs

// User crontab access.
//
// It lives here because starting processes is this package's job (lint rule 13):
// the runner, its rlimits and its argv rules all live here, and a module that
// shelled out on its own would be a second answer to "who may execute what".

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// crontabTimeout bounds the call: `crontab` talks to a setuid binary and a spool
// directory, and neither should be able to hang a request.
const crontabTimeout = 10 * time.Second

// ReadUserCrontab returns a user's crontab, empty when there is none.
func ReadUserCrontab(ctx context.Context, binary, user string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, crontabTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "-u", user, "-l").Output()
	if err != nil {
		// "no crontab for X" is not an error worth failing on: it is an empty one.
		if strings.Contains(strings.ToLower(err.Error()), "no crontab") {
			return "", nil
		}
		return "", err
	}
	return string(out), nil
}

// WriteUserCrontab replaces a user's crontab with content.
//
// The panel never writes root's: a task it schedules runs with the panel's
// privileges, which is the whole point of a separate backend.
func WriteUserCrontab(ctx context.Context, binary, user, content string) error {
	ctx, cancel := context.WithTimeout(ctx, crontabTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-u", user, "-")
	cmd.Stdin = strings.NewReader(content)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("write the %s crontab: %w: %s", user, err, strings.TrimSpace(string(out)))
	}
	return nil
}
