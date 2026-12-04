package docker

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func imageAgent() *fakeDockerAgent {
	return &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionImageTag:
			return protocol.DockerImageTagResult{Source: req.ID, Target: req.Reference, ID: "sha256:abc"}, nil
		case protocol.DockerActionImagePush:
			return protocol.DockerPushProgress{
				Reference: req.Reference, Registry: "registry.example.com", Running: true,
			}, nil
		case protocol.DockerActionPushStatus, protocol.DockerActionPushCancel:
			return protocol.DockerPushProgress{Reference: "registry.example.com/team/app:1.0", Done: true}, nil
		case protocol.DockerActionImageSave:
			return protocol.DockerImageSaveResult{
				Reference: req.Reference, Name: "alpine_3.20-1.tar", Bytes: 9, Path: "/x",
			}, nil
		case protocol.DockerActionImageLoad:
			return protocol.DockerImageLoadResult{Bytes: 4, Loaded: []string{"alpine:3.20"}}, nil
		case protocol.DockerActionImageBuild:
			return protocol.DockerBuildProgress{Tag: req.Reference, Running: true}, nil
		default:
			return protocol.DockerBuildProgress{Tag: "app:1.0", Done: true}, nil
		}
	}}
}

func TestDockerImageTagPushSaveRoutes(t *testing.T) {
	agent := imageAgent()
	m := enabledModule(agent, "web")

	rec := serveDocker(t, m, dockerRequest(http.MethodPost, "/images/tag",
		`{"source":"alpine:3.20","target":"registry.example.com/team/app:1.0"}`, true))
	if rec.Code != http.StatusOK || agent.last().ID != "alpine:3.20" ||
		agent.last().Reference != "registry.example.com/team/app:1.0" {
		t.Fatalf("tag = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/images/push",
		`{"reference":"registry.example.com/team/app:1.0","username":"u","password":"p"}`, true))
	if rec.Code != http.StatusAccepted || agent.last().Username != "u" ||
		agent.last().Password != "p" || agent.last().Action != protocol.DockerActionImagePush {
		t.Fatalf("push = %d %s req=%+v", rec.Code, rec.Body.String(), agent.last())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/images/push/status", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"done":true`) {
		t.Fatalf("push status = %d %s", rec.Code, rec.Body.String())
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodPost, "/images/save",
		`{"reference":"alpine:3.20"}`, true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"alpine_3.20-1.tar"`) {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerImageExportDownload(t *testing.T) {
	m := enabledModule(&fakeDockerAgent{}, "web")
	root := t.TempDir()
	m.deps.Root = root
	dir := filepath.Join(root, "state", "images", "exports")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "alpine_3.20-1.tar"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("tar-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := serveDocker(t, m, dockerRequest(http.MethodGet, "/images/export?name="+name, "", true))
	if rec.Code != http.StatusOK || rec.Body.String() != "tar-bytes" {
		t.Fatalf("export = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, name) {
		t.Fatalf("disposition = %q", got)
	}

	rec = serveDocker(t, m, dockerRequest(http.MethodGet, "/images/export?name=../secret", "", true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("traversal = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerImageLoadUploadsToInbox(t *testing.T) {
	agent := imageAgent()
	m := enabledModule(agent, "web")
	m.deps.Root = t.TempDir()

	req := dockerRequest(http.MethodPost, "/images/load", "", true)
	req.Body = http.NoBody
	req = req.Clone(req.Context())
	req.Body = nopCloser{bytes.NewReader([]byte("tarball"))}
	rec := serveDocker(t, m, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"loaded":["alpine:3.20"]`) {
		t.Fatalf("load = %d %s", rec.Code, rec.Body.String())
	}
	path := agent.last().Path
	if !strings.HasPrefix(path, filepath.Join(m.deps.Root, "state", "images", "inbox")) {
		t.Fatalf("upload path = %q", path)
	}
	if agent.last().Action != protocol.DockerActionImageLoad {
		t.Fatalf("action = %q", agent.last().Action)
	}
}

func TestDockerImageBuildNeedsContext(t *testing.T) {
	m := enabledModule(imageAgent(), "web")
	m.deps.Root = t.TempDir()
	req := dockerRequest(http.MethodPost, "/images/build?tag=app:1.0", "", true)
	rec := serveDocker(t, m, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty build = %d %s", rec.Code, rec.Body.String())
	}
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }
