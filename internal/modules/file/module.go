// Package file is the 文件 module: browse/read/search plus the write tools.
//
// Reads go through policy.Open (O_NOFOLLOW, three-zone allowlist). Writes never
// touch the filesystem here: they build a pipeline.Request and the safety
// pipeline does precheck → snapshot → execute → verify → audit. That split is
// what makes the same rollback and audit apply to M2/M3/M4 later.
package file

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/trash"
	"saopanel/pkg/tool"
)

// Name is the module id. Tool names must be prefixed with it.
const Name = "file"

// Deps is what the module needs from the composition root. A nil Pipeline is
// allowed only for `saopanel module list`, which never calls a tool.
type Deps struct {
	Policy    *policy.Policy
	Pipeline  *pipeline.Pipeline
	Approvals Approver
	DataDir   string
	Logger    *slog.Logger
	// TrashKeep overrides the 7-day retention. TrashDir overrides
	// <DataDir>/state/trash. Both are optional so the composition root does
	// not need a change; the environment fallbacks are documented in
	// deploy/config.example.yaml.
	TrashKeep time.Duration
	TrashDir  string
}

// Approver is the approval gate; the module only calls Consume.
type Approver interface {
	Consume(ctx context.Context, nonce, tool, argsHash string) (approval.Approval, error)
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	tr   *trash.Store
}

// New builds the module.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Module{deps: d, tr: trash.New(trashOptions(d))}
}

func (m *Module) Name() string { return Name }

// Meta drives the sidebar entry (title/icon/order/group).
func (m *Module) Meta() registry.Meta {
	return registry.Meta{Title: "文件", Icon: "folder", Order: 60, Group: "运维"}
}

func (m *Module) Depends() []string { return nil }

// Register is the module-private hook; dependencies arrive through New.
func (m *Module) Register(*registry.Registry) error { return nil }

func (m *Module) Start(context.Context) error {
	if _, err := m.tr.PurgeExpired(); err != nil {
		m.deps.Logger.Warn("file: purge expired trash entries failed", "err", err)
	}
	return nil
}
func (m *Module) Stop(context.Context) error { return nil }

// Routes declares the page.
func (m *Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/file", Title: "文件", Kind: registry.RouteBuiltin, Component: "file"}}
}

// HTTP serves the two streaming endpoints that must not pass through invoke.
func (m *Module) HTTP() http.Handler { return m.routes() }

// Tools is the module's capability surface (05 red line 10).
func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{
		m.listTool(), m.statTool(), m.readTool(), m.searchTool(),
		m.writeTool(), m.mkdirTool(), m.renameTool(), m.deleteTool(), m.copyTool(), m.moveTool(),
		m.chmodTool(), m.chownTool(), m.compressTool(), m.extractTool(),
		m.trashListTool(), m.trashRestoreTool(), m.trashPurgeTool(),
	}
}

// Resources names the rings this module works in, not paths: "$managed" and
// "$workspace" expand to whatever policy currently allows (01 §7.3), so an
// auto-enrolled directory or a user grant reaches the AI's tool list without a
// code change. Policy stays the authority on whether one specific path is
// writable; this declaration only says where the tool operates at all.
func (m *Module) Resources() tool.Resources {
	return tool.Resources{Roots: []string{policy.PlaceholderManaged, policy.PlaceholderWorkspace}}
}

// ready reports whether the safety net is wired. A tool called on a
// `module list` registry gets a clear error instead of a nil dereference.
func (m *Module) ready() error {
	if m.deps.Pipeline == nil || m.deps.Policy == nil {
		return &toolError{code: "internal", msg: "file module is not wired to the safety pipeline"}
	}
	return nil
}

type toolError struct {
	code string
	msg  string
}

func (e *toolError) Error() string { return e.msg }

func (e *toolError) Code() string { return e.code }
