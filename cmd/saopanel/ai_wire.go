package main

// P9-6: the AI module's door to a node's HTTP API, plus its wiring.
//
// The AI surface (chat attachments, executable skills) must not grow a second
// transport: every call goes through the one bff.Client the browser uses, so the
// credential, the read-only mode, the writer lease and the approval signature are
// the same on both paths. This file is the adapter that turns the module's small
// agentlink.Request into a bff.ProxyRequest and back.

import (
	"context"
	"errors"
	"net/http"

	"saopanel/internal/ai/agentlink"
	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	aipkg "saopanel/internal/modules/ai"
)

// aiAgentLink resolves a node address from the hub and sends the call through
// the shared BFF client.
type aiAgentLink struct {
	hub  *nodehub.Hub
	http *bff.Client
}

// Do sends one agent call. An empty node id means "the home node"; a panel with
// no home answers node_required instead of picking the freshest agent.
func (l aiAgentLink) Do(ctx context.Context, nodeID string, req agentlink.Request) (agentlink.Response, error) {
	if l.http == nil || l.hub == nil {
		return agentlink.Response{}, errors.New("agent link: hub or BFF is not wired")
	}
	target := nodeID
	if target == "" {
		home, ok := l.hub.HomeNodeID()
		if !ok {
			return agentlink.Response{}, &agentlink.Failure{Status: http.StatusConflict,
				Code: "node_required", Msg: "没有选择节点，也没有默认节点"}
		}
		target = home
	}
	addr, ok := l.hub.AgentAPIAddr(target)
	if !ok {
		return agentlink.Response{}, &agentlink.Failure{Status: http.StatusConflict,
			Code: "node_offline", Msg: "节点 " + target + " 没有可用的 API 地址"}
	}
	pr := bff.ProxyRequest{
		Method: req.Method, NodeID: target, Path: req.Path, RawQuery: req.Query,
		Header: req.Header, Body: req.Body, BodyBytes: req.BodyBytes,
		Timeout: req.Timeout,
	}
	if req.Approval != nil {
		pr.Approval = &bff.ApprovalRequest{
			NodeID: target, Tool: req.Approval.Tool, Risk: req.Approval.Risk,
			Actor: req.Approval.Actor,
		}
	}
	if pr.Header == nil && len(req.BodyBytes) > 0 {
		pr.Header = http.Header{"Content-Type": []string{"application/json"}}
	}
	resp, err := l.http.Do(ctx, addr, pr)
	if err != nil {
		return agentlink.Response{}, &agentlink.Failure{Status: http.StatusBadGateway,
			Code: "agent_api_unavailable", Msg: err.Error()}
	}
	return agentlink.Response{
		Status: resp.Status, Body: resp.Body, ETag: resp.ETag,
		RetryAfter: resp.RetryAfter, ContentType: resp.ContentType,
	}, nil
}

// wireAIAgentLink installs the link on the AI module. It runs after the hub and
// the BFF exist, like wireAI; a panel without the AI module simply does nothing.
func wireAIAgentLink(reg *registry.Registry, hub *nodehub.Hub, client *bff.Client) {
	mod, ok := reg.Get(aipkg.Name)
	if !ok {
		return
	}
	ai, ok := mod.(*aipkg.Module)
	if !ok {
		return
	}
	ai.SetAgentLink(aiAgentLink{hub: hub, http: client})
}
