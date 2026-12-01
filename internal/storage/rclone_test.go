package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRcloneRC struct {
	mu       sync.Mutex
	user     string
	pass     string
	objects  map[string][]byte
	failOp   string
	hugeList bool
	absolute bool
	getCalls int
}

func (f *fakeRcloneRC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.user != "" {
		user, pass, ok := r.BasicAuth()
		if !ok || user != f.user || pass != f.pass {
			http.Error(w, `{"error":"auth"}`, http.StatusUnauthorized)
			return
		}
	}
	op := strings.TrimPrefix(r.URL.Path, "/")
	if f.failOp == op {
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
		return
	}
	switch op {
	case "operations/uploadfile":
		f.upload(w, r)
	case "operations/deletefile":
		f.delete(w, r)
	case "operations/list":
		f.list(w, r)
	case "operations/stat":
		f.stat(w, r)
	case "operations/getfile":
		f.getfile(w, r)
	default:
		http.Error(w, `{"error":"command not found"}`, http.StatusNotFound)
	}
}

func (f *fakeRcloneRC) upload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	remote := strings.Trim(r.URL.Query().Get("remote"), "/")
	key := strings.Trim(remote+"/"+header.Filename, "/")
	f.mu.Lock()
	f.objects[key] = body
	f.mu.Unlock()
	writeJSONRC(w, map[string]any{})
}

func (f *fakeRcloneRC) delete(w http.ResponseWriter, r *http.Request) {
	var req rcloneTestRequest
	if !decodeRCTest(w, r, &req) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.objects[req.Remote]; !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	delete(f.objects, req.Remote)
	writeJSONRC(w, map[string]any{})
}

func (f *fakeRcloneRC) list(w http.ResponseWriter, r *http.Request) {
	var req rcloneTestRequest
	if !decodeRCTest(w, r, &req) {
		return
	}
	if f.hugeList {
		items := make([]map[string]any, 0, rcloneListMax+1)
		for i := 0; i <= rcloneListMax; i++ {
			items = append(items, map[string]any{"Path": fmt.Sprintf("x/%d", i), "Name": "x", "Size": 1})
		}
		writeJSONRC(w, map[string]any{"list": items})
		return
	}
	prefix := strings.Trim(req.Remote, "/")
	if prefix != "" {
		prefix += "/"
	}
	f.mu.Lock()
	keys := make([]string, 0, len(f.objects))
	for key := range f.objects {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	items := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		rel := strings.TrimPrefix(key, prefix)
		path := rel
		if f.absolute {
			path = strings.TrimSuffix(req.Remote, "/") + "/" + rel
		}
		items = append(items, map[string]any{
			"Path": path, "Name": key[strings.LastIndex(key, "/")+1:],
			"Size": len(f.objects[key]), "ModTime": time.Now().UTC(),
		})
	}
	f.mu.Unlock()
	writeJSONRC(w, map[string]any{"list": items})
}

func (f *fakeRcloneRC) stat(w http.ResponseWriter, r *http.Request) {
	var req rcloneTestRequest
	if !decodeRCTest(w, r, &req) {
		return
	}
	f.mu.Lock()
	body, ok := f.objects[req.Remote]
	f.mu.Unlock()
	if !ok {
		writeJSONRC(w, map[string]any{"item": nil})
		return
	}
	writeJSONRC(w, map[string]any{"item": map[string]any{
		"Path": req.Remote, "Name": req.Remote[strings.LastIndex(req.Remote, "/")+1:],
		"Size": len(body), "ModTime": time.Now().UTC(), "IsDir": false,
	}})
}

func (f *fakeRcloneRC) getfile(w http.ResponseWriter, r *http.Request) {
	var req rcloneTestRequest
	if !decodeRCTest(w, r, &req) {
		return
	}
	f.mu.Lock()
	body, ok := f.objects[req.Remote]
	if ok {
		f.getCalls++
	}
	f.mu.Unlock()
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	start := req.Offset
	if start > int64(len(body)) {
		start = int64(len(body))
	}
	end := start + req.Count
	if req.Count < 0 || end > int64(len(body)) {
		end = int64(len(body))
	}
	writeJSONRC(w, map[string]any{"result": base64.StdEncoding.EncodeToString(body[start:end])})
}

type rcloneTestRequest struct {
	FS      string `json:"fs"`
	Remote  string `json:"remote"`
	Offset  int64  `json:"offset"`
	Count   int64  `json:"count"`
	MaxSize int64  `json:"maxSize"`
	Base64  bool   `json:"base64"`
}

func decodeRCTest(w http.ResponseWriter, r *http.Request, out any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(out); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSONRC(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func rcloneTestConfig(url string) Config {
	return Config{
		Provider: "rclone", Enabled: true,
		Rclone: RcloneConfig{
			RCURL: url, Username: "u", Password: "p",
			Remote: "s3:bucket/path", Prefix: "saopanel",
		},
	}
}

func TestRcloneRoundTripAndChunkedGet(t *testing.T) {
	fake := &fakeRcloneRC{user: "u", pass: "p", absolute: true, objects: map[string][]byte{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	p, err := New(rcloneTestConfig(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("x"), rcloneGetChunk+17)
	if err := p.Put(context.Background(), "site/a.bin", bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	obj, err := p.Stat(context.Background(), "site/a.bin")
	if err != nil || obj.Size != int64(len(body)) {
		t.Fatalf("stat=%+v err=%v", obj, err)
	}
	var got bytes.Buffer
	if err := p.Get(context.Background(), "site/a.bin", &got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), body) {
		t.Fatalf("read %d bytes, want %d", got.Len(), len(body))
	}
	if fake.getCalls < 2 {
		t.Fatalf("getfile calls=%d, want chunked read", fake.getCalls)
	}
	objs, err := p.List(context.Background(), "site/")
	if err != nil || len(objs) != 1 || objs[0].Key != "site/a.bin" {
		t.Fatalf("list=%+v err=%v", objs, err)
	}
	if err := p.Delete(context.Background(), "site/a.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stat(context.Background(), "site/a.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete err=%v", err)
	}
}

func TestRcloneRejectsBadKeysAndEndpoints(t *testing.T) {
	fake := &fakeRcloneRC{objects: map[string][]byte{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	p, err := New(rcloneTestConfig(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stat(context.Background(), "../escape"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("escape err=%v", err)
	}
	if _, err := p.List(context.Background(), "../escape/"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("list escape err=%v", err)
	}
	cfg := rcloneTestConfig(srv.URL)
	cfg.Rclone.Remote = "s3:bucket/../escape"
	if err := cfg.Validate(); err == nil {
		t.Fatal("remote traversal accepted")
	}
	cfg = rcloneTestConfig(srv.URL)
	cfg.Rclone.RCURL = "http://example.com:5572"
	if err := cfg.Validate(); err == nil {
		t.Fatal("plain http endpoint accepted")
	}
}

func TestRcloneAuthAndErrorPropagation(t *testing.T) {
	fake := &fakeRcloneRC{user: "u", pass: "p", objects: map[string][]byte{"bucket/path/saopanel/site/a": []byte("a")}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := rcloneTestConfig(srv.URL)
	cfg.Rclone.Password = "wrong"
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.List(context.Background(), "site/"); err == nil {
		t.Fatal("bad basic auth accepted")
	}
	fake.failOp = "operations/list"
	p, err = New(rcloneTestConfig(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.List(context.Background(), "site/"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error not propagated: %v", err)
	}
}

func TestRcloneListLimitAndStatusHidesPassword(t *testing.T) {
	fake := &fakeRcloneRC{hugeList: true, objects: map[string][]byte{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	p, err := New(rcloneTestConfig(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.List(context.Background(), "site/"); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("list limit err=%v", err)
	}
	cfg := rcloneTestConfig(srv.URL)
	cfg.Rclone.Password = "SECRET_RCLONE_PASS"
	status := cfg.Status()
	if status.Provider != "rclone" || status.Remote != "s3:bucket/path" || status.EndpointHost == "" {
		t.Fatalf("status=%+v", status)
	}
	if bytes.Contains([]byte(fmt.Sprintf("%+v", status)), []byte(cfg.Rclone.Password)) {
		t.Fatal("password leaked into status")
	}
}
