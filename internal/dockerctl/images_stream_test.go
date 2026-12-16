package dockerctl

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

// progressFlood writes more than 16 MiB of daemon progress lines and then the
// terminal line a caller must see. The old readers capped the response at
// 16 MiB, so the terminal line was never reached and the pull or push was
// reported as an unparseable stream.
func progressFlood(w http.ResponseWriter, terminal string) {
	bw := bufio.NewWriter(w)
	line := `{"status":"Downloading","id":"layer","progressDetail":{"current":1,"total":2},"pad":"` +
		strings.Repeat("x", 900) + `"}` + "\n"
	for written := 0; written < 17<<20; {
		n, _ := bw.WriteString(line)
		written += n
	}
	_, _ = bw.WriteString(terminal + "\n")
	_ = bw.Flush()
}

func TestPullReadsProgressStreamPastSixteenMiB(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/images/create" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		progressFlood(w, `{"status":"Status: Downloaded newer image for app:1.0","aux":{"ID":"sha256:done"}}`)
	})
	result, err := client.Pull(context.Background(), "app:1.0")
	if err != nil {
		t.Fatalf("pull = %v", err)
	}
	if result.ID != "sha256:done" || !strings.Contains(result.Status, "Downloaded newer image") {
		t.Fatalf("the terminal line was lost: %+v", result)
	}
}

func TestPushReadsProgressStreamPastSixteenMiB(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/push") {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		progressFlood(w, `{"status":"Pushed","id":"layer"}`)
	})
	var last protocol.DockerPushProgress
	err := client.PushWithProgress(context.Background(), "registry.example.com/team/app:1.0", nil,
		func(p protocol.DockerPushProgress) { last = p })
	if err != nil {
		t.Fatalf("push = %v", err)
	}
	if last.Status != "Pushed" || last.LayersDone != 1 {
		t.Fatalf("the terminal line was lost: %+v", last)
	}
}

func TestLoadImageRejectsTruncatedStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "img.tar")
	if err := os.WriteFile(path, []byte("not-a-tar"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"stream":"Loaded image: app:1.0\n"}`)
		_, _ = io.WriteString(w, `{"stream":"half a messa`)
	})
	_, err := client.LoadImage(context.Background(), path)
	if err == nil {
		t.Fatal("a truncated load stream must not report success")
	}
	if CodeOf(err) == "" {
		t.Fatalf("the failure must keep a stable code: %v", err)
	}
}
