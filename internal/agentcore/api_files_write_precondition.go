package agentcore

// File-write preconditions and the content-addressed etag. Split from
// api_files_write.go when the chunked upload added enough lines to cross the
// 400-line architecture budget; the handlers and this validation are still one
// surface.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"

	"saopanel/internal/core/policy"
)

func (s *APIServer) prepareFileWrite(w http.ResponseWriter, r *http.Request, path, rid string) (string, bool) {
	real, _, ok := s.prepareFileWriteState(w, r, path, rid)
	return real, ok
}

// fileWritePrecondition is what a successful prepare promised about the
// target: it did not exist (create-only) or it existed with expectedETag.
// A chunked upload stores it and re-applies it at complete, because the
// browser's If-Match header belongs to the init request, not the commit.
type fileWritePrecondition struct {
	createOnly   bool
	expectedETag string
}

// prepareFileWriteState is prepareFileWrite plus the precondition it accepted.
func (s *APIServer) prepareFileWriteState(w http.ResponseWriter, r *http.Request, path, rid string) (string, fileWritePrecondition, bool) {
	d := s.pol.DecideCreate(path, policy.ModeWrite)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return "", fileWritePrecondition{}, false
	}
	info, err := os.Lstat(d.Path)
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		writeFileOpError(w, err, rid)
		return "", fileWritePrecondition{}, false
	case err == nil && !info.Mode().IsRegular():
		writeAPIFieldError(w, rid, "path", "path is not a regular file")
		return "", fileWritePrecondition{}, false
	case err == nil && ifNoneMatchStar(r.Header.Get("If-None-Match")):
		// Answer the create guard before hashing the existing file: a chunked
		// init over a GB target must not read the whole old file just to say
		// "already exists".
		writeAPIError(w, http.StatusConflict, "already_exists", "file already exists", rid)
		return "", fileWritePrecondition{}, false
	case err != nil:
		// The target does not exist: only If-None-Match:* is meaningful, and
		// If-Match can never be satisfied.
		if strings.TrimSpace(r.Header.Get("If-Match")) != "" {
			writePreconditionFailed(w, rid, "")
			return "", fileWritePrecondition{}, false
		}
		return d.Path, fileWritePrecondition{createOnly: true}, true
	}
	current, err := fileETagAt(d.Path)
	if err != nil {
		writeFileOpError(w, err, rid)
		return "", fileWritePrecondition{}, false
	}
	if !checkOverwritePreconditions(w, r, current, rid) {
		return "", fileWritePrecondition{}, false
	}
	want, _, _ := parseIfMatch(r.Header.Get("If-Match"))
	return d.Path, fileWritePrecondition{expectedETag: want}, true
}

// checkOverwritePreconditions implements §7.2 for an existing file: a create
// guard, a mandatory strong If-Match, and a 409 with the current etag.
func checkOverwritePreconditions(w http.ResponseWriter, r *http.Request, current, rid string) bool {
	if ifNoneMatchStar(r.Header.Get("If-None-Match")) {
		writeAPIError(w, http.StatusConflict, "already_exists", "file already exists", rid)
		return false
	}
	want, present, valid := parseIfMatch(r.Header.Get("If-Match"))
	switch {
	case !valid:
		writeAPIFieldError(w, rid, "If-Match", "If-Match must be one strong etag")
		return false
	case !present:
		writeAPIError(w, http.StatusPreconditionRequired, "precondition_required",
			"If-Match is required to overwrite an existing file", rid)
		return false
	case want != current:
		writePreconditionFailed(w, rid, current)
		return false
	}
	return true
}

// parseIfMatch accepts exactly one strong etag. `*`, a list and a weak tag are
// argument errors, not a conflict (§7.2).
func parseIfMatch(raw string) (value string, present, valid bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", false, true
	}
	if v == "*" || strings.HasPrefix(v, "W/") || strings.Contains(v, ",") {
		return "", true, false
	}
	return v, true, true
}

// ifNoneMatchStar reports whether the header carries the create-only wildcard.
func ifNoneMatchStar(raw string) bool {
	for _, part := range strings.Split(raw, ",") {
		if strings.TrimSpace(part) == "*" {
			return true
		}
	}
	return false
}

// fileETag is the content-addressed etag of §7.5. The quotes are part of the
// value: a client sends them back verbatim in If-Match.
func fileETag(sha string) string { return `"file:` + sha + `"` }

// fileETagAt hashes an existing file. A precondition needs the current bytes,
// not a stat: a same-size rewrite must still change the etag.
func fileETagAt(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fileETag(hex.EncodeToString(h.Sum(nil))), nil
}

// readFileWriteBody enforces the 4 MiB write bound while reading. A chunked
// request has ContentLength -1, so MaxBytesReader is the real gate; the
// ContentLength check only avoids reading a body we already know is too big.
