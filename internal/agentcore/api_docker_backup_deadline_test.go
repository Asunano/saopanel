package agentcore

// Deadline tests of the P12 backup surface. They need a real http.Server,
// because a recorder never enforces a write deadline. Kept out of
// api_docker_backups_test.go to stay inside the 400-line file budget.

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// serveDockerAPI runs the API handler on a real http.Server whose write
// deadline is scaled down from the production 30s. A recorder never enforces a
// deadline, so only a real server can prove that a long answer survives one.
func serveDockerAPI(t *testing.T, s *APIServer, writeTimeout time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: s, ReadTimeout: 5 * time.Second, WriteTimeout: writeTimeout}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String()
}

// readDownloadSlowly drains a body slower than the server's write deadline, so
// the server is still writing when the deadline passes. It returns the byte
// count and the first failure; a clean end of the body is not one.
func readDownloadSlowly(body io.Reader) (int64, error) {
	buf := make([]byte, 64<<10)
	var total int64
	for {
		n, err := body.Read(buf)
		total += int64(n)
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return total, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// slowArchiveFixture writes an archive large enough to still be streaming when
// a short write deadline expires.
func slowArchiveFixture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, make([]byte, 8<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// assertDownloadOutlivesWriteTimeout reads the whole body and a Range slice of
// one download slower than the server's write deadline: both shapes must arrive
// complete, because the handler sets the deadline before ServeContent.
func assertDownloadOutlivesWriteTimeout(t *testing.T, target string, size int64) {
	t.Helper()
	for _, tc := range []struct {
		name       string
		rangeValue string
		wantStatus int
		wantBytes  int64
	}{
		{"full body", "", http.StatusOK, size},
		{"range slice", "bytes=1048576-", http.StatusPartialContent, size - (1 << 20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, target, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+apiTestToken)
			if tc.rangeValue != "" {
				req.Header.Set("Range", tc.rangeValue)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			got, err := readDownloadSlowly(resp.Body)
			if err != nil {
				t.Fatalf("download stopped after %d of %d bytes: %v", got, tc.wantBytes, err)
			}
			if got != tc.wantBytes {
				t.Fatalf("bytes = %d, want %d", got, tc.wantBytes)
			}
		})
	}
}

// TestDockerBackupDownloadOutlivesWriteTimeout: the server's write deadline
// bounds the whole response, not one write, so a bundle that takes longer than
// it to stream must still arrive in full.
func TestDockerBackupDownloadOutlivesWriteTimeout(t *testing.T) {
	const size = 8 << 20
	s := newBackupRouteServer(t, &backupRouteManager{
		archive: slowArchiveFixture(t, "20261212-101755.tar.gz"),
	})
	base := serveDockerAPI(t, s, 150*time.Millisecond)
	assertDownloadOutlivesWriteTimeout(t,
		base+apiPathDockerBackupProjects+"/demo/archives/20261212-101755.tar.gz/download", size)
}

// TestDockerBackupDeadlinesOutliveBudgets: every long answer must be able to
// write itself after its context budget is spent, so each write deadline is
// strictly longer than the budget it bounds.
func TestDockerBackupDeadlinesOutliveBudgets(t *testing.T) {
	if dockerBackupResponseDeadline <= dockerBackupTimeout {
		t.Fatalf("export write deadline %v does not outlive its budget %v",
			dockerBackupResponseDeadline, dockerBackupTimeout)
	}
	if backupImportCompleteDeadline <= uploadCompleteTimeout {
		t.Fatalf("complete write deadline %v does not outlive its budget %v",
			backupImportCompleteDeadline, uploadCompleteTimeout)
	}
	if backupImportRestoreDeadline <= dockerBackupTimeout {
		t.Fatalf("restore write deadline %v does not outlive its budget %v",
			backupImportRestoreDeadline, dockerBackupTimeout)
	}
}
