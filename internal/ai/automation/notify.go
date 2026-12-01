package automation

import (
	"context"
	"database/sql"
	"time"
)

// WebhookNotifier reads the notification channels the monitor module already
// owns. It does not create or edit channels; that remains one product surface.
type WebhookNotifier struct {
	DB     *sql.DB
	Client *WebhookClient
	Now    func() time.Time
}

type channel struct {
	ID   string
	Name string
	URL  string
}

// Notify posts the report once per selected enabled webhook. One broken
// channel does not stop the others; the aggregate result is visible in the UI.
func (n *WebhookNotifier) Notify(ctx context.Context, report Report, ids []string) (Delivery, error) {
	if n == nil || n.DB == nil {
		return Delivery{}, nil
	}
	channels, err := n.channels(ctx, ids)
	if err != nil {
		return Delivery{}, err
	}
	out := Delivery{Configured: len(channels)}
	client := n.Client
	if client == nil {
		client = NewWebhookClient()
	}
	now := time.Now
	if n.Now != nil {
		now = n.Now
	}
	for _, ch := range channels {
		if err := client.Send(ctx, ch, report, now()); err != nil {
			out.Failed++
			out.Errors = append(out.Errors, err.Error())
			continue
		}
		out.Delivered++
	}
	return out, nil
}

func (n *WebhookNotifier) channels(ctx context.Context, ids []string) ([]channel, error) {
	rows, err := n.DB.QueryContext(ctx, `SELECT id,name,url
		FROM sp_notification_channels WHERE enabled=1 AND kind='webhook' ORDER BY name`)
	if err != nil {
		return nil, nil // monitor is optional for this feature
	}
	defer rows.Close()
	want := map[string]bool{}
	for _, id := range cleanIDs(ids) {
		want[id] = true
	}
	var out []channel
	for rows.Next() {
		var ch channel
		if rows.Scan(&ch.ID, &ch.Name, &ch.URL) != nil {
			continue
		}
		if len(want) > 0 && !want[ch.ID] {
			continue
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}
