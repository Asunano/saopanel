package agentcore

// Compose project directories (P11). A default project lives under the
// canonical ComposeRoot; a custom directory is an absolute path the operator
// chose. The mapping is persisted in the agent database so file/list/up/down/
// logs/backup still find the project after a restart.
//
// Validation is deliberately local to the node: the panel can reject an
// obviously bad string, but only the agent knows its own roots and which
// directories other projects already own. The rules here answer three
// questions: is this a dedicated directory (not "/" and not an ancestor of a
// panel-owned tree), is it already another project's directory, and does a
// symlink point somewhere else than the string says.
//
// database/sql stays in internal/core/composerepo; this file talks through a
// small interface so the compose manager itself stays DB-free and testable.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/composerepo"
	"saopanel/internal/core/store"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	sourceDirDefault        = "default"
	sourceDirCustom         = "custom"
	composeSourceDiscovered = "discovered"
)

// composeProjectRecord is the mapping the manager needs; it deliberately has no
// node id, because this repository is only ever built for one node.
type composeProjectRecord struct {
	Project string
	Dir     string
	Source  string
}

// composeProjectDirs is the storage seam. Nil means the agent has no database:
// default projects still work, a custom directory is refused instead of being
// lost on the next restart.
type composeProjectDirs interface {
	Get(ctx context.Context, project string) (composeProjectRecord, bool, error)
	Upsert(ctx context.Context, rec composeProjectRecord) error
	Delete(ctx context.Context, project string) error
	List(ctx context.Context) ([]composeProjectRecord, error)
}

// composeSaveOptions is one save request after the protocol fields are mapped.
// Start is the historical Up default; Pull is honoured only while starting.
type composeSaveOptions struct {
	Project    string
	ProjectDir string
	Body       string
	Env        string
	Start      bool
	Pull       bool
}

type dbComposeDirs struct {
	repo *composerepo.Repo
}

// newComposeProjectDirs wires the repository from the agent database. A nil or
// connectionless database returns nil, which is the documented no-persistence
// mode.
func newComposeProjectDirs(db *store.DB) composeProjectDirs {
	if db == nil || db.SQL() == nil {
		return nil
	}
	return dbComposeDirs{repo: composerepo.New(db.SQL(), nil)}
}

func (d dbComposeDirs) Get(ctx context.Context, project string) (composeProjectRecord, bool, error) {
	rec, err := d.repo.Get(ctx, project)
	if errors.Is(err, composerepo.ErrNotFound) {
		return composeProjectRecord{}, false, nil
	}
	if err != nil {
		return composeProjectRecord{}, false, err
	}
	return composeProjectRecord{Project: rec.Project, Dir: rec.Dir, Source: rec.Source}, true, nil
}

func (d dbComposeDirs) Upsert(ctx context.Context, rec composeProjectRecord) error {
	return d.repo.Upsert(ctx, composerepo.Record{
		Project: rec.Project, Dir: rec.Dir, Source: rec.Source,
	})
}

func (d dbComposeDirs) Delete(ctx context.Context, project string) error {
	return d.repo.Delete(ctx, project)
}

func (d dbComposeDirs) List(ctx context.Context) ([]composeProjectRecord, error) {
	records, err := d.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]composeProjectRecord, 0, len(records))
	for _, rec := range records {
		out = append(out, composeProjectRecord{Project: rec.Project, Dir: rec.Dir, Source: rec.Source})
	}
	return out, nil
}

// defaultDir is the one place the default project directory is composed.
func (m *composeManager) defaultDir(project string) string {
	return filepath.Join(m.root, project)
}

// lookup reads the persisted mapping, tolerating a manager without a database.
func (m *composeManager) lookup(ctx context.Context, project string) (composeProjectRecord, bool, error) {
	if m.dirs == nil {
		return composeProjectRecord{}, false, nil
	}
	return m.dirs.Get(ctx, project)
}

// projectDir resolves a project's directory for a read or CLI verb. A missing
// mapping means the derived default, which is how a project that predates the
// table is still found.
func (m *composeManager) projectDir(ctx context.Context, project string) (string, string, error) {
	if rec, found, err := m.lookup(ctx, project); err != nil {
		return "", "", dockerctl.Coded(protocol.CodeDockerError, "读取 Compose 项目目录失败")
	} else if found {
		return rec.Dir, rec.Source, nil
	}
	return m.defaultDir(project), sourceDirDefault, nil
}

// resolveProjectDir decides the directory for a save. An empty request keeps an
// existing mapping, otherwise it uses the derived default. A custom directory
// must be safe, must not collide with another project and is persisted.
func (m *composeManager) resolveProjectDir(ctx context.Context, project, requested string) (string, string, error) {
	existing, found, err := m.lookup(ctx, project)
	if err != nil {
		return "", "", dockerctl.Coded(protocol.CodeDockerError, "读取 Compose 项目目录失败")
	}
	if strings.TrimSpace(requested) == "" {
		if found {
			// Re-saves keep the stored directory, but the static host rules
			// still apply: a tampered row must not write into /etc or through
			// a symlink the operator created after the save. The emptiness
			// rule does not: the project owns the directory, and files the
			// operator added next to it are preserved by Remove.
			if existing.Source != sourceDirDefault || existing.Dir != m.defaultDir(project) {
				if err := m.validateStoredCustomDir(existing.Dir); err != nil {
					return "", "", err
				}
			}
			return existing.Dir, existing.Source, nil
		}
		return m.defaultDir(project), sourceDirDefault, nil
	}
	clean, err := dockerctl.NormalizeComposeProjectDir(requested)
	if err != nil {
		return "", "", err
	}
	if clean == m.defaultDir(project) {
		if found && existing.Dir != clean {
			return "", "", composeDirConflict(project)
		}
		return clean, sourceDirDefault, nil
	}
	if m.dirs == nil {
		return "", "", dockerctl.Coded(protocol.CodeDockerError,
			"自定义 Compose 项目目录需要 agent 数据库")
	}
	if found && existing.Dir != clean {
		return "", "", composeDirConflict(project)
	}
	records, err := m.dirs.List(ctx)
	if err != nil {
		return "", "", dockerctl.Coded(protocol.CodeDockerError, "读取 Compose 项目目录失败")
	}
	if err := m.validateCustomDir(clean, project, records); err != nil {
		return "", "", err
	}
	// The directory is adopted (not merely re-saved), so it must be empty:
	// adopting a directory that already holds files would write into someone
	// else's tree. A project that already owns its directory may be saved
	// again after the operator added files; Remove preserves those.
	if !found {
		if err := m.checkDefaultDirUnused(project); err != nil {
			return "", "", err
		}
		if err := checkAdoptableDir(clean); err != nil {
			return "", "", err
		}
	}
	return clean, sourceDirCustom, nil
}

// checkDefaultDirUnused refuses a custom directory for a project whose default
// directory already holds a compose file while no row maps the project (a
// restored or replaced database, or a directory made outside the panel). The
// default file would become a second, hidden copy of the project and reappear
// as a panel-managed one after the custom directory is removed.
func (m *composeManager) checkDefaultDirUnused(project string) error {
	dir := m.defaultDir(project)
	if _, err := os.Lstat(filepath.Join(dir, composeFileName)); err == nil {
		return refuseCustomDir("默认目录 " + dir + " 已有同名项目的 compose 文件，请先删除该文件或改用默认目录")
	}
	return nil
}

// persistProjectDir writes the mapping for every saved project. Defaults could
// be derived without a row, but one uniform row is what makes the list's
// storage_source and a later custom change honest.
func (m *composeManager) persistProjectDir(ctx context.Context, project, dir, source string) error {
	if m.dirs == nil {
		if source == sourceDirCustom {
			return dockerctl.Coded(protocol.CodeDockerError,
				"自定义 Compose 项目目录需要 agent 数据库")
		}
		return nil
	}
	if err := m.dirs.Upsert(ctx, composeProjectRecord{Project: project, Dir: dir, Source: source}); err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "保存 Compose 项目目录失败")
	}
	return nil
}

func composeDirConflict(project string) error {
	return dockerctl.Coded(protocol.CodeDockerComposeInvalid,
		"项目 "+project+" 已有不同的项目目录，不能直接改到新目录")
}

// validateCustomDir applies the agent-side rules that a path string alone
// cannot answer. A project directory is the root of its own relative binds, so
// it must be a dedicated directory: "/" or an ancestor of a panel-owned tree
// would make a later remove escape its project.
func (m *composeManager) validateCustomDir(clean, project string, records []composeProjectRecord) error {
	if clean == "" || !filepath.IsAbs(clean) {
		return refuseCustomDir("自定义项目目录必须是绝对路径")
	}
	if clean == string(os.PathSeparator) {
		return refuseCustomDir("自定义项目目录不能是 /")
	}
	if hasDotDotSegment(clean) {
		return refuseCustomDir("自定义项目目录不能含 ..")
	}
	if err := checkSystemRoot(clean); err != nil {
		return err
	}
	if err := m.checkPanelTrees(clean); err != nil {
		return err
	}
	for _, rec := range records {
		if rec.Project == project || strings.TrimSpace(rec.Dir) == "" {
			continue
		}
		other := filepath.Clean(rec.Dir)
		if clean == other || pathWithin(clean, other) || pathWithin(other, clean) {
			return refuseCustomDir("自定义项目目录与项目 " + rec.Project + " 的目录重叠")
		}
	}
	return checkSymlinkEscape(clean)
}

// checkPanelTrees refuses the panel's own tree: a project may not be inside
// <root> (every slot included, so a subdirectory nobody listed is still
// refused) and may not be an ancestor of any slot.
func (m *composeManager) checkPanelTrees(clean string) error {
	root := filepath.Clean(m.layout.Root())
	if root != "" && root != string(os.PathSeparator) && pathWithin(root, clean) {
		return refuseCustomDir("自定义项目目录不能位于面板目录 " + root + " 内")
	}
	protected := []string{
		root, m.layout.DockerRoot(), m.layout.DockerData(),
		m.layout.ComposeRoot(), m.layout.BindsRoot(), m.layout.ComposeBackupsRoot(),
		m.layout.Bin(), m.layout.Etc(), m.layout.Share(), m.layout.Manifests(),
		m.layout.Units(), m.layout.Apps(), m.layout.Log(), m.layout.State(),
		m.layout.WWW(), m.layout.Data(), m.layout.Snapshots(), m.layout.Work(),
	}
	for _, slot := range protected {
		slot = filepath.Clean(slot)
		if slot == "" || slot == string(os.PathSeparator) {
			continue
		}
		if pathWithin(clean, slot) {
			return refuseCustomDir("自定义项目目录不能包含面板目录 " + slot)
		}
	}
	return nil
}

// hasDotDotSegment checks the string, not the cleaned path: filepath.Clean
// would hide "../x" before the rule could see it.
func hasDotDotSegment(p string) bool {
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// pathWithin reports whether target is base or below it. Both are cleaned
// absolute paths; "/" is handled explicitly so a caller cannot turn it into
// "//x".
func pathWithin(base, target string) bool {
	base = filepath.Clean(base)
	target = filepath.Clean(target)
	if base == target {
		return true
	}
	if base == string(os.PathSeparator) {
		return filepath.IsAbs(target)
	}
	return strings.HasPrefix(target, base+string(os.PathSeparator))
}
