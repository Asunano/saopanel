package redisctl

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func ptr[T any](v T) *T { return &v }

func strWriteReq(key, value string, ttl int64) protocol.RedisKeyWriteRequest {
	return protocol.RedisKeyWriteRequest{Key: key, Type: "string", TTLSeconds: ttl, Value: &value}
}

func writeReply(command string) []byte {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return nil
	}
	switch fields[0] {
	case "EXISTS":
		return []byte("0\n")
	case "DEL":
		return []byte("1\n")
	case "EXPIRE", "PERSIST":
		return []byte("1\n")
	default:
		return []byte("OK\n")
	}
}

func writeCommands(exec *fakeExecutor) []string {
	out := make([]string, 0, len(exec.calls))
	for _, call := range exec.calls {
		out = append(out, commandOf(call.args))
	}
	return out
}

func TestCreateWritesTypesAndTTL(t *testing.T) {
	cases := []struct {
		name string
		req  protocol.RedisKeyWriteRequest
		want []string
	}{
		{"string", strWriteReq("k", "v", 60),
			[]string{"EXISTS k", "SET k v", "EXPIRE k 60"}},
		{"string empty", strWriteReq("k", "", 0), []string{"EXISTS k", "SET k "}},
		{"hash", protocol.RedisKeyWriteRequest{Key: "h", Type: "hash",
			Hash: &[]protocol.RedisFieldValue{{Field: "f1", Value: "v1"}, {Field: "f2", Value: "v2"}}},
			[]string{"EXISTS h", "HSET h f1 v1 f2 v2"}},
		{"list", protocol.RedisKeyWriteRequest{Key: "l", Type: "list",
			TTLSeconds: 5, List: &[]string{"a", "b"}},
			[]string{"EXISTS l", "RPUSH l a b", "EXPIRE l 5"}},
		{"set", protocol.RedisKeyWriteRequest{Key: "s", Type: "set",
			Set: &[]string{"a"}}, []string{"EXISTS s", "SADD s a"}},
		{"zset", protocol.RedisKeyWriteRequest{Key: "z", Type: "zset",
			ZSet: &[]protocol.RedisScoredMember{{Member: "m1", Score: "1.5"}, {Member: "m2", Score: "2"}}},
			[]string{"EXISTS z", "ZADD z 1.5 m1 2 m2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
				return writeReply(commandOf(args)), nil, nil
			})
			out, err := client.Create(context.Background(), 3, tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if out.Key != tc.req.Key || out.Type != tc.req.Type || out.TTLSeconds != tc.req.TTLSeconds {
				t.Fatalf("result = %+v", out)
			}
			got := writeCommands(exec)
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("commands = %v, want %v", got, tc.want)
			}
			for _, call := range exec.calls {
				if !hasDBFlag(call.args, "3") {
					t.Fatalf("missing -n 3: %v", call.args)
				}
			}
		})
	}
}

func TestCreateRejectsExistingKeyAndInvalidDB(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		if commandOf(args) == "EXISTS k" {
			return []byte("1\n"), nil, nil
		}
		return nil, nil, errors.New("unexpected " + commandOf(args))
	})
	_, err := client.Create(context.Background(), 0, strWriteReq("k", "v", 0))
	if CodeOf(err) != protocol.CodeRedisKeyExists {
		t.Fatalf("existing code = %s err=%v", CodeOf(err), err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("calls = %+v", exec.calls)
	}
	if _, err := client.Create(context.Background(), 256, strWriteReq("k", "v", 0)); CodeOf(err) != protocol.CodeRedisRequestInvalid {
		t.Fatalf("db code = %s", CodeOf(err))
	}
	client, exec, _ = testClient(t, func(args []string) ([]byte, []byte, error) {
		return []byte("oops\n"), nil, nil
	})
	if _, err := client.Create(context.Background(), 0, strWriteReq("k", "v", 0)); CodeOf(err) != protocol.CodeRedisError {
		t.Fatalf("bad EXISTS reply code = %s", CodeOf(err))
	}
	if len(exec.calls) != 1 {
		t.Fatalf("bad reply issued more commands: %d", len(exec.calls))
	}
}

func TestNormalizeKeyWriteRejectsInvalidShapes(t *testing.T) {
	cases := []struct {
		name string
		req  protocol.RedisKeyWriteRequest
		code string
	}{
		{"empty key", strWriteReq("", "v", 0), protocol.CodeRedisKeyInvalid},
		{"control key", strWriteReq("a\nb", "v", 0), protocol.CodeRedisKeyInvalid},
		{"missing value", protocol.RedisKeyWriteRequest{Key: "k", Type: "string"}, protocol.CodeRedisRequestInvalid},
		{"string with hash", protocol.RedisKeyWriteRequest{Key: "k", Type: "string",
			Value: ptr("v"), Hash: &[]protocol.RedisFieldValue{{Field: "f", Value: "v"}}},
			protocol.CodeRedisRequestInvalid},
		{"unknown type", protocol.RedisKeyWriteRequest{Key: "k", Type: "json"},
			protocol.CodeRedisRequestInvalid},
		{"stream type", protocol.RedisKeyWriteRequest{Key: "k", Type: "stream"},
			protocol.CodeRedisUnsupported},
		{"negative ttl", strWriteReq("k", "v", -1), protocol.CodeRedisRequestInvalid},
		{"ttl too big", strWriteReq("k", "v", MaxTTLSeconds+1), protocol.CodeRedisRequestInvalid},
		{"empty hash", protocol.RedisKeyWriteRequest{Key: "k", Type: "hash",
			Hash: &[]protocol.RedisFieldValue{}}, protocol.CodeRedisRequestInvalid},
		{"hash with list", protocol.RedisKeyWriteRequest{Key: "k", Type: "hash",
			Hash: &[]protocol.RedisFieldValue{{Field: "f", Value: "v"}}, List: &[]string{"a"}},
			protocol.CodeRedisRequestInvalid},
		{"list with set", protocol.RedisKeyWriteRequest{Key: "k", Type: "list",
			List: &[]string{"a"}, Set: &[]string{"b"}}, protocol.CodeRedisRequestInvalid},
		{"set empty", protocol.RedisKeyWriteRequest{Key: "k", Type: "set",
			Set: &[]string{}}, protocol.CodeRedisRequestInvalid},
		{"zset missing", protocol.RedisKeyWriteRequest{Key: "k", Type: "zset"},
			protocol.CodeRedisRequestInvalid},
		{"zset NaN", protocol.RedisKeyWriteRequest{Key: "k", Type: "zset",
			ZSet: &[]protocol.RedisScoredMember{{Member: "m", Score: "NaN"}}},
			protocol.CodeRedisRequestInvalid},
		{"zset empty score", protocol.RedisKeyWriteRequest{Key: "k", Type: "zset",
			ZSet: &[]protocol.RedisScoredMember{{Member: "m", Score: ""}}},
			protocol.CodeRedisRequestInvalid},
		{"nul string", strWriteReq("k", "a\x00b", 0), protocol.CodeRedisRequestInvalid},
		{"invalid utf8", strWriteReq("k", string([]byte{0xff}), 0), protocol.CodeRedisRequestInvalid},
		{"nul element", protocol.RedisKeyWriteRequest{Key: "k", Type: "list",
			List: &[]string{"a\x00b"}}, protocol.CodeRedisRequestInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req
			if got := CodeOf(NormalizeKeyWrite(&req)); got != tc.code {
				t.Fatalf("code = %s, want %s (err %v)", got, tc.code, NormalizeKeyWrite(&req))
			}
		})
	}
	// Multiline strings and tabs are valid values; only NUL and invalid UTF-8
	// are refused on element text.
	req := strWriteReq("k", "line1\nline2\tend", 0)
	if err := NormalizeKeyWrite(&req); err != nil {
		t.Fatalf("multiline value rejected: %v", err)
	}
}

func TestUpdateStringAndCollection(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		cmd := commandOf(args)
		switch {
		case cmd == "TYPE k":
			return []byte("string\n"), nil, nil
		case cmd == "SET k new":
			return []byte("OK\n"), nil, nil
		case cmd == "EXPIRE k 30":
			return []byte("1\n"), nil, nil
		default:
			return nil, nil, errors.New("unexpected " + cmd)
		}
	})
	out, err := client.Update(context.Background(), 2, strWriteReq("k", "new", 30))
	if err != nil {
		t.Fatal(err)
	}
	if out.Key != "k" || out.Type != "string" || out.TTLSeconds != 30 {
		t.Fatalf("result = %+v", out)
	}
	want := []string{"TYPE k", "SET k new", "EXPIRE k 30"}
	if got := writeCommands(exec); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("commands = %v, want %v", got, want)
	}

	// Collection update builds a temp key, expires it, then renames it.
	client, exec, _ = testClient(t, func(args []string) ([]byte, []byte, error) {
		cmd := commandOf(args)
		switch {
		case cmd == "TYPE h":
			return []byte("hash\n"), nil, nil
		case strings.HasPrefix(cmd, "HSET "+tempKeyPrefix):
			return []byte("1\n"), nil, nil
		case strings.HasPrefix(cmd, "EXPIRE "+tempKeyPrefix):
			return []byte("1\n"), nil, nil
		case strings.HasPrefix(cmd, "RENAME "+tempKeyPrefix):
			return []byte("OK\n"), nil, nil
		default:
			return nil, nil, errors.New("unexpected " + cmd)
		}
	})
	req := protocol.RedisKeyWriteRequest{Key: "h", Type: "hash", TTLSeconds: 60,
		Hash: &[]protocol.RedisFieldValue{{Field: "f", Value: "v"}}}
	if _, err := client.Update(context.Background(), 0, req); err != nil {
		t.Fatal(err)
	}
	cmds := writeCommands(exec)
	if len(cmds) != 4 || cmds[0] != "TYPE h" || !strings.HasPrefix(cmds[1], "HSET "+tempKeyPrefix) ||
		!strings.HasPrefix(cmds[2], "EXPIRE "+tempKeyPrefix) ||
		!strings.HasPrefix(cmds[3], "RENAME "+tempKeyPrefix) {
		t.Fatalf("collection commands = %v", cmds)
	}
	temp := strings.Fields(cmds[1])[1]
	if strings.Fields(cmds[2])[1] != temp || strings.Fields(cmds[2])[2] != "60" ||
		strings.Fields(cmds[3])[1] != temp || strings.Fields(cmds[3])[2] != "h" {
		t.Fatalf("temp key mismatch = %v", cmds)
	}
}

func TestUpdateErrorsAndTempCleanup(t *testing.T) {
	cases := []struct {
		name, code string
		reply      []byte
	}{
		{"missing", protocol.CodeRedisKeyNotFound, []byte("none\n")},
		{"stream", protocol.CodeRedisUnsupported, []byte("stream\n")},
		{"mismatch", protocol.CodeRedisTypeMismatch, []byte("hash\n")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
				if commandOf(args) == "TYPE k" {
					return tc.reply, nil, nil
				}
				return nil, nil, errors.New("unexpected " + commandOf(args))
			})
			_, err := client.Update(context.Background(), 0, strWriteReq("k", "v", 0))
			if CodeOf(err) != tc.code {
				t.Fatalf("code = %s err=%v", CodeOf(err), err)
			}
			if len(exec.calls) != 1 {
				t.Fatalf("calls = %v", writeCommands(exec))
			}
		})
	}

	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		cmd := commandOf(args)
		switch {
		case cmd == "TYPE s":
			return []byte("set\n"), nil, nil
		case strings.HasPrefix(cmd, "SADD "+tempKeyPrefix):
			return []byte("1\n"), nil, nil
		case strings.HasPrefix(cmd, "RENAME "+tempKeyPrefix):
			return nil, []byte("ERR rename failed"), errors.New("exit 1")
		default:
			return []byte("1\n"), nil, nil
		}
	})
	req := protocol.RedisKeyWriteRequest{Key: "s", Type: "set", Set: &[]string{"a"}}
	if _, err := client.Update(context.Background(), 0, req); CodeOf(err) != protocol.CodeRedisError {
		t.Fatalf("rename error code = %s err=%v", CodeOf(err), err)
	}
	cmds := writeCommands(exec)
	if len(cmds) != 4 || cmds[0] != "TYPE s" || !strings.HasPrefix(cmds[1], "SADD "+tempKeyPrefix) ||
		!strings.HasPrefix(cmds[2], "RENAME "+tempKeyPrefix) || !strings.HasPrefix(cmds[3], "DEL "+tempKeyPrefix) {
		t.Fatalf("cleanup commands = %v", cmds)
	}
	temp := strings.Fields(cmds[1])[1]
	if strings.Fields(cmds[3])[1] != temp {
		t.Fatalf("cleanup targeted wrong key: %v", cmds)
	}
}

func TestWriteChunkingKeepsArgsBounded(t *testing.T) {
	hash := make([]protocol.RedisFieldValue, 0, 70)
	for i := 0; i < 70; i++ {
		f := "f" + strings.Repeat("x", i%5)
		hash = append(hash, protocol.RedisFieldValue{Field: f, Value: "v"})
	}
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		return writeReply(commandOf(args)), nil, nil
	})
	req := protocol.RedisKeyWriteRequest{Key: "h", Type: "hash", Hash: &hash}
	if _, err := client.Create(context.Background(), 0, req); err != nil {
		t.Fatal(err)
	}
	cmds := writeCommands(exec)
	if len(cmds) != 3 || cmds[0] != "EXISTS h" || strings.Count(cmds[1], " f") != 64 ||
		strings.Count(cmds[2], " f") != 6 {
		t.Fatalf("chunked commands = %d %v", len(cmds), cmds)
	}
}
