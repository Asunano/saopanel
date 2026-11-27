package loop

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	aitools "saopanel/internal/ai/tools"
)

// TestDefaultLimitsLeaveRoomForLongTasks pins the fix for the 16-call/20-call
// ceiling: an inventory that reads a host, its sites and database must not be
// mistaken for an attack, and a 90s turn must not cut off a legitimate sweep.
func TestDefaultLimitsLeaveRoomForLongTasks(t *testing.T) {
	l := DefaultLimits()
	if l.PerTurn < 100 || l.PerSession < l.PerTurn {
		t.Fatalf("tool-call budget = %d/%d, want at least 100 per turn and a larger session budget", l.PerTurn, l.PerSession)
	}
	if l.Turn < 5*time.Minute {
		t.Fatalf("turn budget = %v, want at least 5 minutes", l.Turn)
	}
	if l.ContextChars < 200*1024 {
		t.Fatalf("context budget = %d chars, want at least 200KB", l.ContextChars)
	}
	if maxExtraTurnCalls < 128 || maxGrantPerRequest < 64 {
		t.Fatalf("extra-call budget = %d/%d, want at least 128/64", maxExtraTurnCalls, maxGrantPerRequest)
	}
}

// TestEveryExtraGrantHasARequestTool: the model must be able to ask before the
// base budget ends, and the model-round ceiling must cover the full tool budget.
func TestExtraCallGrantIsBounded(t *testing.T) {
	r := &Runner{limits: DefaultLimits()}
	s := &Session{}
	if got, err := r.grantMoreCalls(s, 128); err != nil || got != 128 {
		t.Fatalf("first grant = %d, %v", got, err)
	}
	if got, err := r.grantMoreCalls(s, 128); err != nil || got != 128 {
		t.Fatalf("second grant = %d, %v", got, err)
	}
	if got, err := r.grantMoreCalls(s, 128); err != nil || got != 128 {
		t.Fatalf("third grant = %d, %v", got, err)
	}
	if _, err := r.grantMoreCalls(s, 128); err == nil {
		t.Fatal("fourth grant should hit the 384-call ceiling")
	}
	if maxModelCalls < r.limits.PerTurn+maxExtraTurnCalls {
		t.Fatalf("model rounds = %d, want at least %d", maxModelCalls, r.limits.PerTurn+maxExtraTurnCalls)
	}
}

func TestRequestMoreCallsArgsAreBounded(t *testing.T) {
	good := json.RawMessage(`{"calls":128,"reason":"a long inventory is still running"}`)
	if got, err := parseMoreCalls(good); err != nil || got.Calls != 128 {
		t.Fatalf("good request = %+v, %v", got, err)
	}
	for _, raw := range []string{
		`{}`,
		`{"calls":0,"reason":"x"}`,
		`{"calls":129,"reason":"x"}`,
		`{"calls":1,"reason":""}`,
		`{"calls":1,"reason":"` + strings.Repeat("x", moreCallsReasonMax+1) + `"}`,
	} {
		if _, err := parseMoreCalls(json.RawMessage(raw)); err == nil {
			t.Fatalf("bad request accepted: %s", raw)
		}
	}
}

func TestRequestMoreCallsUsesProviderSafeName(t *testing.T) {
	specs, names := ToolSpecsAndNames([]aitools.Tool{requestMoreCallsTool()})
	if len(specs) != 1 || specs[0].Name != "ai_request_more_calls" {
		t.Fatalf("wire specs = %+v, want ai_request_more_calls", specs)
	}
	if names[specs[0].Name] != RequestMoreCallsTool {
		t.Fatalf("reverse name = %q, want %q", names[specs[0].Name], RequestMoreCallsTool)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(specs[0].Name) {
		t.Fatalf("unsafe provider name %q", specs[0].Name)
	}
}
