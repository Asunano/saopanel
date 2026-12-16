// Package exec is the executable half of the AI skills (P9-6, plan §3.7).
//
// A skill in internal/ai/skills is a prompt fragment and a tool allowlist; this
// package is where its tools actually do something. Each tool validates its
// arguments, calls one existing agent v1 route through the panel's BFF link, and
// returns the agent's data. Nothing here bypasses approval: a write tool is
// declared RiskWrite (or RiskDestructive), so the loop first asks a human, and the
// agent call then spends a panel-signed approval token naming that route's tool.
//
// The tools deliberately reuse routes that already exist (site create/update,
// certificate issue, appstore action, docker container/image/compose, file
// copy/extract/compress, database backup/restore) instead of adding a second
// server-management surface just for the assistant.
package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"saopanel/internal/ai/agentlink"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/agentapi"
)

// DefaultTimeout bounds one agent call unless the tool declares its own.
const DefaultTimeout = 2 * time.Minute

// timeMinute is the short budget for metadata calls.
const timeMinute = time.Minute

// Recorder receives the outcome of every executable tool call so the skills
// page can show "最近调用/失败". A nil recorder keeps the tools working.
type Recorder interface {
	RecordTool(ctx context.Context, skill, tool string, ok bool, errMsg string)
}

// Options wires a Runner. A nil Link answers agent_link_unavailable: a panel
// without the node hub must not pretend a node is offline.
type Options struct {
	Link     agentlink.Link
	Recorder Recorder
	Logger   *slog.Logger
	// Allow is the ai.exec.allow whitelist for cmd.run; empty keeps cmd.run unpublished.
	Allow []string
}

// Runner executes the skill tools.
type Runner struct {
	link  agentlink.Link
	rec   Recorder
	log   *slog.Logger
	allow []string
}

// New builds the runner.
func New(o Options) *Runner {
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Runner{link: o.Link, rec: o.Recorder, log: log, allow: append([]string{}, o.Allow...)}
}

// SetLink installs the panel -> node door after construction. The composition
// root builds modules before the node hub, so the runner is created first and
// wired second; until then every tool answers agent_link_unavailable.
func (r *Runner) SetLink(l agentlink.Link) { r.link = l }

// decodeArgs reads one tool's arguments, refusing unknown fields: a typo in a
// path or image must be a readable 422 before an approval card is shown.
func decodeArgs(raw json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("请求包含多余 JSON 值")
	}
	return nil
}

// node returns the node this turn is pinned to, or "" for the home node.
func node(ctx context.Context) string {
	id, _ := nodehub.NodeIDFromContext(ctx)
	return id
}

// call performs one agent API call through the BFF link. The body is re-encoded
// from a value so every call site gets the same exact-bytes approval hash.
func (r *Runner) call(ctx context.Context, method, path string, body any,
	ap *agentlink.Approval, timeout time.Duration) (json.RawMessage, error) {
	return r.callWithHeader(ctx, method, path, body, ap, timeout, nil)
}

// callWithHeader is call plus the request headers a route requires as its
// precondition (site.create needs If-None-Match: *). Headers are outside both
// approval hashes — the panel hashes tool+args, the agent hashes
// method+URI+body — so a precondition header cannot invalidate a signed call.
//
// The link only defaults Content-Type when Header is nil, so a call that sends
// headers sets it here: a JSON body must still look like one.
func (r *Runner) callWithHeader(ctx context.Context, method, path string, body any,
	ap *agentlink.Approval, timeout time.Duration, hdr http.Header) (json.RawMessage, error) {
	if r.link == nil {
		return nil, errors.New("agent_link_unavailable: 面板没有接线节点调用")
	}
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("args_invalid: %v", err)
		}
	}
	if len(raw) > 0 {
		if hdr == nil {
			hdr = http.Header{}
		}
		if hdr.Get("Content-Type") == "" {
			hdr.Set("Content-Type", "application/json")
		}
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	path, query := splitQuery(path)
	resp, err := r.link.Do(ctx, node(ctx), agentlink.Request{
		Method: method, Path: path, Query: query, Header: hdr, BodyBytes: raw,
		Approval: ap, Timeout: timeout,
	})
	if err != nil {
		return nil, err
	}
	return decodeEnvelope(resp)
}

// callBytesWithHeader sends a raw non-JSON body (files.write content) with the
// preconditions/headers the route requires.
func (r *Runner) callBytesWithHeader(ctx context.Context, method, path string, body []byte,
	ap *agentlink.Approval, timeout time.Duration, hdr http.Header) (json.RawMessage, error) {
	if r.link == nil {
		return nil, errors.New("agent_link_unavailable: 面板没有接线节点调用")
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	path, query := splitQuery(path)
	resp, err := r.link.Do(ctx, node(ctx), agentlink.Request{
		Method: method, Path: path, Query: query, Header: hdr, BodyBytes: body,
		Approval: ap, Timeout: timeout,
	})
	if err != nil {
		return nil, err
	}
	return decodeEnvelope(resp)
}

// splitQuery separates a query string from a tool's path. Tool arguments only
// ever reach the query through this one helper, so a caller cannot smuggle a
// fragment or a second '?' into the request line.
func splitQuery(path string) (string, string) {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		return path[:i], path[i+1:]
	}
	return path, ""
}

// callRaw performs one read whose answer is the raw body (GET /v1/files/content
// is octet-stream, not an envelope). The result is returned as text so the model
// can read a config file; a binary file is the caller's problem, not the prompt's.
func (r *Runner) callRaw(ctx context.Context, path string, timeout time.Duration) (string, error) {
	if r.link == nil {
		return "", errors.New("agent_link_unavailable: 面板没有接线节点调用")
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	path, query := splitQuery(path)
	resp, err := r.link.Do(ctx, node(ctx), agentlink.Request{
		Method: http.MethodGet, Path: path, Query: query, Timeout: timeout,
	})
	if err != nil {
		return "", err
	}
	if resp.Status >= http.StatusBadRequest {
		return "", &agentlink.Failure{Status: resp.Status, Code: "agent_error",
			Msg: fmt.Sprintf("节点返回 HTTP %d", resp.Status)}
	}
	return string(resp.Body), nil
}

// decodeEnvelope turns one agent answer into env.Data or a Failure. The agent
// always answers the shared {ok,data,error} envelope, including for 4xx.
func decodeEnvelope(resp agentlink.Response) (json.RawMessage, error) {
	// A 2xx with no body is a valid answer for routes that reply 204
	// (for example cron.delete). It has no envelope, so it is success with
	// empty data rather than an unparsable response.
	if resp.Status >= 200 && resp.Status < 300 && len(bytes.TrimSpace(resp.Body)) == 0 {
		return json.RawMessage(`{}`), nil
	}
	var env struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error *agentapi.Error `json:"error"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		return nil, &agentlink.Failure{Status: resp.Status, Code: "agent_bad_response",
			Msg: fmt.Sprintf("节点返回了无法解析的响应（HTTP %d）", resp.Status)}
	}
	if !env.OK || resp.Status >= http.StatusBadRequest {
		if env.Error != nil {
			return nil, &agentlink.Failure{Status: resp.Status, Code: env.Error.Code,
				Msg: failureMessage(env.Error)}
		}
		return nil, &agentlink.Failure{Status: resp.Status, Code: "agent_error",
			Msg: fmt.Sprintf("节点返回 HTTP %d 但没有错误码", resp.Status)}
	}
	if len(env.Data) == 0 {
		return json.RawMessage(`{}`), nil
	}
	return env.Data, nil
}

// failureDetailKeys is the whitelist of agent error.details keys that may reach
// the model. Details is supplementary by contract (pkg/agentapi), but it is
// where the self-correction data lives — the hint of precondition_required, the
// current_etag/current_version of version_conflict — and the loop renders only
// Failure.Msg, so without this summary the model can only retry the same call.
// A node could also put a config dump in there, hence a positive key list.
var failureDetailKeys = []string{
	"hint", "resource", "current_version", "current_etag", "expected_version", "field", "reason",
}

const (
	// failureDetailsLimit bounds the rendered summary, so one refusal cannot
	// eat the model's context.
	failureDetailsLimit = 1024
	// failureDetailValueLimit bounds one value before the total budget applies.
	failureDetailValueLimit = 256
)

// failureMessage is the agent's message plus the bounded details summary. Msg is
// the field the loop renders verbatim, so the summary has to live there to reach
// the model (agentlink.Failure keeps its shape).
func failureMessage(e *agentapi.Error) string {
	if d := failureDetails(e.Details); d != "" {
		return e.Message + " (details: " + d + ")"
	}
	return e.Message
}

// failureDetails renders a bounded "key=value, ..." summary of an agent
// refusal's details. Only failureDetailKeys are considered, values are clipped
// and the whole string never exceeds failureDetailsLimit bytes. An empty answer
// means nothing worth showing.
func failureDetails(details map[string]any) string {
	if len(details) == 0 {
		return ""
	}
	var b strings.Builder
	for _, key := range failureDetailKeys {
		v, ok := details[key]
		if !ok || v == nil {
			continue
		}
		frag := key + "=" + failureDetailValue(v)
		sep := ""
		if b.Len() > 0 {
			sep = ", "
		}
		if b.Len()+len(sep)+len(frag) > failureDetailsLimit {
			break
		}
		b.WriteString(sep)
		b.WriteString(frag)
	}
	return b.String()
}

// failureDetailValue renders one details value as compact JSON: a string is
// quoted (so a hint reads unambiguously), everything else is marshalled. The
// value is clipped before quoting, so the result never ends mid-escape.
func failureDetailValue(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(clipText(s, failureDetailValueLimit))
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return strconv.Quote(clipText(fmt.Sprint(v), failureDetailValueLimit))
	}
	if len(raw) > failureDetailValueLimit {
		return strconv.Quote(clipText(string(raw), failureDetailValueLimit))
	}
	return string(raw)
}

// clipText truncates s to at most n bytes on a rune boundary and marks the cut.
func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// run wraps one tool body with the skill recorder. The recorder never changes
// the tool's result: a metrics write failing must not fail the operation.
func (r *Runner) run(skill, name string, fn func(context.Context, json.RawMessage) (any, error)) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		v, err := fn(ctx, raw)
		if r.rec != nil {
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			r.rec.RecordTool(ctx, skill, name, err == nil, msg)
		}
		if err != nil {
			r.log.Debug("ai exec tool failed", "tool", name, "err", err)
		}
		return v, err
	}
}

// data returns one agent answer's data field, or an empty object.
func dataObject(raw json.RawMessage) any {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}
	}
	return raw
}

// idSegment validates an id that becomes a path segment of the agent URL.
// Tool arguments are model output, so an id is never concatenated unchecked.
func idSegment(field, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("args_invalid: %s is required", field)
	}
	if len(v) > 128 || strings.ContainsAny(v, "/\\?#% \t") {
		return "", fmt.Errorf("args_invalid: %s contains characters that cannot be a path segment", field)
	}
	return v, nil
}

// absPath validates one absolute path argument before it goes to the node.
func absPath(field, v string, required bool) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		if required {
			return "", fmt.Errorf("args_invalid: %s is required", field)
		}
		return "", nil
	}
	if !strings.HasPrefix(v, "/") || strings.ContainsRune(v, 0) {
		return "", fmt.Errorf("args_invalid: %s must be an absolute path", field)
	}
	return v, nil
}

// approval builds the write approval one call spends.
func approval(toolID, risk string) *agentlink.Approval {
	if risk == "" {
		risk = "write"
	}
	return &agentlink.Approval{Tool: toolID, Risk: risk, Actor: "ai"}
}
