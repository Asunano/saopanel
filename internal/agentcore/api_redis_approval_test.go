package agentcore

import (
	"net/http"
	"testing"

	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

type redisApprovalCase struct {
	name, method, target string
	body                 []byte
	tool, risk           string
}

var redisApprovalCases = []redisApprovalCase{
	{
		name: "create key", method: http.MethodPost, target: apiPathRedisKeys,
		body: []byte(`{"key":"k","type":"string","ttl_seconds":0,"value":"v"}`),
		tool: apiToolRedisKeyWrite, risk: apiApprovalRiskWrite,
	},
	{
		name: "update key", method: http.MethodPut, target: apiPathRedisKeys + "?db=1",
		body: []byte(`{"key":"k","type":"list","ttl_seconds":0,"list":["a"]}`),
		tool: apiToolRedisKeyWrite, risk: apiApprovalRiskWrite,
	},
	{
		name: "delete keys", method: http.MethodPost, target: apiPathRedisKeysDelete,
		body: []byte(`{"keys":["a"],"confirm":"DELETE"}`),
		tool: apiToolRedisKeyDelete, risk: apiApprovalRiskDestructive,
	},
	{
		name: "expire keys", method: http.MethodPost, target: apiPathRedisKeysExpire + "?db=2",
		body: []byte(`{"keys":["a"],"ttl_seconds":60}`),
		tool: apiToolRedisKeyWrite, risk: apiApprovalRiskWrite,
	},
	{
		name: "flush", method: http.MethodPost, target: apiPathRedisFlush + "?db=3",
		body: []byte(`{"confirm":"FLUSHDB"}`),
		tool: apiToolRedisFlush, risk: apiApprovalRiskDestructive,
	},
	{
		name: "create backup", method: http.MethodPost, target: apiPathRedisBackups,
		body: []byte(`{}`), tool: apiToolRedisBackup, risk: apiApprovalRiskWrite,
	},
	{
		name: "delete backup", method: http.MethodDelete,
		target: apiPathRedisBackups + "/redis-20260101-000000.rdb?confirm=redis-20260101-000000.rdb",
		tool:   apiToolRedisBackupDelete, risk: apiApprovalRiskDestructive,
	},
	{
		name: "create connection", method: http.MethodPost, target: apiPathRedisConnections,
		body: []byte(`{"id":"c1","name":"prod","host":"127.0.0.1","port":6379}`),
		tool: apiToolRedisConnectionWrite, risk: apiApprovalRiskWrite,
	},
	{
		name: "delete connection", method: http.MethodDelete,
		target: apiPathRedisConnections + "/c1?confirm=c1",
		tool:   apiToolRedisConnectionDelete, risk: apiApprovalRiskDestructive,
	},
}

func newRedisApprovalFixture(t *testing.T) (*approvalFixture, *apiRedisManager) {
	t.Helper()
	fx := newApprovalFixture(t)
	mgr := &apiRedisManager{}
	fx.s.redis = mgr
	return fx, mgr
}

func (fx *approvalFixture) mintRedis(t *testing.T, tc redisApprovalCase) string {
	t.Helper()
	return fx.mint(t, tc.tool, tc.method, tc.target, tc.body, func(c *approvaltoken.Claims) {
		c.Risk = tc.risk
	})
}

func TestAPIRedisApprovalRoutesAccepted(t *testing.T) {
	for _, tc := range redisApprovalCases {
		t.Run(tc.name, func(t *testing.T) {
			fx, mgr := newRedisApprovalFixture(t)
			token := fx.mintRedis(t, tc)
			rec := fx.do(t, tc.method, tc.target, tc.body, token)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			if mgr.calls != 1 {
				t.Fatalf("manager calls = %d, want 1", mgr.calls)
			}
			if row := fx.lastConsumed(t); row.tool != tc.tool {
				t.Fatalf("consumed tool = %q, want %q", row.tool, tc.tool)
			}
		})
	}
}

func TestAPIRedisApprovalMissingToken(t *testing.T) {
	for _, tc := range redisApprovalCases {
		t.Run(tc.name, func(t *testing.T) {
			fx, mgr := newRedisApprovalFixture(t)
			rec := fx.do(t, tc.method, tc.target, tc.body, "")
			wantAPIError(t, rec, http.StatusForbidden, codeApprovalRequired)
			if mgr.calls != 0 || fx.consumedCount(t) != 0 {
				t.Fatalf("calls=%d consumed=%d", mgr.calls, fx.consumedCount(t))
			}
		})
	}
}

func TestAPIRedisApprovalConfirmBeforeConsume(t *testing.T) {
	cases := []struct {
		name, method, target string
		body                 []byte
		tool                 string
	}{
		{"delete keys", http.MethodPost, apiPathRedisKeysDelete,
			[]byte(`{"keys":["a"],"confirm":"NOPE"}`), apiToolRedisKeyDelete},
		{"flush", http.MethodPost, apiPathRedisFlush,
			[]byte(`{"confirm":"FLUSHALL"}`), apiToolRedisFlush},
		{"delete backup", http.MethodDelete,
			apiPathRedisBackups + "/redis-20260101-000000.rdb?confirm=wrong",
			nil, apiToolRedisBackupDelete},
		{"delete connection", http.MethodDelete,
			apiPathRedisConnections + "/c1?confirm=wrong",
			nil, apiToolRedisConnectionDelete},
		{"delete connection missing confirm", http.MethodDelete,
			apiPathRedisConnections + "/c1",
			nil, apiToolRedisConnectionDelete},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, mgr := newRedisApprovalFixture(t)
			token := fx.mint(t, tc.tool, tc.method, tc.target, tc.body,
				func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
			rec := fx.do(t, tc.method, tc.target, tc.body, token)
			wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeRedisConfirmInvalid)
			if mgr.calls != 0 || fx.consumedCount(t) != 0 {
				t.Fatalf("calls=%d consumed=%d", mgr.calls, fx.consumedCount(t))
			}
		})
	}
}

func TestAPIRedisApprovalToolAndRiskBinding(t *testing.T) {
	fx, mgr := newRedisApprovalFixture(t)
	tc := redisApprovalCases[2] // delete keys (destructive)
	token := fx.mint(t, apiToolRedisKeyWrite, tc.method, tc.target, tc.body, nil)
	rec := fx.do(t, tc.method, tc.target, tc.body, token)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalToolMismatch)
	if mgr.calls != 0 || fx.consumedCount(t) != 0 {
		t.Fatalf("wrong tool consumed or ran: calls=%d consumed=%d", mgr.calls, fx.consumedCount(t))
	}

	// A destructive call presented as a write-risk token is refused before
	// the confirm check runs and the token is not consumed.
	token = fx.mint(t, tc.tool, tc.method, tc.target, tc.body, nil)
	rec = fx.do(t, tc.method, tc.target, tc.body, token)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRiskMismatch)
	if mgr.calls != 0 || fx.consumedCount(t) != 0 {
		t.Fatalf("wrong risk consumed or ran: calls=%d consumed=%d", mgr.calls, fx.consumedCount(t))
	}

	// A write route rejects a destructive token the same way.
	create := redisApprovalCases[0]
	token = fx.mint(t, create.tool, create.method, create.target, create.body,
		func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive })
	rec = fx.do(t, create.method, create.target, create.body, token)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRiskMismatch)
	if mgr.calls != 0 || fx.consumedCount(t) != 0 {
		t.Fatalf("destructive token ran write: calls=%d consumed=%d", mgr.calls, fx.consumedCount(t))
	}
}

func TestAPIRedisApprovalToolRiskTable(t *testing.T) {
	want := map[string]string{
		apiToolRedisKeyWrite:         apiApprovalRiskWrite,
		apiToolRedisKeyDelete:        apiApprovalRiskDestructive,
		apiToolRedisFlush:            apiApprovalRiskDestructive,
		apiToolRedisBackup:           apiApprovalRiskWrite,
		apiToolRedisBackupDelete:     apiApprovalRiskDestructive,
		apiToolRedisConnectionWrite:  apiApprovalRiskWrite,
		apiToolRedisConnectionDelete: apiApprovalRiskDestructive,
	}
	for tool, risk := range want {
		if got := toolRisk(tool); got != risk {
			t.Fatalf("toolRisk(%q) = %q, want %q", tool, got, risk)
		}
	}
	if writeToolMethod[apiToolRedisKeyDelete] != http.MethodPost ||
		writeToolMethod[apiToolRedisFlush] != http.MethodPost ||
		writeToolMethod[apiToolRedisBackup] != http.MethodPost ||
		writeToolMethod[apiToolRedisBackupDelete] != http.MethodDelete ||
		writeToolMethod[apiToolRedisConnectionWrite] != http.MethodPost ||
		writeToolMethod[apiToolRedisConnectionDelete] != http.MethodDelete {
		t.Fatal("redis writeToolMethod table drifted")
	}
}
