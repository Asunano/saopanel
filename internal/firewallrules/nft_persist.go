package firewallrules

// nftables persistence writes one fragment, never the distribution ruleset.
// The fragment is only claimed as saved when /etc/nftables.conf includes the
// fragment directory, because a file the boot loader never reads is not
// persistence. A failure is a warning, not a fake success.

import (
	"context"
	"strings"
)

const (
	nftPersistWarning = "nft 规则已生效但未确认持久化；重启后可能丢失"
	nftPersistDetail  = "写入 /etc/nftables.d/99-saopanel.nft；需 /etc/nftables.conf include 该目录"
)

// persistNFT dumps only the dedicated table and writes the fixed fragment.
func (m *Manager) persistNFT(ctx context.Context) (PersistResult, []string) {
	out := PersistResult{Attempted: true, Tool: "nft"}
	if !m.hasBinary("nft") {
		out.Detail = "主机没有安装 nftables（nft）"
		return out, []string{"没有 nft，无法保存规则"}
	}
	res, err := m.run(ctx, nftListTableArgv()...)
	if err != nil {
		out.Detail = err.Error()
		return out, []string{"执行 nft list table 失败，无法保存：" + err.Error()}
	}
	if res.ExitCode != 0 {
		out.Detail = commandDetail(res)
		return out, []string{"nft table inet saopanel 不可读，无法保存"}
	}
	path, err := m.opts.Host.WriteNFTPersistence([]byte(res.Stdout))
	if err != nil {
		out.Detail = err.Error()
		return out, []string{"写入 nft 持久化片段失败：" + err.Error()}
	}
	out.Path = path
	detail, warn := m.nftIncludeState()
	if warn != "" {
		out.Detail = nftPersistDetail + "；" + warn
		return out, []string{warn}
	}
	out.Saved = true
	out.Detail = detail
	return out, nil
}

// nftIncludeState reads the fixed /etc/nftables.conf. A missing include is a
// real persistence gap, not an error: the rules are live and the fragment
// exists, but the next boot will not load it.
func (m *Manager) nftIncludeState() (detail, warning string) {
	raw, err := m.opts.Host.ReadFile("/etc/nftables.conf")
	if err != nil {
		return "", "无法读取 /etc/nftables.conf，不能确认持久化；请手动 include " +
			NFTPersistencePath
	}
	text := string(raw)
	if !nftIncludeOK(text) {
		return "", "/etc/nftables.conf 未 include /etc/nftables.d/，重启后规则可能丢失"
	}
	return nftPersistDetail, ""
}

func nftIncludeOK(conf string) bool {
	for _, line := range strings.Split(conf, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "include") {
			continue
		}
		if strings.Contains(line, "/etc/nftables.d/") {
			return true
		}
	}
	return false
}
