package agentcore

// The site's tool surface: the calls the panel makes and the answers it gets.
//
// The tools live apart from the operations they call because the operations
// are about files and nginx, while this file is about the wire: which call is
// which, and how the answer is wrapped.

import (
	"context"
	"encoding/json"

	"saopanel/pkg/protocol"
)

// execSiteTool answers the site tools. The bool says "this call was mine",
// so execTool's switch keeps only what it owns.
func (a *Agent) execSiteTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	switch call.Tool {
	case "site.read":
		res := a.site.Read(ctx)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.stat":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.Stat(req.ID)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.apply":
		var req SiteApplyRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.Apply(ctx, req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.delete":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.Delete(ctx, req.ID)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.archive":
		var req SiteArchiveRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.Archive(ctx, req.ID)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.unarchive":
		var req SiteArchiveRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.Unarchive(ctx, req.ID)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.purgeTrash":
		var req SitePurgeTrashRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.PurgeTrash(ctx, req.ID)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.swapFiles", "site.rollbackSwap", "site.removeRoot":
		return a.execSwapTool(id, call), true
	case "site.webappStage":
		var req SiteWebAppRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.StageWebApp(req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.webappRemove":
		var req SiteWebAppRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.RemoveWebAppRoot(req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.certIssue", "site.certRenew", "site.reload":
		return a.execCertTool(ctx, id, call), true
	}
	return protocol.Frame{}, false
}

func (a *Agent) execCertTool(ctx context.Context, id string, call *protocol.ToolCall) protocol.Frame {
	if call.Tool == "site.reload" {
		res := a.site.Reload(ctx)
		return siteFrame(id, res.OK, res.Code, res.Msg, res)
	}
	var req SiteCertRequest
	if err := json.Unmarshal(call.Args, &req); err != nil {
		return siteFrame(id, false, "args_invalid", err.Error(), nil)
	}
	res := a.site.IssueCertificate(ctx, req)
	return siteFrame(id, res.OK, res.Code, res.Msg, res)
}

// siteFrame wraps a site result in the tool envelope.
func siteFrame(id string, ok bool, code, msg string, data any) protocol.Frame {
	raw, err := json.Marshal(data)
	if err != nil {
		return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
			OK: false, Code: "internal", Msg: err.Error()}}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: ok, Code: code, Msg: msg, Data: raw}}
}
