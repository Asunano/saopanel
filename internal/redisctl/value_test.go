package redisctl

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func valueFixture(t *testing.T, responses map[string]string) *Client {
	t.Helper()
	client, _, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		command := commandOf(args)
		value, ok := responses[command]
		if !ok {
			return nil, nil, errors.New("unexpected " + command)
		}
		return []byte(value), nil, nil
	})
	return client
}

func TestValueStringIsBoundedAndUTF8Safe(t *testing.T) {
	client := valueFixture(t, map[string]string{
		"TYPE key":             "string\n",
		"TTL key":              "60\n",
		"MEMORY USAGE key":     "70000\n",
		"STRLEN key":           "70000\n",
		"GETRANGE key 0 65535": strings.Repeat("a", 65536) + "\n",
	})
	value, err := client.Value(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	if !value.Truncated || value.Length != 70000 || len(value.Value) != 65536 || value.TTL != 60 {
		t.Fatalf("value = %+v len=%d", value, len(value.Value))
	}

	client = valueFixture(t, map[string]string{
		"TYPE bin":             "string\n",
		"TTL bin":              "-1\n",
		"MEMORY USAGE bin":     "3\n",
		"STRLEN bin":           "2\n",
		"GETRANGE bin 0 65535": string([]byte{0xff, 'a', '\n'}),
	})
	value, err = client.Value(context.Background(), "bin")
	if err != nil {
		t.Fatal(err)
	}
	if value.Value != "\uFFFDa" || value.Truncated {
		t.Fatalf("binary value = %q truncated=%v", value.Value, value.Truncated)
	}
}

func TestValueHashIsCappedAndTruncated(t *testing.T) {
	items := []string{}
	for i := 0; i < 200; i++ {
		items = append(items, "field"+strconv.Itoa(i), "value"+strconv.Itoa(i))
	}
	items[1] = "line\nbreak"
	reply, _ := json.Marshal([]any{"0", items})
	client := valueFixture(t, map[string]string{
		"TYPE h":              "hash\n",
		"TTL h":               "-1\n",
		"MEMORY USAGE h":      "100\n",
		"HLEN h":              "200\n",
		"HSCAN h 0 COUNT 100": string(reply),
	})
	value, err := client.Value(context.Background(), "h")
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Hash) != collectionLimit || !value.Truncated || value.Length != 200 {
		t.Fatalf("hash len=%d truncated=%v length=%d", len(value.Hash), value.Truncated, value.Length)
	}
	if value.Hash[0].Value != "line\nbreak" {
		t.Fatalf("hash multiline value = %q", value.Hash[0].Value)
	}
}

func TestValueListIsCappedAndKeepsMultilineElements(t *testing.T) {
	items := make([]string, 100)
	for i := range items {
		items[i] = "item" + strconv.Itoa(i)
	}
	items[3] = "line\nbreak"
	reply, _ := json.Marshal(items)
	client := valueFixture(t, map[string]string{
		"TYPE l":         "list\n",
		"TTL l":          "-1\n",
		"MEMORY USAGE l": "10\n",
		"LLEN l":         "150\n",
		"LRANGE l 0 99":  string(reply),
	})
	value, err := client.Value(context.Background(), "l")
	if err != nil {
		t.Fatal(err)
	}
	if len(value.List) != 100 || !value.Truncated || value.List[3] != "line\nbreak" {
		t.Fatalf("list = %+v", value)
	}
}

func TestValueSetIsCapped(t *testing.T) {
	items := []string{}
	for i := 0; i < 100; i++ {
		items = append(items, "member"+strconv.Itoa(i))
	}
	items[0] = "member\nzero"
	reply, _ := json.Marshal([]any{"0", items})
	client := valueFixture(t, map[string]string{
		"TYPE s":              "set\n",
		"TTL s":               "-1\n",
		"MEMORY USAGE s":      "10\n",
		"SCARD s":             "150\n",
		"SSCAN s 0 COUNT 100": string(reply),
	})
	value, err := client.Value(context.Background(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Set) != 100 || !value.Truncated {
		t.Fatalf("set = %+v", value)
	}
	if value.Set[0] != "member\nzero" {
		t.Fatalf("set multiline member = %q", value.Set[0])
	}
}

func TestValueZSetIsCapped(t *testing.T) {
	items := []string{}
	for i := 0; i < 100; i++ {
		items = append(items, "m"+strconv.Itoa(i), strconv.Itoa(i))
	}
	items[0] = "m\nzero"
	reply, _ := json.Marshal(items)
	client := valueFixture(t, map[string]string{
		"TYPE z":                   "zset\n",
		"TTL z":                    "-1\n",
		"MEMORY USAGE z":           "10\n",
		"ZCARD z":                  "150\n",
		"ZRANGE z 0 99 WITHSCORES": string(reply),
	})
	value, err := client.Value(context.Background(), "z")
	if err != nil {
		t.Fatal(err)
	}
	if len(value.ZSet) != 100 || !value.Truncated {
		t.Fatalf("zset = %+v", value)
	}
	if value.ZSet[0].Member != "m\nzero" {
		t.Fatalf("zset multiline member = %q", value.ZSet[0].Member)
	}
}

func TestDecodeZSetAcceptsRESP3PairsAndNumericScores(t *testing.T) {
	members, err := decodeZSet([]byte(`[["alpha",1.5],["beta",2]]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 || members[0].Member != "alpha" ||
		members[0].Score != "1.5" || members[1].Score != "2" {
		t.Fatalf("members = %+v", members)
	}
}

func TestValueStreamReturnsBoundedRecentEntries(t *testing.T) {
	entries := []any{}
	for i := 0; i < 20; i++ {
		entries = append(entries, []any{
			"170000000" + strconv.Itoa(i) + "-0",
			[]string{"field", "value" + strconv.Itoa(i), "looks_like_id", "123-456"},
		})
	}
	reply, _ := json.Marshal(entries)
	client := valueFixture(t, map[string]string{
		"TYPE st":                   "stream\n",
		"TTL st":                    "-1\n",
		"MEMORY USAGE st":           "10\n",
		"XLEN st":                   "25\n",
		"XREVRANGE st + - COUNT 20": string(reply),
	})
	value, err := client.Value(context.Background(), "st")
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Stream.Entries) != 20 || !value.Truncated {
		t.Fatalf("stream = %+v", value.Stream)
	}
	if len(value.Stream.Entries[0].Fields) != 2 ||
		value.Stream.Entries[0].Fields[0].Value != "value0" {
		t.Fatalf("first stream entry = %+v", value.Stream.Entries[0])
	}
	if value.Stream.Entries[0].Fields[1].Value != "123-456" {
		t.Fatalf("stream field mistaken for an id: %+v", value.Stream.Entries[0])
	}
}

func TestValueNotFoundAndUnsupportedType(t *testing.T) {
	client := valueFixture(t, map[string]string{"TYPE gone": "none\n"})
	if _, err := client.Value(context.Background(), "gone"); CodeOf(err) != protocol.CodeRedisKeyNotFound {
		t.Fatalf("not found code = %s", CodeOf(err))
	}
	client = valueFixture(t, map[string]string{
		"TYPE json": "ReJSON-RL\n", "TTL json": "-1\n", "MEMORY USAGE json": "1\n",
	})
	if _, err := client.Value(context.Background(), "json"); CodeOf(err) != protocol.CodeRedisUnsupported {
		t.Fatalf("unsupported code = %s", CodeOf(err))
	}
}

func TestValueCollectionRejectsAmbiguousRawOutput(t *testing.T) {
	client := valueFixture(t, map[string]string{
		"TYPE h": "hash\n", "TTL h": "-1\n", "MEMORY USAGE h": "1\n",
		"HLEN h": "1\n", "HSCAN h 0 COUNT 100": "0\nfield\nvalue\n",
	})
	if _, err := client.Value(context.Background(), "h"); CodeOf(err) != protocol.CodeRedisUnsupported {
		t.Fatalf("raw HSCAN code = %s", CodeOf(err))
	}
	client = valueFixture(t, map[string]string{
		"TYPE st": "stream\n", "TTL st": "-1\n", "MEMORY USAGE st": "1\n",
		"XLEN st": "1\n", "XREVRANGE st + - COUNT 20": "1-0\nfield\nvalue\n",
	})
	if _, err := client.Value(context.Background(), "st"); CodeOf(err) != protocol.CodeRedisUnsupported {
		t.Fatalf("raw XREVRANGE code = %s", CodeOf(err))
	}
}

func TestValueCollectionReplacesInvalidUTF8(t *testing.T) {
	reply := []byte("[\"0\",[\"field\",\"")
	reply = append(reply, 0xff)
	reply = append(reply, []byte("\"]]")...)
	client := valueFixture(t, map[string]string{
		"TYPE h": "hash\n", "TTL h": "-1\n", "MEMORY USAGE h": "1\n",
		"HLEN h": "1\n", "HSCAN h 0 COUNT 100": string(reply),
	})
	value, err := client.Value(context.Background(), "h")
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Hash) != 1 || value.Hash[0].Value != "\uFFFD" {
		t.Fatalf("hash = %+v", value.Hash)
	}
}
