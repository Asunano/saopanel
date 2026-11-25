package agentcore

// The Web App tool cases: stage a prepared payload into a site root, and
// remove a root this feature installed.

import (
	"encoding/json"

	"saopanel/pkg/protocol"
)

func (a *Agent) execWebAppTool(id string, call *protocol.ToolCall) protocol.Frame {
	var req SiteWebAppRequest
	if err := json.Unmarshal(call.Args, &req); err != nil {
		return siteFrame(id, false, "args_invalid", err.Error(), nil)
	}
	if call.Tool == "site.webappStage" {
		res := a.site.StageWebApp(req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res)
	}
	res := a.site.RemoveWebAppRoot(req)
	return siteFrame(id, res.OK, res.Code, res.Msg, res)
}
