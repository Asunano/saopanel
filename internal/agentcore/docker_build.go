package agentcore

//lint:allow-exec image builds run the Docker CLI with a tag the panel validated
//lint:allow-exec and a context directory the agent extracted itself into its own
//lint:allow-exec tree. No path, Dockerfile name or build argument reaches argv
//lint:allow-exec without validation, and the context is extracted by the same
//lint:allow-exec safe extractor the file manager uses.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"saopanel/internal/archive"
	"saopanel/internal/core/rt"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	buildTimeout  = 30 * time.Minute
	buildLogLimit = 8 << 10
)

var dockerfileRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// buildManager runs one build at a time and keeps the tail of its log.
type buildManager struct {
	images *imageManager
	now    func() time.Time

	mu     sync.Mutex
	state  protocol.DockerBuildProgress
	cancel context.CancelFunc
}

func newBuildManager(images *imageManager) *buildManager {
	return &buildManager{images: images, now: time.Now}
}

func (m *buildManager) Start(uploadPath, tag, dockerfile string) (protocol.DockerBuildProgress, error) {
	ref, err := normalizeBuildTag(tag)
	if err != nil {
		return protocol.DockerBuildProgress{}, err
	}
	name := strings.TrimSpace(dockerfile)
	if name == "" {
		name = "Dockerfile"
	}
	if !dockerfileRE.MatchString(name) {
		return protocol.DockerBuildProgress{}, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"Dockerfile 名无效（只能是文件名，不含目录）")
	}
	source, err := m.images.stateFile(uploadPath, m.images.inbox)
	if err != nil {
		return protocol.DockerBuildProgress{}, err
	}
	m.mu.Lock()
	if m.state.Running {
		current := m.state
		m.mu.Unlock()
		return current, dockerctl.Coded(protocol.CodeDockerConflict,
			"已经有一个镜像构建在进行："+current.Tag)
	}
	buildCtx, cancel := context.WithCancel(context.Background())
	m.state = protocol.DockerBuildProgress{Tag: ref, Running: true, StartedAt: m.now().Unix()}
	m.cancel = cancel
	m.mu.Unlock()
	rt.Go("docker.build", func(context.Context) { m.run(buildCtx, source, ref, name) })
	return m.Status(), nil
}

func (m *buildManager) Status() protocol.DockerBuildProgress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *buildManager) Cancel() (protocol.DockerBuildProgress, error) {
	m.mu.Lock()
	cancel, running := m.cancel, m.state.Running
	m.mu.Unlock()
	if !running || cancel == nil {
		return m.Status(), dockerctl.Coded(protocol.CodeDockerConflict, "当前没有正在进行的镜像构建")
	}
	cancel()
	return m.Status(), nil
}

func (m *buildManager) run(ctx context.Context, source, tag, dockerfile string) {
	defer os.Remove(source)
	id, output, err := m.build(ctx, source, tag, dockerfile)
	switch {
	case err == nil:
		m.finish(func(state *protocol.DockerBuildProgress) {
			state.Done, state.ImageID, state.Output = true, id, output
		})
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		m.finish(func(state *protocol.DockerBuildProgress) {
			state.Canceled = true
			state.Error = "镜像构建已取消或超时"
			state.Output = output
		})
	default:
		m.finish(func(state *protocol.DockerBuildProgress) {
			state.Failed, state.Error, state.Output = true, err.Error(), output
		})
	}
}

func (m *buildManager) build(ctx context.Context, source, tag, dockerfile string) (string, string, error) {
	dir, err := m.contextDir()
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	if err := extractBuildContext(ctx, source, dir); err != nil {
		return "", "", err
	}
	file := filepath.Join(dir, dockerfile)
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return "", "", dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"构建上下文里没有 "+dockerfile)
	}
	output, err := m.runCLI(ctx, file, tag, dir)
	if err != nil {
		return "", output, err
	}
	return m.lookupTag(ctx, tag), output, nil
}

func (m *buildManager) contextDir() (string, error) {
	if err := os.MkdirAll(m.images.builds, 0o700); err != nil {
		return "", dockerctl.Coded(protocol.CodeDockerError, "无法创建构建目录")
	}
	dir, err := os.MkdirTemp(m.images.builds, "ctx-")
	if err != nil {
		return "", dockerctl.Coded(protocol.CodeDockerError, "无法创建构建目录")
	}
	return dir, nil
}

func extractBuildContext(ctx context.Context, source, dir string) error {
	format, err := archive.Detect(source)
	if err != nil || format != archive.FormatTarGz {
		return dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"构建上下文必须是 .tar.gz")
	}
	file, err := os.Open(source)
	if err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "无法读取构建上下文")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "无法读取构建上下文")
	}
	if _, err := archive.Extract(ctx, file, info.Size(), archive.FormatTarGz, dir); err != nil {
		return dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"构建上下文解压失败："+err.Error())
	}
	return nil
}

// runCLI streams the build log into the manager state while the CLI runs.
func (m *buildManager) runCLI(ctx context.Context, dockerfile, tag, dir string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "docker", "build",
		"--progress=plain", "-t", tag, "-f", dockerfile, dir)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		return "", dockerctl.Coded(protocol.CodeDockerError, "无法启动 docker build："+err.Error())
	}
	done := make(chan struct{})
	rt.Go("docker.build.log", func(context.Context) {
		defer close(done)
		reader := bufio.NewReader(pr)
		for {
			line, err := reader.ReadString('\n')
			if line != "" {
				m.appendOutput(line)
			}
			if err != nil {
				return
			}
		}
	})
	err := cmd.Wait()
	pw.Close()
	<-done
	output := m.Status().Output
	if err != nil {
		if runCtx.Err() != nil {
			return output, runCtx.Err()
		}
		return output, dockerctl.Coded(protocol.CodeDockerError,
			"docker build 失败："+lastLine(output, err))
	}
	return output, nil
}

func lastLine(output string, err error) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
		return strings.TrimSpace(lines[len(lines)-1])
	}
	return err.Error()
}

func (m *buildManager) appendOutput(chunk string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.Output += chunk
	if len(m.state.Output) > buildLogLimit {
		m.state.Output = "…" + m.state.Output[len(m.state.Output)-buildLogLimit:]
		m.state.Truncated = true
	}
}

// lookupTag finds the image the build just produced.
func (m *buildManager) lookupTag(ctx context.Context, tag string) string {
	images, err := m.images.client.ListImages(ctx)
	if err != nil {
		return ""
	}
	for _, img := range images.Images {
		for _, ref := range img.RepoTags {
			if ref == tag {
				return img.ID
			}
		}
	}
	return ""
}

// normalizeBuildTag insists on an explicit tag: an untagged build would replace
// :latest silently, which is a decision the page should not make for the user.
func normalizeBuildTag(raw string) (string, error) {
	ref, err := dockerctl.NormalizeImageRef(raw)
	if err != nil {
		return "", err
	}
	lastSlash, lastColon := strings.LastIndex(ref, "/"), strings.LastIndex(ref, ":")
	if lastColon <= lastSlash || lastColon == len(ref)-1 {
		return "", dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"构建镜像必须带 tag，例如 app:1.0")
	}
	return ref, nil
}

func (m *buildManager) finish(mutate func(*protocol.DockerBuildProgress)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mutate(&m.state)
	m.state.Running = false
	m.state.FinishedAt = m.now().Unix()
	m.cancel = nil
}
