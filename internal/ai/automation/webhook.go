package automation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"saopanel/internal/metrics"
)

// WebhookClient is the HTTP half of the notifier. Keeping it separate from the
// SQL read keeps this file transport-only and the notifier storage-only.
type WebhookClient struct {
	HTTP *http.Client
}

type inspectionPayload struct {
	Kind     string   `json:"kind"`
	SentAt   int64    `json:"sent_at"`
	Channel  string   `json:"channel"`
	Health   string   `json:"health"`
	Text     string   `json:"text"`
	Findings []string `json:"findings,omitempty"`
}

// NewWebhookClient builds the bounded client used by the scheduler.
func NewWebhookClient() *WebhookClient {
	return &WebhookClient{HTTP: &http.Client{Timeout: 8 * time.Second}}
}

// Send posts one inspection. Redirects are checked with the same URL policy as
// monitor, so a configured webhook cannot become an SSRF pivot.
func (c *WebhookClient) Send(ctx context.Context, ch channel, report Report, at time.Time) error {
	if err := metrics.ValidateWebhookURL(ch.URL); err != nil {
		return fmt.Errorf("channel %s: %w", ch.Name, err)
	}
	body, err := json.Marshal(inspectionPayload{
		Kind: "inspection", SentAt: at.Unix(), Channel: ch.Name,
		Health: report.Health, Text: report.Text(), Findings: report.Findings,
	})
	if err != nil {
		return err
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("too many redirects")
		}
		return metrics.ValidateWebhookURL(req.URL.String())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SAOPanel-AI/1")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("channel %s: %w", ch.Name, err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 32<<10))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		u, _ := url.Parse(ch.URL)
		host := ""
		if u != nil {
			host = u.Host
		}
		return fmt.Errorf("channel %s (%s) returned HTTP %d", ch.Name, host, res.StatusCode)
	}
	return nil
}
