//go:build linux

// assembled from the closed protocol vocabulary and never comes from a shell.
//
//lint:allow-exec systemctl is the only fixed binary this file starts; argv is
package agentcore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

type linuxService struct {
	procRoot   string
	passwdPath string
	selfPID    int
	clockTicks float64
	delay      time.Duration
	now        func() time.Time
	run        func(context.Context, string, ...string) ([]byte, error)
}

func newPlatformService(procRoot string) serviceBackend {
	if strings.TrimSpace(procRoot) == "" {
		procRoot = "/proc"
	}
	return &linuxService{
		procRoot: procRoot, passwdPath: "/etc/passwd", selfPID: os.Getpid(),
		clockTicks: 100, delay: 150 * time.Millisecond, now: time.Now,
		run: runSystemctl,
	}
}

func runSystemctl(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		msg := strings.TrimSpace(string(exit.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if msg != "" {
			return out, fmt.Errorf("%s", truncateText(msg, 300))
		}
	}
	return out, err
}

func truncateText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (s *linuxService) systemdRunning() bool {
	info, err := os.Stat("/run/systemd/system")
	return err == nil && info.IsDir()
}

func (s *linuxService) systemctl(ctx context.Context, args ...string) ([]byte, error) {
	if !s.systemdRunning() {
		return nil, protocol.SystemCoded(protocol.CodeSystemdUnavailable,
			"宿主机未运行 systemd（常见于容器）；服务管理不可用")
	}
	out, err := s.run(ctx, "systemctl", args...)
	if err != nil {
		if protocol.SystemCodeOf(err) != "" {
			return nil, err
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, protocol.SystemCoded(protocol.CodeSystemdUnavailable, "找不到 systemctl")
		}
		return nil, protocol.SystemCoded(protocol.CodeSystemError, "systemctl 执行失败："+err.Error())
	}
	return out, nil
}

func (s *linuxService) Services(ctx context.Context, req protocol.SystemServicesRequest) (protocol.SystemServicesResult, error) {
	if !s.systemdRunning() {
		return protocol.SystemServicesResult{Systemd: false}, protocol.SystemCoded(
			protocol.CodeSystemdUnavailable, "宿主机未运行 systemd（常见于容器）；服务列表不可用")
	}
	unitsOut, err := s.run(ctx, "systemctl",
		"list-units", "--type=service", "--all", "--no-legend", "--no-pager", "--plain")
	if err != nil {
		return protocol.SystemServicesResult{Systemd: false}, protocol.SystemCoded(
			protocol.CodeSystemdUnavailable, "读取 systemd 服务失败："+err.Error())
	}
	filesOut, _ := s.run(ctx, "systemctl",
		"list-unit-files", "--type=service", "--no-legend", "--no-pager", "--plain")
	rows := mergeServiceRows(parseUnitRows(string(unitsOut)), parseUnitFileRows(string(filesOut)))

	filtered := make([]protocol.SystemService, 0, len(rows))
	for _, row := range rows {
		if serviceMatches(row, req) {
			filtered = append(filtered, row)
		}
	}
	total := len(filtered)
	truncated := total > req.Limit
	if truncated {
		filtered = filtered[:req.Limit]
	}
	return protocol.SystemServicesResult{
		Services: filtered, Count: len(filtered), Total: total, Truncated: truncated,
		Systemd: true, State: req.State, Query: req.Query,
	}, nil
}

func (s *linuxService) Service(ctx context.Context, req protocol.SystemServiceRequest) (protocol.SystemServiceResult, error) {
	if err := protocol.NormalizeServiceRequest(&req); err != nil {
		return protocol.SystemServiceResult{}, err
	}
	if _, err := s.systemctl(ctx, req.Action, req.Unit); err != nil {
		return protocol.SystemServiceResult{}, err
	}
	return protocol.SystemServiceResult{Unit: req.Unit, Action: req.Action, OK: true}, nil
}

func (s *linuxService) procPath(pid int, elem ...string) string {
	parts := append([]string{s.procRoot, fmt.Sprint(pid)}, elem...)
	return filepath.Join(parts...)
}
