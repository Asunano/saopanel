package pipeline

// Argument precheck and the snapshot path list. Split from pipeline.go so the
// new tree operations (copy/move/remove a directory) fit the 400-line budget;
// the checks themselves are unchanged.

import (
	"fmt"
	"path/filepath"
	"strings"

	"saopanel/internal/core/policy"
)

// precheck refuses anything the policy does not explicitly grant. It runs
// before the snapshot so a denied path never creates a snapshot directory.
func (p *Pipeline) precheck(req Request) error {
	for _, op := range req.Ops {
		if !filepath.IsAbs(op.Path) || strings.ContainsRune(op.Path, 0) {
			return fmt.Errorf("%w: path must be absolute: %q", ErrBadOp, op.Path)
		}
		if op.Kind == OpWrite && op.Data == nil && op.Reader == nil {
			return fmt.Errorf("%w: write needs data or a reader", ErrBadOp)
		}
		// OpRestore reads from panel-owned storage (the source) and writes the
		// allowed destination. Everything else writes Path.
		if op.Kind == OpRestore {
			if op.Dest == "" || !filepath.IsAbs(op.Dest) || strings.ContainsRune(op.Dest, 0) {
				return fmt.Errorf("%w: restore destination must be absolute: %q", ErrBadOp, op.Dest)
			}
			if err := p.pol.AllowCreate(op.Dest, policy.ModeWrite); err != nil {
				return err
			}
			continue
		}
		if err := p.pol.AllowCreate(op.Path, policy.ModeWrite); err != nil {
			return err
		}
		if op.Kind == OpTrash {
			if op.Dest == "" || !filepath.IsAbs(op.Dest) || strings.ContainsRune(op.Dest, 0) {
				return fmt.Errorf("%w: trash destination must be absolute: %q", ErrBadOp, op.Dest)
			}
			continue
		}
		if op.Dest != "" {
			if !filepath.IsAbs(op.Dest) {
				return fmt.Errorf("%w: destination must be absolute: %q", ErrBadOp, op.Dest)
			}
			if err := p.pol.AllowCreate(op.Dest, policy.ModeWrite); err != nil {
				return err
			}
		}
		if needsDestination(op.Kind) && op.Dest == "" {
			return fmt.Errorf("%w: %s needs a destination", ErrBadOp, op.Kind)
		}
	}
	return nil
}

// needsDestination covers the two-path operations: a rename/copy, a tree copy
// and a move. Keeping it one predicate stops the next op kind from silently
// accepting an empty destination.
func needsDestination(kind OpKind) bool {
	switch kind {
	case OpRename, OpCopy, OpCopyTree, OpMove:
		return true
	}
	return false
}

// snapshotPaths lists every path the operation may change. A rename or copy
// touches both ends; a write touches only its target.
func snapshotPaths(ops []Op) []string {
	var out []string
	for _, op := range ops {
		// OpRestore's user-visible target is Dest; Path is panel-owned trash or
		// staging that must never be snapshotted as a user file.
		if op.Kind == OpRestore {
			out = append(out, op.Dest)
			continue
		}
		out = append(out, op.Path)
		if op.Dest != "" && twoPath(op.Kind) {
			out = append(out, op.Dest)
		}
	}
	return out
}

// twoPath reports the operations whose Dest is also a user path that changes.
// OpTrash's Dest is panel-owned and must not be snapshotted as a user file.
func twoPath(kind OpKind) bool {
	switch kind {
	case OpRename, OpCopy, OpCopyTree, OpMove:
		return true
	}
	return false
}
