package storage

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestLocalRoundTripAndTraversal(t *testing.T) {
	cfg := Config{Provider: "local", Enabled: true, Local: LocalConfig{Root: t.TempDir()}}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("hello remote")
	if err := p.Put(context.Background(), "site/a.txt", bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	obj, err := p.Stat(context.Background(), "site/a.txt")
	if err != nil || obj.Size != int64(len(body)) {
		t.Fatalf("stat=%+v err=%v", obj, err)
	}
	var got bytes.Buffer
	if err := p.Get(context.Background(), "site/a.txt", &got); err != nil || !bytes.Equal(got.Bytes(), body) {
		t.Fatalf("get=%q err=%v", got.String(), err)
	}
	objs, err := p.List(context.Background(), "site/")
	if err != nil || len(objs) != 1 || objs[0].Key != "site/a.txt" {
		t.Fatalf("list=%+v err=%v", objs, err)
	}
	if err := p.Delete(context.Background(), "site/a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(context.Background(), "site/a.txt"); err != nil {
		t.Fatalf("delete must be idempotent: %v", err)
	}
	if _, err := p.Stat(context.Background(), "../escape"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("escape err=%v", err)
	}
}

func TestLocalRejectsSizeMismatch(t *testing.T) {
	cfg := Config{Provider: "local", Enabled: true, Local: LocalConfig{Root: t.TempDir()}}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Put(context.Background(), "a", bytes.NewReader([]byte("abc")), 2)
	if err == nil {
		t.Fatal("size mismatch accepted")
	}
	if _, statErr := p.Stat(context.Background(), "a"); !errors.Is(statErr, ErrNotFound) {
		t.Fatalf("partial object was published: %v", statErr)
	}
}

func TestStatusNeverContainsSecrets(t *testing.T) {
	cfg := Config{Provider: "s3", Enabled: true, S3: S3Config{
		Endpoint: "https://s3.example.test", Bucket: "b", AccessKey: "AKIA",
		SecretKey: "SECRET", Prefix: "p",
	}}
	status := cfg.Status()
	if !status.Configured || status.Bucket != "b" || status.Prefix != "p" {
		t.Fatalf("status=%+v", status)
	}
	if bytes.Contains([]byte(status.Provider+status.Bucket+status.Prefix), []byte("SECRET")) {
		t.Fatal("secret leaked into status")
	}
}
