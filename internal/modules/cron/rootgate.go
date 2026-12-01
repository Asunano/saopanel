package cron

// The root gate: a task may run as root, but never by accident and never
// because an assistant asked. Two things have to be true at the API edge:
//
//   1. a destructive approval exists, is approved, and is bound to this exact
//      task (tool "cron.root");
//   2. the caller typed the task's name into `confirm`.
//
// The approval is minted by POST /api/cron/tasks/root-approval, which creates
// and immediately approves it for the signed-in administrator. That is still a
// real audit row (created → decided → consumed) and still a deliberate second
// step in the UI; it just does not pretend there is a second human on a
// single-admin box. The AI tools are refused outright: an assistant cannot type
// a name, so it cannot make a root task.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"saopanel/internal/core/approval"
	cronstore "saopanel/internal/cron/store"
)

// Tool names the approval binds to. They are part of the hash, so an approval
// minted for a save cannot be spent on a run.
const (
	ToolRootSave = "cron.root"
	ToolRootRun  = "cron.root.run"
)

// rootConfirmError is a coded 422 the UI can show next to the confirm box.
type rootConfirmError struct{ code, msg string }

func (e *rootConfirmError) Error() string { return e.code + ": " + e.msg }

// Code implements the invoke error interface, so the HTTP layer needs no
// special case for this file.
func (e *rootConfirmError) Code() string { return e.code }

// ErrRootNeedsHuman is the tool-side refusal. It is deliberately not an
// approval prompt: the AI may ask the human to do it, not do it itself.
var ErrRootNeedsHuman = errors.New("root_requires_human: a root task can only be created or changed by a person in the panel")

// rootArgs is the stable payload an approval is bound to. Keeping it in one
// function is what makes save/run binding exact: the hash is over these bytes,
// not over whatever the browser happened to send.
type rootArgs struct {
	Action     string `json:"action"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Expr       string `json:"expr,omitempty"`
	Command    string `json:"command,omitempty"`
	Type       string `json:"type,omitempty"`
	ParamsHash string `json:"params_hash,omitempty"`
	RunAs      string `json:"run_as"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
}

func rootPayload(t cronstore.Task, action string) json.RawMessage {
	params, _ := json.Marshal(t.Params)
	sum := sha256.Sum256(params)
	raw, _ := json.Marshal(rootArgs{
		Action: action, ID: t.ID, Name: t.Name, Expr: t.Expr,
		Command: t.Command, Type: string(t.Type), ParamsHash: fmt.Sprintf("%x", sum),
		RunAs: t.RunAs, TimeoutSec: t.TimeoutSec,
	})
	return raw
}

// mintRootApproval creates and approves the destructive row, then returns its
// nonce. The caller shows the approval id in the UI; the nonce is the secret
// that authorises exactly one save or run.
func (m *Module) mintRootApproval(ctx context.Context, t cronstore.Task, action, actor string) (approval.Approval, error) {
	if m.deps.Approvals == nil {
		return approval.Approval{}, errors.New("approvals are not wired")
	}
	tool := ToolRootSave
	if action == "run" {
		tool = ToolRootRun
	}
	a, err := m.deps.Approvals.Create(ctx, approval.Request{
		Tool: tool, Risk: "destructive", Actor: actor,
		ArgsHash: approval.HashArgs(tool, rootPayload(t, action)),
		Reason:   fmt.Sprintf("run cron task %s as root", t.ID),
	})
	if err != nil {
		return approval.Approval{}, err
	}
	return m.deps.Approvals.Approve(ctx, a.ID, actor)
}

// consumeRootApproval checks the nonce against this exact task and action.
func (m *Module) consumeRootApproval(ctx context.Context, nonce string, t cronstore.Task, action string) error {
	if m.deps.Approvals == nil {
		return errors.New("approvals are not wired")
	}
	tool := ToolRootSave
	if action == "run" {
		tool = ToolRootRun
	}
	if strings.TrimSpace(nonce) == "" {
		return &rootConfirmError{"root_task_needs_approval", "this task runs as root; confirm it in the panel first"}
	}
	_, err := m.deps.Approvals.Consume(ctx, nonce, tool, approval.HashArgs(tool, rootPayload(t, action)))
	if err != nil {
		return err
	}
	return nil
}

// checkRootConfirm implements "type the task name". A trimmed exact match is
// enough: this is a human-speed guard, not a password.
func checkRootConfirm(t cronstore.Task, confirm string) error {
	if t.Name == "" {
		return &rootConfirmError{"root_task_needs_name", "a root task needs a name to confirm"}
	}
	if strings.TrimSpace(confirm) != strings.TrimSpace(t.Name) {
		return &rootConfirmError{"root_task_confirm_mismatch", "type the task name to confirm"}
	}
	return nil
}
