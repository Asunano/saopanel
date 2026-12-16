package agentcore

// Deadline tests of the image export pair: a save and a download that take
// longer than the server's write deadline must still answer. Kept out of
// api_docker_exports_test.go to stay inside the 400-line file budget.

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// TestP4aDockerImageSaveOutlivesWriteTimeout: `docker save` is
// size-proportional and its budget is minutes, so the save's answer must
// outlive the server's 30s write deadline. Otherwise the tar is written and
// audited, but the panel never learns its name.
func TestP4aDockerImageSaveOutlivesWriteTimeout(t *testing.T) {
	mgr := &p4aDockerExportManager{delay: 500 * time.Millisecond, data: protocol.DockerImageSaveResult{
		Reference: "nginx:1.25", Name: p4aDockerExportName(t), Bytes: 4096,
	}}
	s := newP4aDockerExportServer(t, mgr)
	base := serveDockerAPI(t, s, 150*time.Millisecond)
	req, err := http.NewRequest(http.MethodPost, base+apiPathImagesSave,
		strings.NewReader(`{"reference":"nginx:1.25"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("save answer lost: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%s)", resp.StatusCode, raw)
	}
	if len(mgr.calls) != 1 {
		t.Fatalf("manager calls = %d, want 1", len(mgr.calls))
	}
}

// TestP4aDockerImageExportDownloadOutlivesWriteTimeout: a multi-GB export tar
// streamed to a slow client takes longer than the server's write deadline, and
// must still arrive in full.
func TestP4aDockerImageExportDownloadOutlivesWriteTimeout(t *testing.T) {
	const size = 8 << 20
	name := p4aDockerExportName(t)
	s := newP4aDockerExportServer(t, &p4aDockerExportManager{path: slowArchiveFixture(t, name)})
	base := serveDockerAPI(t, s, 150*time.Millisecond)
	assertDownloadOutlivesWriteTimeout(t, base+apiPathImagesExports+"/"+name+"/download", size)
}
