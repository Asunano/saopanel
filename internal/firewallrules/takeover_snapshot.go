package firewallrules

// Snapshot capture for a takeover. Every involved backend is read before the
// first write; any unreadable required backend aborts the plan. Snapshots are
// operator evidence and the source of the daemon-file states rollback restores
// where the host allows it. Preview measures them without writing a file.

import (
	"bytes"
	"context"
	"strconv"
	"strings"
)

const takeoverSnapshotMax = 256 << 10

// takeoverSnapshotPart is one backend's captured text before it is saved.
type takeoverSnapshotPart struct {
	backend  string
	kind     string
	data     []byte
	detail   string
	required bool
}

// takeoverFileState is one daemon file captured for rollback.
type takeoverFileState struct {
	Path   string
	Name   string
	Exists bool
	Data   []byte
}

// takeoverAssets is the file state an apply may need to restore.
type takeoverAssets struct {
	NftFragment takeoverFileState
	Persistence map[string]takeoverFileState
}

// capturePlanSnapshots reads every involved backend and records the size a
// preview shows. A required failure becomes a blocker, never a silent skip.
func (m *Manager) capturePlanSnapshots(ctx context.Context, plan *takeoverPlan) {
	plan.assets = takeoverAssets{Persistence: map[string]takeoverFileState{}}
	involved := takeoverInvolvedBackends(m, plan)
	for _, backend := range involved {
		part, err := m.captureTakeoverBackend(ctx, backend)
		if err != nil {
			plan.snapshots = append(plan.snapshots, TakeoverSnapshot{
				Backend: backend, Kind: "unavailable", OK: false, Detail: err.Error()})
			plan.blockers = append(plan.blockers, "snapshot_unavailable: "+err.Error())
			continue
		}
		plan.parts = append(plan.parts, part)
		plan.snapshots = append(plan.snapshots, TakeoverSnapshot{
			Backend: part.backend, Kind: part.kind, Bytes: len(part.data),
			OK: true, Detail: part.detail})
	}
	m.captureTakeoverFiles(ctx, plan)
}

// takeoverInvolvedBackends is the union of the active sources and every backend
// the target owns. iptables includes ip6tables when that binary exists.
func takeoverInvolvedBackends(m *Manager, plan *takeoverPlan) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, source := range plan.sources {
		add(source)
	}
	if plan.target == "iptables" {
		add("iptables")
		if m.hasBinary("ip6tables") {
			add("ip6tables")
		}
	} else {
		for _, backend := range plan.backends {
			add(backend)
		}
	}
	return out
}

func (m *Manager) captureTakeoverBackend(ctx context.Context, backend string) (takeoverSnapshotPart, error) {
	switch backend {
	case "ufw":
		return m.captureUFWSnapshot(ctx)
	case "iptables", "ip6tables":
		return m.captureIPTablesSnapshot(ctx, backend)
	case "firewalld":
		return m.captureFirewalldSnapshot(ctx)
	case "nftables":
		return m.captureNFTSnapshot(ctx)
	}
	return takeoverSnapshotPart{}, codedf(CodeSnapshotFailed, "未知的防火墙后端 "+backend)
}

func (m *Manager) captureUFWSnapshot(ctx context.Context) (takeoverSnapshotPart, error) {
	if !m.hasBinary("ufw") {
		return takeoverSnapshotPart{}, coded(CodeUnsupported, "主机没有安装 ufw")
	}
	var buf bytes.Buffer
	ok := false
	for _, argv := range [][]string{{"ufw", "status", "numbered"}, {"ufw", "show", "added"}} {
		if snapshotCommand(ctx, m, &buf, argv) {
			ok = true
		}
	}
	if !ok {
		return takeoverSnapshotPart{}, coded(CodeSnapshotFailed, "ufw 状态与已配置规则均无法读取")
	}
	return takeoverSnapshotPart{backend: "ufw", kind: "ufw", data: buf.Bytes(),
		required: true}, nil
}

func (m *Manager) captureIPTablesSnapshot(ctx context.Context, backend string) (takeoverSnapshotPart, error) {
	tool := "iptables-save"
	if backend == "ip6tables" {
		tool = "ip6tables-save"
	}
	if !m.hasBinary(tool) {
		return takeoverSnapshotPart{}, coded(CodeUnsupported, "主机没有安装 "+tool)
	}
	var buf bytes.Buffer
	if !snapshotCommand(ctx, m, &buf, []string{tool}) {
		return takeoverSnapshotPart{}, coded(CodeSnapshotFailed, tool+" 执行失败")
	}
	return takeoverSnapshotPart{backend: backend, kind: tool, data: buf.Bytes(),
		required: true}, nil
}

func (m *Manager) captureFirewalldSnapshot(ctx context.Context) (takeoverSnapshotPart, error) {
	if !m.hasBinary("firewall-cmd") {
		return takeoverSnapshotPart{}, coded(CodeUnsupported, "主机没有安装 firewalld（firewall-cmd）")
	}
	var buf bytes.Buffer
	ok := false
	commands := [][]string{
		{"firewall-cmd", "--permanent", "--list-all-zones"},
		{"firewall-cmd", "--permanent", "--list-all-policies"},
		{"systemctl", "is-active", "firewalld"},
	}
	if m.hasBinary("firewall-offline-cmd") {
		commands = append(commands,
			[]string{"firewall-offline-cmd", "--list-all-zones"},
			[]string{"firewall-offline-cmd", "--list-all-policies"})
	}
	for _, argv := range commands {
		if snapshotCommand(ctx, m, &buf, argv) {
			ok = true
		}
	}
	if !ok {
		return takeoverSnapshotPart{}, coded(CodeSnapshotFailed,
			"firewalld 永久 zone/policy 配置无法读取")
	}
	return takeoverSnapshotPart{backend: "firewalld", kind: "firewalld-permanent",
		data: buf.Bytes(), required: true}, nil
}

func (m *Manager) captureNFTSnapshot(ctx context.Context) (takeoverSnapshotPart, error) {
	if !m.hasBinary("nft") {
		return takeoverSnapshotPart{}, coded(CodeUnsupported, "主机没有安装 nftables（nft）")
	}
	var buf bytes.Buffer
	ok := snapshotCommand(ctx, m, &buf, []string{"nft", "list", "ruleset"})
	if m.hasBinary("systemctl") {
		snapshotCommand(ctx, m, &buf, []string{"systemctl", "is-active", "nftables"})
	}
	if !ok {
		return takeoverSnapshotPart{}, coded(CodeSnapshotFailed, "nft list ruleset 执行失败")
	}
	return takeoverSnapshotPart{backend: "nftables", kind: "nft-ruleset",
		data: buf.Bytes(), required: true}, nil
}

// snapshotCommand appends one read command and reports whether it succeeded.
// A failed read stays in the text with its exit status as evidence.
func snapshotCommand(ctx context.Context, m *Manager, buf *bytes.Buffer, argv []string) bool {
	res, err := m.run(ctx, argv...)
	buf.WriteString("## " + strings.Join(argv, " ") + "\n")
	if err != nil {
		buf.WriteString("# error: " + err.Error() + "\n")
		return false
	}
	if res.Stdout != "" {
		buf.WriteString(res.Stdout)
		if !strings.HasSuffix(res.Stdout, "\n") {
			buf.WriteByte('\n')
		}
	}
	if res.ExitCode != 0 {
		buf.WriteString("# exit " + strconv.Itoa(res.ExitCode) + "\n")
		if res.Stderr != "" {
			buf.WriteString("# stderr: " + strings.TrimSpace(res.Stderr) + "\n")
		}
		return false
	}
	return true
}

// captureTakeoverFiles records the daemon files rollback may restore. A missing
// file is recorded as absent; it is never an error, because the takeover only
// refuses to proceed when a *backend* snapshot failed.
func (m *Manager) captureTakeoverFiles(ctx context.Context, plan *takeoverPlan) {
	if plan.target == "nftables" || takeoverContains(plan.sources, "nftables") {
		plan.assets.NftFragment = m.captureTakeoverFile(NFTPersistencePath, "nft-fragment")
	}
	for _, name := range []string{"rules.v4", "rules.v6"} {
		if !takeoverNeedsIPTablesFiles(plan, name) {
			continue
		}
		state := m.captureTakeoverPersistence(name)
		plan.assets.Persistence[name] = state
	}
}

func takeoverNeedsIPTablesFiles(plan *takeoverPlan, name string) bool {
	if name == "rules.v4" {
		return plan.target == "iptables" || plan.target == "ip6tables" ||
			takeoverContains(plan.sources, "iptables")
	}
	return plan.target == "iptables" || plan.target == "ip6tables" ||
		takeoverContains(plan.sources, "ip6tables")
}

func (m *Manager) captureTakeoverPersistence(name string) takeoverFileState {
	paths := map[string][]string{
		"rules.v4": {"/etc/iptables/rules.v4", "/etc/sysconfig/iptables"},
		"rules.v6": {"/etc/iptables/rules.v6", "/etc/sysconfig/ip6tables"},
	}[name]
	for _, path := range paths {
		if state := m.captureTakeoverFile(path, name); state.Exists {
			return state
		}
	}
	return takeoverFileState{Name: name, Path: paths[0]}
}

func (m *Manager) captureTakeoverFile(path, name string) takeoverFileState {
	state := takeoverFileState{Path: path, Name: name}
	raw, err := m.opts.Host.ReadFile(path)
	if err != nil {
		return state
	}
	state.Exists = true
	state.Data = raw
	return state
}

func takeoverContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
