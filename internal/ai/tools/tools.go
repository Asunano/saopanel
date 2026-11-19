// Package tools projects the registry into the tool list the model may see
// (08 §6 ②). It does two things, both pure:
//
//   - visibility: a capability the operator cannot use must not exist for the
//     model either — a disabled module, an unhealthy module, or a write tool
//     that cannot name the roots it acts on is not offered at all. Hiding is
//     better than refusing later: the model cannot propose what it never saw,
//     and a refusal costs a round trip to explain.
//   - shape: name, description, schema, risk and resources. Nothing about the
//     panel's internals — no handler names, no data directory, no argv.
//
// The projection reads the registry only, so it needs no model, no key and no
// network, and it cannot execute anything by construction.
package tools

import (
	"encoding/json"

	"saopanel/pkg/tool"
)

// Resources is what the model is told about a tool's reach: the roots its
// module declared, and whether the tool may change them.
//
// Readonly is derived from the risk class, not from the module: a read tool
// only looks inside those roots, a write or destructive tool may change them.
type Resources struct {
	Roots []string `json:"roots"`
	// Readonly is true for a tool that cannot modify anything.
	Readonly bool `json:"readonly"`
}

// Tool is one entry of the projected list. The JSON shape is the contract with
// the model: change it only with 03 §3.2 in mind.
type Tool struct {
	Name   string          `json:"name"`
	Desc   string          `json:"desc"`
	Risk   string          `json:"risk"`
	Schema json.RawMessage `json:"schema,omitempty"`
	// Resources is never null: an empty root list means "no fixed root", which
	// the model reads as "the path comes from the arguments".
	Resources Resources `json:"resources"`
}

// Registry is the read-only slice of core/registry this package needs. It is
// an interface so the projection is testable without a panel, and so this
// package can never grow a write path into the registry.
type Registry interface {
	ToolNames() []string
	FindTool(name string) (owner string, t tool.Tool, ok bool)
	IsDisabled(name string) bool
	Health(name string) string
	Resources(name string) tool.Resources
}

// List returns the visible tools in registration order. Order is stable on
// purpose: it is part of the prompt, and a list that shuffles between turns
// defeats prefix caching (03 §3.1).
func List(r Registry) []Tool {
	if r == nil {
		return nil
	}
	names := r.ToolNames()
	out := make([]Tool, 0, len(names))
	for _, name := range names {
		owner, t, ok := r.FindTool(name)
		if !ok || !visible(r, owner, t) {
			continue
		}
		out = append(out, project(r, owner, t))
	}
	return out
}

// Names returns just the visible tool names, for tests and for count checks.
func Names(list []Tool) []string {
	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.Name)
	}
	return out
}

// Find returns one visible tool by name.
func Find(list []Tool, name string) (Tool, bool) {
	for _, t := range list {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// visible is the whole visibility policy. An unhealthy module keeps its tools
// out of the list until it recovers: offering a capability that is currently
// failing is how a model learns to retry into a circuit breaker.
func visible(r Registry, owner string, t tool.Tool) bool {
	if r.IsDisabled(owner) {
		return false
	}
	if h := r.Health(owner); h != "" && h != "ok" {
		return false
	}
	// A write or destructive tool with no declared roots cannot appear on an
	// approval card with an honest "affects …" line, so it is not offered.
	if t.Risk.NeedsApproval() && len(r.Resources(owner).Roots) == 0 {
		return false
	}
	return true
}

// project copies the declared fields and derives the rest.
func project(r Registry, owner string, t tool.Tool) Tool {
	// Tools declared in M1 carry a short Title and no Desc (file/logs do); the
	// model needs a sentence, so the title stands in rather than leaving the
	// description empty.
	desc := t.Desc
	if desc == "" {
		desc = t.Title
	}
	return Tool{
		Name:   t.Name,
		Desc:   desc,
		Risk:   t.Risk.String(),
		Schema: t.Schema,
		Resources: Resources{
			Roots:    append([]string{}, r.Resources(owner).Roots...),
			Readonly: !t.Risk.NeedsApproval(),
		},
	}
}
