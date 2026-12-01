package security

// Port observation. The source of truth is the kernel's /proc/net tables; the
// process name is a best-effort lookup through /proc/<pid>/fd. A socket whose
// fd cannot be read is still reported, with process_known=false, because
// hiding it would make the table look safer than the host is.

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type procTable struct {
	file       string
	protocol   string
	family     string
	listenOnly bool
}

type processInfo struct {
	pid  int
	name string
}

var procTables = []procTable{
	{file: "tcp", protocol: "tcp", family: "inet", listenOnly: true},
	{file: "tcp6", protocol: "tcp", family: "inet6", listenOnly: true},
	{file: "udp", protocol: "udp", family: "inet", listenOnly: false},
	{file: "udp6", protocol: "udp", family: "inet6", listenOnly: false},
}

// Ports collects the listeners using the module's configured /proc root.
func (m *Module) Ports(context.Context) PortsResult {
	return collectPorts(m.config())
}

func collectPorts(d Deps) PortsResult {
	now := d.Now()
	out := PortsResult{
		Listeners: []PortListener{},
		ScannedAt: now.UTC().Format(time.RFC3339),
	}
	seen := map[string]bool{}
	readable := 0
	var lastErr error
	for _, table := range procTables {
		data, err := os.ReadFile(filepath.Join(d.ProcRoot, "net", table.file))
		if err != nil {
			lastErr = err
			continue
		}
		readable++
		for _, listener := range parseProcNet(data, table) {
			key := listenerKey(listener)
			if seen[key] {
				continue
			}
			seen[key] = true
			out.Listeners = append(out.Listeners, listener)
		}
	}
	if readable == 0 {
		out.Available = false
		out.Reason = "无法读取 /proc/net/tcp*：" + errorText(lastErr)
		return out
	}
	resolveProcesses(d.ProcRoot, out.Listeners)
	sort.Slice(out.Listeners, func(i, j int) bool {
		a, b := out.Listeners[i], out.Listeners[j]
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		return a.Address < b.Address
	})
	out.Available = true
	out.Count = len(out.Listeners)
	return out
}

func listenerKey(l PortListener) string {
	return fmt.Sprintf("%s|%s|%s|%d|%d|%d", l.Protocol, l.Family, l.Address, l.Port, l.Inode, l.PID)
}

func errorText(err error) string {
	if err == nil {
		return "没有可读的 /proc/net 表"
	}
	return err.Error()
}

// parseProcNet reads the kernel's text format. Only the columns the security
// center needs are interpreted: local endpoint, remote endpoint, state, uid and
// inode. Comments and malformed rows are skipped.
func parseProcNet(data []byte, table procTable) []PortListener {
	var out []PortListener
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 || strings.HasPrefix(fields[0], "sl") {
			continue
		}
		local, ok := parseHexEndpoint(fields[1], table.family)
		if !ok || local.Port == 0 {
			continue
		}
		if table.listenOnly && !strings.EqualFold(fields[3], "0A") {
			continue
		}
		inode, _ := strconv.ParseUint(fields[9], 10, 64)
		state := socketState(fields[2], fields[3], table.protocol)
		out = append(out, PortListener{
			Protocol: table.protocol,
			Family:   table.family,
			Address:  local.Address,
			Port:     local.Port,
			State:    state,
			Inode:    inode,
		})
	}
	return out
}

type endpoint struct {
	Address string
	Port    int
}

func parseHexEndpoint(value, family string) (endpoint, bool) {
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return endpoint{}, false
	}
	port, err := strconv.ParseUint(parts[1], 16, 16)
	if err != nil {
		return endpoint{}, false
	}
	raw, err := hex.DecodeString(parts[0])
	if err != nil {
		return endpoint{}, false
	}
	ip, ok := decodeAddress(raw, family)
	if !ok {
		return endpoint{}, false
	}
	return endpoint{Address: ip, Port: int(port)}, true
}

func decodeAddress(raw []byte, family string) (string, bool) {
	if family == "inet6" {
		return decodeIPv6(raw)
	}
	if len(raw) != 4 {
		return "", false
	}
	return net.IPv4(raw[3], raw[2], raw[1], raw[0]).String(), true
}

// decodeIPv6 handles the kernel's four little-endian 32-bit words. A naive
// big-endian decode turns ::1 into ::100:0, a convincing but wrong answer.
func decodeIPv6(raw []byte) (string, bool) {
	if len(raw) != 16 {
		return "", false
	}
	ip := make(net.IP, 16)
	for word := 0; word < 4; word++ {
		for b := 0; b < 4; b++ {
			ip[word*4+b] = raw[word*4+3-b]
		}
	}
	return ip.String(), true
}

// socketState distinguishes a TCP listener from a UDP socket. UDP has no
// LISTEN state; a zero remote port means unconnected, anything else connected.
func socketState(remote, state, protocol string) string {
	if protocol == "tcp" {
		if strings.EqualFold(state, "0A") {
			return "listen"
		}
		return "unknown"
	}
	if strings.HasSuffix(remote, ":0000") {
		return "unconnected"
	}
	return "connected"
}

// resolveProcesses fills pid/name where /proc allows it. The scan is driven by
// the socket inodes we already found, so a host with thousands of processes
// still only stats the fds it needs.
func resolveProcesses(procRoot string, listeners []PortListener) {
	wanted := map[uint64]bool{}
	for _, l := range listeners {
		if l.Inode != 0 {
			wanted[l.Inode] = true
		}
	}
	if len(wanted) == 0 {
		return
	}
	found := findSocketOwners(procRoot, wanted)
	for i := range listeners {
		info, ok := found[listeners[i].Inode]
		if !ok {
			continue
		}
		listeners[i].PID = info.pid
		listeners[i].Process = info.name
		listeners[i].ProcessKnown = true
	}
}

func findSocketOwners(procRoot string, wanted map[uint64]bool) map[uint64]processInfo {
	out := map[uint64]processInfo{}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		scanProcessFDs(procRoot, entry.Name(), pid, wanted, out)
	}
	return out
}

func scanProcessFDs(procRoot, name string, pid int, wanted map[uint64]bool, out map[uint64]processInfo) {
	fdDir := filepath.Join(procRoot, name, "fd")
	fds, err := os.ReadDir(fdDir)
	if err != nil {
		return
	}
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
		if err != nil {
			continue
		}
		inode, ok := parseSocketInode(target)
		if !ok || !wanted[inode] {
			continue
		}
		if _, exists := out[inode]; exists {
			continue
		}
		out[inode] = processInfo{pid: pid, name: readProcessName(procRoot, name)}
	}
}

func parseSocketInode(target string) (uint64, bool) {
	const prefix = "socket:["
	if !strings.HasPrefix(target, prefix) || !strings.HasSuffix(target, "]") {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(target, prefix), "]"), 10, 64)
	return n, err == nil
}

func readProcessName(procRoot, pid string) string {
	if raw, err := os.ReadFile(filepath.Join(procRoot, pid, "comm")); err == nil {
		if name := strings.TrimSpace(string(raw)); name != "" {
			return name
		}
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, pid, "cmdline"))
	if err != nil {
		return "unknown"
	}
	fields := strings.Split(string(raw), "\x00")
	if len(fields) == 0 || fields[0] == "" {
		return "unknown"
	}
	return filepath.Base(fields[0])
}
