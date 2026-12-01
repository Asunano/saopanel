package storage

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ensureCollections makes a nested PUT possible on WebDAV servers that do not
// create intermediate collections themselves. It walks the configured prefix
// and the key's parent directories from the top down, issuing MKCOL for each.
func (p *webDAVProvider) ensureCollections(ctx context.Context, key string) error {
	for _, dir := range parentCollections(p.prefix, key) {
		if err := p.ensureCollection(ctx, dir); err != nil {
			return err
		}
	}
	return nil
}

// parentCollections returns every directory that must exist before key can be
// written, relative to the provider base URL. The file name itself and the
// base URL (root) are never included.
func parentCollections(prefix, key string) []string {
	segments := make([]string, 0, 8)
	if prefix = strings.Trim(prefix, "/"); prefix != "" {
		segments = append(segments, strings.Split(prefix, "/")...)
	}
	segments = append(segments, strings.Split(key, "/")...)
	segments = segments[:len(segments)-1]
	dirs := make([]string, 0, len(segments))
	for i := 1; i <= len(segments); i++ {
		dirs = append(dirs, strings.Join(segments[:i], "/"))
	}
	return dirs
}

// ensureCollection creates one collection. WebDAV servers answer MKCOL with a
// wide range of statuses when the collection already exists (405 is the RFC
// default, but 301/302/409 are common), so those are confirmed with PROPFIND
// instead of being trusted blindly.
func (p *webDAVProvider) ensureCollection(ctx context.Context, dir string) error {
	req, err := http.NewRequestWithContext(ctx, "MKCOL", p.collectionAt(dir).String(), nil)
	if err != nil {
		return fmt.Errorf("storage: webdav mkcol %q: %w", dir, err)
	}
	res, err := p.sendNoRedirect(req)
	if err != nil {
		return fmt.Errorf("storage: webdav mkcol %q: %w", dir, err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusCreated, http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusMethodNotAllowed, http.StatusMovedPermanently, http.StatusFound,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect, http.StatusConflict:
		if err := p.confirmCollection(ctx, dir); err != nil {
			return fmt.Errorf("storage: webdav mkcol %q returned %d: %w", dir, res.StatusCode, err)
		}
		return nil
	default:
		return statusError{op: "webdav mkcol " + dir, status: res.StatusCode}
	}
}

// confirmCollection proves that dir exists and is a collection, not a file.
func (p *webDAVProvider) confirmCollection(ctx context.Context, dir string) error {
	ms, err := p.propfind(ctx, p.collectionAt(dir), "0")
	if err != nil {
		return err
	}
	for i := range ms.Responses {
		prop := firstProp(ms.Responses[i])
		if prop != nil && prop.ResourceType.Collection != nil {
			return nil
		}
	}
	return fmt.Errorf("collection %q is missing after mkcol", dir)
}

// collectionAt builds the URL of a collection in the provider tree. Unlike
// collectionURL it takes a path that already contains the configured prefix,
// which is what ensureCollections walks.
func (p *webDAVProvider) collectionAt(rel string) *url.URL {
	u := *p.base
	u.Path = strings.TrimSuffix(joinURLPath(p.base.Path, rel), "/") + "/"
	u.RawPath = ""
	u.RawQuery = ""
	return &u
}
