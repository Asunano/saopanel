package file

// Delete-to-trash. The move itself is pipeline OpTrash (snapshot + audit); this
// file owns the metadata, the retention sweep and the restore/purge decisions.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/trash"
	"saopanel/internal/paths"
)

func trashOptions(d Deps) trash.Options {
	root := strings.TrimSpace(d.TrashDir)
	if root == "" {
		root = strings.TrimSpace(os.Getenv("SAOPANEL_FILE_TRASH_DIR"))
	}
	dataDir := strings.TrimSpace(d.DataDir)
	if dataDir == "" {
		dataDir = paths.Root()
	}
	if root == "" {
		root = filepath.Join(dataDir, "state", "trash")
	}
	keep := d.TrashKeep
	if keep <= 0 {
		keep = trash.DefaultKeep
		if days, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SAOPANEL_FILE_TRASH_KEEP_DAYS"))); err == nil && days > 0 {
			keep = time.Duration(days) * 24 * time.Hour
		}
	}
	return trash.Options{Root: root, Keep: keep}
}

// deleteToTrash is what file.delete now does. A directory of any size moves as
// one entry; the old "empty directory only" restriction belonged to the
// irreversible os.Remove path.
func (m *Module) deleteToTrash(ctx context.Context, path string) (any, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	real, err := m.resolve(path, policy.ModeWrite)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(real)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, &toolError{code: "args_invalid", msg: "symlinks cannot be moved to the trash"}
	}
	sha, size, dir, err := trash.Fingerprint(real)
	if err != nil {
		return nil, err
	}
	id, err := m.tr.NewID()
	if err != nil {
		return nil, err
	}
	payload := m.tr.Payload(id)
	res, err := m.deps.Pipeline.Run(ctx, pipeline.Request{
		Tool: "file.delete", Actor: actorFrom(ctx), ApprovalID: approval.IDFrom(ctx),
		Ops: []pipeline.Op{{Kind: pipeline.OpTrash, Path: real, Dest: payload}},
	})
	if err != nil {
		return nil, err
	}
	e := trash.Entry{ID: id, OriginalPath: real, Size: size, Dir: dir, SHA256: sha, Actor: actorFrom(ctx)}
	if err := m.tr.WriteMeta(e); err != nil {
		// The bytes are already in the trash. Losing the metadata must not
		// turn into losing the file: put it back when possible, otherwise
		// leave the payload for manual recovery and say so.
		if _, rbErr := m.deps.Pipeline.Run(ctx, pipeline.Request{
			Tool: "file.delete", Actor: actorFrom(ctx),
			Ops: []pipeline.Op{{Kind: pipeline.OpRestore, Path: payload, Dest: real}},
		}); rbErr != nil {
			m.deps.Logger.Error("file: trash metadata write failed and payload could not be restored",
				"id", id, "payload", payload, "err", err, "restore_err", rbErr)
		} else {
			_ = m.tr.RemoveEntry(id)
		}
		return nil, fmt.Errorf("file: write trash metadata: %w", err)
	}
	saved, err := m.tr.Get(id)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, audit.Event{
		Event: "file.trash", Tool: "file.delete", Actor: actorFrom(ctx), Path: real,
		Extra: map[string]any{"trash_id": id, "dir": dir, "size": size, "sha256": sha},
	})
	return map[string]any{
		"trash_id": id, "original_path": real, "expires_at": saved.ExpiresAt,
		"snapshot_id": res.SnapshotID, "bytes": size, "sha256": sha, "dir": dir,
	}, nil
}

func (m *Module) trashList(ctx context.Context) (any, error) {
	if _, err := m.tr.PurgeExpired(); err != nil {
		m.deps.Logger.Warn("file: purge expired trash entries failed", "err", err)
	}
	entries, err := m.tr.List()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"entries": entries, "keep_days": int(m.tr.Keep().Hours() / 24),
		"root": m.tr.Root(),
	}, nil
}

func (m *Module) restoreFromTrash(ctx context.Context, id string) (any, error) {
	e, err := m.tr.Get(strings.TrimSpace(id))
	if errors.Is(err, trash.ErrNotFound) {
		return nil, &toolError{code: "trash_not_found", msg: "trash entry not found"}
	}
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(e.OriginalPath); err == nil {
		return nil, &toolError{code: "trash_target_exists", msg: "target already exists: " + e.OriginalPath}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	res, err := m.deps.Pipeline.Run(ctx, pipeline.Request{
		Tool: "file.trash_restore", Actor: actorFrom(ctx), ApprovalID: approval.IDFrom(ctx),
		Ops: []pipeline.Op{{Kind: pipeline.OpRestore, Path: m.tr.Payload(e.ID), Dest: e.OriginalPath}},
	})
	if err != nil {
		return nil, err
	}
	if err := m.tr.RemoveEntry(e.ID); err != nil {
		m.deps.Logger.Warn("file: trash entry metadata left behind after restore", "id", e.ID, "err", err)
	}
	audit.Emit(ctx, audit.Event{
		Event: "file.trash_restore", Tool: "file.trash_restore", Actor: actorFrom(ctx), Path: e.OriginalPath,
		Extra: map[string]any{"trash_id": e.ID, "snapshot_id": res.SnapshotID},
	})
	return map[string]any{"id": e.ID, "restored_to": e.OriginalPath, "snapshot_id": res.SnapshotID}, nil
}

func (m *Module) purgeTrash(ctx context.Context, id string, all bool) (any, error) {
	if all {
		n, err := m.tr.Clear()
		if err != nil {
			return nil, err
		}
		audit.Emit(ctx, audit.Event{Event: "file.trash_clear", Tool: "file.trash_purge", Actor: actorFrom(ctx),
			Extra: map[string]any{"removed": n}})
		return map[string]any{"removed": n}, nil
	}
	e, err := m.tr.Get(strings.TrimSpace(id))
	if errors.Is(err, trash.ErrNotFound) {
		return nil, &toolError{code: "trash_not_found", msg: "trash entry not found"}
	}
	if err != nil {
		return nil, err
	}
	if err := m.tr.RemoveEntry(e.ID); err != nil {
		return nil, err
	}
	audit.Emit(ctx, audit.Event{Event: "file.trash_purge", Tool: "file.trash_purge", Actor: actorFrom(ctx),
		Path: e.OriginalPath, Extra: map[string]any{"trash_id": e.ID}})
	return map[string]any{"id": e.ID, "purged": true}, nil
}
