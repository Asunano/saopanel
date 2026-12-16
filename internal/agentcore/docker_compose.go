package agentcore

//lint:allow-exec compose projects run the Docker CLI with a project name the
//lint:allow-exec agent validated and a file path the agent itself owns. No part
//lint:allow-exec of the command line comes from the panel except the project
//lint:allow-exec name and -d/--volumes switches.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const (
	composeFileLimit    = 128 << 10 // one compose file
	composeOutputLimit  = 8 << 10   // tail kept from one command
	composeWriteTimeout = 10 * time.Minute
	composeFileName     = "compose.yaml"
	maxComposeServices  = 64
)

var errComposeMissing = dockerctl.Coded(protocol.CodeDockerUnavailable,
	"没有找到 docker compose（需要 docker compose 插件或 docker-compose）")

// composeManager owns the panel's compose tree and the CLI calls for it.
type composeManager struct {
	// layout is the install tree this manager serves; root is its canonical
	// ComposeRoot. Carrying the layout (instead of reading paths.Default())
	// keeps a test's temporary root, its bind policy and its backup root in one
	// consistent tree.
	layout paths.Layout
	root   string
	client *dockerctl.Client
	// dirs persists the project -> directory mapping (default or custom). Nil
	// means no agent database: default projects still work, a custom directory
	// is refused rather than silently forgotten on restart.
	dirs composeProjectDirs
	// bindRoots are the only host trees a service volume may bind from. They
	// are the same www/ and data/ roots the create form uses.
	bindRoots []string
	runner    dockerHostRunner
	// runCmd is the process seam: production uses runCompose, tests capture the
	// argv without starting anything.
	runCmd func(ctx context.Context, name string, args []string) ([]byte, []byte, error)
}

func newComposeManager(root string, client *dockerctl.Client) *composeManager {
	layout := paths.Under(root)
	return &composeManager{
		layout:    layout,
		root:      layout.ComposeRoot(),
		client:    client,
		bindRoots: []string{layout.WWW(), layout.Data()},
		runner:    execDockerHostRunner{},
		runCmd:    runCompose,
	}
}

// policy is the per-project half of the compose file rules. dir is the resolved
// project directory, so a custom directory's relative binds and build contexts
// are judged against the directory the file actually lives in.
func (m *composeManager) policy(dir string) composePolicy {
	return composePolicy{
		roots:      append([]string{}, m.bindRoots...),
		projectDir: dir,
	}
}

// Storage reports the canonical roots. It is a read from the manager's own
// layout, so the answer cannot drift from the paths the writes use.
func (m *composeManager) Storage() protocol.DockerComposeStorage {
	return protocol.DockerComposeStorage{
		DockerRoot:  m.layout.DockerRoot(),
		DataRoot:    m.layout.DockerData(),
		ComposeRoot: m.layout.ComposeRoot(),
		BindsRoot:   m.layout.BindsRoot(),
		BackupsRoot: m.layout.ComposeBackupsRoot(),
	}
}

// Save validates the file, writes it atomically and, unless the caller only
// stores it, starts the project.
func (m *composeManager) Save(ctx context.Context, project, body string, start bool) (protocol.DockerComposeSaveResult, error) {
	return m.SaveWithEnv(ctx, project, body, "", start)
}

// SaveWithEnv is Save plus the optional .env body, with the default project
// directory and no pull. It is the historical entry point; the HTTP/API path
// calls SaveProject with a resolved directory and the optional pull switch.
func (m *composeManager) SaveWithEnv(ctx context.Context, project, body, env string,
	start bool) (protocol.DockerComposeSaveResult, error) {
	return m.SaveProject(ctx, composeSaveOptions{
		Project: project, Body: body, Env: env, Start: start,
	})
}

// SaveProject writes a compose file in its resolved directory (default or
// custom, persisted so a restart finds it), then optionally pulls and starts.
// Pull only runs for a start request: "save only" must not touch the daemon.
// A failed pull returns before `up`, so a typo'd tag leaves the stack untouched.
func (m *composeManager) SaveProject(ctx context.Context,
	opt composeSaveOptions) (protocol.DockerComposeSaveResult, error) {
	name, err := composeProjectName(opt.Project)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	dir, source, err := m.resolveProjectDir(ctx, name, opt.ProjectDir)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	services, warnings, err := validateComposeFile(opt.Body, m.policy(dir))
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	if err := m.writeFile(dir, opt.Body); err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	if err := m.writeComposeEnv(dir, opt.Env); err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	if err := m.persistProjectDir(ctx, name, dir, source); err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	out := protocol.DockerComposeSaveResult{
		Project: name, ProjectDir: dir, Path: filepath.Join(dir, composeFileName),
		Bytes: len(opt.Body), Services: services,
		Warnings: append(warnings, composeOverrideNote(dir)...),
	}
	if !opt.Start {
		return out, nil
	}
	if opt.Pull {
		log, err := m.runIn(ctx, dir, name, "pull")
		out.Output = log
		if err != nil {
			return out, fmt.Errorf("compose pull 失败：%w", err)
		}
		out.Pulled = true
	}
	log, err := m.runIn(ctx, dir, name, "up", "-d", "--remove-orphans")
	out.Output = joinComposeOutput(out.Output, log)
	if err != nil {
		return out, fmt.Errorf("compose up 失败：%w", err)
	}
	out.Started = true
	return out, nil
}

// File returns one stored file. Only the panel's own tree is readable: a
// project discovered from container labels has no file here.
func (m *composeManager) File(ctx context.Context, project string) (protocol.DockerComposeFile, error) {
	name, path, err := m.locate(ctx, project)
	if err != nil {
		return protocol.DockerComposeFile{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return protocol.DockerComposeFile{}, dockerctl.Coded(protocol.CodeDockerComposeNotFound,
			"项目 "+name+" 没有面板管理的 compose 文件")
	}
	if info.Size() > composeFileLimit {
		return protocol.DockerComposeFile{}, dockerctl.Coded(protocol.CodeDockerComposeInvalid,
			"compose 文件超过 128 KiB")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return protocol.DockerComposeFile{}, dockerctl.Coded(protocol.CodeDockerError, "读取 compose 文件失败")
	}
	services, _ := composeServices(string(raw), m.policy(filepath.Dir(path)))
	env, envPath, envBytes, envErr := m.readComposeEnv(filepath.Dir(path))
	if envErr != nil {
		return protocol.DockerComposeFile{}, envErr
	}
	return protocol.DockerComposeFile{
		Project: name, Path: path, Content: string(raw),
		Size: len(raw), UpdatedAt: info.ModTime().Unix(), Services: services,
		Env: env, EnvPath: envPath, EnvBytes: envBytes,
	}, nil
}

// Apply starts an existing file without changing it.
func (m *composeManager) Apply(ctx context.Context, project string) (protocol.DockerComposeSaveResult, error) {
	name, path, err := m.locate(ctx, project)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	if _, err := os.Stat(path); err != nil {
		return protocol.DockerComposeSaveResult{}, dockerctl.Coded(protocol.CodeDockerComposeNotFound,
			"项目 "+name+" 没有 compose 文件，先保存一份")
	}
	log, err := m.run(ctx, name, "up", "-d", "--remove-orphans")
	out := protocol.DockerComposeSaveResult{
		Project: name, ProjectDir: filepath.Dir(path), Path: path, Output: log, Started: true,
	}
	if err != nil {
		return out, fmt.Errorf("compose up 失败：%w", err)
	}
	return out, nil
}

// Logs tails a project's output. It never follows. A project the panel does
// not store has no file to load, so it answers the same 404 as File instead of
// letting the CLI report a missing path.
func (m *composeManager) Logs(ctx context.Context, project string, tail int) (protocol.DockerComposeLogs, error) {
	name, _, err := m.locateExisting(ctx, project)
	if err != nil {
		return protocol.DockerComposeLogs{}, err
	}
	if tail <= 0 {
		tail = 200
	}
	logs, err := m.run(ctx, name, "logs", "--no-color", "--tail", fmt.Sprint(tail))
	if err != nil {
		return protocol.DockerComposeLogs{}, err
	}
	out := protocol.DockerComposeLogs{Project: name, Logs: logs, Bytes: len(logs)}
	if len(logs) >= composeOutputLimit {
		out.Logs = logs[len(logs)-composeOutputLimit:]
		out.Bytes = len(out.Logs)
		out.Truncated = true
	}
	return out, nil
}

// Remove stops and deletes the project, then deletes the files the panel
// wrote. The confirmation is the project name; volumes are only removed when
// asked. Directory cleanup never recurses: a custom directory may hold files
// the operator put there, so it is only rmdir'd once it is empty and otherwise
// preserved and reported (see docker_compose_dir_policy.go).
//
// A project whose name the CLI rejects (one stored before the grammar check)
// cannot have been started by compose, so there is nothing for `down` to
// remove: composeDown is skipped and only the panel's files and the mapping go.
func (m *composeManager) Remove(ctx context.Context, project, confirm string, removeVolumes bool) (protocol.DockerComposeRemoveResult, error) {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return protocol.DockerComposeRemoveResult{}, err
	}
	_, file, err := m.locateDir(ctx, name)
	if err != nil {
		return protocol.DockerComposeRemoveResult{}, err
	}
	if _, err := dockerctl.NormalizeConfirm(confirm); err != nil {
		return protocol.DockerComposeRemoveResult{}, err
	}
	if confirm != name {
		return protocol.DockerComposeRemoveResult{}, dockerctl.Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入 Compose 项目名确认删除")
	}
	dir := filepath.Dir(file)
	// A persisted custom directory was validated when it was saved; a tampered
	// row must not turn this removal into a write into /etc or through a
	// symlink the operator created later. The default directory needs no such
	// guard: it is composed from this manager's own ComposeRoot.
	if _, source, err := m.projectDir(ctx, name); err != nil {
		return protocol.DockerComposeRemoveResult{}, err
	} else if source != sourceDirDefault || dir != m.defaultDir(name) {
		if err := assertRemovableCustomDir(dir); err != nil {
			return protocol.DockerComposeRemoveResult{}, err
		}
	}
	out, err := m.composeDown(ctx, name, removeVolumes)
	if err != nil {
		return out, err
	}
	kept, err := removeComposeProjectDir(dir)
	if err != nil {
		return out, err
	}
	out.DirPreserved = kept > 0
	out.DirPreservedEntries = kept
	if kept > 0 {
		out.Output = joinComposeOutput(out.Output, composeDirPreservedNote(dir, kept))
	}
	if m.dirs != nil {
		if err := m.dirs.Delete(ctx, name); err != nil {
			return out, dockerctl.Coded(protocol.CodeDockerError, "删除 Compose 项目目录映射失败")
		}
	}
	out.Removed = true
	return out, nil
}

// composeDown is the CLI half of Remove. A name the CLI rejects is the one
// case that runs no command: compose could never have created a container
// under it, so `down` would only fail and leave the project undeletable. The
// result says the command was skipped and reports no volume as removed.
func (m *composeManager) composeDown(ctx context.Context, name string, removeVolumes bool) (protocol.DockerComposeRemoveResult, error) {
	out := protocol.DockerComposeRemoveResult{Project: name}
	if !composeCLIProjectName(name) {
		out.Output = "已跳过 compose down（项目名不符合 CLI 语法）：只删除了面板文件与目录映射"
		return out, nil
	}
	args := []string{"down", "--remove-orphans"}
	if removeVolumes {
		args = append(args, "--volumes")
	}
	log, err := m.run(ctx, name, args...)
	out.Output, out.RemovedVolumes = log, removeVolumes
	if err != nil {
		return out, fmt.Errorf("compose down 失败：%w", err)
	}
	return out, nil
}
