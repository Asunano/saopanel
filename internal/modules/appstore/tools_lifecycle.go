package appstore

// Lifecycle tools for the AI. They submit the same app_start/app_stop jobs as
// the store's HTTP surface; no tool shells out or talks to systemd directly.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/appinstall"
	"saopanel/pkg/tool"
)

const (
	appActionStart   = "start"
	appActionStop    = "stop"
	appActionRestart = "restart"

	codeAppConfirmRequired = "app_confirm_required"
	codeAppConfirmInvalid  = "app_confirm_invalid"
	codeAppAlreadyRunning  = "app_already_running"
	codeAppAlreadyStopped  = "app_already_stopped"
	codeAppNotRunning      = "app_not_running"
	codeAppStateInvalid    = "app_state_invalid"
	codeAppRestartFailed   = "app_restart_failed"

	appLifecycleTimeout = 90 * time.Second
)

type lifecycleToolError struct {
	code string
	msg  string
}

func (e *lifecycleToolError) Error() string { return e.msg }
func (e *lifecycleToolError) Code() string  { return e.code }

func lifecycleCoded(code, msg string) error {
	return &lifecycleToolError{code: code, msg: msg}
}

type lifecycleArgs struct {
	ID      string `json:"id"`
	Confirm string `json:"confirm,omitempty"`
}

func (m *Module) startTool() tool.Tool {
	return m.lifecycleTool("appstore.start", "启动应用",
		"启动一个已安装且当前停止的应用（写入）", appActionStart)
}

func (m *Module) stopTool() tool.Tool {
	return m.lifecycleTool("appstore.stop", "停止应用",
		"停止一个正在运行的应用（写入）；confirm 必须等于应用 id", appActionStop)
}

func (m *Module) restartTool() tool.Tool {
	return m.lifecycleTool("appstore.restart", "重启应用",
		"先停止再启动一个正在运行的应用（写入）；confirm 可选但必须等于应用 id", appActionRestart)
}

func (m *Module) lifecycleTool(name, title, desc, action string) tool.Tool {
	return tool.Tool{
		Name: name, Title: title, Desc: desc, Risk: tool.RiskWrite,
		Timeout: appLifecycleTimeout,
		Schema:  lifecycleSchema(action),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := appstoreToolGate(ctx); err != nil {
				return nil, err
			}
			args, err := parseLifecycleArgs(raw)
			if err != nil {
				return nil, err
			}
			return m.runLifecycle(ctx, args, action)
		},
	}
}

func lifecycleSchema(action string) json.RawMessage {
	id := `"id":{"type":"string","minLength":1,"maxLength":128,"description":"应用 id"}`
	confirm := `"confirm":{"type":"string","minLength":1,"maxLength":128,"description":"输入应用 id 确认"}`
	if action == appActionStop {
		return json.RawMessage(`{"type":"object","additionalProperties":false,` +
			`"required":["id","confirm"],"properties":{` + id + `,` + confirm + `}}`)
	}
	return json.RawMessage(`{"type":"object","additionalProperties":false,` +
		`"required":["id"],"properties":{` + id + `,` + confirm + `}}`)
}

func parseLifecycleArgs(raw json.RawMessage) (lifecycleArgs, error) {
	var args lifecycleArgs
	if len(bytes.TrimSpace(raw)) == 0 {
		return args, lifecycleCoded("args_invalid", "id is required")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return args, lifecycleCoded("args_invalid", "invalid arguments: "+err.Error())
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return args, lifecycleCoded("args_invalid", "invalid arguments: trailing JSON value")
	}
	args.ID = strings.TrimSpace(args.ID)
	if args.ID == "" {
		return args, lifecycleCoded("args_invalid", "id is required")
	}
	return args, nil
}

func appstoreToolGate(ctx context.Context) error {
	switch approval.RoleFrom(ctx) {
	case "", "admin":
		return nil
	default:
		return lifecycleCoded(codeAppstoreAdmin, "administrator role required")
	}
}

func (m *Module) runLifecycle(ctx context.Context, args lifecycleArgs, action string) (any, error) {
	if err := checkLifecycleConfirm(args, action); err != nil {
		return nil, err
	}
	mf, rec, err := m.lifecycleState(ctx, args.ID)
	if err != nil {
		return nil, err
	}
	if err := checkLifecycleState(rec, action); err != nil {
		return nil, err
	}
	if action == appActionRestart {
		return m.restartLifecycle(ctx, mf)
	}
	return m.submitLifecycle(ctx, mf, action)
}

func checkLifecycleConfirm(args lifecycleArgs, action string) error {
	confirm := strings.TrimSpace(args.Confirm)
	if action == appActionStop {
		if confirm == "" {
			return lifecycleCoded(codeAppConfirmRequired, "confirm must equal the app id")
		}
		if args.Confirm != args.ID {
			return lifecycleCoded(codeAppConfirmInvalid, "confirm must equal the app id")
		}
		return nil
	}
	if confirm != "" && args.Confirm != args.ID {
		return lifecycleCoded(codeAppConfirmInvalid, "confirm must equal the app id")
	}
	return nil
}

func (m *Module) lifecycleState(ctx context.Context, id string) (manifest.Manifest, state.Record, error) {
	mf, ok, err := m.find(id)
	if err != nil {
		return manifest.Manifest{}, state.Record{}, err
	}
	if !ok {
		return manifest.Manifest{}, state.Record{}, lifecycleCoded("app_not_found", "no manifest for "+id)
	}
	if mf.IsFiles() {
		return manifest.Manifest{}, state.Record{},
			lifecycleCoded(codeNotAService, "kind files has no service to start or stop")
	}
	if m.deps.Jobs == nil {
		return manifest.Manifest{}, state.Record{},
			lifecycleCoded("executor_unavailable", "this panel has no job queue")
	}
	if m.deps.State == nil {
		return manifest.Manifest{}, state.Record{},
			lifecycleCoded(appinstall.CodeNotInstalled, "appstore state is not wired")
	}
	rec, found, err := m.deps.State.Get(ctx, id)
	if err != nil {
		return manifest.Manifest{}, state.Record{}, err
	}
	if !found || rec.State == state.NotInstalled {
		return manifest.Manifest{}, state.Record{},
			lifecycleCoded(appinstall.CodeNotInstalled, id+" is not installed")
	}
	if rec.State == state.Installing || rec.State == state.Removing {
		return manifest.Manifest{}, state.Record{},
			lifecycleCoded(appinstall.CodeBusy, "another operation on "+id+" is in progress")
	}
	return mf, rec, nil
}

func checkLifecycleState(rec state.Record, action string) error {
	switch action {
	case appActionStart:
		if rec.State == state.Running {
			return lifecycleCoded(codeAppAlreadyRunning, "application is already running")
		}
		if rec.State == state.Stopped {
			return nil
		}
	case appActionStop:
		if rec.State == state.Stopped {
			return lifecycleCoded(codeAppAlreadyStopped, "application is already stopped")
		}
		if rec.State == state.Running {
			return nil
		}
	case appActionRestart:
		if rec.State == state.Stopped {
			return lifecycleCoded(codeAppNotRunning, "application is not running")
		}
		if rec.State == state.Running {
			return nil
		}
	}
	return lifecycleCoded(codeAppStateInvalid,
		"application state "+string(rec.State)+" cannot be changed with "+action)
}

func (m *Module) submitLifecycle(ctx context.Context, mf manifest.Manifest, action string) (any, error) {
	kind := jobs.KindAppStart
	if action == appActionStop {
		kind = jobs.KindAppStop
	}
	job, _, err := m.submitLifecycleJob(ctx, mf, kind)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": mf.ID, "action": action, "job": job}, nil
}

func (m *Module) restartLifecycle(ctx context.Context, mf manifest.Manifest) (any, error) {
	stop, _, err := m.submitLifecycleJob(ctx, mf, jobs.KindAppStop)
	if err != nil {
		return nil, err
	}
	if err := m.waitForLifecycleJob(ctx, stop.ID); err != nil {
		return nil, err
	}
	stopped, ok := m.jobByID(ctx, stop.ID)
	if !ok || stopped.Status != jobs.StatusSucceeded {
		msg := "stop job did not succeed"
		if ok && stopped.Message != "" {
			msg += ": " + stopped.Message
		}
		return nil, lifecycleCoded(codeAppRestartFailed, msg)
	}
	start, _, err := m.submitLifecycleJob(ctx, mf, jobs.KindAppStart)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id": mf.ID, "action": appActionRestart, "stop_job": stopped, "job": start,
	}, nil
}

// submitLifecycleJob uses the same app job builder as the HTTP lifecycle path,
// so the agent sees an ordinary app_start/app_stop rather than a new command.
func (m *Module) submitLifecycleJob(ctx context.Context, mf manifest.Manifest, kind jobs.Kind) (jobs.Job, bool, error) {
	if mf.IsFiles() {
		return jobs.Job{}, false,
			lifecycleCoded(codeNotAService, "kind files has no service to start or stop")
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, false,
			lifecycleCoded("executor_unavailable", "this panel has no job queue")
	}
	return m.deps.Jobs.Submit(ctx, m.appJob(mf, kind))
}

func (m *Module) waitForLifecycleJob(ctx context.Context, id string) error {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		if job, ok := m.jobByID(ctx, id); ok && job.Status.Terminal() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (m *Module) jobByID(ctx context.Context, id string) (jobs.Job, bool) {
	if m.deps.Jobs == nil {
		return jobs.Job{}, false
	}
	list, err := m.deps.Jobs.List(ctx, 100)
	if err != nil {
		return jobs.Job{}, false
	}
	for _, job := range list {
		if job.ID == id {
			return job, true
		}
	}
	return jobs.Job{}, false
}
