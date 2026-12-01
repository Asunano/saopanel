//go:build linux

package agentcore

//lint:allow-exec the terminal starts one fixed shell; argv is never built from
//lint:allow-exec panel input, and the panel can only write bytes to the PTY.

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
)

// startPTY starts exactly one shell on a new pseudo-terminal. There is no
// command string here: argv is fixed to the shell plus -i, and every later
// byte comes from the terminal input frame.
func startPTY(shell, dir string, env []string, cols, rows uint16) (*os.File, *exec.Cmd, error) {
	cmd := exec.Command(shell, "-i")
	cmd.Dir = dir
	cmd.Env = env
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, nil, err
	}
	return ptmx, cmd, nil
}

func resizePTY(ptmx *os.File, cols, rows uint16) error {
	return pty.Setsize(ptmx, &pty.Winsize{Cols: cols, Rows: rows})
}
