package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	aidocs "saopanel/internal/ai/docs"
	"saopanel/internal/core/approval"
	"saopanel/pkg/tool"
)

type docsToolError struct {
	code string
	msg  string
}

func (e *docsToolError) Error() string { return e.msg }
func (e *docsToolError) Code() string  { return e.code }

func deniedTool() error {
	return &docsToolError{code: "permission_denied", msg: "administrator role required"}
}

func unavailableTool() error {
	return &docsToolError{code: "docs_unavailable", msg: "项目文档存储尚未接线"}
}

func (m *Module) docTools() []tool.Tool {
	return []tool.Tool{
		{
			Name: "docs.list", Title: "列出项目文档", Risk: tool.RiskRead, Idempotent: true,
			Desc: "按节点、站点或状态列出任务看板中的项目文档",
			Schema: json.RawMessage(`{"type":"object","properties":{
				"node_id":{"type":"string"},"site_id":{"type":"string"},
				"status":{"type":"string","enum":["active","blocked","done"]},
				"limit":{"type":"integer"}}}`),
			Call: m.docsList,
		},
		{
			Name: "docs.read", Title: "读取项目文档", Risk: tool.RiskRead, Idempotent: true,
			Desc: "读取一个项目文档的目标、步骤、状态和阻塞",
			Schema: json.RawMessage(`{"type":"object","required":["id"],
				"properties":{"id":{"type":"string"}}}`),
			Call: m.docsRead,
		},
		{
			Name: "docs.write", Title: "写入项目文档", Risk: tool.RiskWrite,
			Desc: "新建或更新项目文档；step 会追加到步骤时间线",
			Schema: json.RawMessage(`{"type":"object","properties":{
				"id":{"type":"string"},"node_id":{"type":"string"},"site_id":{"type":"string"},
				"title":{"type":"string"},"goal":{"type":"string"},
				"status":{"type":"string","enum":["active","blocked","done"]},
				"blockers":{"type":"string"},"conv_id":{"type":"string"},
				"step":{"type":"object","properties":{"title":{"type":"string"},
					"result":{"type":"string"},"duration_ms":{"type":"integer"}}}}}`),
			Call: m.docsWrite,
		},
	}
}

func (m *Module) planTools() []tool.Tool {
	return []tool.Tool{{
		Name: "plan.update", Title: "更新执行计划", Risk: tool.RiskWrite, Idempotent: true,
		Desc: "更新任务状态/阻塞，并追加一条带时间与耗时的步骤",
		Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{
			"id":{"type":"string"},"status":{"type":"string","enum":["active","blocked","done"]},
			"blockers":{"type":"string"},
			"step":{"type":"object","properties":{"title":{"type":"string"},
				"result":{"type":"string"},"duration_ms":{"type":"integer"}}}}}`),
		Call: m.planUpdate,
	}}
}

func (m *Module) docsList(ctx context.Context, raw json.RawMessage) (any, error) {
	if !allowedRole(ctx) {
		return nil, deniedTool()
	}
	if m.docs == nil {
		return nil, unavailableTool()
	}
	var in struct {
		NodeID string `json:"node_id"`
		SiteID string `json:"site_id"`
		Status string `json:"status"`
		Limit  int    `json:"limit"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, &docsToolError{code: "args_invalid", msg: err.Error()}
		}
	}
	list, err := m.docs.List(ctx, aidocs.Filter{
		NodeID: in.NodeID, SiteID: in.SiteID, Status: aidocs.Status(in.Status), Limit: in.Limit,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"documents": list}, nil
}

func (m *Module) docsRead(ctx context.Context, raw json.RawMessage) (any, error) {
	if !allowedRole(ctx) {
		return nil, deniedTool()
	}
	if m.docs == nil {
		return nil, unavailableTool()
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || strings.TrimSpace(in.ID) == "" {
		return nil, &docsToolError{code: "args_invalid", msg: "id is required"}
	}
	d, err := m.docs.Get(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (m *Module) docsWrite(ctx context.Context, raw json.RawMessage) (any, error) {
	if !allowedRole(ctx) {
		return nil, deniedTool()
	}
	if m.docs == nil {
		return nil, unavailableTool()
	}
	var in struct {
		ID       string       `json:"id"`
		NodeID   string       `json:"node_id"`
		SiteID   string       `json:"site_id"`
		Title    string       `json:"title"`
		Goal     string       `json:"goal"`
		Status   string       `json:"status"`
		Blockers *string      `json:"blockers"`
		ConvID   string       `json:"conv_id"`
		Step     *aidocs.Step `json:"step"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, &docsToolError{code: "args_invalid", msg: err.Error()}
	}
	if strings.TrimSpace(in.ID) == "" {
		d, err := m.docs.Create(ctx, aidocs.CreateInput{
			NodeID: in.NodeID, SiteID: in.SiteID, Title: in.Title, Goal: in.Goal,
			Status: aidocs.Status(in.Status), Blockers: strValue(in.Blockers), ConvID: in.ConvID,
			Step: in.Step,
		})
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	status, err := patchStatus(in.Status)
	if err != nil {
		return nil, err
	}
	p := aidocs.Patch{
		Step: in.Step, Status: status,
	}
	setString(&p.NodeID, in.NodeID)
	setString(&p.SiteID, in.SiteID)
	setString(&p.Title, in.Title)
	setString(&p.Goal, in.Goal)
	p.Blockers = in.Blockers
	setString(&p.ConvID, in.ConvID)
	d, err := m.docs.Update(ctx, strings.TrimSpace(in.ID), p)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (m *Module) planUpdate(ctx context.Context, raw json.RawMessage) (any, error) {
	if !allowedRole(ctx) {
		return nil, deniedTool()
	}
	if m.docs == nil {
		return nil, unavailableTool()
	}
	var in struct {
		ID       string       `json:"id"`
		Status   string       `json:"status"`
		Blockers *string      `json:"blockers"`
		Step     *aidocs.Step `json:"step"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || strings.TrimSpace(in.ID) == "" {
		return nil, &docsToolError{code: "args_invalid", msg: "id is required"}
	}
	status, err := patchStatus(in.Status)
	if err != nil {
		return nil, err
	}
	p := aidocs.Patch{Status: status, Step: in.Step, Blockers: in.Blockers}
	d, err := m.docs.Update(ctx, strings.TrimSpace(in.ID), p)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func allowedRole(ctx context.Context) bool {
	role := approval.RoleFrom(ctx)
	return role == "" || role == "admin"
}

func patchStatus(raw string) (*aidocs.Status, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	s := aidocs.Status(raw)
	switch s {
	case aidocs.Active, aidocs.Blocked, aidocs.Done:
		return &s, nil
	default:
		return nil, &docsToolError{code: "args_invalid",
			msg: fmt.Sprintf("status must be active, blocked or done (got %q)", raw)}
	}
}

func setString(dst **string, value string) {
	if value != "" {
		*dst = &value
	}
}

func strValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
