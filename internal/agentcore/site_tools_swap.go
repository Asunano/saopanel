package agentcore

// The file-swap half of backup restore/clone. It lives apart from the main site
// tool switch so that switch stays inside the function budget.

import (
	"encoding/json"

	"saopanel/pkg/protocol"
)

func (a *Agent) execSwapTool(id string, call *protocol.ToolCall) protocol.Frame {
	switch call.Tool {
	case "site.swapFiles":
		var req SiteSwapRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil)
		}
		res := a.site.SwapFiles(req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res)
	case "site.rollbackSwap":
		var req SiteRollbackSwapRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil)
		}
		res := a.site.RollbackSwap(req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res)
	default:
		var req SiteRemoveRootRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil)
		}
		res := a.site.RemoveRoot(req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res)
	}
}
