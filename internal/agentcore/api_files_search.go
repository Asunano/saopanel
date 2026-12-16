package agentcore

// The one searching read endpoint of the P2a file surface. It lives in its own
// file because api_files.go is already at the rule-8 size budget; the walk and
// its policy filter are also the only part of that surface that visits paths
// the caller did not name.

import (
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/pkg/agentapi"
)

// handleFileSearch answers GET /v1/files/search?root=&q=&limit=. Names are
// matched case-insensitively by base name, recursively, but a hit is only
// reported once the policy still allows reading it.
func (s *APIServer) handleFileSearch(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileAPIWired(w, rid) {
		return
	}
	root, ok := apiAbsPathArg(w, r, rid, "root")
	if !ok {
		return
	}
	query := r.URL.Query().Get("q")
	if query == "" {
		writeAPIFieldError(w, rid, "q", "q is required")
		return
	}
	pol := s.filePolicy(r)
	dir, ok := s.searchRoot(w, pol, root, rid)
	if !ok {
		return
	}
	limit := fileListLimit(r)
	items, truncated, err := s.walkSearch(pol, dir, query, limit, fileListHidden(r))
	if err != nil {
		writeFileAPIError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileSearch{
			Root: dir, Query: query, Items: items, Truncated: truncated, Limit: limit,
		},
		RequestID: rid,
	})
}

// searchRoot opens root through policy.Open (O_NOFOLLOW) and requires a
// directory. Opening instead of just deciding means a symlink cannot be
// swapped in as the search root between the check and the walk, and the
// resolved path on the handle is what WalkDir then visits.
func (s *APIServer) searchRoot(w http.ResponseWriter, pol *policy.Policy, root, rid string) (string, bool) {
	f, err := pol.Open(root, policy.ModeRead)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeFileAPIError(w, err, rid)
		return "", false
	}
	if !info.IsDir() {
		writeAPIFieldError(w, rid, "root", "root is not a directory")
		return "", false
	}
	return filepath.Clean(f.Name()), true
}

// walkSearch collects the hits under dir. Three filters keep the result
// honest: dot entries are pruned (they never inherit a parent grant), WalkDir
// does not follow symlinks and anything that is not a regular file or a
// directory is dropped, and every candidate is re-decided. A refused candidate
// is skipped instead of failing the request: one out-of-policy path deeper in
// the tree must not turn the whole search into a 403.
func (s *APIServer) walkSearch(pol *policy.Policy, dir, query string, limit int, hidden bool) ([]agentapi.FileEntry, bool, error) {
	needle := strings.ToLower(query)
	items := make([]agentapi.FileEntry, 0, limit)
	err := filepath.WalkDir(dir, func(p string, de fs.DirEntry, err error) error {
		if err != nil || p == dir {
			// An unreadable subtree is skipped, not fatal: the caller asked
			// for a name, not for a complete census.
			return nil
		}
		if !hidden && strings.HasPrefix(de.Name(), ".") {
			if de.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !de.IsDir() && !de.Type().IsRegular() {
			return nil
		}
		if !strings.Contains(strings.ToLower(de.Name()), needle) {
			return nil
		}
		d := pol.Decide(p, policy.ModeRead)
		info, statErr := de.Info()
		if !d.Allowed || statErr != nil {
			return nil
		}
		items = append(items, newFileEntry(d.Path, de.Name(), info))
		if len(items) >= limit {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	return items, len(items) >= limit, nil
}
