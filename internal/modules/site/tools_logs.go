package site

// Top URLs, IPs and status codes from one site's access log.
//
// The reader is deliberately site-scoped: the only path it can open is
// <site log dir>/<validated site id>.access.log, and it reads a bounded tail
// rather than the whole file. It never accepts a path from the model.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

const (
	siteLogTailWindow = 4 << 20
	siteLogMaxKeys    = 256
)

var siteAccessLine = regexp.MustCompile(
	`^(\S+) \S+ \S+ \[[^\]]*\] "([^"]*)" (\d{3}) `)

type siteLogCounter struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type siteLogsTopResult struct {
	SiteID  string           `json:"site_id"`
	Source  string           `json:"source"`
	Window  int64            `json:"window"`
	Lines   int              `json:"lines"`
	TopURLs []siteLogCounter `json:"top_urls"`
	TopIPs  []siteLogCounter `json:"top_ips"`
	Status  []siteLogCounter `json:"status"`
}

type siteLogAgg struct {
	top      int
	lines    int
	urls     *siteBoundedCounter
	ips      *siteBoundedCounter
	statuses *siteBoundedCounter
}

type siteBoundedCounter struct {
	capacity int
	counts   map[string]int
}

func (m *Module) logsTopTool() tool.Tool {
	return tool.Tool{
		Name: "site.logs_top", Title: "站点访问 Top", Risk: tool.RiskRead, Idempotent: true,
		Desc: "读取站点 access.log 尾部窗口的 Top URL、IP 和状态码；N 为 1-100，默认 20",
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id"],
			"properties":{"id":{"type":"string"},"top":{"type":"integer","minimum":1,"maximum":100,
			"default":20,"description":"number of rows per ranking"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID  string `json:"id"`
				Top int    `json:"top"`
			}
			if err := decodeStrictSiteArgs(raw, &in); err != nil {
				return nil, err
			}
			if !siteToolSiteIDPattern.MatchString(in.ID) {
				return nil, coded("args_invalid", "id must be 1-32 lowercase letters, digits or hyphens")
			}
			if in.Top == 0 {
				in.Top = 20
			}
			if in.Top < 1 || in.Top > 100 {
				return nil, coded("args_invalid", "top must be between 1 and 100")
			}
			return m.siteLogsTop(ctx, in.ID, in.Top)
		},
	}
}

func (m *Module) siteLogsTop(ctx context.Context, id string, top int) (siteLogsTopResult, error) {
	if err := ctx.Err(); err != nil {
		return siteLogsTopResult{}, err
	}
	f, info, err := m.openSiteAccessLog(id)
	if err != nil {
		return siteLogsTopResult{}, err
	}
	defer f.Close()
	start := info.Size() - siteLogTailWindow
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return siteLogsTopResult{}, err
	}
	reader := bufio.NewReaderSize(f, 64<<10)
	if start > 0 {
		if _, err := reader.ReadString('\n'); err != nil {
			return siteLogsTopResult{}, err
		}
	}
	agg := newSiteLogAgg(top)
	for {
		line, readErr := reader.ReadString('\n')
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line != "" {
			agg.add(line)
		}
		if readErr != nil {
			if readErr != io.EOF {
				return siteLogsTopResult{}, readErr
			}
			break
		}
	}
	return agg.finish(id, info.Size()-start), nil
}

func (m *Module) openSiteAccessLog(id string) (*os.File, os.FileInfo, error) {
	dir := strings.TrimSpace(m.deps.LogDir)
	if dir == "" {
		dir = sitemodel.DefaultLogDir()
	}
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return nil, nil, coded("log_unavailable", "the site log directory is not absolute")
	}
	if !siteToolSiteIDPattern.MatchString(id) {
		return nil, nil, coded("args_invalid", "bad site id")
	}
	path := filepath.Join(dir, id+".access.log")
	if filepath.Dir(path) != dir {
		return nil, nil, coded("log_unsafe", "the access log path escapes the site log directory")
	}
	before, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil, coded("log_not_found", "the site has no access log yet")
	}
	if err != nil {
		return nil, nil, err
	}
	if before.Mode()&os.ModeSymlink != 0 {
		return nil, nil, coded("log_unsafe", "the site access log must not be a symlink")
	}
	if !before.Mode().IsRegular() {
		return nil, nil, coded("log_unsafe", "the site access log is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !os.SameFile(before, after) || !after.Mode().IsRegular() {
		f.Close()
		return nil, nil, coded("log_unsafe", "the site access log changed while opening it")
	}
	return f, after, nil
}

func newSiteLogAgg(top int) *siteLogAgg {
	return &siteLogAgg{
		top:      top,
		urls:     newSiteBoundedCounter(siteLogMaxKeys),
		ips:      newSiteBoundedCounter(siteLogMaxKeys),
		statuses: newSiteBoundedCounter(16),
	}
}

func (a *siteLogAgg) add(line string) {
	m := siteAccessLine.FindStringSubmatch(line)
	if m == nil {
		return
	}
	a.lines++
	a.ips.add(m[1])
	a.statuses.add(m[3])
	if path := siteRequestPath(m[2]); path != "" {
		a.urls.add(path)
	}
}

func (a *siteLogAgg) finish(id string, window int64) siteLogsTopResult {
	return siteLogsTopResult{
		SiteID: id, Source: "access", Window: window, Lines: a.lines,
		TopURLs: a.urls.top(a.top), TopIPs: a.ips.top(a.top), Status: a.statuses.top(a.top),
	}
}

func siteRequestPath(request string) string {
	fields := strings.Fields(request)
	if len(fields) < 2 {
		return ""
	}
	raw := fields[1]
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		return u.Path
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

func newSiteBoundedCounter(capacity int) *siteBoundedCounter {
	return &siteBoundedCounter{capacity: capacity, counts: make(map[string]int, capacity)}
}

func (c *siteBoundedCounter) add(key string) {
	if key == "" {
		return
	}
	if _, ok := c.counts[key]; ok {
		c.counts[key]++
		return
	}
	if len(c.counts) < c.capacity {
		c.counts[key] = 1
		return
	}
	for k, n := range c.counts {
		if n <= 1 {
			delete(c.counts, k)
			continue
		}
		c.counts[k] = n - 1
	}
	if len(c.counts) < c.capacity {
		c.counts[key] = 1
	}
}

func (c *siteBoundedCounter) top(n int) []siteLogCounter {
	out := make([]siteLogCounter, 0, len(c.counts))
	for value, count := range c.counts {
		out = append(out, siteLogCounter{Value: value, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}
