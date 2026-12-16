package loop

// The turn loop (03 §3): stream, collect tool calls, execute the read ones,
// ask about the write ones, feed the results back and repeat, until the model
// answers, the budget runs out, or a human decision is needed.
//
// The loop never executes anything itself: reads go through invoke (which
// enforces policy, roots and approval) and writes go through the approval
// service first, then invoke with the nonce. That is why the same three guards
// protect a chat turn and a REST call.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/ai/provider"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
)

// Stream event names.
const (
	EventDelta = "delta"
	// EventReasoning carries thinking deltas. The client renders them inside a
	// collapsed block, so they never enter the answer text.
	EventReasoning  = "reasoning"
	EventToolCall   = "tool_call"
	EventToolResult = "tool_result"
	EventApproval   = "approval_required"
	// EventGrant announces a turn-wide plan authorization the human just gave.
	EventGrant = "grant"
	// EventGrantUsed reports one call auto-allowed by the active grant.
	EventGrantUsed = "grant_used"
	EventError     = "error"
	EventDone      = "done"
)

// Error codes the SPA and the tests branch on.
const (
	CodeToolNotAllowed = "tool_not_allowed"
	CodeModuleDisabled = "module_disabled"
	CodeOutsideRoots   = "outside_tool_roots"
	// Access-mode refusals. They are tool results, not popups: the model is
	// told why the call cannot run in the session's current mode.
	CodeModeReadOnly          = "mode_read_only"
	CodeModeWorkspaceDenied   = "mode_workspace_denied"
	CodeModeDestructiveDenied = "mode_destructive_denied"
	CodeTurnLimit             = "single_turn_tool_limit"
	// CodeSessionBudget means the conversation has spent its whole tool-call
	// budget. It is terminal for this conversation: the browser offers a new
	// chat, and the model is told about ai.request_more_calls for the next one.
	CodeSessionBudget    = "session_budget_exhausted"
	CodeTurnTimeout      = "turn_timeout"
	CodeApprovalNotFound = "approval_not_found"
	CodeApprovalDecided  = "approval_already_decided"
	CodeApprovalExpired  = "approval_expired"
	// CodeApprovalSessionLost means the approval row survived but the session
	// (and its batch) did not. The tool was not executed and its result is gone.
	CodeApprovalSessionLost = "approval_session_lost"
	// CodeApprovalInProgress means the row is already approved and its tool is
	// being executed by another request. Re-running it would write a second tool
	// result for one call, which the next provider request rejects.
	CodeApprovalInProgress = "approval_in_progress"
	// CodeTurnInProgress means a second request tried to drive a conversation
	// that is still answering. The HTTP layer answers 409 before opening SSE.
	CodeTurnInProgress = "turn_in_progress"
	// CodeToolLoop means the model repeated the same failing call with the same
	// arguments. Repeating a deterministic failure cannot succeed; the turn ends
	// with advice instead of burning the budget (A3/T-2).
	CodeToolLoop = "tool_loop_detected"
	CodeNotWired = "orchestrator_not_wired"
)

// actorAI is the audit actor for anything the model asks for; a human decision
// is recorded as actorUser.
const (
	actorAI   = "ai"
	actorUser = "user"
)

// maxModelCalls bounds how many times one turn may ask the model, so a model
// that keeps calling tools cannot hold a stream open forever. The explicit
// extra-call grant can take the tool budget up to PerTurn + maxExtraTurnCalls,
// so one tool per model round remains a legitimate long-task pattern.
const maxModelCalls = 512

// Emitter receives one event. The module adapts it to SSE; the loop never
// imports the transport.
type Emitter func(event string, payload any)

// Limits are the budgets of 08 §6 ④.
type Limits struct {
	Turn            time.Duration
	PerTurn         int
	PerSession      int
	ContextChars    int
	ToolResultBytes int
}

// DefaultLimits is the long-task set: 15 minutes, 128 calls per turn and 512
// per session, 512k characters of context (about 128k tokens), 8KB per tool
// result. The previous 16/20/90s set cut off a normal inventory at the 17th
// tool call and forced the operator to start over; these ceilings still stop a
// runaway loop, but no longer mistake a multi-step task for one.
func DefaultLimits() Limits {
	return Limits{
		Turn:            15 * time.Minute,
		PerTurn:         128,
		PerSession:      512,
		ContextChars:    512 * 1024,
		ToolResultBytes: 8 * 1024,
	}
}

// Invoker is the single execution door (invoke.Dispatcher).
type Invoker interface {
	Invoke(ctx context.Context, req invoke.Request) (invoke.Envelope, int)
}

// Approvals is the human-in-the-loop service.
type Approvals interface {
	Create(ctx context.Context, req approval.Request) (approval.Approval, error)
	Approve(ctx context.Context, id, by string) (approval.Approval, error)
	Reject(ctx context.Context, id, by, reason string) (approval.Approval, error)
	Get(ctx context.Context, id string) (approval.Approval, error)
}

// Options wires a Runner.
type Options struct {
	Providers *provider.Service
	Registry  *registry.Registry
	Policy    *policy.Policy
	Invoker   Invoker
	Approvals Approvals
	Client    *client.Client
	Store     *Store
	Logger    *slog.Logger
	Now       func() time.Time
	Limits    Limits
}

// Runner drives one conversation at a time per session.
type Runner struct {
	providers *provider.Service
	reg       *registry.Registry
	pol       *policy.Policy
	invoker   Invoker
	approvals Approvals
	client    *client.Client
	store     *Store
	log       *slog.Logger
	now       func() time.Time
	limits    Limits
	// toolFilter and skillHints are optional. They are installed by the AI
	// module when the operator enables one or more scenarios. A nil filter must
	// behave exactly like the pre-A4 catalogue.
	toolFilter func([]aitools.Tool) []aitools.Tool
	skillHints func() string
	// locks serialises one conversation's execution (Turn/Resume). See
	// sessionlock.go; lockMu guards the map and each entry's refcount.
	lockMu sync.Mutex
	locks  map[string]*sessionLock
}

// New validates what the loop cannot work without.
func New(o Options) (*Runner, error) {
	if o.Providers == nil || o.Registry == nil || o.Invoker == nil || o.Approvals == nil {
		return nil, errors.New("loop: providers, registry, invoker and approvals are required")
	}
	r := &Runner{
		providers: o.Providers, reg: o.Registry, pol: o.Policy, invoker: o.Invoker,
		approvals: o.Approvals, client: o.Client, store: o.Store, log: o.Logger,
		now: o.Now, limits: o.Limits,
	}
	if r.client == nil {
		r.client = client.New()
	}
	if r.store == nil {
		r.store = NewStore(DefaultTTL)
	}
	if r.log == nil {
		r.log = slog.Default()
	}
	if r.now == nil {
		r.now = time.Now
	}
	if r.limits.Turn == 0 {
		r.limits = DefaultLimits()
	}
	return r, nil
}

// TurnInput is one user message plus, optionally, the history a stateless
// client resent.
type TurnInput struct {
	Message string
	History []client.Message
	// Attachments are the uploaded files this turn may use. They carry absolute
	// paths on the pinned node; no bytes travel through the chat request.
	Attachments []TurnAttachment
	// AccessMode is the optional override for this turn (read|workspace|full).
	// Empty keeps the session's stored mode (workspace for a new session).
	AccessMode string
	// ApprovalMode selects per-call approvals (ask) or turn plan offers (plan,
	// the default when empty).
	ApprovalMode string
}

// TurnResult is what the caller audits and logs.
type TurnResult struct {
	SessionID string
	Model     string
	Provider  string
	Tokens    int
	ToolCalls int
	Pending   string
	Error     string
	Committed bool
	Decision  string
}

// CodedError is a failure with a stable code for the wire.
type CodedError struct {
	Code string
	Msg  string
}

func (e *CodedError) Error() string { return e.Code + ": " + e.Msg }

func coded(code, msg string, args ...any) *CodedError {
	if len(args) > 0 {
		msg = fmt.Sprintf(msg, args...)
	}
	return &CodedError{Code: code, Msg: msg}
}
