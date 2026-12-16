package agentcore

// The host terminal's starting directory. Empty keeps the agent's safe workdir;
// an explicit directory is accepted only when it names a real absolute
// directory. "/" is a normal answer for a root shell, not an escape: the agent
// already owns the whole filesystem, so there is no narrower root to enforce.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func resolveTerminalCwd(raw, home string) (string, error) {
	cwd := strings.TrimSpace(raw)
	if cwd == "" {
		dir, err := safeWorkdir(home)
		if err != nil {
			return "", codedTerminalError("terminal_no_workdir", err.Error())
		}
		return dir, nil
	}
	if strings.IndexByte(cwd, 0) >= 0 || !filepath.IsAbs(cwd) {
		return "", codedTerminalError("terminal_cwd_invalid",
			"the terminal working directory must be an absolute path")
	}
	clean := filepath.Clean(cwd)
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", codedTerminalError("terminal_cwd_missing",
				"the terminal working directory does not exist: "+clean)
		}
		return "", codedTerminalError("terminal_cwd_invalid",
			fmt.Sprintf("cannot resolve the terminal working directory %q: %v", clean, err))
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", codedTerminalError("terminal_cwd_missing",
				"the terminal working directory does not exist: "+clean)
		}
		return "", codedTerminalError("terminal_cwd_invalid",
			fmt.Sprintf("cannot inspect the terminal working directory %q: %v", clean, err))
	}
	if !info.IsDir() {
		return "", codedTerminalError("terminal_cwd_not_directory",
			"the terminal working directory is not a directory: "+clean)
	}
	return resolved, nil
}
