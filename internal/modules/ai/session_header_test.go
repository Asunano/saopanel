package ai

// The session header lets a browser that reloads mid-answer learn which
// conversation the stream belongs to before the final done frame arrives.

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func postResponse(t *testing.T, url, body string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp, string(raw)
}

func TestChatResponseCarriesSessionHeader(t *testing.T) {
	h := newHarness(t, newModel(t, text("你好"), text("又来了")), nil)

	resp, body := postResponse(t, h.srv.URL+"/chat", `{"message":"你好"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d body = %s", resp.StatusCode, body)
	}
	sid := doneSession(t, events(t, body))
	if sid == "" {
		t.Fatalf("done frame carried no session_id: %s", body)
	}
	if got := resp.Header.Get("X-AI-Session"); got != sid {
		t.Fatalf("X-AI-Session = %q, want done session_id %q", got, sid)
	}

	// A turn on the same conversation echoes the caller's id.
	resp, body = postResponse(t, h.srv.URL+"/chat", `{"message":"继续","session_id":"`+sid+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second chat status = %d body = %s", resp.StatusCode, body)
	}
	if got := doneSession(t, events(t, body)); got != sid {
		t.Fatalf("second done session_id = %q, want %q", got, sid)
	}
	if got := resp.Header.Get("X-AI-Session"); got != sid {
		t.Fatalf("second X-AI-Session = %q, want %q", got, sid)
	}
}

func TestApproveResponseCarriesSessionHeader(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")),
		text("写好了"))
	h := newHarnessAt(t, dir, model, nil)

	resp, body := postResponse(t, h.srv.URL+"/chat", `{"message":"写一个文件"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d body = %s", resp.StatusCode, body)
	}
	sid := doneSession(t, events(t, body))
	if got := resp.Header.Get("X-AI-Session"); got != sid {
		t.Fatalf("chat X-AI-Session = %q, want %q", got, sid)
	}
	id := approvalID(t, events(t, body))

	resp, body = postResponse(t, h.srv.URL+"/approve",
		`{"approval_id":"`+id+`","decision":"approve"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve status = %d body = %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("X-AI-Session"); got != sid {
		t.Fatalf("approve X-AI-Session = %q, want %q", got, sid)
	}
	// An unresolved approval must not emit an empty header.
	resp, _ = postResponse(t, h.srv.URL+"/approve", `{"approval_id":"unknown","decision":"approve"}`)
	if got := resp.Header.Get("X-AI-Session"); got != "" {
		t.Fatalf("unknown approval X-AI-Session = %q, want empty", got)
	}
}
