// Package system is the 系统 module (M0-2 shell).
//
// It owns the one tool M0-2 needs to prove the invoke path end to end:
// system.info. The tool is read-only, idempotent and does no I/O — it reports
// the panel build and the Go runtime, not host metrics (those arrive with the
// agent in M0-3, read from /proc rather than forked).
package system

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"time"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// Name is the module id. Tool names must be prefixed with it.
const Name = "system"

// Module implements registry.Module.
type Module struct {
	reg *registry.Registry
}

func (*Module) Name() string { return Name }

// Meta drives the sidebar entry (title/icon/order/group).
func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "系统", Icon: "cpu", Order: 20, Group: "系统"}
}

func (*Module) Depends() []string { return nil }

// Register captures the registry so Tools() can report the running build.
func (m *Module) Register(r *registry.Registry) error {
	m.reg = r
	return nil
}

func (*Module) Start(context.Context) error { return nil }
func (*Module) Stop(context.Context) error  { return nil }

// Routes declares the page; the Vue component arrives in M0-4.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/system", Title: "系统", Kind: registry.RouteBuiltin}}
}

// Tools exposes the read-only panel/host fact sheet used by M0-2 acceptance
// and by the AI's first diagnostic round.
func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{{
		Name:       "system.info",
		Title:      "面板与主机基本信息",
		Desc:       "返回面板版本、启动时间与 Go 运行时/主机架构信息（只读、不读 /proc）",
		Risk:       tool.RiskRead,
		Idempotent: true,
		Timeout:    5 * time.Second,
		Call:       m.info,
	}}
}

// Resources declares nothing: system.info touches no path, binary or unit.
func (*Module) Resources() tool.Resources { return tool.Resources{} }

type infoResult struct {
	Panel panelInfo `json:"panel"`
	Host  hostInfo  `json:"host"`
}

type panelInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	GoVersion string `json:"go_version"`
	UptimeSec int64  `json:"uptime_sec"`
	StartedAt string `json:"started_at"`
}

type hostInfo struct {
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	NumCPU     int    `json:"num_cpu"`
	Goroutines int    `json:"goroutines"`
	PID        int    `json:"pid"`
}

func (m *Module) info(context.Context, json.RawMessage) (any, error) {
	build := registry.BuildInfo{Version: "unknown", GoVersion: runtime.Version()}
	if m.reg != nil {
		build = m.reg.BuildInfo()
	}
	started := build.Started
	var uptime int64
	if !started.IsZero() {
		uptime = int64(time.Since(started).Seconds())
	}

	return infoResult{
		Panel: panelInfo{
			Version:   build.Version,
			Commit:    build.Commit,
			GoVersion: build.GoVersion,
			UptimeSec: uptime,
			StartedAt: started.UTC().Format(time.RFC3339),
		},
		Host: hostInfo{
			OS:         runtime.GOOS,
			Arch:       runtime.GOARCH,
			NumCPU:     runtime.NumCPU(),
			Goroutines: runtime.NumGoroutine(),
			PID:        os.Getpid(),
		},
	}, nil
}
