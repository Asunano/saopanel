package dockerctl

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func statsBody(id, name string) string {
	return `{"id":"` + id + `","name":"` + name + `","read":"2026-12-01T00:00:00Z",
		"cpu_stats":{"cpu_usage":{"total_usage":200},"system_usage":200,"online_cpus":2},
		"precpu_stats":{"cpu_usage":{"total_usage":100},"system_usage":100},
		"memory_stats":{"usage":50,"limit":100},"pids_stats":{"current":3}}`
}

func TestStatsBatchDedupesAndCaps64(t *testing.T) {
	var calls atomic.Int32
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		id := strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, "/stats"), "/v1.45/containers/")
		_, _ = io.WriteString(w, statsBody(id, "c-"+id))
	})
	out, err := client.StatsBatch(context.Background(), []string{"a", "a", "b", ""})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || len(out.Samples) != 2 {
		t.Fatalf("calls = %d samples = %+v", calls.Load(), out.Samples)
	}
	if out.Samples[0].Name != "c-a" || out.Samples[1].Name != "c-b" {
		t.Fatalf("order = %+v", out.Samples)
	}
	if _, err := NormalizeStatsIDs(strings.Repeat("x,", MaxStatsBatch) + "x"); err == nil {
		t.Fatal("65 ids must be refused")
	}
}

func TestStatsBatchEmptyMeansRunning(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.45/containers/json":
			if r.URL.Query().Get("all") != "" {
				t.Errorf("empty batch must ask only running containers: %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[{"Id":"a"},{"Id":"b"}]`)
		case strings.HasSuffix(r.URL.Path, "/stats"):
			id := strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, "/stats"), "/v1.45/containers/")
			_, _ = io.WriteString(w, statsBody(id, id))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	out, err := client.StatsBatch(context.Background(), nil)
	if err != nil || len(out.Samples) != 2 {
		t.Fatalf("batch = %+v err=%v", out, err)
	}
}

func TestStatsBatchPartialFailureKeepsOtherSamples(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/bad/stats") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"No such container"}`)
			return
		}
		_, _ = io.WriteString(w, statsBody("good", "good"))
	})
	out, err := client.StatsBatch(context.Background(), []string{"good", "bad"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Samples) != 1 || len(out.Errors) != 1 ||
		!strings.Contains(out.Errors[0], "bad") {
		t.Fatalf("batch = %+v", out)
	}
}

func TestStatsBatchCapsOverflow(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, "/stats"), "/v1.45/containers/")
		_, _ = io.WriteString(w, statsBody(id, id))
	})
	ids := make([]string, 0, MaxStatsBatch+3)
	for i := 0; i < MaxStatsBatch+3; i++ {
		ids = append(ids, fmt.Sprintf("c%d", i))
	}
	out, err := client.StatsBatch(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Skipped) != 3 || len(out.Samples) > MaxStatsBatch {
		t.Fatalf("samples=%d skipped=%d", len(out.Samples), len(out.Skipped))
	}
}

// TestStatsBatchBudgetBoundsInFlightSamples pins the batch budget: a sample that
// is still running when the 8s budget expires must be cut, and the overflow must
// be one named summary instead of one unnamed error per remaining container.
func TestStatsBatchBudgetBoundsInFlightSamples(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.45/containers/json" {
			rows := make([]string, 0, 20)
			for i := 0; i < 20; i++ {
				rows = append(rows, fmt.Sprintf(`{"Id":"c%d","Names":["/c%d"]}`, i, i))
			}
			_, _ = io.WriteString(w, "["+strings.Join(rows, ",")+"]")
			return
		}
		time.Sleep(3500 * time.Millisecond) // slower than the per-sample budget
		_, _ = io.WriteString(w, statsBody("x", "x"))
	})
	start := time.Now()
	out, err := client.StatsBatch(context.Background(), nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed > statsBatchBudget+2*time.Second {
		t.Errorf("batch ran %s, past its %s budget", elapsed, statsBatchBudget)
	}
	unnamed := 0
	for _, item := range out.Errors {
		if strings.HasPrefix(item, "batch:") {
			unnamed++
		}
	}
	if unnamed > 1 {
		t.Errorf("%d unnamed batch errors: %v", unnamed, out.Errors)
	}
}
