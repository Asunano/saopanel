package sshdharden

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"saopanel/pkg/protocol"
)

// publicKey checks the existing authorized_keys file without ever writing it.
// A key is accepted only when the file is a regular non-symlink, is not
// group/world writable, and contains at least one parseable public key.
func (m *Manager) publicKey(name string) (protocol.SSHPublicKey, error) {
	out := protocol.SSHPublicKey{User: name}
	u, err := m.opts.LookupUser(name)
	if err != nil {
		return out, coded(protocol.CodeSSHUserInvalid, "SSH 管理用户不存在："+name)
	}
	if u.Home == "" {
		return out, coded(protocol.CodeSSHUserInvalid, "SSH 管理用户没有 home 目录："+name)
	}
	if reason := inspectSSHDir(filepath.Join(u.Home, ".ssh"), u); reason != "" {
		return out, coded(protocol.CodeSSHPublicKeyInvalid, reason)
	}
	var lastReason string
	for _, rel := range []string{".ssh/authorized_keys", ".ssh/authorized_keys2"} {
		path := filepath.Join(u.Home, rel)
		keys, reason := inspectAuthorizedKeys(path, u, m.opts.Host)
		if keys > 0 {
			out.Found, out.Valid, out.Path, out.Keys = true, true, path, keys
			return out, nil
		}
		if reason != "" {
			lastReason = reason
		}
	}
	out.Reason = lastReason
	if out.Reason == "" {
		out.Reason = "未找到 " + filepath.Join(u.Home, ".ssh", "authorized_keys")
	}
	return out, coded(protocol.CodeSSHPublicKeyMissing, "没有可用公钥："+out.Reason)
}

func inspectAuthorizedKeys(path string, u User, host Host) (int, string) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, ""
	}
	if err != nil {
		return 0, "无法读取 " + path
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return 0, path + " 不是普通文件"
	}
	if !secureMode(info) {
		return 0, path + " 对组或其他用户可写"
	}
	if ok, reason := ownedBy(info, u); !ok {
		return 0, path + " " + reason
	}
	if n, err := host.PublicKeyCount(path); err == nil && n > 0 {
		return n, ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, "无法读取 " + path
	}
	n := parsePublicKeyLines(string(data))
	if n == 0 {
		return 0, path + " 没有可解析的公钥"
	}
	return n, ""
}

func inspectSSHDir(path string, u User) string {
	info, err := os.Lstat(path)
	if err != nil {
		return ""
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return path + " 不是普通目录"
	}
	if !secureMode(info) {
		return path + " 对组或其他用户可写"
	}
	if ok, reason := ownedBy(info, u); !ok {
		return path + " " + reason
	}
	return ""
}

func parsePublicKeyLines(text string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		for i := 0; i+1 < len(fields); i++ {
			if !isPublicKeyType(fields[i]) {
				continue
			}
			blob, err := base64.StdEncoding.DecodeString(fields[i+1])
			if err != nil || len(blob) < 32 {
				break
			}
			n++
			break
		}
	}
	return n
}

func isPublicKeyType(value string) bool {
	for _, prefix := range []string{
		"ssh-rsa", "ssh-dss", "ssh-ed25519", "ecdsa-sha2-",
		"sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-",
	} {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}
