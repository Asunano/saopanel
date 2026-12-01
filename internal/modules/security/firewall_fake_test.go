package security

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"saopanel/pkg/protocol"
)

const testFirewallChangeID = "0011223344556677"

type fakeFirewallAgent struct {
	requests []protocol.FirewallRequest
	fn       func(protocol.FirewallRequest) (protocol.FirewallResult, error)
}

func (f *fakeFirewallAgent) Call(_ context.Context, name string, raw json.RawMessage) (string, json.RawMessage, error) {
	if name != firewallTool {
		return "", nil, errors.New("unexpected tool " + name)
	}
	var req protocol.FirewallRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", nil, err
	}
	f.requests = append(f.requests, req)
	if f.fn != nil {
		res, err := f.fn(req)
		if err != nil {
			return "node-1", nil, err
		}
		out, _ := json.Marshal(res)
		return "node-1", out, nil
	}
	res, err := f.defaultResult(req)
	if err != nil {
		return "node-1", nil, err
	}
	out, _ := json.Marshal(res)
	return "node-1", out, nil
}

func (f *fakeFirewallAgent) defaultResult(req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	switch req.Op {
	case protocol.FirewallOpInspect:
		return firewallInspectFixture(), nil
	case protocol.FirewallOpGet:
		return firewallAppliedFixture(now), nil
	case protocol.FirewallOpUndo:
		return firewallCancelledFixture(), nil
	case protocol.FirewallOpPlan:
		return firewallPlanFixture(req)
	case protocol.FirewallOpSchedule:
		return firewallScheduleFixture(req, now)
	default:
		return protocol.FirewallResult{}, errors.New("unknown op")
	}
}

func firewallInspectFixture() protocol.FirewallResult {
	return protocol.FirewallResult{
		Available: true, Hostname: "test-host", Backend: "ufw", Active: true,
		Rules: []protocol.FirewallManagedRule{{
			Number: 2, ID: "abcdefabcdefabcd", Action: "allow",
			Proto: "tcp", Port: 443, Source: "any", Direction: "IN",
		}},
	}
}

func firewallAppliedFixture(now time.Time) protocol.FirewallResult {
	applied := now
	return protocol.FirewallResult{
		Available: true, Hostname: "test-host",
		Change: &protocol.FirewallChange{
			ID: testFirewallChangeID, Rule: firewallRuleForTests(),
			Status: protocol.FirewallStatusApplied, CreatedAt: now,
			EffectiveAt: now.Add(60 * time.Second), UndoDeadline: now.Add(60 * time.Second),
			AppliedAt: &applied, GuardPorts: []int{8080},
		},
	}
}

func firewallCancelledFixture() protocol.FirewallResult {
	return protocol.FirewallResult{
		Available: true, Hostname: "test-host",
		Change: &protocol.FirewallChange{
			ID: testFirewallChangeID, Rule: firewallRuleForTests(),
			Status:     protocol.FirewallStatusCancelled,
			GuardPorts: []int{8080}, Steps: []string{"cancelled"},
		},
	}
}

func firewallPlanFixture(req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	if req.Rule == nil {
		return protocol.FirewallResult{}, errors.New("missing rule")
	}
	return protocol.FirewallResult{
		Available: true, Hostname: "test-host", Backend: "ufw", Active: true,
		Plan: &protocol.FirewallPlan{
			Hostname: "test-host", Backend: "ufw", Rule: *req.Rule,
			GuardPorts: req.GuardPorts,
			Steps:      []string{"preview"},
		},
	}, nil
}

func firewallScheduleFixture(req protocol.FirewallRequest, now time.Time) (protocol.FirewallResult, error) {
	if req.Rule == nil {
		return protocol.FirewallResult{}, errors.New("missing rule")
	}
	return protocol.FirewallResult{
		Available: true, Hostname: "test-host", Backend: "ufw", Active: true,
		Change: &protocol.FirewallChange{
			ID: testFirewallChangeID, Rule: *req.Rule,
			Status: protocol.FirewallStatusPending, CreatedAt: now,
			EffectiveAt:  now.Add(60 * time.Second),
			UndoDeadline: now.Add(60 * time.Second),
			GuardPorts:   req.GuardPorts, Steps: []string{"scheduled"},
		},
	}, nil
}

func firewallRuleForTests() protocol.FirewallRule {
	return protocol.FirewallRule{
		ID: "0123456789abcdef", Action: "allow", Proto: "tcp",
		Port: 443, Source: "any",
	}
}
