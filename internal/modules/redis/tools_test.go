package redis

import (
	"context"
	"encoding/json"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

func TestRedisToolSetAndRisks(t *testing.T) {
	m := New(Deps{})
	want := map[string]tool.Risk{
		"redis.status":  tool.RiskRead,
		"redis.keys":    tool.RiskRead,
		"redis.key":     tool.RiskRead,
		"redis.delete":  tool.RiskDestructive,
		"redis.backup":  tool.RiskWrite,
		"redis.backups": tool.RiskRead,
	}
	seen := map[string]bool{}
	for _, item := range m.Tools() {
		risk, ok := want[item.Name]
		if !ok {
			t.Fatalf("unexpected tool %s", item.Name)
		}
		seen[item.Name] = true
		if item.Risk != risk {
			t.Fatalf("%s risk = %s, want %s", item.Name, item.Risk, risk)
		}
		if len(item.Schema) == 0 || item.Validate == nil || item.Call == nil {
			t.Fatalf("%s is not callable", item.Name)
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("seen = %v", seen)
	}
}

func TestRedisToolRoleGate(t *testing.T) {
	agent := &fakeRedisAgent{reply: func(protocol.RedisManageRequest) (any, error) {
		return protocol.RedisStatus{Version: "7.2.9"}, nil
	}}
	m := New(Deps{})
	m.SetAgent(agent)
	status := findRedisTool(t, m, "redis.status")
	if _, err := status.Call(approval.WithRole(context.Background(), "viewer"), nil); redisctl.CodeOf(err) != protocol.CodeRedisAdminRequired {
		t.Fatalf("viewer error = %v", err)
	}
	if _, err := status.Call(context.Background(), nil); err != nil {
		t.Fatalf("empty role status: %v", err)
	}
}

func TestRedisDeleteNeedsMatchingConfirm(t *testing.T) {
	m := New(Deps{})
	del := findRedisTool(t, m, "redis.delete")
	err := del.Validate(json.RawMessage(`{"key":"session:1","confirm":"session:2"}`))
	if redisctl.CodeOf(err) != protocol.CodeRedisConfirmInvalid {
		t.Fatalf("validate = %v", err)
	}
	_, err = del.Call(context.Background(), json.RawMessage(
		`{"key":"session:1","confirm":"session:2"}`))
	if redisctl.CodeOf(err) != protocol.CodeRedisConfirmInvalid {
		t.Fatalf("call = %v", err)
	}
}

func TestRedisKeyValidation(t *testing.T) {
	m := New(Deps{})
	key := findRedisTool(t, m, "redis.key")
	if err := key.Validate(json.RawMessage(`{"key":""}`)); redisctl.CodeOf(err) != protocol.CodeRedisKeyInvalid {
		t.Fatalf("empty key = %v", err)
	}
	keys := findRedisTool(t, m, "redis.keys")
	long := make([]byte, redisctl.MaxPatternBytes+1)
	for i := range long {
		long[i] = 'a'
	}
	raw, _ := json.Marshal(map[string]string{"match": string(long)})
	if err := keys.Validate(raw); err == nil {
		t.Fatal("oversized match must fail validation")
	}
}

func TestRedisBackupAllowsEmptyAIRole(t *testing.T) {
	agent := &fakeRedisAgent{reply: func(req protocol.RedisManageRequest) (any, error) {
		if req.Action != protocol.RedisActionBackup {
			return nil, nil
		}
		return protocol.RedisBackup{Name: "redis-20261201-120000.rdb", Size: 16}, nil
	}}
	m := New(Deps{})
	m.SetAgent(agent)
	backup := findRedisTool(t, m, "redis.backup")
	out, err := backup.Call(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if item, ok := out.(protocol.RedisBackup); !ok || item.Name == "" {
		t.Fatalf("backup = %#v", out)
	}
}

func findRedisTool(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, item := range m.Tools() {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("tool %s not found", name)
	return tool.Tool{}
}
