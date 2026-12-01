package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Notifier posts alert payloads to webhook channels. It never follows a
// redirect to a URL the webhook policy would have rejected.
type Notifier struct {
	client *http.Client
}

func NewNotifier(client *http.Client) *Notifier {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	n := &Notifier{client: client}
	n.client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("webhook 重定向过多")
		}
		return ValidateWebhookURL(req.URL.String())
	}
	return n
}

type webhookPayload struct {
	Kind    string         `json:"kind"`
	SentAt  int64          `json:"sent_at"`
	Event   *Event         `json:"event,omitempty"`
	Channel string         `json:"channel"`
	Extra   map[string]any `json:"extra,omitempty"`
}

// Send delivers one event. A disabled channel is skipped by the caller, not
// here: this method always attempts the delivery it was asked for.
func (n *Notifier) Send(ctx context.Context, ch Channel, ev Event) error {
	return n.post(ctx, ch, webhookPayload{
		Kind: "alert", SentAt: time.Now().Unix(), Event: &ev, Channel: ch.Name,
	})
}

// Test sends a synthetic payload so an operator can verify reachability.
func (n *Notifier) Test(ctx context.Context, ch Channel) error {
	return n.post(ctx, ch, webhookPayload{
		Kind: "test", SentAt: time.Now().Unix(), Channel: ch.Name,
		Extra: map[string]any{"message": "SAOP 通知渠道测试"},
	})
}

func (n *Notifier) post(ctx context.Context, ch Channel, payload webhookPayload) error {
	if err := ValidateWebhookURL(ch.URL); err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SAOPanel-Alert/1")
	res, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		u, _ := url.Parse(ch.URL)
		host := ""
		if u != nil {
			host = u.Host
		}
		return fmt.Errorf("webhook %s 返回 HTTP %d", host, res.StatusCode)
	}
	return nil
}
