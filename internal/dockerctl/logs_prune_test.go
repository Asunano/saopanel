package dockerctl

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

// frameLogs builds a multiplexed stream of n lines, each padded so the stream
// is larger than the 512 KiB log cap.
func frameLogs(n int) []byte {
	out := make([]byte, 0, n*140)
	for i := 0; i < n; i++ {
		line := "log-line-" + itoa(i) + "-" + strings.Repeat("x", 100) + "\n"
		var header [8]byte
		header[0] = 1
		binary.BigEndian.PutUint32(header[4:], uint32(len(line)))
		out = append(out, header[:]...)
		out = append(out, line...)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// TestLogsKeepNewestLines is the audit D4 regression: an 8000-line container
// with a capped response must keep the newest lines, not the oldest.
func TestLogsKeepNewestLines(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(frameLogs(8000))
	})
	logs, err := client.Logs(context.Background(), "web", 8000, false)
	if err != nil {
		t.Fatal(err)
	}
	if !logs.Truncated || logs.Bytes > maxLogBytes {
		t.Fatalf("truncated=%v bytes=%d, want truncated and <=%d", logs.Truncated, logs.Bytes, maxLogBytes)
	}
	if !strings.Contains(logs.Logs, "log-line-7999-") {
		t.Fatal("newest line 7999 is missing")
	}
	if strings.Contains(logs.Logs, "log-line-0-") {
		t.Fatal("oldest line 0 survived the cap; the head must be the part dropped")
	}
	// The head cut must land on a line boundary, not in the middle of a line.
	if strings.HasPrefix(logs.Logs, "x") {
		t.Fatalf("head cut left a partial line: %q", logs.Logs[:40])
	}
}

// TestLogsRawKeepNewest checks the non-multiplexed (TTY) shape keeps its tail
// too.
func TestLogsRawKeepNewest(t *testing.T) {
	body := strings.Repeat("old\n", maxLogBytes) + "newest\n"
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	})
	logs, err := client.Logs(context.Background(), "web", 5000, false)
	if err != nil {
		t.Fatal(err)
	}
	if !logs.Truncated || !strings.Contains(logs.Logs, "newest") {
		t.Fatalf("truncated=%v tail=%q", logs.Truncated, tailString(logs.Logs, 40))
	}
}

func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// TestCreateNetworkInvalidatesListCache is audit D8: the list right after a
// create must include the new network, and removal must be able to resolve it.
func TestCreateNetworkInvalidatesListCache(t *testing.T) {
	gets := 0
	networks := `[{"Id":"net-1","Name":"bridge","Driver":"bridge"}]`
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.45/networks":
			gets++
			_, _ = io.WriteString(w, networks)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/networks/create":
			networks = `[{"Id":"net-1","Name":"bridge","Driver":"bridge"},` +
				`{"Id":"net-2","Name":"front","Driver":"bridge"}]`
			_, _ = io.WriteString(w, `{"Id":"net-2","Warning":""}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	first, err := client.ListNetworks(context.Background())
	if err != nil || first.Count != 1 {
		t.Fatalf("first list = %+v err=%v", first, err)
	}
	if _, err := client.CreateNetwork(context.Background(), "front", "bridge"); err != nil {
		t.Fatal(err)
	}
	second, err := client.ListNetworks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second.Count != 2 || gets != 2 {
		t.Fatalf("list after create = %+v, network GETs=%d; the cache was not invalidated",
			second, gets)
	}
}

// TestStartPortConflictKeepsDaemonMessage is audit D6: Docker answers 500 for a
// start-time port conflict, and the panel must report a conflict with the
// daemon's sentence instead of an opaque 502.
func TestStartPortConflictKeepsDaemonMessage(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"message":"driver failed programming external connectivity on endpoint web: `+
			`Bind for 0.0.0.0:18080 failed: port is already allocated"}`)
	})
	_, err := client.Lifecycle(context.Background(), protocol.DockerActionStart, "web")
	if CodeOf(err) != protocol.CodeDockerConflict {
		t.Fatalf("code = %q, want %q (%v)", CodeOf(err), protocol.CodeDockerConflict, err)
	}
	if !strings.Contains(err.Error(), "port is already allocated") {
		t.Fatalf("daemon message dropped: %v", err)
	}
}

// TestCreateRollbackKeepsPortConflict is the create path: the rollback text is
// kept, and the inner error still decides the code.
func TestCreateRollbackKeepsPortConflict(t *testing.T) {
	removed := false
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/create":
			_, _ = io.WriteString(w, `{"Id":"new-id","Warnings":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/containers/new-id/start":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"message":"Bind for 0.0.0.0:18080 failed: port is already allocated"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.45/containers/new-id":
			removed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	_, err := client.CreateUserContainer(context.Background(), protocol.DockerCreateSpec{
		Image: "nginx:alpine", Name: "web-1", Ports: []string{"18080:80"},
	}, nil, "")
	if CodeOf(err) != protocol.CodeDockerConflict {
		t.Fatalf("code = %q (%v)", CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "port is already allocated") {
		t.Fatalf("daemon message dropped: %v", err)
	}
	if !removed {
		t.Fatal("the half-created container was not rolled back")
	}
}

func pruneCase(t *testing.T, client *Client, name string,
	run func() (protocol.DockerPruneResult, error)) protocol.DockerPruneResult {
	t.Helper()
	out, err := run()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(out.Deleted) != 1 {
		t.Fatalf("%s deleted = %+v", name, out.Deleted)
	}
	return out
}

func TestPruneConfirmationsAndEndpoints(t *testing.T) {
	var paths []string
	volumeFilters := ""
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/v1.45/containers/prune":
			_, _ = io.WriteString(w, `{"ContainersDeleted":["web-1"],"SpaceReclaimed":10}`)
		case "/v1.45/volumes/prune":
			volumeFilters = r.URL.Query().Get("filters")
			_, _ = io.WriteString(w, `{"VolumesDeleted":["vol-1"],"SpaceReclaimed":20}`)
		case "/v1.45/networks/prune":
			_, _ = io.WriteString(w, `{"NetworksDeleted":["front"],"SpaceReclaimed":0}`)
		case "/v1.45/build/prune":
			_, _ = io.WriteString(w, `{"CachesDeleted":["cache-1"],"SpaceReclaimed":30}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	pruneCase(t, client, "containers", func() (protocol.DockerPruneResult, error) {
		return client.PruneContainers(context.Background(), "prune")
	})
	pruneCase(t, client, "volumes", func() (protocol.DockerPruneResult, error) {
		return client.PruneVolumes(context.Background(), "Prune", true)
	})
	pruneCase(t, client, "networks", func() (protocol.DockerPruneResult, error) {
		return client.PruneNetworks(context.Background(), "PRUNE")
	})
	pruneCase(t, client, "build-cache", func() (protocol.DockerPruneResult, error) {
		return client.PruneBuildCache(context.Background(), "prune")
	})
	if len(paths) != 4 {
		t.Fatalf("paths = %v", paths)
	}
	var filters map[string][]string
	if err := json.Unmarshal([]byte(volumeFilters), &filters); err != nil ||
		len(filters["all"]) != 1 || filters["all"][0] != "true" {
		t.Fatalf("volume prune filters = %q err=%v", volumeFilters, err)
	}
}

func TestPruneRejectsWrongConfirm(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("wrong confirm reached the daemon: %s", r.URL.Path)
	})
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"containers", func() error { _, err := client.PruneContainers(context.Background(), "nope"); return err }},
		{"volumes", func() error { _, err := client.PruneVolumes(context.Background(), "", false); return err }},
		{"networks", func() error { _, err := client.PruneNetworks(context.Background(), "delete"); return err }},
		{"build-cache", func() error { _, err := client.PruneBuildCache(context.Background(), "all"); return err }},
	} {
		if err := tc.run(); CodeOf(err) != protocol.CodeDockerConfirmInvalid {
			t.Fatalf("%s wrong confirm = %v", tc.name, err)
		}
	}
}

// TestPruneVolumesWithoutAllHasNoFilters keeps the safe default: only the
// daemon's anonymous unused volumes are pruned unless the caller opts in.
func TestPruneVolumesWithoutAllHasNoFilters(t *testing.T) {
	rawQuery := "unset"
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		_, _ = io.WriteString(w, `{"VolumesDeleted":[],"SpaceReclaimed":0}`)
	})
	if _, err := client.PruneVolumes(context.Background(), "prune", false); err != nil {
		t.Fatal(err)
	}
	if rawQuery != "" {
		t.Fatalf("query = %q, want no filters", rawQuery)
	}
}

func TestPruneNetworkInvalidatesCache(t *testing.T) {
	gets := 0
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/networks":
			gets++
			_, _ = io.WriteString(w, `[]`)
		case "/v1.45/networks/prune":
			_, _ = io.WriteString(w, `{"NetworksDeleted":["front"],"SpaceReclaimed":0}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	if _, err := client.ListNetworks(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := client.PruneNetworks(context.Background(), "prune"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListNetworks(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gets != 2 {
		t.Fatalf("network GETs = %d, want a refetch after prune", gets)
	}
}
