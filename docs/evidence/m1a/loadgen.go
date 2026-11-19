// loadgen is the M1-A p99 probe: a fixed request rate against one URL, with a
// latency histogram printed at the end. Kept in the repo so the "50 QPS while a
// 100MB backup runs" number can be reproduced instead of trusted.
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8080/api/modules", "target")
	qps := flag.Int("qps", 50, "requests per second")
	seconds := flag.Int("seconds", 12, "how long to run")
	flag.Parse()

	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{MaxIdleConnsPerHost: 32},
	}
	var mu sync.Mutex
	var lat []time.Duration
	var errs int

	interval := time.Second / time.Duration(*qps)
	deadline := time.Now().Add(time.Duration(*seconds) * time.Second)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var wg sync.WaitGroup
	for now := range ticker.C {
		if now.After(deadline) {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			resp, err := client.Get(*url)
			d := time.Since(start)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs++
				return
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode >= 400 {
				errs++
				return
			}
			lat = append(lat, d)
		}()
	}
	wg.Wait()

	if len(lat) == 0 {
		fmt.Fprintf(os.Stderr, "loadgen: no successful requests (%d errors)\n", errs)
		os.Exit(1)
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pct := func(p float64) time.Duration {
		i := int(float64(len(lat)-1) * p)
		return lat[i]
	}
	fmt.Printf("requests=%d errors=%d p50=%s p95=%s p99=%s max=%s\n",
		len(lat), errs, pct(0.50), pct(0.95), pct(0.99), lat[len(lat)-1])
}
