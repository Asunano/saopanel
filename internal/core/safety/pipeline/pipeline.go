// Package pipeline is the only place in the panel that mutates user files.
//
// Every write tool goes through five steps (05 §M1-B):
//
//	precheck  policy allowlist + argument sanity
//	snapshot  capture the "before" image (snapshot package)
//	execute   perform the operation
//	verify    read back and compare (sha256 / existence)
//	audit     one record with actor, tool, paths, hashes, approval, snapshot
//
// If execute or verify fails, the snapshot is restored and the failure is
// audited. Modules never call os.WriteFile or os.Remove themselves; lint-arch
// rule 13 enforces that.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/snapshot"
)

// OpKind is one filesystem mutation.
type OpKind string

const (
	OpWrite  OpKind = "write"
	OpMkdir  OpKind = "mkdir"
	OpRemove OpKind = "remove"
	OpRename OpKind = "rename"
	OpCopy   OpKind = "copy"
	// OpChmod and OpChown change metadata, never bytes. They still take a
	// snapshot and write an audit row: a broken permission mask is a change the
	// operator must be able to see and, where the snapshot has an owner, undo.
	OpChmod OpKind = "chmod"
	OpChown OpKind = "chown"
	// OpTrash moves a user path into panel-owned trash storage. OpRestore is
	// the reverse: a panel-owned payload (trash entry, extracted tree) moved
	// into an allowlisted user path. Only the user-side path is policy-checked;
	// the panel side is trusted because the caller owns that store.
	OpTrash   OpKind = "trash"
	OpRestore OpKind = "restore"
)

// Errors callers can branch on.
var (
	ErrBadOp      = errors.New("pipeline: bad operation")
	ErrVerify     = errors.New("pipeline: post-write verification failed")
	ErrRollback   = errors.New("pipeline: rollback failed")
	ErrNoRollback = errors.New("pipeline: snapshot cannot be rolled back")
)

// Op is a single mutation. Write uses Data for small payloads and Reader for
// streamed ones (an upload never becomes a []byte); exactly one is set.
type Op struct {
	Kind   OpKind
	Path   string
	Dest   string
	Data   []byte
	Reader io.Reader
	Mode   os.FileMode
	// UID/GID are only read by OpChown. -1 keeps the current value, matching
	// os.Chown's contract.
	UID int
	GID int
}

// Request is one user-visible operation, even when it touches two paths.
type Request struct {
	Tool       string
	Actor      string
	ApprovalID string
	Ops        []Op
}

// Result reports what happened.
type Result struct {
	SnapshotID string
	SHA256     string
	Bytes      int64
}

// Options wires a Pipeline.
type Options struct {
	Policy    *policy.Policy
	Snapshots *snapshot.Store
	Logger    *slog.Logger
	Now       func() time.Time
	// AfterExecute runs between execute and verify. Tests use it to corrupt a
	// file so the rollback path is exercised without faking the verifier.
	AfterExecute func()
}

// Pipeline executes write operations.
type Pipeline struct {
	pol   *policy.Policy
	snaps *snapshot.Store
	log   *slog.Logger
	now   func() time.Time
	after func()
}

// New builds a pipeline. Policy and snapshots are mandatory: a pipeline that
// cannot check or cannot roll back is not a safety net.
func New(o Options) (*Pipeline, error) {
	if o.Policy == nil || o.Snapshots == nil {
		return nil, errors.New("pipeline: Policy and Snapshots are required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Pipeline{pol: o.Policy, snaps: o.Snapshots, log: o.Logger, now: o.Now, after: o.AfterExecute}, nil
}

// Run performs the five steps for one request.
func (p *Pipeline) Run(ctx context.Context, req Request) (Result, error) {
	if len(req.Ops) == 0 {
		return Result{}, fmt.Errorf("%w: no operations", ErrBadOp)
	}
	if err := p.precheck(req); err != nil {
		return Result{}, err
	}
	m, err := p.snaps.Take(ctx, req.Tool, req.Actor, snapshotPaths(req.Ops))
	if err != nil {
		return Result{}, err
	}
	res := Result{SnapshotID: m.ID}

	err = p.execute(ctx, req.Ops, &res)
	if err == nil {
		if p.after != nil {
			p.after()
		}
		err = p.verify(ctx, req.Ops, &res)
	}
	if err != nil {
		if rbErr := p.rollback(ctx, m, req, err); rbErr != nil {
			return res, fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
		}
		return res, err
	}
	p.record(req, m, res)
	return res, nil
}

// precheck refuses anything the allowlist does not explicitly grant. It runs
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
		// allowlisted destination. Everything else writes Path.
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
		if (op.Kind == OpCopy || op.Kind == OpRename) && op.Dest == "" {
			return fmt.Errorf("%w: %s needs a destination", ErrBadOp, op.Kind)
		}
	}
	return nil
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
		if op.Dest != "" && (op.Kind == OpRename || op.Kind == OpCopy) {
			out = append(out, op.Dest)
		}
	}
	return out
}

func (p *Pipeline) execute(ctx context.Context, ops []Op, res *Result) error {
	for _, op := range ops {
		var err error
		switch op.Kind {
		case OpWrite:
			res.SHA256, res.Bytes, err = p.write(ctx, op)
		case OpMkdir:
			err = os.MkdirAll(op.Path, modeOf(op.Mode, 0o755))
		case OpRemove:
			err = os.Remove(op.Path)
		case OpRename:
			err = os.Rename(op.Path, op.Dest)
		case OpCopy:
			res.SHA256, res.Bytes, err = p.copy(ctx, op)
		case OpChmod:
			err = os.Chmod(op.Path, op.Mode)
		case OpChown:
			err = os.Chown(op.Path, op.UID, op.GID)
		case OpTrash, OpRestore:
			// Never overwrite: os.Rename replaces an existing file on Unix,
			// which would turn a restore conflict into silent data loss.
			if _, statErr := os.Lstat(op.Dest); statErr == nil {
				err = fmt.Errorf("%w: destination already exists: %s", ErrBadOp, op.Dest)
			} else {
				err = movePath(ctx, op.Path, op.Dest)
			}
		default:
			err = fmt.Errorf("%w: unknown kind %q", ErrBadOp, op.Kind)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// verify reads the result back. A short write, a full disk or a concurrent
// modification shows up here as a hash mismatch.
func (p *Pipeline) verify(ctx context.Context, ops []Op, res *Result) error {
	for _, op := range ops {
		switch op.Kind {
		case OpWrite, OpCopy:
			target := op.Path
			if op.Kind == OpCopy {
				target = op.Dest
			}
			sum, n, err := hashFile(ctx, target)
			if err != nil {
				return fmt.Errorf("%w: %s: %v", ErrVerify, target, err)
			}
			if res.SHA256 != "" && sum != res.SHA256 {
				return fmt.Errorf("%w: %s sha256 %s, want %s", ErrVerify, target, sum, res.SHA256)
			}
			res.SHA256, res.Bytes = sum, n
		case OpRemove:
			if _, err := os.Lstat(op.Path); !os.IsNotExist(err) {
				return fmt.Errorf("%w: %s still exists", ErrVerify, op.Path)
			}
		case OpMkdir:
			if info, err := os.Stat(op.Path); err != nil || !info.IsDir() {
				return fmt.Errorf("%w: %s is not a directory", ErrVerify, op.Path)
			}
		case OpRename:
			if _, err := os.Lstat(op.Path); !os.IsNotExist(err) {
				return fmt.Errorf("%w: %s still exists after rename", ErrVerify, op.Path)
			}
			if _, err := os.Lstat(op.Dest); err != nil {
				return fmt.Errorf("%w: %s missing after rename", ErrVerify, op.Dest)
			}
		case OpTrash, OpRestore:
			if _, err := os.Lstat(op.Path); !os.IsNotExist(err) {
				return fmt.Errorf("%w: %s still exists after move", ErrVerify, op.Path)
			}
			if _, err := os.Lstat(op.Dest); err != nil {
				return fmt.Errorf("%w: %s missing after move", ErrVerify, op.Dest)
			}
		case OpChmod:
			info, err := os.Stat(op.Path)
			if err != nil {
				return fmt.Errorf("%w: %s: %v", ErrVerify, op.Path, err)
			}
			if keep := modeMask(); info.Mode()&keep != op.Mode&keep {
				return fmt.Errorf("%w: %s mode %v, want %v", ErrVerify, op.Path, info.Mode(), op.Mode)
			}
		case OpChown:
			if _, err := os.Stat(op.Path); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrVerify, op.Path, err)
			}
			if err := verifyOwner(op.Path, op.UID, op.GID); err != nil {
				return fmt.Errorf("%w: %v", ErrVerify, err)
			}
		}
	}
	return nil
}

// rollback restores the snapshot. Files that did not exist before are deleted;
// files that did are copied back. A no_rollback entry makes the whole rollback
// fail loudly — a clear error beats a silent half-restore.
func (p *Pipeline) rollback(ctx context.Context, m *snapshot.Manifest, req Request, cause error) error {
	if err := p.restore(ctx, m); err != nil {
		audit.Emit(ctx, audit.Event{
			Event: "safety.rollback_failed", Tool: req.Tool, Actor: req.Actor,
			Extra: map[string]any{"snapshot_id": m.ID, "cause": cause.Error(), "err": err.Error()},
		})
		return err
	}
	audit.Emit(ctx, audit.Event{
		Event: "safety.rollback", Tool: req.Tool, Actor: req.Actor,
		Extra: map[string]any{"snapshot_id": m.ID, "cause": cause.Error()},
	})
	// A failed Trash move may have already copied the payload into panel
	// storage before verification failed. The source has just been restored
	// from the snapshot; drop the orphan so the trash list does not grow a
	// duplicate entry nobody can see.
	for _, op := range req.Ops {
		if op.Kind == OpTrash {
			_ = os.RemoveAll(op.Dest)
		}
	}
	return nil
}

func (p *Pipeline) restore(ctx context.Context, m *snapshot.Manifest) error {
	for i := len(m.Files) - 1; i >= 0; i-- {
		f := m.Files[i]
		if !f.Exists {
			if err := os.Remove(f.Path); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		if f.NoRollback || f.Stored == "" {
			return fmt.Errorf("%w: %s (%d bytes, metadata only)", ErrNoRollback, f.Path, f.Size)
		}
		if _, _, err := writeStream(ctx, f.Path, mustOpen(p.snaps.Stored(m, f)), nil, os.FileMode(f.Mode)); err != nil {
			return err
		}
		if f.HasOwner {
			if err := restoreOwner(f.Path, f.UID, f.GID); err != nil {
				return err
			}
		}
	}
	return nil
}

// record writes the one audit line every mutation gets. path_before and
// path_after differ for a rename/copy so the trail can be replayed.
func (p *Pipeline) record(req Request, m *snapshot.Manifest, res Result) {
	pathBefore, pathAfter, beforeSHA := "", "", ""
	if len(req.Ops) > 0 {
		pathBefore, pathAfter = req.Ops[0].Path, req.Ops[0].Path
		if req.Ops[0].Dest != "" {
			pathAfter = req.Ops[0].Dest
		}
	}
	if len(m.Files) > 0 {
		beforeSHA = m.Files[0].SHA256
	}
	audit.Emit(context.Background(), audit.Event{
		Event: "safety.write", Tool: req.Tool, Actor: req.Actor,
		Path: pathAfter, SHA256: res.SHA256, ApprovalID: req.ApprovalID,
		Extra: map[string]any{
			"path_before": pathBefore, "path_after": pathAfter,
			"sha256_before": beforeSHA, "snapshot_id": res.SnapshotID, "bytes": res.Bytes,
		},
	})
}
