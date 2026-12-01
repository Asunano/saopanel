package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDAV models the parts of RFC 4918 the provider relies on, including the
// fact that PUT fails when its parent collection was never created with MKCOL.
type fakeDAV struct {
	mu         sync.Mutex
	dirs       map[string]bool
	files      map[string][]byte
	requests   int
	mkcolNew   int
	mkcolExist int
	mkcolFail  int
	mkcolMoved int
}

func newFakeDAV() *fakeDAV {
	return &fakeDAV{dirs: map[string]bool{}, files: map[string][]byte{}}
}

func (f *fakeDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || user != "u" || pass != "p" {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	path := davRelPath(r.URL.Path)
	switch r.Method {
	case "MKCOL":
		f.mkcol(w, path)
	case http.MethodPut:
		f.put(w, r, path)
	case http.MethodGet:
		f.get(w, path)
	case http.MethodDelete:
		f.del(w, path)
	case "PROPFIND":
		f.propfind(w, r, path)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (f *fakeDAV) mkcol(w http.ResponseWriter, path string) {
	if f.mkcolFail != 0 {
		w.WriteHeader(f.mkcolFail)
		return
	}
	if f.mkcolMoved != 0 {
		w.WriteHeader(f.mkcolMoved)
		return
	}
	if path == "" || f.dirs[path] || f.files[path] != nil {
		f.mkcolExist++
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if parent := davParent(path); parent != "" && !f.dirs[parent] {
		w.WriteHeader(http.StatusConflict)
		return
	}
	f.dirs[path] = true
	f.mkcolNew++
	w.WriteHeader(http.StatusCreated)
}

func (f *fakeDAV) put(w http.ResponseWriter, r *http.Request, path string) {
	parent := davParent(path)
	if parent != "" && !f.dirs[parent] {
		http.Error(w, "no such directory", http.StatusConflict)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.files[path] = body
	w.WriteHeader(http.StatusCreated)
}

func (f *fakeDAV) get(w http.ResponseWriter, path string) {
	body, ok := f.files[path]
	if !ok {
		http.NotFound(w, &http.Request{})
		return
	}
	_, _ = w.Write(body)
}

func (f *fakeDAV) del(w http.ResponseWriter, path string) {
	if _, ok := f.files[path]; ok {
		delete(f.files, path)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !f.dirs[path] {
		http.NotFound(w, &http.Request{})
		return
	}
	prefix := path + "/"
	for key := range f.files {
		if strings.HasPrefix(key, prefix) {
			delete(f.files, key)
		}
	}
	for key := range f.dirs {
		if key == path || strings.HasPrefix(key, prefix) {
			delete(f.dirs, key)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeDAV) propfind(w http.ResponseWriter, r *http.Request, path string) {
	if !f.dirs[path] && f.files[path] == nil {
		http.NotFound(w, &http.Request{})
		return
	}
	items := []davItem{{path: path, dir: f.dirs[path]}}
	if r.Header.Get("Depth") != "0" {
		items = append(items, f.children(path)...)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].path < items[j].path })
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
	for _, item := range items {
		writeDAVItem(&b, item, f.files[item.path])
	}
	b.WriteString(`</d:multistatus>`)
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(w, b.String())
}

func (f *fakeDAV) children(path string) []davItem {
	prefix := ""
	if path != "" {
		prefix = path + "/"
	}
	var out []davItem
	add := func(key string, dir bool) {
		rest := strings.TrimPrefix(key, prefix)
		if key == path || rest == "" || strings.Contains(rest, "/") {
			return
		}
		out = append(out, davItem{path: key, dir: dir})
	}
	for key := range f.dirs {
		add(key, true)
	}
	for key := range f.files {
		add(key, false)
	}
	return out
}

type davItem struct {
	path string
	dir  bool
}

func writeDAVItem(b *strings.Builder, item davItem, body []byte) {
	href := (&url.URL{Path: "/dav/" + item.path}).EscapedPath()
	if item.dir {
		fmt.Fprintf(b, `<d:response><d:href>%s/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, href)
		return
	}
	fmt.Fprintf(b, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>%s</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
		href, len(body), time.Now().UTC().Format(time.RFC1123))
}

func davRelPath(p string) string {
	return strings.Trim(strings.TrimPrefix(p, "/dav"), "/")
}

func davParent(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[:i]
	}
	return ""
}

func newTestDAV(t *testing.T) (Provider, *fakeDAV) {
	t.Helper()
	fake := newFakeDAV()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	cfg := Config{Provider: "webdav", Enabled: true, WebDAV: WebDAVConfig{
		BaseURL: srv.URL + "/dav", Username: "u", Password: "p", Prefix: "saopanel",
	}}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p, fake
}

func TestWebDAVPutCreatesParentCollections(t *testing.T) {
	p, fake := newTestDAV(t)
	key := "site/with space.txt"
	body := []byte("dav body")
	if err := p.Put(context.Background(), key, bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	if !fake.dirs["saopanel"] || !fake.dirs["saopanel/site"] {
		t.Fatalf("parent collections missing: %+v", fake.dirs)
	}
	if got := fake.files["saopanel/site/with space.txt"]; !bytes.Equal(got, body) {
		t.Fatalf("stored body=%q", got)
	}
	obj, err := p.Stat(context.Background(), key)
	if err != nil || obj.Size != int64(len(body)) {
		t.Fatalf("stat=%+v err=%v", obj, err)
	}
	var got bytes.Buffer
	if err := p.Get(context.Background(), key, &got); err != nil || !bytes.Equal(got.Bytes(), body) {
		t.Fatalf("get=%q err=%v", got.String(), err)
	}
	objs, err := p.List(context.Background(), "site/")
	if err != nil || len(objs) != 1 || objs[0].Key != key {
		t.Fatalf("list=%+v err=%v", objs, err)
	}
	if err := p.Delete(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(context.Background(), key); err != nil {
		t.Fatalf("delete must be idempotent: %v", err)
	}
}

func TestWebDAVFakeRequiresMKCOL(t *testing.T) {
	_, fake := newTestDAV(t)
	srv := httptest.NewServer(fake)
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/dav/saopanel/missing/x.txt", strings.NewReader("x"))
	req.SetBasicAuth("u", "p")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("fake accepted nested PUT without MKCOL: %d", res.StatusCode)
	}
}

func TestWebDAVMKCOLAlreadyExists(t *testing.T) {
	p, fake := newTestDAV(t)
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := p.Put(context.Background(), "site/"+name, strings.NewReader("x"), 1); err != nil {
			t.Fatalf("put %s: %v", name, err)
		}
	}
	if fake.mkcolExist == 0 {
		t.Fatal("expected at least one 405 MKCOL for an existing collection")
	}
}

func TestWebDAVMKCOLRedirectConfirmedByPropfind(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound} {
		p, fake := newTestDAV(t)
		fake.dirs["saopanel"] = true
		fake.dirs["saopanel/site"] = true
		fake.mkcolMoved = status
		if err := p.Put(context.Background(), "site/a.txt", strings.NewReader("x"), 1); err != nil {
			t.Fatalf("status %d: %v", status, err)
		}
	}
}

func TestWebDAVMKCOLFailureIsReported(t *testing.T) {
	p, fake := newTestDAV(t)
	fake.mkcolFail = http.StatusInternalServerError
	err := p.Put(context.Background(), "site/a.txt", strings.NewReader("x"), 1)
	if err == nil || !strings.Contains(err.Error(), "mkcol") {
		t.Fatalf("mkcol failure was swallowed: %v", err)
	}
	if len(fake.files) != 0 {
		t.Fatalf("object stored despite mkcol failure: %+v", fake.files)
	}
}

func TestWebDAVCollectionOccupiedByFile(t *testing.T) {
	p, fake := newTestDAV(t)
	fake.dirs["saopanel"] = true
	fake.files["saopanel/site"] = []byte("not a collection")
	err := p.Put(context.Background(), "site/a.txt", strings.NewReader("x"), 1)
	if err == nil || !strings.Contains(err.Error(), "mkcol") {
		t.Fatalf("file parent accepted as collection: %v", err)
	}
	if fake.files["saopanel/site/a.txt"] != nil {
		t.Fatal("object stored below a file")
	}
}

func TestWebDAVRejectsUnsafeKeys(t *testing.T) {
	p, fake := newTestDAV(t)
	bad := []string{"../escape", "/absolute", "a/../b", `a\b`, "a//b", "a/./b", "", "a/"}
	for _, key := range bad {
		if err := p.Put(context.Background(), key, strings.NewReader("x"), 1); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("put %q err=%v", key, err)
		}
		if _, err := p.Stat(context.Background(), key); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("stat %q err=%v", key, err)
		}
		if err := p.Delete(context.Background(), key); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("delete %q err=%v", key, err)
		}
	}
	if fake.requests != 0 {
		t.Fatalf("unsafe keys reached the network: %d requests", fake.requests)
	}
}
