package agentcore

//lint:allow-exec compose projects run the Docker CLI with a project name the
//lint:allow-exec agent validated and a file path the agent itself owns. No part
//lint:allow-exec of the command line comes from the panel except the project
//lint:allow-exec name and -d/--volumes switches.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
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
	root   string
	client *dockerctl.Client
	runner dockerHostRunner
	// runCmd is the process seam: production uses runCompose, tests capture the
	// argv without starting anything.
	runCmd func(ctx context.Context, name string, args []string) ([]byte, []byte, error)
}

func newComposeManager(root string, client *dockerctl.Client) *composeManager {
	return &composeManager{
		root:   filepath.Join(root, "compose"),
		client: client,
		runner: execDockerHostRunner{},
		runCmd: runCompose,
	}
}

// Save validates the file, writes it atomically and, unless the caller only
// stores it, starts the project.
func (m *composeManager) Save(ctx context.Context, project, body string, start bool) (protocol.DockerComposeSaveResult, error) {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	services, err := validateComposeFile(body)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	dir := filepath.Join(m.root, name)
	if err := m.writeFile(dir, body); err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	out := protocol.DockerComposeSaveResult{
		Project: name, Path: filepath.Join(dir, composeFileName),
		Bytes: len(body), Services: services,
	}
	if !start {
		return out, nil
	}
	log, err := m.run(ctx, name, "up", "-d", "--remove-orphans")
	out.Output = log
	if err != nil {
		return out, fmt.Errorf("compose up 失败：%w", err)
	}
	return out, nil
}

// File returns one stored file. Only the panel's own tree is readable: a
// project discovered from container labels has no file here.
func (m *composeManager) File(_ context.Context, project string) (protocol.DockerComposeFile, error) {
	name, path, err := m.locate(project)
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
	services, _ := composeServices(string(raw))
	return protocol.DockerComposeFile{
		Project: name, Path: path, Content: string(raw),
		Size: len(raw), UpdatedAt: info.ModTime().Unix(), Services: services,
	}, nil
}

// Apply starts an existing file without changing it.
func (m *composeManager) Apply(ctx context.Context, project string) (protocol.DockerComposeSaveResult, error) {
	name, path, err := m.locate(project)
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	if _, err := os.Stat(path); err != nil {
		return protocol.DockerComposeSaveResult{}, dockerctl.Coded(protocol.CodeDockerComposeNotFound,
			"项目 "+name+" 没有 compose 文件，先保存一份")
	}
	log, err := m.run(ctx, name, "up", "-d", "--remove-orphans")
	out := protocol.DockerComposeSaveResult{Project: name, Path: path, Output: log}
	if err != nil {
		return out, fmt.Errorf("compose up 失败：%w", err)
	}
	return out, nil
}

// Logs tails a project's output. It never follows.
func (m *composeManager) Logs(ctx context.Context, project string, tail int) (protocol.DockerComposeLogs, error) {
	name, _, err := m.locate(project)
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

// Remove stops and deletes the project, then deletes the file directory. The
// confirmation is the project name; volumes are only removed when asked.
func (m *composeManager) Remove(ctx context.Context, project, confirm string, removeVolumes bool) (protocol.DockerComposeRemoveResult, error) {
	name, file, err := m.locate(project)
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
	args := []string{"down", "--remove-orphans"}
	if removeVolumes {
		args = append(args, "--volumes")
	}
	log, err := m.run(ctx, name, args...)
	out := protocol.DockerComposeRemoveResult{Project: name, Output: log, RemovedVolumes: removeVolumes}
	if err != nil {
		return out, fmt.Errorf("compose down 失败：%w", err)
	}
	if err := os.RemoveAll(filepath.Dir(file)); err != nil {
		return out, dockerctl.Coded(protocol.CodeDockerError, "删除 compose 目录失败："+err.Error())
	}
	out.Removed = true
	return out, nil
}

// Projects merges what the daemon shows (from labels) with the files the panel
// stores, so a stopped project is still listed and editable.
func (m *composeManager) Projects(ctx context.Context) (protocol.DockerComposeList, error) {
	stored, _ := m.stored()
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
			list.Projects[idx].PanelManaged = true
			list.Projects[idx].Source = item.Source
			continue
		}
		list.Projects = append(list.Projects, item)
	}
	sort.Slice(list.Projects, func(i, j int) bool { return list.Projects[i].Name < list.Projects[j].Name })
	list.Count = len(list.Projects)
	return list, nil
}

// stored lists the files under the compose root as empty projects.
func (m *composeManager) stored() ([]protocol.DockerComposeProject, error) {
	entries, err := os.ReadDir(m.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]protocol.DockerComposeProject, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(m.root, entry.Name(), composeFileName)
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		services, _ := composeServices(string(raw))
		out = append(out, protocol.DockerComposeProject{
			Name: entry.Name(), Services: services, PanelManaged: true, Source: path,
			Containers: []protocol.DockerComposeContainer{},
		})
	}
	return out, nil
}

func (m *composeManager) locate(project string) (string, string, error) {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(m.root, name)
	// The name grammar has no separators, but the file is still built from a
	// cleaned path so a future grammar change cannot escape the root.
	if filepath.Dir(dir) != filepath.Clean(m.root) {
		return "", "", dockerctl.Coded(protocol.CodeDockerComposeInvalid, "项目路径无效")
	}
	return name, filepath.Join(dir, composeFileName), nil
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

// run executes one compose verb in the stored directory.
func (m *composeManager) run(ctx context.Context, project string, args ...string) (string, error) {
	base, err := m.command()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.root, project)
	argv := append(append([]string{}, base...), "--project-directory", dir,
		"--project-name", project, "--file", filepath.Join(dir, composeFileName))
	argv = append(argv, args...)
	runCtx, cancel := context.WithTimeout(ctx, composeWriteTimeout)
	defer cancel()
	stdout, stderr, err := m.runCmd(runCtx, argv[0], argv[1:])
	out := combineComposeOutput(stdout, stderr)
	if err != nil {
		if strings.TrimSpace(out) == "" {
			out = err.Error()
		}
		return out, dockerctl.Coded(protocol.CodeDockerError, out)
	}
	return out, nil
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
