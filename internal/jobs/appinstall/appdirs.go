package appinstall

// app trees are read by the service account during config tests and at runtime.
// The process may have been started with umask 077 (the systemd unit and the
// container entrypoint both use it for secret files), so every directory that is
// part of an app tree is made explicitly 0755 rather than relying on MkdirAll's
// mode argument. Data, run, secret and backup directories keep their stricter
// modes; this helper is only for app trees.
import "os"

func ensureAppTreeDir(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	return os.Chmod(path, 0o755)
}
