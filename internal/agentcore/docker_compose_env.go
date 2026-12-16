package agentcore

// Compose .env handling (P10 T10). The file lives next to compose.yaml, is
// written atomically at 0600, and the previous body is kept once as .env.bak
// (0600) so a save is reversible without a second copy scheme. The panel never
// supplies a path; the directory comes from the project name.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	composeEnvFile   = ".env"
	composeEnvBackup = ".env.bak"
)

// writeComposeEnv stores env in the project directory. An empty body means "no
// change": the form loads the current file, so an absent field is not a request
// to erase secrets.
func (m *composeManager) writeComposeEnv(dir, env string) error {
	if env == "" {
		return nil
	}
	if err := dockerctl.NormalizeComposeEnv(env); err != nil {
		return err
	}
	path := filepath.Join(dir, composeEnvFile)
	if base, err := os.ReadFile(path); err == nil {
		if err := writeAtomicComposeFile(filepath.Join(dir, composeEnvBackup), base); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return dockerctl.Coded(protocol.CodeDockerError, "读取 .env 失败")
	}
	return writeAtomicComposeFile(path, []byte(env))
}

func writeAtomicComposeFile(path string, body []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".compose-env-*")
	if err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "写入 .env 失败："+err.Error())
	}
	name := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "写入 .env 失败")
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "写入 .env 失败")
	}
	if err := os.Chmod(name, 0o600); err != nil {
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "设置 .env 权限失败")
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "替换 .env 失败")
	}
	return nil
}

// readComposeEnv returns the current .env body and its size; an absent file is
// an empty body, not an error.
func (m *composeManager) readComposeEnv(dir string) (string, string, int, error) {
	path := filepath.Join(dir, composeEnvFile)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", 0, nil
	}
	if err != nil {
		return "", "", 0, nil
	}
	if info.Size() > dockerctl.MaxComposeEnv {
		return "", path, int(info.Size()), dockerctl.Coded(protocol.CodeDockerComposeInvalid,
			".env 超过 64 KiB，未读取")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", path, 0, nil
	}
	return string(raw), path, len(raw), nil
}
