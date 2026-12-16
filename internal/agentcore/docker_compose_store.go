package agentcore

//lint:allow-exec compose projects run the Docker CLI with a project name the
//lint:allow-exec agent validated and a directory the agent itself resolved and
//lint:allow-exec owns. No part of the command line comes from the panel except
//lint:allow-exec the project name and the fixed verb.

// Compose project discovery and the fixed CLI runner. Split from
// docker_compose.go to stay inside the file budget and to keep the mapping
// rules (which directory belongs to a project) apart from the save verbs.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// Projects merges what the daemon shows (from labels) with the files the panel
// stores, so a stopped project is still listed and editable. A stored custom
// directory is authoritative: the labels of an old `up` may still name the
// directory the project used before it was moved.
func (m *composeManager) Projects(ctx context.Context) (protocol.DockerComposeList, error) {
	stored, _ := m.stored(ctx)
	list, err := m.client.ComposeProjects(ctx)
	if err != nil && len(stored) == 0 {
		return protocol.DockerComposeList{}, err
	}
	byName := make(map[string]int, len(list.Projects))
	for i := range list.Projects {
		byName[list.Projects[i].Name] = i
	}
	for _, item := range stored {
		if idx, ok := byName[item.Name]; ok {
			mergeStoredProject(&list.Projects[idx], item)
			continue
		}
		list.Projects = append(list.Projects, item)
	}
	for i := range list.Projects {
		fillProjectDirInfo(m, &list.Projects[i])
	}
	sort.Slice(list.Projects, func(i, j int) bool { return list.Projects[i].Name < list.Projects[j].Name })
	list.Count = len(list.Projects)
	return list, nil
}

// mergeStoredProject keeps the daemon's container half and replaces the file
// half with what the panel stores.
func mergeStoredProject(dst *protocol.DockerComposeProject, stored protocol.DockerComposeProject) {
	dst.PanelManaged = true
	dst.Source = stored.Source
	dst.WorkingDir = stored.WorkingDir
	dst.StorageSource = stored.StorageSource
	dst.DefaultDir = stored.DefaultDir
	if len(dst.Services) == 0 {
		dst.Services = stored.Services
	}
	// Warnings come from the panel's own file, not from the labels, so they
	// replace whatever the daemon half knew (which is always nothing).
	dst.Warnings = stored.Warnings
}

// fillProjectDirInfo answers the two fields every list row needs. A project the
// panel never stored is "discovered": its labels are all the daemon exposes,
// and the default directory is still a useful suggestion.
func fillProjectDirInfo(m *composeManager, p *protocol.DockerComposeProject) {
	if p.DefaultDir == "" {
		p.DefaultDir = m.defaultDir(p.Name)
	}
	if p.StorageSource == "" {
		p.StorageSource = composeSourceDiscovered
	}
}

// stored lists the panel's own projects: directories under the default Compose
// root and every persisted custom mapping. A custom record is listed even if
// its file has disappeared, so Remove can clean up the mapping and directory.
func (m *composeManager) stored(ctx context.Context) ([]protocol.DockerComposeProject, error) {
	byName := map[string]protocol.DockerComposeProject{}
	entries, err := os.ReadDir(m.root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(m.root, entry.Name())
		item, ok := m.storedProject(entry.Name(), dir, sourceDirDefault)
		if !ok {
			continue
		}
		byName[item.Name] = item
	}
	custom, err := m.customProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, item := range custom {
		byName[item.Name] = item
	}
	out := make([]protocol.DockerComposeProject, 0, len(byName))
	for _, item := range byName {
		out = append(out, item)
	}
	return out, nil
}

func (m *composeManager) customProjects(ctx context.Context) ([]protocol.DockerComposeProject, error) {
	if m.dirs == nil {
		return nil, nil
	}
	records, err := m.dirs.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.DockerComposeProject, 0, len(records))
	for _, rec := range records {
		item, ok := m.storedProject(rec.Project, rec.Dir, rec.Source)
		if !ok && rec.Source == sourceDirCustom {
			// The mapping is proof the panel owns the project even when the
			// file is missing; keep it removable instead of hiding it.
			item = protocol.DockerComposeProject{Name: rec.Project}
			ok = true
		}
		if !ok {
			continue
		}
		if item.WorkingDir == "" {
			item.WorkingDir = rec.Dir
		}
		item.StorageSource = rec.Source
		out = append(out, item)
	}
	return out, nil
}

func (m *composeManager) storedProject(name, dir, source string) (protocol.DockerComposeProject, bool) {
	path := filepath.Join(dir, composeFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return protocol.DockerComposeProject{}, false
	}
	services, warnings, _ := validateComposeFile(string(raw), m.policy(dir))
	item := protocol.DockerComposeProject{
		Name: name, Services: services, Warnings: append(warnings, composeOverrideNote(dir)...),
		PanelManaged: true, Source: path,
		WorkingDir: dir, StorageSource: source, DefaultDir: m.defaultDir(name),
		Containers: []protocol.DockerComposeContainer{},
	}
	return item, true
}

// locate resolves a project to its stored directory and compose file. The
// project name must be one the compose CLI itself accepts, and a persisted
// custom directory is re-checked against the host rules before any read or CLI
// verb uses it: a tampered or corrupted row must not turn this into a read or
// a `compose up` in a tree the operator never named. The derived default
// directory needs no such guard: it is composed from this manager's own
// ComposeRoot.
func (m *composeManager) locate(ctx context.Context, project string) (string, string, error) {
	name, err := composeProjectName(project)
	if err != nil {
		return "", "", err
	}
	return m.locateDir(ctx, name)
}

// locateDir is locate for a name that already passed a grammar check. Remove
// uses it with the wider NormalizeProject grammar: a project the CLI refuses to
// name can still be cleaned up, because that one path runs no CLI command.
func (m *composeManager) locateDir(ctx context.Context, name string) (string, string, error) {
	dir, source, err := m.projectDir(ctx, name)
	if err != nil {
		return "", "", err
	}
	if dir == string(os.PathSeparator) || !filepath.IsAbs(dir) {
		return "", "", dockerctl.Coded(protocol.CodeDockerComposeInvalid, "项目路径无效")
	}
	if source != sourceDirDefault || dir != m.defaultDir(name) {
		if err := m.validateStoredCustomDir(dir); err != nil {
			return "", "", err
		}
	}
	return name, filepath.Join(dir, composeFileName), nil
}

// composeProjectName is dockerctl.NormalizeProject plus the grammar the compose
// CLI enforces on --project-name. NormalizeProject is deliberately wider (it
// also serves the label-level up/down, which match a project case-insensitively),
// but a file-level project is started, logged and removed by the CLI: a name it
// rejects would be stored, never started, and could not be removed again.
func composeProjectName(raw string) (string, error) {
	name, err := dockerctl.NormalizeProject(raw)
	if err != nil {
		return "", err
	}
	if !composeCLIProjectName(name) {
		return "", dockerctl.Coded(protocol.CodeDockerComposeInvalid,
			"Compose 项目名只能包含小写字母、数字、下划线和连字符，并以字母或数字开头")
	}
	return name, nil
}

// composeCLIProjectName mirrors the CLI's rule: lowercase alphanumerics,
// hyphens and underscores, starting with a letter or a digit.
func composeCLIProjectName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || i > 0 && (r == '_' || r == '-')
		if !ok {
			return false
		}
	}
	return true
}

// writeFile creates the project directory and replaces the file atomically.
func (m *composeManager) writeFile(dir, body string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "创建项目目录失败："+err.Error())
	}
	tmp, err := os.CreateTemp(dir, ".compose-*.yaml")
	if err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "写入 compose 文件失败："+err.Error())
	}
	name := tmp.Name()
	if _, err := tmp.WriteString(body); err != nil {
		tmp.Close()
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "写入 compose 文件失败："+err.Error())
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "写入 compose 文件失败："+err.Error())
	}
	if err := os.Chmod(name, 0o600); err != nil {
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "设置 compose 文件权限失败")
	}
	if err := os.Rename(name, filepath.Join(dir, composeFileName)); err != nil {
		os.Remove(name)
		return dockerctl.Coded(protocol.CodeDockerError, "替换 compose 文件失败")
	}
	return nil
}

// run executes one compose verb in the project's stored directory.
func (m *composeManager) run(ctx context.Context, project string, args ...string) (string, error) {
	dir, _, err := m.projectDir(ctx, project)
	if err != nil {
		return "", err
	}
	return m.runIn(ctx, dir, project, args...)
}

// runIn is run with the directory already resolved. SaveProject uses it after
// writing a new mapping, so pull/up cannot read an older mapping.
//
// The CLI loads the default override file next to compose.yaml only when it is
// given no --file, so the panel passes that file itself: the project directory
// then means the same thing to the panel and to a plain `docker compose` in it
// (a restored bundle rewrites its ports in the override file). `down` is the one
// exception: Remove deletes the whole project, and a service that exists only in
// the override is an orphan to it, so it has to go with the rest.
func (m *composeManager) runIn(ctx context.Context, dir, project string, args ...string) (string, error) {
	base, err := m.command()
	if err != nil {
		return "", err
	}
	argv := append(append([]string{}, base...), "--project-directory", dir,
		"--project-name", project, "--file", filepath.Join(dir, composeFileName))
	if len(args) > 0 && args[0] != "down" {
		if name := composeOverrideFile(dir); name != "" {
			argv = append(argv, "--file", filepath.Join(dir, name))
		}
	}
	argv = append(argv, args...)
	runCtx, cancel := context.WithTimeout(ctx, composeWriteTimeout)
	defer cancel()
	stdout, stderr, err := m.runCmd(runCtx, argv[0], argv[1:])
	out := combineComposeOutput(stdout, stderr)
	if err != nil {
		if strings.TrimSpace(out) == "" {
			out = err.Error()
		}
		// A CLI the budget killed is a timeout, not a compose error: the caller
		// and the UI must be able to tell "it failed" from "it ran out of time".
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return out, dockerctl.Coded(protocol.CodeDockerTimeout, "compose 命令超时："+out)
		}
		return out, dockerctl.Coded(protocol.CodeDockerError, out)
	}
	return out, nil
}

// composeOverrideNames is the CLI's own discovery order for an override file
// next to compose.yaml: the first name that exists is the one it loads.
var composeOverrideNames = []string{
	"compose.override.yml", "compose.override.yaml",
	"docker-compose.override.yml", "docker-compose.override.yaml",
}

// composeOverrideFile returns the override file the CLI would load in dir, or
// "" when there is none. The panel never writes one: it comes from a restored
// bundle or from the operator.
func composeOverrideFile(dir string) string {
	for _, name := range composeOverrideNames {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return name
		}
	}
	return ""
}

// composeOverrideNote is the risk note for a project whose directory holds an
// override file: the panel shows and validates compose.yaml only, so whatever
// the override adds is not in the warning list.
func composeOverrideNote(dir string) []string {
	name := composeOverrideFile(dir)
	if name == "" {
		return nil
	}
	return []string{"项目目录中的覆盖文件 " + name +
		"（面板未校验其内容；除删除项目外，compose 动作会与 compose.yaml 一并加载）"}
}

// command prefers the v2 plugin and falls back to the legacy binary.
func (m *composeManager) command() ([]string, error) {
	if _, err := m.runner.LookPath("docker"); err == nil {
		return []string{"docker", "compose"}, nil
	}
	if _, err := m.runner.LookPath("docker-compose"); err == nil {
		return []string{"docker-compose"}, nil
	}
	return nil, errComposeMissing
}

// runCompose starts the compose CLI with a fixed argv built by the manager.
func runCompose(ctx context.Context, name string, args []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "COMPOSE_PROGRESS=plain", "DOCKER_CLI_HINTS=false")
	var stdout, stderr tailBuffer
	stdout.limit, stderr.limit = composeOutputLimit, composeOutputLimit
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// tailBuffer keeps the last N bytes, which is where compose puts the reason a
// command failed.
type tailBuffer struct {
	buf   []byte
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if b.limit > 0 && len(b.buf) > b.limit {
		b.buf = append([]byte{}, b.buf[len(b.buf)-b.limit:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte { return b.buf }
