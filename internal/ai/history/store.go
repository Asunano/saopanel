// Package history persists the assistant's visible conversation transcripts.
//
// The execution state (pending approvals, the model's tool-call batch) stays in
// internal/ai/loop; this package only stores the bubbles and tool cards the
// browser showed. Keeping the two separate means a restart loses no transcript
// but also cannot resurrect a half-approved write.
package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/store/writer"
)

// ErrNotFound is returned when a conversation id is unknown.
var ErrNotFound = errors.New("ai history: conversation not found")

// ErrConflict means a conditional save was based on an updated_at another
// writer already replaced. The caller re-reads and asks the human to retry
// instead of overwriting the other tab's transcript.
var ErrConflict = errors.New("ai history: conversation was changed by another save")

// Item is one rendered chat item. The JSON field names are the browser's
// ChatItem names (cardId, callId, argsBytes) so the saved transcript can be
// replayed without a translation layer.
type Item struct {
	ID   int    `json:"id"`
	Role string `json:"role"`
	Text string `json:"text"`
	// Reasoning is the model's thinking for this bubble. DeepSeek requires it
	// back on the next request when the assistant message also carries tool
	// calls, so the transcript has to keep it: a rebuilt session that drops it
	// is refused by the provider (F-02). The browser does not send it; the
	// server's own draft writes it, and the browser's own thinking block is
	// stored as a "reasoning" item instead.
	Reasoning string `json:"reasoning,omitempty"`
	// Reasoning items: wall-clock bounds used to render "用时 N 秒" after a
	// reload. Other roles leave them zero.
	StartedAt     int64  `json:"startedAt,omitempty"`
	EndedAt       int64  `json:"endedAt,omitempty"`
	CardID        string `json:"cardId,omitempty"`
	CallID        string `json:"callId,omitempty"`
	Name          string `json:"name,omitempty"`
	Args          string `json:"args,omitempty"`
	ArgsBytes     int    `json:"argsBytes,omitempty"`
	ArgsTruncated bool   `json:"argsTruncated,omitempty"`
	Risk          string `json:"risk,omitempty"`
	Status        string `json:"status,omitempty"`
	// Attachments are the files a user bubble carried (P9-6). They are display
	// metadata only: the bytes live on the node and may already have expired, so
	// a reopened transcript never promises the file is still there.
	Attachments []AttachmentRef `json:"attachments,omitempty"`
}

// AttachmentRef is the saved form of one chat attachment chip.
type AttachmentRef struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Mime     string `json:"mime,omitempty"`
	Size     int64  `json:"size,omitempty"`
	NodeID   string `json:"node_id,omitempty"`
}

// Summary is what the sidebar needs; it deliberately carries no transcript.
type Summary struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Preview  string `json:"preview"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	// AccessMode is the conversation's saved mode (read|workspace|full),
	// defaulting to workspace.
	AccessMode string `json:"access_mode,omitempty"`
	// Status is "streaming" for a live draft and "done" for a finished turn.
	// Interrupted drafts keep "interrupted"; the browser can offer a retry.
	Status    string `json:"status,omitempty"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Conversation is a summary plus its transcript. Messages is derived on read
// and is not persisted: it is the text-only context a fresh loop session can
// accept if the old in-memory session has already expired.
type Conversation struct {
	Summary
	Items    []Item           `json:"items"`
	Messages []client.Message `json:"messages,omitempty"`
}

// Execer is the panel's single-writer queue. History writes use the same door
// as provider and approval writes so a busy panel never gets SQLITE_BUSY.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Options wires a Store.
type Options struct {
	DB     *sql.DB
	Writer Execer
	Logger *slog.Logger
	Now    func() time.Time
}

// Store reads and writes ai_conversations.
type Store struct {
	db       *sql.DB
	w        Execer
	concrete *writer.Writer
	log      *slog.Logger
	now      func() time.Time
}

// New validates the dependencies.
func New(o Options) (*Store, error) {
	if o.DB == nil {
		return nil, errors.New("ai history: DB is required")
	}
	if o.Writer == nil {
		return nil, errors.New("ai history: writer is required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Store{db: o.DB, w: o.Writer, log: o.Logger, now: o.Now}
	if w, ok := o.Writer.(*writer.Writer); ok {
		s.concrete = w
	}
	return s, nil
}

// DB is the read handle of the panel database. The A4/A5 stores live in the
// same database as the transcript; exposing the handle avoids a second
// composition-root dependency for features that are only active with AI on.
func (s *Store) DB() *sql.DB { return s.db }

// Writer returns the concrete single-writer when the caller supplied one.
// Tests may inject a tiny Execer, in which case this is nil and write-only
// features report unavailable rather than opening a second write path.
func (s *Store) Writer() *writer.Writer { return s.concrete }

// List returns the most recently updated conversations.
func (s *Store) List(ctx context.Context, limit int) ([]Summary, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, preview, model, provider, status,
		access_mode, created_at, updated_at
		FROM ai_conversations
		ORDER BY updated_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Summary, 0, limit)
	for rows.Next() {
		var c Summary
		if err := rows.Scan(&c.ID, &c.Title, &c.Preview, &c.Model, &c.Provider, &c.Status,
			&c.AccessMode, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.AccessMode = defaultAccessMode(c.AccessMode)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Get returns one conversation with its transcript.
func (s *Store) Get(ctx context.Context, id string) (Conversation, error) {
	var c Conversation
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT id, title, preview, model, provider, status,
		access_mode, created_at, updated_at, items_json
		FROM ai_conversations WHERE id = ?`, id).
		Scan(&c.ID, &c.Title, &c.Preview, &c.Model, &c.Provider, &c.Status,
			&c.AccessMode, &c.CreatedAt, &c.UpdatedAt, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, err
	}
	if err := json.Unmarshal([]byte(raw), &c.Items); err != nil {
		return Conversation{}, fmt.Errorf("ai history: decode items: %w", err)
	}
	if c.Items == nil {
		c.Items = []Item{}
	}
	c.AccessMode = defaultAccessMode(c.AccessMode)
	c.Messages = MessageHistory(c.Items, 24, 16<<10)
	return c, nil
}

// Delete removes one conversation. It is idempotent; deleting a missing id is
// not an error.
func (s *Store) Delete(ctx context.Context, id string) error {
	return s.w.Exec(ctx, `DELETE FROM ai_conversations WHERE id = ?`, id)
}

// defaultAccessMode keeps a missing/blank column readable as the workspace
// default even on a database migrated from an older shape.
func defaultAccessMode(mode string) string {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return "workspace"
	}
	return mode
}

// MessageHistory turns the rendered transcript into the text-only history a
// provider can accept after an in-memory session is gone. Tool cards and tool
// output are intentionally omitted: the next turn gets the conversation's
// intent, not a replay of untrusted tool payloads.
func MessageHistory(items []Item, maxMessages, maxChars int) []client.Message {
	if maxMessages <= 0 {
		maxMessages = 24
	}
	if maxChars <= 0 {
		maxChars = 16 << 10
	}
	out := make([]client.Message, 0, maxMessages)
	for _, item := range items {
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		text := strings.TrimSpace(item.Text)
		if text == "" {
			continue
		}
		out = append(out, client.Message{Role: item.Role, Content: text})
	}
	if len(out) > maxMessages {
		out = out[len(out)-maxMessages:]
	}
	// Drop the oldest messages until the text fits the provider-side cap.
	total := 0
	for _, m := range out {
		total += len(m.Content)
	}
	for total > maxChars && len(out) > 1 {
		total -= len(out[0].Content)
		out = out[1:]
	}
	return out
}
