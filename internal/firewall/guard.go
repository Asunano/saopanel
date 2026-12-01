package firewall

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

// guardLocked checks that every port the operator must retain still accepts a
// local TCP connection. Both loopbacks are tried: a service may bind only IPv4
// or only IPv6.
func (m *Manager) guardLocked(ctx context.Context, ports []int) []protocol.FirewallGuardCheck {
	out := make([]protocol.FirewallGuardCheck, 0, len(ports))
	for _, port := range ports {
		out = append(out, m.guardPortLocked(ctx, port))
	}
	return out
}

func (m *Manager) guardPortLocked(ctx context.Context, port int) protocol.FirewallGuardCheck {
	check := protocol.FirewallGuardCheck{Port: port}
	var lastErr error
	for _, attempt := range []struct {
		network string
		host    string
	}{
		{network: "tcp4", host: "127.0.0.1"},
		{network: "tcp6", host: "::1"},
	} {
		address := net.JoinHostPort(attempt.host, strconv.Itoa(port))
		ok, err := m.dialLocked(ctx, attempt.network, address)
		if ok {
			check.Address, check.OK = address, true
			return check
		}
		lastErr = err
	}
	check.Error = trimDialError(lastErr)
	return check
}

func (m *Manager) dialLocked(ctx context.Context, network, address string) (bool, error) {
	if m.opts.Host == nil {
		return false, errors.New("防火墙执行层未初始化")
	}
	dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := m.opts.Host.Dial(dialCtx, network, address)
	if err != nil {
		return false, err
	}
	_ = conn.Close()
	return true, nil
}

func trimDialError(err error) string {
	if err == nil {
		return "连接失败"
	}
	text := strings.TrimSpace(err.Error())
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

func firstFailedGuard(checks []protocol.FirewallGuardCheck) *protocol.FirewallGuardCheck {
	for i := range checks {
		if !checks[i].OK {
			return &checks[i]
		}
	}
	return nil
}
