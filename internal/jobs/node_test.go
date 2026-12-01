package jobs

import (
	"context"
	"testing"

	"saopanel/pkg/protocol"
)

type routingAgent struct {
	fallbackNode string
	strictNode   string
	run          protocol.JobRun
}

func (a *routingAgent) Online() bool { return true }

func (a *routingAgent) RunJob(_ context.Context, run protocol.JobRun,
	_ func(protocol.JobProgress), _ func(protocol.JobLog)) (protocol.JobResult, error) {
	a.fallbackNode = run.NodeID
	return protocol.JobResult{ID: run.ID, OK: true}, nil
}

func (a *routingAgent) RunJobNode(_ context.Context, node string, run protocol.JobRun,
	_ func(protocol.JobProgress), _ func(protocol.JobLog)) (protocol.JobResult, error) {
	a.strictNode, a.run = node, run
	return protocol.JobResult{ID: run.ID, OK: true}, nil
}

func TestSpecNodeSelectorValidation(t *testing.T) {
	cases := []struct {
		node string
		ok   bool
	}{
		{"", true},
		{"local", true},
		{"node-1", true},
		{"*", false},
		{"node/1", false},
		{"node 1", false},
	}
	for _, tc := range cases {
		spec := Spec{Kind: KindProbe, Node: tc.node}
		err := spec.Validate()
		if tc.ok && err != nil {
			t.Fatalf("node %q: %v", tc.node, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("node %q accepted", tc.node)
		}
	}
}

func TestRunAgentJobUsesExplicitNode(t *testing.T) {
	agent := &routingAgent{}
	svc := &Service{}
	res, err := svc.runAgentJob(context.Background(), agent, Job{ID: "j1", Node: "node-2"}, nil, nil)
	if err != nil || !res.OK {
		t.Fatalf("runAgentJob: res=%+v err=%v", res, err)
	}
	if agent.strictNode != "node-2" || agent.fallbackNode != "" {
		t.Fatalf("strict=%q fallback=%q", agent.strictNode, agent.fallbackNode)
	}
	if agent.run.NodeID != "node-2" {
		t.Fatalf("frame node_id=%q", agent.run.NodeID)
	}
}

func TestSpecNodeIsCanonicalized(t *testing.T) {
	spec := Spec{Kind: KindProbe, Node: "  node-1  "}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	if spec.Node != "node-1" {
		t.Fatalf("node = %q", spec.Node)
	}
}

func TestRunAgentJobLocalUsesFallback(t *testing.T) {
	agent := &routingAgent{}
	svc := &Service{}
	if _, err := svc.runAgentJob(context.Background(), agent, Job{ID: "j1", Node: "local"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if agent.strictNode != "" || agent.fallbackNode != "local" {
		t.Fatalf("strict=%q fallback=%q", agent.strictNode, agent.fallbackNode)
	}
}
