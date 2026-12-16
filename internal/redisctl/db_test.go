package redisctl

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func hasDBFlag(args []string, db string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-n" && args[i+1] == db {
			return true
		}
	}
	return false
}

func TestCommandArgsDBPositionAndDefault(t *testing.T) {
	client := &Client{socket: "/run/saopanel/redis/redis.sock"}
	got := client.commandArgs("--json", "SCAN", "0")
	want := []string{"-s", "/run/saopanel/redis/redis.sock", "-e", "--no-auth-warning", "--json", "SCAN", "0"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("db0 args = %q, want %q", got, want)
	}
	got = client.atDB(3).commandArgs("--json", "SCAN", "0")
	want = []string{"-s", "/run/saopanel/redis/redis.sock", "-n", "3", "-e", "--no-auth-warning", "--json", "SCAN", "0"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("db3 args = %q, want %q", got, want)
	}
}

func TestScanDBPassesSelectedDatabase(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		if commandOf(args) != "SCAN 0 MATCH * COUNT 100" {
			return nil, nil, errors.New("unexpected " + commandOf(args))
		}
		return []byte(`["0",["k1","k2"]]`), nil, nil
	})
	res, err := client.ScanDB(context.Background(), 3, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 2 {
		t.Fatalf("scan = %+v", res)
	}
	if len(exec.calls) != 1 || !hasDBFlag(exec.calls[0].args, "3") {
		t.Fatalf("scan db3 calls = %+v", exec.calls)
	}
	exec.calls = nil
	if _, err := client.Scan(context.Background(), "", ""); err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) != 1 || hasDBFlag(exec.calls[0].args, "0") ||
		strings.Contains(strings.Join(exec.calls[0].args, " "), " -n ") {
		t.Fatalf("scan db0 calls = %+v", exec.calls)
	}
}

func TestScanDBAndValueDBRejectInvalidDB(t *testing.T) {
	client, exec, _ := testClient(t, func([]string) ([]byte, []byte, error) {
		return nil, nil, errors.New("should not run")
	})
	for _, db := range []int{-1, 256} {
		if _, err := client.ScanDB(context.Background(), db, "", ""); CodeOf(err) != protocol.CodeRedisRequestInvalid {
			t.Fatalf("ScanDB db %d code = %s err=%v", db, CodeOf(err), err)
		}
		if _, err := client.ValueDB(context.Background(), db, "k"); CodeOf(err) != protocol.CodeRedisRequestInvalid {
			t.Fatalf("ValueDB db %d code = %s err=%v", db, CodeOf(err), err)
		}
	}
	if len(exec.calls) != 0 {
		t.Fatalf("invalid db reached executor: %+v", exec.calls)
	}
}

func TestValueDBStringAllSubcommandsUseSelectedDB(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		switch commandOf(args) {
		case "TYPE key":
			return []byte("string\n"), nil, nil
		case "TTL key":
			return []byte("60\n"), nil, nil
		case "MEMORY USAGE key":
			return []byte("10\n"), nil, nil
		case "STRLEN key":
			return []byte("5\n"), nil, nil
		case "GETRANGE key 0 65535":
			return []byte("hello\n"), nil, nil
		default:
			return nil, nil, errors.New("unexpected " + commandOf(args))
		}
	})
	value, err := client.ValueDB(context.Background(), 3, "key")
	if err != nil {
		t.Fatal(err)
	}
	if value.Type != "string" || value.Value != "hello" || value.TTL != 60 || value.Length != 5 {
		t.Fatalf("value = %+v", value)
	}
	if len(exec.calls) != 5 {
		t.Fatalf("calls = %+v", exec.calls)
	}
	for _, call := range exec.calls {
		if !hasDBFlag(call.args, "3") {
			t.Fatalf("subcommand missing -n 3: %v", call.args)
		}
	}

	// Value (no db argument) keeps the original argv with no -n flag.
	exec.calls = nil
	if _, err := client.Value(context.Background(), "key"); err != nil {
		t.Fatal(err)
	}
	for _, call := range exec.calls {
		if strings.Contains(strings.Join(call.args, " "), " -n ") {
			t.Fatalf("db0 value unexpectedly has -n: %v", call.args)
		}
	}
}

func TestValueDBHashSubcommandsUseSelectedDB(t *testing.T) {
	client, exec, _ := testClient(t, func(args []string) ([]byte, []byte, error) {
		switch commandOf(args) {
		case "TYPE h":
			return []byte("hash\n"), nil, nil
		case "TTL h":
			return []byte("-1\n"), nil, nil
		case "MEMORY USAGE h":
			return []byte("12\n"), nil, nil
		case "HLEN h":
			return []byte("1\n"), nil, nil
		case "HSCAN h 0 COUNT 100":
			return []byte(`["0",["field","value"]]`), nil, nil
		default:
			return nil, nil, errors.New("unexpected " + commandOf(args))
		}
	})
	value, err := client.ValueDB(context.Background(), 15, "h")
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Hash) != 1 || value.Hash[0].Field != "field" || value.Hash[0].Value != "value" {
		t.Fatalf("value = %+v", value)
	}
	if len(exec.calls) != 5 {
		t.Fatalf("calls = %+v", exec.calls)
	}
	for _, call := range exec.calls {
		if !hasDBFlag(call.args, "15") {
			t.Fatalf("hash subcommand missing -n 15: %v", call.args)
		}
	}
}
