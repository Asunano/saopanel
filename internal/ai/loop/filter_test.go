package loop

// The skill filter is enforced twice: it hides tools from the model's catalogue
// (SetToolFilter) and the loop refuses a name that is not in that catalogue. The
// second half is what makes "disabled skills are not callable" true even for a
// model that remembers the tool from an earlier turn or a restored transcript.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

func newAllowedRunner(t *testing.T) *Runner {
	t.Helper()
	reg := registry.New()
	err := reg.RegisterToolProvider("site", tool.Tool{
		Name: "site.create", Title: "创建站点", Risk: tool.RiskWrite,
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return &Runner{reg: reg}
}

func TestValidateRefusesToolOutsideTheTurnCatalogue(t *testing.T) {
	r := newAllowedRunner(t)
	s := &Session{Allowed: map[string]bool{"docs.read": true}}
	if _, err := r.validate(s, "site.create", nil); err == nil {
		t.Fatal("a tool absent from the turn catalogue was accepted")
	} else {
		var coded *CodedError
		if !errors.As(err, &coded) || coded.Code != CodeToolNotAllowed {
			t.Fatalf("refusal = %v, want %s", err, CodeToolNotAllowed)
		}
	}
	// The same tool is callable once its skill is enabled for the turn.
	s.Allowed["site.create"] = true
	if _, err := r.validate(s, "site.create", nil); err != nil {
		t.Fatalf("allowed tool refused: %v", err)
	}
	// A nil catalogue is the pre-P9 behaviour and must keep validating.
	if _, err := r.validate(&Session{}, "site.create", nil); err != nil {
		t.Fatalf("nil catalogue refused a registered tool: %v", err)
	}
}
