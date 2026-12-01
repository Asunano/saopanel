package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		http.Error(w, "missing sigv4", http.StatusUnauthorized)
		return
	}
	const prefix = "/bucket/"
	path := strings.TrimPrefix(r.URL.Path, prefix)
	if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
		f.list(w, r.URL.Query().Get("prefix"))
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[path] = body
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		body, ok := f.objects[path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", `"etag"`)
		_, _ = w.Write(body)
	case http.MethodHead:
		body, ok := f.objects[path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		w.Header().Set("ETag", `"etag"`)
	case http.MethodDelete:
		delete(f.objects, path)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (f *fakeS3) list(w http.ResponseWriter, prefix string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := make([]string, 0, len(f.objects))
	for key := range f.objects {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("<ListBucketResult>")
	for _, key := range keys {
		fmt.Fprintf(&b, "<Contents><Key>%s</Key><Size>%d</Size><LastModified>%s</LastModified><ETag>\"e\"</ETag></Contents>",
			key, len(f.objects[key]), time.Now().UTC().Format(time.RFC3339))
	}
	b.WriteString("</ListBucketResult>")
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(b.String()))
}

func TestS3RoundTripAndSigV4(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := Config{Provider: "s3", Enabled: true, S3: S3Config{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "bucket",
		AccessKey: "AKIA", SecretKey: "SECRET", PathStyle: true, Prefix: "saopanel",
	}}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("bucket body")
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
	if _, err := p.Stat(context.Background(), "site/a.txt"); err != ErrNotFound {
		t.Fatalf("after delete err=%v", err)
	}
}

func TestS3RejectsPlainHTTPOutsideLoopback(t *testing.T) {
	cfg := Config{Provider: "s3", Enabled: true, S3: S3Config{
		Endpoint: "http://example.com", Bucket: "b", AccessKey: "a", SecretKey: "s",
	}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("plain http endpoint accepted")
	}
}
