package dockerctl

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestTagImageSendsRepoAndTag(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/images/alpine:3.20/tag":
			if r.URL.Query().Get("repo") != "registry.example.com/team/app" ||
				r.URL.Query().Get("tag") != "1.0" {
				t.Errorf("tag query = %s", r.URL.RawQuery)
			}
			w.WriteHeader(http.StatusCreated)
		case "/v1.45/images/json":
			_, _ = io.WriteString(w, `[{"Id":"sha256:abc","RepoTags":["registry.example.com/team/app:1.0"]}]`)
		case "/v1.45/containers/json":
			// P10 T11: the image projection now asks which containers use it.
			_, _ = io.WriteString(w, `[]`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	out, err := client.TagImage(context.Background(), "alpine:3.20", "registry.example.com/team/app:1.0")
	if err != nil || out.Target != "registry.example.com/team/app:1.0" || out.ID != "sha256:abc" {
		t.Fatalf("tag = %+v err=%v", out, err)
	}
	if _, err := client.TagImage(context.Background(), "alpine:3.20", "bad/repo:tag:extra"); err == nil {
		t.Fatal("bad target must be refused")
	}
}

func TestPushRequiresRegistryAndSendsAuth(t *testing.T) {
	var authHeader string
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/images/registry.example.com/team/app/push" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		authHeader = r.Header.Get("X-Registry-Auth")
		_, _ = io.WriteString(w, `{"status":"Pushing","id":"a","progressDetail":{"current":5,"total":10}}`+"\n"+
			`{"status":"Pushed","id":"a"}`+"\n")
	})
	if err := client.PushWithProgress(context.Background(), "alpine:3.20", nil, nil); err == nil {
		t.Fatal("a bare docker.io name must not be pushed")
	}
	var last protocol.DockerPushProgress
	err := client.PushWithProgress(context.Background(), "registry.example.com/team/app:1.0",
		&RegistryAuth{Username: "u", Password: "p", Server: "registry.example.com"},
		func(p protocol.DockerPushProgress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	if last.LayersDone != 1 || last.LayersTotal != 1 {
		t.Fatalf("progress = %+v", last)
	}
	raw, err := base64.URLEncoding.DecodeString(authHeader)
	if err != nil {
		t.Fatalf("auth header = %q", authHeader)
	}
	var creds map[string]string
	if err := json.Unmarshal(raw, &creds); err != nil || creds["username"] != "u" {
		t.Fatalf("creds = %v err=%v", creds, err)
	}
}

func TestExportImageWritesFile(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("tar-bytes"))
	})
	dest := filepath.Join(t.TempDir(), "out.tar")
	n, err := client.ExportImage(context.Background(), "alpine:3.20", dest)
	if err != nil || n != 9 {
		t.Fatalf("export = %d err=%v", n, err)
	}
	raw, _ := os.ReadFile(dest)
	if string(raw) != "tar-bytes" {
		t.Fatalf("content = %q", raw)
	}
	info, _ := os.Stat(dest)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}

func writeTarGz(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := []byte("layer")
	_ = tw.WriteHeader(&tar.Header{Name: "layer.tar", Mode: 0o600, Size: int64(len(payload))})
	_, _ = tw.Write(payload)
	_ = tw.Close()
	_ = gz.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadImageDecompressesGzip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "img.tar.gz")
	writeTarGz(t, path)
	var sawStream bool
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/images/load" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		tr := tar.NewReader(bytes.NewReader(body))
		hdr, err := tr.Next()
		if err != nil || hdr.Name != "layer.tar" {
			t.Errorf("daemon got %v err=%v", hdr, err)
		}
		sawStream = true
		_, _ = io.WriteString(w, `{"stream":"Loaded image: alpine:3.20"}`+"\n")
	})
	out, err := client.LoadImage(context.Background(), path)
	if err != nil || !sawStream {
		t.Fatalf("load = %+v err=%v", out, err)
	}
	if len(out.Loaded) != 1 || out.Loaded[0] != "alpine:3.20" {
		t.Fatalf("loaded = %+v", out.Loaded)
	}
	if !strings.Contains(out.Output, "Loaded image") {
		t.Fatalf("output = %q", out.Output)
	}
}

func TestPullWithAuthSendsRegistryHeader(t *testing.T) {
	var headers []string
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/images/create" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		headers = append(headers, r.Header.Get("X-Registry-Auth"))
		_, _ = io.WriteString(w, `{"status":"Pulling"}`+"\n"+`{"status":"Downloaded"}`+"\n")
	})
	if _, err := client.PullWithAuth(context.Background(), "registry.example.com/team/app:1.0",
		&RegistryAuth{Username: "u", Password: "p", Server: "registry.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.PullWithProgress(context.Background(), "alpine:3.20", nil); err != nil {
		t.Fatal(err)
	}
	if len(headers) != 2 || headers[0] == "" || headers[1] != "" {
		t.Fatalf("headers = %v", headers)
	}
	raw, err := base64.URLEncoding.DecodeString(headers[0])
	if err != nil {
		t.Fatal(err)
	}
	var creds map[string]string
	if err := json.Unmarshal(raw, &creds); err != nil {
		t.Fatal(err)
	}
	if creds["username"] != "u" || creds["password"] != "p" ||
		creds["serveraddress"] != "registry.example.com" {
		t.Fatalf("creds = %v", creds)
	}
}
