package api

import (
	"context"
	"net/http"
	"runtime"
	"time"
)

// healthResponse is the /api/health body. Kept deliberately small: operators
// and the install script only need liveness + version + db state.
type healthResponse struct {
	OK       bool   `json:"ok"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	DataDir  string `json:"data_dir"`
	DB       string `json:"db"`
	UptimeMS int64  `json:"uptime_ms"`
	// NodesOnline lets an installer (and the mem test) assert "a node is
	// actually connected" without a login: creating a session would run argon2
	// and move the RSS it is trying to measure.
	NodesOnline int `json:"nodes_online"`
	// Runtime stats make a 24h memory question answerable: RSS alone cannot
	// distinguish a heap leak from the allocator holding pages.
	Goroutines  int    `json:"goroutines"`
	HeapAllocKB uint64 `json:"heap_alloc_kb"`
	HeapSysKB   uint64 `json:"heap_sys_kb"`
}

func (o Options) handleHealth(w http.ResponseWriter, r *http.Request) {
	resp := healthResponse{
		OK:       true,
		Version:  o.Version,
		Commit:   o.Commit,
		DataDir:  o.DataDir,
		DB:       "ok",
		UptimeMS: time.Since(o.Started).Milliseconds(),
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	resp.Goroutines = runtime.NumGoroutine()
	resp.HeapAllocKB = ms.HeapAlloc >> 10
	resp.HeapSysKB = ms.HeapSys >> 10

	if o.Nodes != nil {
		for _, n := range o.Nodes.List() {
			if n.Status == "online" {
				resp.NodesOnline++
			}
		}
	}

	if o.DB != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := o.DB.Ping(ctx); err != nil {
			resp.OK = false
			resp.DB = "error"
		}
	}

	status := http.StatusOK
	if !resp.OK {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, resp)
}
