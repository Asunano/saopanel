package ai

// F4: the browser's save must not blank the model and the provider.
//
// The SPA puts its own snapshot of the transcript, and a chat whose provider
// was not picked sends two empty strings. The conversation would lose the name
// the sidebar shows, so the stored columns survive an empty value.

import (
	"net/http"
	"strings"
	"testing"
)

// putConversation saves a transcript the way the browser does.
func putConversation(t *testing.T, h *harness, id, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, h.srv.URL+"/conversations/"+id,
		strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		raw = append(raw, buf[:n]...)
		if err != nil {
			break
		}
	}
	return resp.StatusCode, string(raw)
}

// TestBrowserSaveKeepsModelAndProvider is F4: an empty model or provider in
// the browser's PUT keeps the stored columns.
func TestBrowserSaveKeepsModelAndProvider(t *testing.T) {
	model := newModel(t, text("ok"))
	h, _ := newHistoryHarness(t, model)

	status, body := putConversation(t, h, "sess_cols",
		`{"title":"巡检","model":"claude-x","provider":"p1","items":[{"id":1,"role":"user","text":"巡检"}]}`)
	if status != http.StatusOK {
		t.Fatalf("first save = %d body = %s", status, body)
	}

	// The browser's next save carries no model and no provider.
	status, body = putConversation(t, h, "sess_cols",
		`{"title":"巡检","model":"","provider":"","items":[{"id":1,"role":"user","text":"巡检"}]}`)
	if status != http.StatusOK {
		t.Fatalf("second save = %d body = %s", status, body)
	}

	conv := conversation(t, h, "sess_cols")
	if conv.Model != "claude-x" || conv.Provider != "p1" {
		t.Fatalf("model/provider = %q/%q, want the stored ones kept", conv.Model, conv.Provider)
	}

	// A save that names another model replaces it.
	status, body = putConversation(t, h, "sess_cols",
		`{"title":"巡检","model":"gpt","provider":"p2","items":[{"id":1,"role":"user","text":"巡检"}]}`)
	if status != http.StatusOK {
		t.Fatalf("third save = %d body = %s", status, body)
	}
	conv = conversation(t, h, "sess_cols")
	if conv.Model != "gpt" || conv.Provider != "p2" {
		t.Fatalf("model/provider = %q/%q, want the new ones", conv.Model, conv.Provider)
	}
}
