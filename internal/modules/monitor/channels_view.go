package monitor

import (
	"net/url"
	"sort"
	"strings"

	"saopanel/internal/metrics"
)

// channelView returns the configuration view safe to hand back over HTTP or
// to the AI: webhook URLs may embed provider tokens in path or query values,
// so every path segment and query value is masked.
func channelView(ch metrics.Channel) metrics.Channel {
	ch.URL = maskWebhookURL(ch.URL)
	return ch
}

func channelViews(list []metrics.Channel) []metrics.Channel {
	out := make([]metrics.Channel, 0, len(list))
	for _, ch := range list {
		out = append(out, channelView(ch))
	}
	return out
}

// preserveChannelURL treats an empty update URL, or the masked view of the
// stored URL (which is what an edit form round-trips), as "keep the current
// webhook URL". Any other value replaces it.
func preserveChannelURL(in *metrics.ChannelInput, existing metrics.Channel) {
	raw := strings.TrimSpace(in.URL)
	if raw == "" || raw == channelView(existing).URL {
		in.URL = existing.URL
	}
}

func maskWebhookURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "***"
	}
	if u.User != nil {
		u.User = url.User("***")
	}
	if u.EscapedPath() != "" && u.EscapedPath() != "/" {
		u.Path = "/***"
		u.RawPath = ""
	}
	if u.RawQuery != "" {
		u.RawQuery = maskRawQuery(u.RawQuery)
	}
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func maskRawQuery(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return "***"
	}
	if len(values) == 0 {
		return "***"
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		n := len(values[k])
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			parts = append(parts, url.QueryEscape(k)+"=***")
		}
	}
	return strings.Join(parts, "&")
}

// sanitizeChannelError keeps notifier errors useful while replacing the raw
// webhook URL (which net/http errors echo verbatim) with its masked form.
func sanitizeChannelError(err error, rawURL string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	trimmed := strings.TrimSpace(rawURL)
	if trimmed != "" {
		msg = strings.ReplaceAll(msg, trimmed, maskWebhookURL(trimmed))
	}
	return strings.ReplaceAll(msg, rawURL, maskWebhookURL(rawURL))
}
