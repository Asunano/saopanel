package redisctl

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestDeleteKeysBatchAndDedupe(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		if commandOf(args) == "DEL k1 k2" {
			return []byte("1\n"), nil, nil
		}
		return nil, nil, errors.New("unexpected " + commandOf(args))
	})
	req := protocol.RedisDeleteKeysRequest{Keys: []string{"k1", "k2", "k1"}, Confirm: "DELETE"}
	out, err := client.DeleteKeys(context.Background(), 4, req)
	if err != nil {
		t.Fatal(err)
	}
	if out.Deleted != 1 || out.Missing != 1 {
		t.Fatalf("result = %+v", out)
	}
	if len(exec.calls) != 1 || commandOf(exec.calls[0].args) != "DEL k1 k2" ||
		!hasDBFlag(exec.calls[0].args, "4") {
		t.Fatalf("calls = %+v", exec.calls)
	}
}

func TestDeleteKeysErrors(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		switch commandOf(args) {
		case "DEL bad":
			return []byte("oops\n"), nil, nil
		case "DEL too-many":
			return []byte("5\n"), nil, nil
		default:
			return nil, nil, errors.New("unexpected " + commandOf(args))
		}
	})
	cases := []struct {
		name string
		req  protocol.RedisDeleteKeysRequest
		code string
	}{
		{"wrong confirm", protocol.RedisDeleteKeysRequest{Keys: []string{"k"}, Confirm: "delete"},
			protocol.CodeRedisConfirmInvalid},
		{"missing confirm", protocol.RedisDeleteKeysRequest{Keys: []string{"k"}},
			protocol.CodeRedisConfirmInvalid},
		{"empty keys", protocol.RedisDeleteKeysRequest{Keys: nil, Confirm: "DELETE"},
			protocol.CodeRedisRequestInvalid},
		{"control key", protocol.RedisDeleteKeysRequest{Keys: []string{"a\nb"}, Confirm: "DELETE"},
			protocol.CodeRedisKeyInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec.calls = nil
			_, err := client.DeleteKeys(context.Background(), 0, tc.req)
			if CodeOf(err) != tc.code {
				t.Fatalf("code = %s err=%v", CodeOf(err), err)
			}
			if len(exec.calls) != 0 {
				t.Fatalf("invalid request reached executor: %v", writeCommands(exec))
			}
		})
	}
	_, err := client.DeleteKeys(context.Background(), 0,
		protocol.RedisDeleteKeysRequest{Keys: []string{"bad"}, Confirm: "DELETE"})
	if CodeOf(err) != protocol.CodeRedisError {
		t.Fatalf("bad DEL reply code = %s err=%v", CodeOf(err), err)
	}
	_, err = client.DeleteKeys(context.Background(), 0,
		protocol.RedisDeleteKeysRequest{Keys: []string{"too-many"}, Confirm: "DELETE"})
	if CodeOf(err) != protocol.CodeRedisError {
		t.Fatalf("overflow DEL reply code = %s err=%v", CodeOf(err), err)
	}
	if _, err := client.DeleteKeys(context.Background(), 256,
		protocol.RedisDeleteKeysRequest{Keys: []string{"k"}, Confirm: "DELETE"}); CodeOf(err) != protocol.CodeRedisRequestInvalid {
		t.Fatalf("invalid db code = %s", CodeOf(err))
	}
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = "k" + strings.Repeat("x", i%3)
	}
	if _, err := client.DeleteKeys(context.Background(), 0,
		protocol.RedisDeleteKeysRequest{Keys: tooMany, Confirm: "DELETE"}); CodeOf(err) != protocol.CodeRedisRequestInvalid {
		t.Fatalf("101 keys code = %s", CodeOf(err))
	}
}

func TestExpireKeysSetsAndPersists(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		cmd := commandOf(args)
		switch cmd {
		case "EXISTS k1":
			return []byte("1\n"), nil, nil
		case "EXISTS k2":
			return []byte("0\n"), nil, nil
		case "EXPIRE k1 60", "PERSIST k1":
			return []byte("1\n"), nil, nil
		default:
			return nil, nil, errors.New("unexpected " + cmd)
		}
	})
	req := protocol.RedisExpireRequest{Keys: []string{"k1", "k2", "k1"}, TTLSeconds: 60}
	out, err := client.Expire(context.Background(), 2, req)
	if err != nil {
		t.Fatal(err)
	}
	if out.Updated != 1 || out.Missing != 1 {
		t.Fatalf("result = %+v", out)
	}
	want := []string{"EXISTS k1", "EXPIRE k1 60", "EXISTS k2"}
	if got := writeCommands(exec); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	for _, call := range exec.calls {
		if !hasDBFlag(call.args, "2") {
			t.Fatalf("missing -n 2: %v", call.args)
		}
	}

	exec.calls = nil
	if _, err := client.Expire(context.Background(), 2,
		protocol.RedisExpireRequest{Keys: []string{"k1"}, TTLSeconds: 0}); err != nil {
		t.Fatal(err)
	}
	commands := writeCommands(exec)
	if len(commands) != 2 || commands[1] != "PERSIST k1" {
		t.Fatalf("persist commands = %v", commands)
	}
}

func TestExpireRejectsInvalidRequests(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		return []byte("bad\n"), nil, nil
	})
	cases := []struct {
		name string
		req  protocol.RedisExpireRequest
		code string
	}{
		{"negative ttl", protocol.RedisExpireRequest{Keys: []string{"k"}, TTLSeconds: -1},
			protocol.CodeRedisRequestInvalid},
		{"too large ttl", protocol.RedisExpireRequest{Keys: []string{"k"}, TTLSeconds: MaxTTLSeconds + 1},
			protocol.CodeRedisRequestInvalid},
		{"empty keys", protocol.RedisExpireRequest{TTLSeconds: 10},
			protocol.CodeRedisRequestInvalid},
		{"bad key", protocol.RedisExpireRequest{Keys: []string{"a\x00b"}, TTLSeconds: 10},
			protocol.CodeRedisKeyInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec.calls = nil
			_, err := client.Expire(context.Background(), 0, tc.req)
			if CodeOf(err) != tc.code {
				t.Fatalf("code = %s err=%v", CodeOf(err), err)
			}
			if len(exec.calls) != 0 {
				t.Fatalf("invalid request reached executor: %v", writeCommands(exec))
			}
		})
	}
	if _, err := client.Expire(context.Background(), 0,
		protocol.RedisExpireRequest{Keys: []string{"k"}, TTLSeconds: 10}); CodeOf(err) != protocol.CodeRedisError {
		t.Fatalf("bad EXISTS reply code = %s err=%v", CodeOf(err), err)
	}
}

func TestFlushRequiresLiteralAndDB(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		if commandOf(args) == "FLUSHDB" {
			return []byte("OK\n"), nil, nil
		}
		return nil, nil, errors.New("unexpected " + commandOf(args))
	})
	out, err := client.Flush(context.Background(), 5, "FLUSHDB")
	if err != nil || !out.Flushed || out.DB != 5 {
		t.Fatalf("flush = %+v err=%v", out, err)
	}
	if len(exec.calls) != 1 || !hasDBFlag(exec.calls[0].args, "5") {
		t.Fatalf("calls = %+v", exec.calls)
	}
	for _, confirm := range []string{"", "FLUSHALL", "flushdb"} {
		if _, err := client.Flush(context.Background(), 0, confirm); CodeOf(err) != protocol.CodeRedisConfirmInvalid {
			t.Fatalf("confirm %q code = %s", confirm, CodeOf(err))
		}
	}
	if _, err := client.Flush(context.Background(), 256, "FLUSHDB"); CodeOf(err) != protocol.CodeRedisRequestInvalid {
		t.Fatalf("invalid db code = %s", CodeOf(err))
	}
}

func TestDeleteBackupHelperRejectsBadConfirm(t *testing.T) {
	if err := NormalizeBackupDelete("redis-20261201-020304.rdb", "other"); CodeOf(err) != protocol.CodeRedisConfirmInvalid {
		t.Fatalf("confirm code = %s", CodeOf(err))
	}
	if err := NormalizeBackupDelete("../x", "../x"); CodeOf(err) != protocol.CodeRedisBackupInvalid {
		t.Fatalf("name code = %s", CodeOf(err))
	}
	if err := NormalizeFlushConfirm("FLUSHDB"); err != nil {
		t.Fatal(err)
	}
	if err := NormalizeFlushConfirm("FLUSHALL"); CodeOf(err) != protocol.CodeRedisConfirmInvalid {
		t.Fatalf("flush confirm code = %s", CodeOf(err))
	}
}
