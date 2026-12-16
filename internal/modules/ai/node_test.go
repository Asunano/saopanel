package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/sse"
)

type staticNodes []nodehub.NodeView

func (s staticNodes) List() []nodehub.NodeView { return s }

// nodeLoop records the node selector the HTTP layer put on the turn context.
type nodeLoop struct {
	seen string
	has  bool
}

func (l *nodeLoop) Turn(ctx context.Context, sessionID string, _ ailp.TurnInput,
	emit ailp.Emitter) (ailp.TurnResult, error) {
	l.seen, l.has = nodehub.NodeIDFromContext(ctx)
	emit(ailp.EventDone, map[string]any{"finish_reason": "stop", "session_id": sessionID})
	return ailp.TurnResult{SessionID: sessionID}, nil
}

func (*nodeLoop) Resume(context.Context, string, string, string, ailp.Emitter) (ailp.TurnResult, error) {
	return ailp.TurnResult{}, nil
}

type nodeResponse struct {
	Error struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	} `json:"error"`
}

func nodeServer(t *testing.T, nodes NodeLister) (*httptest.Server, *nodeLoop) {
	t.Helper()
	loop := &nodeLoop{}
	mod := New(Deps{Streams: sse.NewHub(), Loop: loop, Nodes: nodes})
	srv := httptest.NewServer(mod.HTTP())
	t.Cleanup(srv.Close)
	return srv, loop
}

func postChat(t *testing.T, srv *httptest.Server, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(srv.URL+"/chat", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post chat: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, string(raw)
}

func decodeNodeError(t *testing.T, raw string) nodeResponse {
	t.Helper()
	var out nodeResponse
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return out
}

func TestChatRejectsInvalidNodeSelector(t *testing.T) {
	srv, _ := nodeServer(t, staticNodes{{ID: "node-a", Status: "online"}})
	for _, selector := range []string{"*", "  "} {
		status, raw := postChat(t, srv, `{"message":"hi","node_id":"`+selector+`"}`)
		if status != http.StatusUnprocessableEntity {
			t.Fatalf("%q: status = %d body = %s", selector, status, raw)
		}
		if got := decodeNodeError(t, raw).Error.Code; got != "args_invalid" {
			t.Fatalf("%q: code = %q", selector, got)
		}
	}
}

func TestChatRejectsUnknownNode(t *testing.T) {
	srv, _ := nodeServer(t, staticNodes{{ID: "node-a", Status: "online"}})
	status, raw := postChat(t, srv, `{"message":"hi","node_id":"ghost"}`)
	if status != http.StatusNotFound {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	if got := decodeNodeError(t, raw).Error.Code; got != "node_not_found" {
		t.Fatalf("code = %q", got)
	}
}

func TestChatRejectsOfflineNode(t *testing.T) {
	srv, _ := nodeServer(t, staticNodes{{ID: "node-b", Status: "offline"}})
	status, raw := postChat(t, srv, `{"message":"hi","node_id":"node-b"}`)
	if status != http.StatusConflict {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	if got := decodeNodeError(t, raw).Error.Code; got != "node_offline" {
		t.Fatalf("code = %q", got)
	}
}

func TestChatBindsOnlineNodeToTurnContext(t *testing.T) {
	srv, loop := nodeServer(t, staticNodes{{ID: "node-a", Status: "online"}})
	status, raw := postChat(t, srv, `{"message":"hi","node_id":"node-a"}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	if !loop.has || loop.seen != "node-a" {
		t.Fatalf("loop saw node %q (has=%v)", loop.seen, loop.has)
	}
}

func TestChatWithoutNodeKeepsFallback(t *testing.T) {
	srv, loop := nodeServer(t, staticNodes{{ID: "node-a", Status: "online"}})
	status, raw := postChat(t, srv, `{"message":"hi"}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	if loop.has {
		t.Fatalf("fallback turn carried node %q", loop.seen)
	}
}

func TestChatExplicitNodeNeedsWiredHub(t *testing.T) {
	srv, _ := nodeServer(t, nil)
	status, raw := postChat(t, srv, `{"message":"hi","node_id":"node-a"}`)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	if got := decodeNodeError(t, raw).Error.Code; got != "node_hub_unavailable" {
		t.Fatalf("code = %q", got)
	}
}
