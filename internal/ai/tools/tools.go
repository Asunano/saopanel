// Package tools projects the registry into the tool list the model may see
// (08 §6 ②). It does two things, both pure:
//
//   - visibility: a capability the operator cannot use must not exist for the
//     model either — a disabled module or an unhealthy module is not offered at
//     all. Hiding is better than refusing later: the model cannot propose what
//     it never saw, and a refusal costs a round trip to explain.
//
// Risk and roots answer different questions and must not be confused: risk
// decides whether a human approves, roots constrain *path* arguments. A tool that
// takes no path - "create a scheduled task", "delete it" - has no roots to
// declare, and hiding it for that reason made whole modules invisible to the
// assistant while the panel could still click them. If the list grows past its
// budget the answer is tool.describe, not a shorter list.
//   - shape: name, description, schema, risk and resources. Nothing about the
//     panel's internals — no handler names, no data directory, no argv.
//
// Roots are resolved through policy at call time, never hard-coded: a module
// declares "$managed" / "$workspace" and the live allowlist expands it, so an
// auto-enrolled directory or a user grant reaches the prompt without a code
// change. A declaration that cannot be resolved is an error: see List.
package tools

import (
	"encoding/json"
	"fmt"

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

// RootExpander turns a module's declared roots into absolute paths.
// policy.Policy implements it; a fake does in tests.
type RootExpander interface {
	ExpandRoots(spec []string) ([]string, error)
}

// List returns the visible tools in registration order. Order is stable on
// purpose: it is part of the prompt, and a list that shuffles between turns
// defeats prefix caching (03 §3.1).
//
// An unresolvable root declaration fails the whole list instead of dropping one
// tool: a silently missing capability looks like a policy decision and hides a
// configuration bug.
func List(r Registry, expand RootExpander) ([]Tool, error) {
	if r == nil {
		return nil, nil
	}
	names := r.ToolNames()
	out := make([]Tool, 0, len(names))
	for _, name := range names {
		owner, t, ok := r.FindTool(name)
		if !ok || r.IsDisabled(owner) || r.Health(owner) != "ok" {
			continue
		}
		roots, err := expandRoots(r, expand, owner)
		if err != nil {
			return nil, err
		}

		out = append(out, project(t, roots))
	}
	return out, nil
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

// expandRoots resolves one module's declaration. A module that declares nothing
// needs no expander; one that declares something without one wired is a
// programming error, not an empty grant.
func expandRoots(r Registry, expand RootExpander, owner string) ([]string, error) {
	declared := r.Resources(owner).Roots
	if len(declared) == 0 {
		return nil, nil
	}
	if expand == nil {
		return nil, fmt.Errorf("tools: module %q declares roots %v but no expander is wired", owner, declared)
	}
	roots, err := expand.ExpandRoots(declared)
	if err != nil {
		return nil, fmt.Errorf("tools: module %q: %w", owner, err)
	}
	return roots, nil
}

// project copies the declared fields and derives the rest.
func project(t tool.Tool, roots []string) Tool {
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
			Roots:    append([]string{}, roots...),
			Readonly: !t.Risk.NeedsApproval(),
		},
	}
}
