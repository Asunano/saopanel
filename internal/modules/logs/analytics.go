package logs

// Site access-log summaries. The reader is the same bounded tail window as the
// rest of this module; aggregation is in-memory and never persists a rollup.

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Counter struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type HourCount struct {
	Hour     string `json:"hour"`
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
}

type Summary struct {
	Source    string         `json:"source"`
	Window    int64          `json:"window"`
	Lines     int            `json:"lines"`
	Status    map[string]int `json:"status"`
	TopURLs   []Counter      `json:"top_urls"`
	TopIPs    []Counter      `json:"top_ips"`
	Hours     []HourCount    `json:"hours"`
	UserAgent []Counter      `json:"user_agents"`
}

// nginx's default combined format: remote_addr, time_local, request, status,
// body_bytes_sent, referer, user_agent.
var accessLine = regexp.MustCompile(`^(\S+) \S+ \S+ \[([^\]]+)\] "([^"]*)" (\d{3}) (\d+|-) "([^"]*)" "([^"]*)"`)

func summarizeSource(src Source, window int64) (Summary, error) {
	if src.Kind != KindFile {
		return Summary{}, &logErr{code: "not_file", msg: "summary requires a file source"}
	}
	if src.Stream != "" && src.Stream != "access" {
		return Summary{}, &logErr{code: "not_access_log", msg: "summary requires an access log"}
	}
	if window <= 0 {
		window = analyticsWindow
	}
	if window > maxAnalyticsWindow {
		window = maxAnalyticsWindow
	}
	b := newSummaryBuilder(src.ID, window)
	lines, err := scanTailWindow(src.Path, window, b.add)
	if err != nil {
		return Summary{}, err
	}
	b.out.Lines = lines
	return b.finish(), nil
}

// The summary is a bounded aggregation, not a log index. A window can contain
// tens of thousands of distinct URLs or user agents; keeping all of them would
// turn one read into a multi-megabyte map and defeat the 20-site RSS budget.
// The caps are deliberately larger than the 20 rows the API returns, so the
// common case is exact and a noisy window still reports its heavy hitters.
const (
	maxCounterKeys = 256
	maxHourBuckets = 24
)

type summaryBuilder struct {
	out   Summary
	urls  *boundedCounter
	ips   *boundedCounter
	uas   *boundedCounter
	hours map[string]*HourCount
	order []string
}

func newSummaryBuilder(source string, window int64) *summaryBuilder {
	return &summaryBuilder{
		out:   Summary{Source: source, Window: window, Status: map[string]int{}},
		urls:  newBoundedCounter(maxCounterKeys),
		ips:   newBoundedCounter(maxCounterKeys),
		uas:   newBoundedCounter(maxCounterKeys),
		hours: map[string]*HourCount{},
	}
}

func (b *summaryBuilder) add(line string) {
	m := accessLine.FindStringSubmatch(line)
	if m == nil {
		return
	}
	ip, stamp, request, status, bytesText, ua := m[1], m[2], m[3], m[4], m[5], m[7]
	b.out.Status[status]++
	b.ips.add(ip)
	b.uas.add(ua)
	if path := requestPath(request); path != "" {
		b.urls.add(path)
	}
	bytes, _ := strconv.ParseInt(bytesText, 10, 64)
	hour := "unknown"
	if t, err := time.Parse("02/Jan/2006:15:04:05 -0700", stamp); err == nil {
		hour = t.UTC().Format("2006-01-02T15:00Z")
	}
	h := b.hours[hour]
	if h == nil {
		if len(b.hours) >= maxHourBuckets {
			oldest := b.order[0]
			b.order = b.order[1:]
			delete(b.hours, oldest)
		}
		h = &HourCount{Hour: hour}
		b.hours[hour] = h
		b.order = append(b.order, hour)
	}
	h.Requests++
	h.Bytes += bytes
}

func (b *summaryBuilder) finish() Summary {
	b.out.TopURLs = b.urls.top(20)
	b.out.TopIPs = b.ips.top(20)
	b.out.UserAgent = b.uas.top(20)
	b.out.Hours = make([]HourCount, 0, len(b.hours))
	for _, h := range b.hours {
		b.out.Hours = append(b.out.Hours, *h)
	}
	sort.Slice(b.out.Hours, func(i, j int) bool {
		if b.out.Hours[i].Hour == "unknown" {
			return false
		}
		if b.out.Hours[j].Hour == "unknown" {
			return true
		}
		return b.out.Hours[i].Hour < b.out.Hours[j].Hour
	})
	return b.out
}

func requestPath(request string) string {
	fields := strings.Fields(request)
	if len(fields) < 2 {
		return ""
	}
	raw := fields[1]
	if u, err := url.Parse(raw); err == nil {
		if u.Path != "" {
			return u.Path
		}
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

// boundedCounter is Misra-Gries style: once the table is full, every key is
// decremented and the weakest are dropped before a new key is admitted. The
// exact counts of the heavy hitters survive; a long tail is allowed to decay.
type boundedCounter struct {
	capacity int
	counts   map[string]int
}

func newBoundedCounter(capacity int) *boundedCounter {
	return &boundedCounter{capacity: capacity, counts: make(map[string]int, capacity)}
}

func (c *boundedCounter) add(key string) {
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

func (c *boundedCounter) top(n int) []Counter {
	out := make([]Counter, 0, len(c.counts))
	for value, count := range c.counts {
		out = append(out, Counter{Value: value, Count: count})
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
