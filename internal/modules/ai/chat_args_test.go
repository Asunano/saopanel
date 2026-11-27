package ai

import (
	"strings"
	"testing"
)

func hasEvent(evs []event, name string) bool {
	for _, e := range evs {
		if e.Name == name {
			return true
		}
	}
	return false
}

// The approval frame must carry the whole argument blob. The card may preview
// 400 bytes, but the human's modal must show what will run.
func TestApprovalFrameCarriesFullArgs(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("x", 1200)
	args := `{"path":"` + dir + `/demo.txt","content":"` + content + `"}`
	model := newModel(t, toolCall("call_1", "file.write", args), text("done"))
	h := newHarnessAt(t, dir, model, nil)

	_, body := h.post(t, "/chat", `{"message":"写长内容"}`)
	evs := events(t, body)
	var asked struct {
		Args      string `json:"args"`
		ArgsBytes int    `json:"args_bytes"`
	}
	decodeInto(t, find(t, evs, "approval_required"), &asked)
	if len(asked.Args) <= 400 || asked.Args != args {
		t.Fatalf("approval args were shortened: %d bytes (full %d)", len(asked.Args), len(args))
	}
	if asked.ArgsBytes != len(args) {
		t.Fatalf("args_bytes = %d, want %d", asked.ArgsBytes, len(args))
	}
}

// A blob over the approval budget is refused before an approval row exists:
// the model is told to split it, and the UI can never approve an invisible tail.
func TestOversizeApprovalArgsAreRefused(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("y", 20000)
	args := `{"path":"` + dir + `/demo.txt","content":"` + content + `"}`
	model := newModel(t, toolCall("call_1", "file.write", args), text("split it"))
	h := newHarnessAt(t, dir, model, nil)

	_, body := h.post(t, "/chat", `{"message":"写超大内容"}`)
	evs := events(t, body)
	if hasEvent(evs, "approval_required") {
		t.Fatalf("an oversized call reached approval: %s", body)
	}
	var result struct {
		OK      bool   `json:"ok"`
		Summary string `json:"summary"`
	}
	decodeInto(t, find(t, evs, "tool_result"), &result)
	if result.OK || !strings.Contains(result.Summary, "approval_args_too_large") {
		t.Fatalf("tool_result = %+v, want an args-too-large refusal", result)
	}
	if h.mod.ran != 0 {
		t.Fatal("an oversized write ran")
	}
}
