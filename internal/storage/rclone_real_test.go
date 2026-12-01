package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

func TestRcloneRealRC(t *testing.T) {
	url := os.Getenv("SAOPANEL_RCLONE_TEST_URL")
	remote := os.Getenv("SAOPANEL_RCLONE_TEST_REMOTE")
	if url == "" || remote == "" {
		t.Skip("SAOPANEL_RCLONE_TEST_URL and SAOPANEL_RCLONE_TEST_REMOTE are not set")
	}
	cfg := Config{Provider: "rclone", Enabled: true, Rclone: RcloneConfig{
		RCURL: url, Username: os.Getenv("SAOPANEL_RCLONE_TEST_USER"),
		Password: os.Getenv("SAOPANEL_RCLONE_TEST_PASS"),
		Remote:   remote, Prefix: "realcheck",
	}}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("rclone-real-"), 300000)
	if err := p.Put(context.Background(), "site/real.bin", bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	obj, err := p.Stat(context.Background(), "site/real.bin")
	if err != nil || obj.Size != int64(len(body)) {
		t.Fatalf("stat=%+v err=%v", obj, err)
	}
	var got bytes.Buffer
	if err := p.Get(context.Background(), "site/real.bin", &got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), body) {
		t.Fatalf("read %d bytes, want %d", got.Len(), len(body))
	}
	objs, err := p.List(context.Background(), "site/")
	if err != nil || len(objs) != 1 || objs[0].Key != "site/real.bin" {
		t.Fatalf("list=%+v err=%v", objs, err)
	}
	if err := p.Delete(context.Background(), "site/real.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stat(context.Background(), "site/real.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete err=%v", err)
	}
}
