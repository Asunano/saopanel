package redisctl

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"saopanel/pkg/protocol"
)

// Scan reads one bounded SCAN page from db 0. The cursor and pattern are
// normalized again here so a caller that bypasses NormalizeManageRequest cannot
// smuggle a non-numeric cursor or an oversized glob.
func (c *Client) Scan(ctx context.Context, match, cursor string) (protocol.RedisScanResult, error) {
	return c.ScanDB(ctx, 0, match, cursor)
}

// ScanDB reads one bounded SCAN page from the selected database.
func (c *Client) ScanDB(ctx context.Context, db int, match, cursor string) (protocol.RedisScanResult, error) {
	result := protocol.RedisScanResult{Keys: []string{}}
	if err := validateDB(db); err != nil {
		return result, err
	}
	c = c.atDB(db)
	cursor, err := NormalizeCursor(cursor)
	if err != nil {
		return result, err
	}
	match, err = NormalizeMatch(match)
	if err != nil {
		return result, err
	}
	raw, err := c.runJSON(ctx, "SCAN", cursor, "MATCH", match, "COUNT", strconv.Itoa(ScanCount))
	if err != nil {
		return result, err
	}
	if !utf8.Valid(raw) {
		return result, Coded(protocol.CodeRedisUnsupported,
			"SCAN 返回包含非 UTF-8 key；为避免删除错误目标，本页不展示")
	}
	next, keys, err := jsonCursorItems(raw)
	if err != nil {
		return result, err
	}
	result.Cursor = next
	for _, key := range keys {
		if !DisplayableKey([]byte(key)) {
			result.Skipped++
			continue
		}
		result.Keys = append(result.Keys, safeText(key))
	}
	result.Count = len(result.Keys)
	return result, nil
}

func splitRawLines(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	text := strings.TrimSuffix(string(raw), "\n")
	text = strings.TrimSuffix(text, "\r")
	if text == "" {
		return []string{""}
	}
	return strings.Split(text, "\n")
}

func trimOneNewline(raw []byte) []byte {
	out := raw
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
		if len(out) > 0 && out[len(out)-1] == '\r' {
			out = out[:len(out)-1]
		}
	}
	return out
}
