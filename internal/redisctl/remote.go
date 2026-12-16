package redisctl

import (
	"net"
	"strings"
	"unicode"
	"unicode/utf8"

	"saopanel/pkg/protocol"
)

// Limits of one stored remote Redis connection. They are enforced at the
// HTTP edge and again by redisctl so no direct caller can bypass them.
const (
	MaxConnectionIDBytes       = 32
	MaxConnectionNameBytes     = 64
	MaxConnectionHostBytes     = 253
	MaxConnectionPasswordBytes = 512
)

// NormalizeConnectionID validates the lowercase id grammar shared by the
// stored connection id, the ?conn= query and the DELETE path.
func NormalizeConnectionID(id string) error {
	if id == "" || len(id) > MaxConnectionIDBytes || id == "local" {
		return requestInvalid("id 必须是 1..32 位小写字母/数字/下划线/连字符，且不能为 local")
	}
	c := id[0]
	if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
		return requestInvalid("id 必须小写字母或数字开头")
	}
	for i := 1; i < len(id); i++ {
		c = id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return requestInvalid("id 只能包含小写字母、数字、下划线或连字符")
	}
	return nil
}

// NormalizeConnectionInput validates and canonicalizes one create body. Name
// and host are trimmed; password is kept byte-for-byte because spaces can be
// part of a credential.
func NormalizeConnectionInput(in *protocol.RedisConnectionInput) error {
	if in == nil {
		return requestInvalid("Redis 连接请求为空")
	}
	if err := NormalizeConnectionID(in.ID); err != nil {
		return err
	}
	name, err := NormalizeConnectionName(in.Name)
	if err != nil {
		return err
	}
	host, err := NormalizeConnectionHost(in.Host)
	if err != nil {
		return err
	}
	if in.Port < 1 || in.Port > 65535 {
		return requestInvalid("port 必须是 1..65535")
	}
	if err := NormalizeConnectionPassword(in.Password); err != nil {
		return err
	}
	in.Name, in.Host = name, host
	return nil
}

// NormalizeConnectionName trims and bounds a display name.
func NormalizeConnectionName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if !utf8.ValidString(name) || strings.IndexByte(name, 0) >= 0 {
		return "", requestInvalid("name 必须是有效 UTF-8 文本")
	}
	count := utf8.RuneCountInString(name)
	if count < 1 || count > MaxConnectionNameBytes {
		return "", requestInvalid("name 长度必须是 1..64 个字符")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", requestInvalid("name 不能包含控制字符")
		}
	}
	return name, nil
}

// NormalizeConnectionHost trims a host and accepts only an IP literal or a
// valid DNS hostname: whitespace, URL/userinfo/backslash characters and
// controls are rejected before any resolver or redis-cli sees the value.
func NormalizeConnectionHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" || len(host) > MaxConnectionHostBytes {
		return "", requestInvalid("host 长度必须是 1..253 字节")
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, " \t\r\n/\\@[]?#") {
		return "", requestInvalid("host 不能包含空白、路径或 URL 字符")
	}
	for _, r := range host {
		if unicode.IsControl(r) {
			return "", requestInvalid("host 不能包含控制字符")
		}
	}
	if net.ParseIP(host) != nil {
		return host, nil
	}
	if !validConnectionHostname(host) {
		return "", requestInvalid("host 必须是 IP 地址或合法主机名")
	}
	return host, nil
}

func validConnectionHostname(host string) bool {
	h := strings.TrimSuffix(host, ".")
	if h == "" || len(h) > MaxConnectionHostBytes {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if !validConnectionLabel(label) {
			return false
		}
	}
	return true
}

func validConnectionLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return true
}

// NormalizeConnectionPassword bounds the write-only credential and refuses
// NUL/CR/LF so it can never corrupt the environment or an audit line.
func NormalizeConnectionPassword(password string) error {
	if len(password) > MaxConnectionPasswordBytes {
		return requestInvalid("password 不能超过 512 字节")
	}
	if strings.ContainsAny(password, "\x00\r\n") {
		return requestInvalid("password 不能包含 NUL、回车或换行")
	}
	return nil
}
